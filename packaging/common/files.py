#!/usr/bin/env python3
# SPDX-License-Identifier: GPL-3.0-or-later
"""Shared payload and SDK lifecycle definitions."""
from __future__ import annotations

import os
import re
import subprocess
import sys
import tempfile
from pathlib import Path

ROOT = Path(__file__).resolve().parents[2]
sys.path.insert(0, str(ROOT))
from scripts.packages import catalog
from scripts.release.prepare import MANAGER, manager_path, web_root
from scripts.ci.size_limits import limits, package_limits


def hooks(package):
    spec = catalog.spec(package)
    base = ROOT / spec["source"]
    result = {}
    for name in spec["hooks"]:
        if (base / "Makefile").is_file():
            block = rf"^define Package/{package}/{name}\n(.*?)^endef$"
            text, = re.findall(block, (base / "Makefile").read_text(), re.M | re.S)
            result[name] = text.replace("$$", "$").encode()
        else:
            result[name] = (base / (name + ".sh")).read_bytes()
        if not result[name].startswith(b"#!/bin/sh\n"):
            raise ValueError("Invalid hook")
    return result


def source_bytes(src):
    if src == "@BOOT@":
        base = ROOT / "packaging/homenet-access"
        boot = (base / "boot.init").read_bytes()
        marker = b"# @paths\n"
        if boot.count(marker) != 1:
            raise ValueError("Access paths marker missing")
        return boot.replace(marker, marker + (base / "paths.sh").read_bytes()).replace(b"# shellcheck shell=sh\n", b"")
    if src == MANAGER:
        path = manager_path(ROOT)
    elif src.startswith("homenet-web/www/"):
        path = web_root(ROOT) / src
    else:
        path = ROOT / src
    if not path.is_file() or path.is_symlink() or not path.stat().st_size:
        raise ValueError("Missing or empty payload: " + src)
    if path.suffix in (".css", ".js"):
        package, _, rel = src.partition("/")
        script = "strip-www.awk" if package == "homenet-web" else "strip.awk"
        return subprocess.check_output(["awk", "-v", "mode=" + path.suffix[1:], "-v",
            "rel=" + rel.replace("htdocs/", "www/"), "-f", ROOT / package / script, path])
    return path.read_bytes()


def payload(spec, binary):
    result = {}
    for row in spec["files"]:
        mode, dest, src = row.split()
        if dest in result or not re.fullmatch(r"[a-zA-Z0-9_.-]+(?:/[a-zA-Z0-9_.-]+)*", dest) or ".." in dest:
            raise ValueError("Invalid payload path")
        if mode == "symlink":
            result[dest] = ("link", 0o777, src.encode())
        else:
            data = binary if src == "@BINARY@" else source_bytes(src)
            if not data:
                raise ValueError("Missing file: " + dest)
            result[dest] = ("file", int(mode, 8), data)
    if spec["name"] == "homenet-web":
        www = [v[2] for k, v in result.items() if k.startswith("usr/share/homenet/www/")]
        if any(re.search(rb"createMockTransport|mock=1|hn-mock|__HN_TRANSPORT__", data, re.I) for data in www):
            raise ValueError("Mock transport in shipped assets")
        size = sum(map(len, www))
        cap = limits()["WWW_SHIPPED_CAP"]
        if not 0 < size <= cap:
            raise ValueError(f"shipped www/ is {size} B (cap {cap})")
    return result


def directory_mode(name):
    # Both package managers can replace existing directory permissions on upgrade.
    return 0o700 if name in ("etc/homenet", "etc/homenet/keys.d") else 0o755


def stage(folder, files, epoch):
    folder.mkdir()
    for name, (kind, mode, data) in sorted(files.items()):
        path = folder / name
        path.parent.mkdir(parents=True, exist_ok=True)
        if kind == "link":
            path.symlink_to(data.decode())
        else:
            path.write_bytes(data)
            path.chmod(mode)
    for path in [folder, *folder.rglob("*")]:
        if not path.is_symlink() and path.is_dir():
            path.chmod(directory_mode(path.relative_to(folder).as_posix()))
        os.utime(path, (epoch, epoch), follow_symlinks=False)


def build(asset, out, binary=None):
    if asset.package == "homenet-web":
        source = sum(p.stat().st_size for p in (web_root(ROOT) / "homenet-web/www").iterdir() if p.is_file())
        if not 0 < source <= limits()["WWW_SOURCE_CAP"]:
            raise ValueError("Generated www/ exceeds the source budget")
    epoch = int(os.environ.get("SOURCE_DATE_EPOCH", "1767225600"))
    if not 0 <= epoch <= 2**32-1:
        raise ValueError("Invalid SOURCE_DATE_EPOCH")
    os.environ.update(SOURCE_DATE_EPOCH=str(epoch), LC_ALL="C", TZ="UTC")
    os.umask(0o022)
    out.mkdir(exist_ok=True, parents=True)
    with tempfile.TemporaryDirectory() as tmp:
        job = Path(tmp)
        if asset.package == "homenet-access" and binary is None:
            binary = job / "program"
            subprocess.run(["go", "build", "-gcflags=all=-l", "-trimpath", "-buildvcs=false",
                            "-ldflags=-s -w", "-o", binary, "./cmd/homenet-access"], cwd=ROOT,
                           env=dict(os.environ, GOARCH=asset.cpu, GOOS="linux", CGO_ENABLED="0"), check=True)
        files = payload(asset.description, binary.read_bytes() if binary else None)
        asset.handler.prepare(asset, files)
        stage(job / "data", files, epoch)
        target = out / asset.filename
        unsigned = asset.handler.build(asset, job, target)
        if unsigned and os.environ.get("HN_UNSIGNED_PROOF"):
            with Path(os.environ["HN_UNSIGNED_PROOF"]).open("a") as log:
                log.write(f"{unsigned}  {asset.filename}\n")
        if asset.package == "homenet" and not 0 < target.stat().st_size <= package_limits(asset.backend):
            raise ValueError("Size limit: " + asset.filename)
        return target


def main(name, package, args):
    spec = catalog.spec(package)
    if args == ["--manifest"]:
        print(*spec["files"], sep="\n")
        return
    if args == ["--depends"]:
        print(", ".join(spec["depends"]))
        return
    b = catalog.backend(name)
    arch = args.pop(0) if spec["binary"] else b.INDEPENDENT
    binary = Path(args.pop(0)) if package == "homenet" else None
    out = Path(args.pop(0)) if args else ROOT / spec["source"] / "dist"
    revision = int(os.environ.get("PKG_RELEASE", "0" if package == "homenet-access" else str(catalog.REVISION)))
    a = catalog.Asset(name, package, arch, catalog.VERSION, revision)
    if args or a not in catalog.matrix(revision=revision):
        raise SystemExit("Unexpected arguments or architecture")
    print(build(a, out.resolve(), binary))


if __name__ == "__main__":
    main(sys.argv[1], sys.argv[2], sys.argv[3:])
