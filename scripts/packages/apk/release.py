# SPDX-License-Identifier: GPL-3.0-or-later
"""OpenWrt APK v3. Only the pinned host tool interprets ADB bytes."""
from __future__ import annotations

import hashlib
import json
import os
from pathlib import Path
import shutil
import subprocess
import tempfile

from packaging.common.files import directory_mode, hooks, ROOT
from scripts.packages.catalog import minimum


def digest(data):
    return hashlib.sha256(data).hexdigest()


def tool(*args):
    executable = Path(os.environ["HN_APK"]).absolute()
    lock = (ROOT / "packaging/apk/toolchain.lock").read_text().splitlines()
    base = executable.parents[1]
    if executable != base / "bin/apk":
        raise ValueError("Expected ImageBuilder bin/apk")
    for row in lock[1:]:
        expected, name = row.split()
        path = base / name
        if path.is_symlink() or digest(path.read_bytes()) != expected:
            raise ValueError("ImageBuilder checksum mismatch")
    return subprocess.check_output([executable, "--no-network", "--repositories-file", "/dev/null", *args])


def prepare(asset, files):
    # OpenWrt's package list and sysupgrade plumbing live in the payload.
    base = "lib/apk/packages/" + asset.package
    names = "".join("/" + p + "\n" for p in sorted(files))
    files[base + ".list"] = ("file", 0o644, names.encode())
    config = asset.description["config"]
    if config:
        names = "".join(p + "\n" for p in config)
        hashes = "".join(p + " " + digest(files[p[1:]][2]) + "\n" for p in config)
        files[base + ".conffiles"] = ("file", 0o644, names.encode())
        files[base + ".conffiles_static"] = ("file", 0o644, hashes.encode())


def lifecycle(package):
    common = hooks(package)
    result = {}
    for phase in ("pre", "post"):
        for action in ("install", "upgrade", "deinstall"):
            body = b'#!/bin/sh\n[ "${IPKG_NO_SCRIPT:-}" != 1 ] || exit 0\n'
            origin = ""
            if action == "upgrade":
                body += b"export PKG_UPGRADE=1\n"
            if action == "deinstall":
                origin = "prerm" if phase == "pre" else "postrm"
            elif phase == "post":
                origin = "postinst"
            elif action == "upgrade" and package == "luci-app-homenet":
                body += b"set -- upgrade\n"
                origin = "prerm"
            body += common.get(origin, b"exit 0\n").removeprefix(b"#!/bin/sh\n")
            result[f"{phase}-{action}"] = body
    return result


def metadata(a):
    spec = a.description
    info = dict(name=a.package, version=a.native, arch=a.arch, license="GPL-3.0-or-later",
                description=spec["description"], origin=a.package, maintainer="HomeNet")
    if spec["depends"]:
        info["depends"] = sorted(p if p != "homenet" else "homenet>=" + minimum(a.backend, a.version)
                                 for p in spec["depends"])
    return info


def dump(path):
    return json.loads(tool("adbdump", "--format", "json", path))


def verify(path):
    keys = Path(os.environ["HN_APK_KEYS"])
    if not keys.is_dir() or not any(keys.glob("*.pub")):
        raise ValueError("Missing trusted HomeNet keys")
    tool("--keys-dir", keys, "verify", path)


def build(asset, job, target):
    if os.geteuid() != 0:
        raise ValueError("Run in an isolated root build container to normalize APK uid/gid")
    args = ["mkpkg", "--files", job / "data"]
    for key, value in metadata(asset).items():
        args.extend(["--info", key + ":" + (" ".join(value) if isinstance(value, list) else value)])
    for name, body in lifecycle(asset.package).items():
        (job / name).write_bytes(body)
        args.extend(["--script", name + ":" + str(job / name)])
    unsigned = job / "unsigned.apk"
    tool(*args, "--output", unsigned)
    # A public rebuild consumes only externally signed, immutable inputs.
    # Local smoke tests issue disposable signatures on the identical tree.
    stage = os.environ.get("HN_UNSIGNED_STAGE")
    if stage and (stage == "access") == (asset.package == "homenet-access"):
        if stage not in ("access", "remaining") or os.environ.get("HN_APK_TEST_KEY"):
            raise ValueError("Invalid unsigned phase")
        shutil.copyfile(unsigned, target)
        return digest(unsigned.read_bytes())
    test_key = os.environ.get("HN_APK_TEST_KEY")
    signed = os.environ.get("HN_SIGNED_INPUTS")
    if bool(test_key) == bool(signed):
        raise ValueError("Supply signed inputs or a disposable test key, never both")
    if signed:
        shutil.copyfile(Path(signed) / asset.filename, target)
    else:
        tool(*args, "--sign-key", test_key, "--output", target)
    verify(target)
    if dump(unsigned) != dump(target):
        raise ValueError("Signing changed APK metadata or payload")
    return digest(unsigned.read_bytes())


def extract(path, folder):
    tool("--keys-dir", os.environ["HN_APK_KEYS"], "extract", "--no-chown", "--destination", folder, path)


def program(path, package):
    verify(path)
    with tempfile.TemporaryDirectory() as tmp:
        extract(path, tmp)
        exe = Path(tmp) / "usr/bin" / package
        if not exe.is_file() or exe.is_symlink() or not 0 < exe.stat().st_size <= 16 << 20:
            raise ValueError("Invalid program")
        return exe.read_bytes()


def inspect(asset, path):
    verify(path)
    data = dump(path)
    info = data["info"].copy()
    size = info.pop("installed-size")
    info.pop("hashes")
    if info != metadata(asset) or set(data) != {"info", "scripts", "paths"}:
        raise ValueError("Unexpected package metadata: " + asset.filename)
    scripts = {k: v.encode() for k, v in data["scripts"].items()}
    if lifecycle(asset.package) != scripts:
        raise ValueError("Unexpected package hooks")
    files, times, dirs = {}, {}, set()
    with tempfile.TemporaryDirectory() as tmp:
        for group in data["paths"]:
            name = group.get("name", "")
            if (name in dirs or name.startswith("/") or ".." in name or
                    group["acl"] != dict(mode=directory_mode(name), user="root", group="root")):
                raise ValueError("Unexpected directory or owner: " + name)
            dirs.add(name)
            for entry in group.get("files", []):
                fn = entry["name"]
                dest = (name + "/" if name else "") + fn
                if (not fn or "/" in fn or fn in (".", "..") or dest in files or
                        entry["acl"] != dict(mode=entry["acl"]["mode"], user="root", group="root")):
                    raise ValueError("Unexpected APK member or owner")
                times[dest] = entry["mtime"]
                files[dest] = entry
        expected_dirs = {str(d) for p in files for d in Path(p).parents if str(d) != "."}
        if dirs != expected_dirs | {""}:
            raise ValueError("Unexpected directory layout")
        extract(path, tmp)
        for name, entry in files.items():
            item = Path(tmp) / name
            if "target" in entry:
                kind, value = "link", os.readlink(item).encode()
                if entry["target"] != "00a0" + value.hex():
                    raise ValueError("Unexpected link target")
            else:
                if not item.is_file() or item.is_symlink():
                    raise ValueError("Invalid file")
                kind, value = "file", item.read_bytes()
                if digest(value) != entry["hash"]:
                    raise ValueError("Invalid payload hash")
            if len(value) != entry["size"]:
                raise ValueError("Invalid member size")
            files[name] = (kind, entry["acl"]["mode"], value)
    if size != sum(len(v) for kind, _, v in files.values() if kind == "file"):
        raise ValueError("Invalid installed size")
    return files, scripts, size, times, {}
