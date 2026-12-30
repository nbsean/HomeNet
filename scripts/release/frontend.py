#!/usr/bin/env python3
# SPDX-License-Identifier: GPL-3.0-or-later
"""Fetch attested release inputs once. All other entry points are offline."""
from __future__ import annotations

import argparse
from functools import lru_cache
import hashlib
import io
import json
import os
from pathlib import Path
import re
import runpy
import stat
import subprocess
import sys
import tarfile
import tempfile

ROOT = Path(__file__).resolve().parents[2]
sys.path.insert(0, str(ROOT))
from scripts.ci.size_limits import limits
from scripts.release.prepare import SENSITIVE, checked

CLIENTS = ("homenet-web", "luci-app-homenet")
STATIC = "frontend/static.json"
PIN = "homenet-web/assets/web.sha256"
WWW = "homenet-web/www/"
SHIPPED = "homenet-web/installed/usr/share/homenet/www/"
MOCK = re.compile(rb"createMockTransport|mock=1|hn-mock|__HN_TRANSPORT__", re.I)
MAX_BYTES = 4 * 1024 * 1024


def sha(data):
    return hashlib.sha256(data).hexdigest()


def require(ok, message):
    if not ok:
        raise ValueError(message)


def read_lock(source):
    lock = json.loads((source / "frontend.lock.json").read_bytes())
    require(lock["schema"] == 1 and lock["repository"] == "nbsean/HomeNet-web"
            and lock["workflow"] == ".github/workflows/release-frontend.yml", "Unexpected frontend producer")
    require(re.fullmatch(r"\d+\.\d+\.\d+(?:-rc\.[1-9]\d*)?", lock["version"])
            and lock["version"] == (source / "VERSION").read_text().strip(), "Frontend version mismatch")
    for name in ("commit", "contracts_commit"):
        require(re.fullmatch("[a-f0-9]{40}", lock[name]), "Invalid " + name)
    for name in ("archive", "manifest", "inventory", "contracts", "web", "static", "services"):
        require(re.fullmatch("[a-f0-9]{64}", lock[name + "_sha256"]), "Invalid digest: " + name)
    require(sha((source / "internal/intent/services.json").read_bytes()) == lock["services_sha256"],
            "Service catalog changed. Update HomeNet-web and frontend.lock.json")
    return lock


def inventory(source, lock, raw):
    require(sha(raw) == lock["inventory_sha256"], "Frontend inventory digest mismatch")
    doc = json.loads(raw)
    for key in ("schema", "version", "web_sha256", "contracts_commit", "contracts_sha256", "source_commit"):
        require(doc[key] == lock["commit" if key == "source_commit" else key], "Frontend mismatch: " + key)
    entries = doc["files"]
    modes = {STATIC: "0644", PIN: "0644", "homenet-web/assets/loader.min.js": "0644",
             "homenet-web/assets/markup.json": "0644"}
    for package in CLIENTS:
        spec = json.loads((source / f"packaging/spec/{package}.json").read_bytes())
        for hook in spec["hooks"]:
            modes[f"{package}/hooks/{hook}"] = "0755"
        for row in spec["files"]:
            mode, dest, src = row.split()
            if mode == "symlink":  # Created by the packager, never extracted.
                continue
            require(src == f"{package}/installed/{dest}", "Unexpected frontend source " + src)
            modes[src] = mode
            if src.startswith(SHIPPED):
                modes[WWW + src[len(SHIPPED):]] = "0644"
    require(entries.keys() == modes.keys(), "Unexpected frontend inventory")
    for name, mode in modes.items():
        require(entries[name]["mode"] == mode and re.fullmatch(r"[a-zA-Z0-9_./-]+", name)
                and not name.startswith("/") and ".." not in name, "Invalid mode or path: " + name)
    return entries


def check_sizes(data):
    caps = limits()
    for prefix, key in ((WWW, "WWW_SOURCE_CAP"), (SHIPPED, "WWW_SHIPPED_CAP")):
        size = sum(len(v) for k, v in data.items() if k.startswith(prefix))
        require(0 < size <= caps[key], f"{key}: {size} B exceeds budget or empty")


@lru_cache(maxsize=64)
def scan(name, body):
    require(not MOCK.search(body) and not SENSITIVE.search(body), "Mock or credential marker: " + name)
    if name.startswith("homenet-web/") and name.endswith(".js"):
        require(b"SPDX-License-Identifier:" in body[:512], "Missing license: " + name)


def validate(source, lock, entries, data):
    require(data.keys() == entries.keys(), "Missing or unexpected frontend member")
    for name, body in data.items():
        item = entries[name]
        require(len(body) == item["size"] and sha(body) == item["sha256"], "Member digest mismatch: " + name)
        scan(name, body)
    check_sizes(data)
    digest = hashlib.sha256()
    for name in sorted(data):
        if name.startswith(WWW) or name in ("homenet-web/assets/loader.min.js", "homenet-web/assets/markup.json"):
            digest.update(name.encode() + b"\0" + hashlib.sha256(data[name]).digest())
    require(digest.hexdigest() == lock["web_sha256"] and data[PIN] == (digest.hexdigest() + "\n").encode(),
            "Web digest mismatch")
    require(sha(data[STATIC]) == lock["static_sha256"], "Static inventory mismatch")
    rows = json.loads(data[STATIC])["files"]
    installed = {k: v for k, v in entries.items() if k.startswith("homenet-web/installed/")}
    for row in rows:
        item = installed.pop("homenet-web/installed/" + row["path"])
        require(all(row[k] == item[k] for k in ("mode", "sha256")), "Static payload mismatch")
    require(not installed, "Incomplete static inventory")
    generate = runpy.run_path(str(source / "scripts/tools/generate-rpc.py"))["generate"]
    for package in CLIENTS:
        expected, = generate(source / "contracts", package).values()
        acl = data[f"{package}/installed/usr/share/rpcd/acl.d/{package}.json"]
        require(json.loads(acl) == json.loads(expected), "ACL mismatch: " + package)


def verify_stage(source, root):
    """Builders receive only a read-only stage, so authenticate its manifest again."""
    lock = read_lock(source)
    entries = inventory(source, lock, checked(root, "manifest.json"))
    require(stat.S_IMODE((root / "manifest.json").stat().st_mode) == 0o644, "Unsafe manifest mode")
    names = {p.relative_to(root).as_posix() for folder in (*CLIENTS, "frontend")
             for p in (root / folder).rglob("*") if p.is_symlink() or not p.is_dir()}
    require(names == entries.keys(), "Unexpected staged frontend inventory")
    data = {}
    for name, item in entries.items():
        require((root / name).is_file() and (root / name).stat().st_size == item["size"], "Member digest mismatch: " + name)
        data[name] = checked(root, name)
        require(stat.S_IMODE((root / name).stat().st_mode) == int(item["mode"], 8), "Unsafe mode: " + name)
    validate(source, lock, entries, data)
    return data


def archive_name(lock):
    return f"homenet-frontend-{lock['version']}.tar"


def consume(source, lock, folder):
    name = archive_name(lock)
    for path in (folder / name, folder / "SHA256SUMS"):
        require(path.is_file() and not path.is_symlink() and path.stat().st_size <= MAX_BYTES,
                "Missing or unsafe frontend input: " + str(path))
    sums = (folder / "SHA256SUMS").read_bytes()
    archive = (folder / name).read_bytes()
    require(sha(sums) == lock["manifest_sha256"] and sums == f"{lock['archive_sha256']}  {name}\n".encode(),
            "SHA256SUMS mismatch")
    require(sha(archive) == lock["archive_sha256"], "Frontend archive digest mismatch")
    data, modes = {}, {}
    with tarfile.open(fileobj=io.BytesIO(archive), mode="r:") as tar:
        for member in tar:
            key = member.name
            require(member.type in (tarfile.REGTYPE, tarfile.AREGTYPE) and not member.linkname
                    and not member.sparse and key not in data and 0 < member.size <= MAX_BYTES,
                    "Unsafe or duplicate tar member: " + key)
            data[key] = tar.extractfile(member).read()
            modes[key] = member.mode
    raw = data.pop("manifest.json")
    entries = inventory(source, lock, raw)
    require(modes.pop("manifest.json") == 0o644 and
            modes == {k: int(v["mode"], 8) for k, v in entries.items()}, "Tar permissions or inventory mismatch")
    validate(source, lock, entries, data)
    data["manifest.json"] = raw
    modes["manifest.json"] = 0o644
    return data, modes


def unpack(source, dest):
    folder = os.environ.get("HN_FRONTEND_CACHE")
    require(folder and Path(folder).is_absolute(), "Set HN_FRONTEND_CACHE to the absolute verified download directory")
    data, modes = consume(source, read_lock(source), Path(folder))
    # Write only allowlisted files after every check. Never use tar.extractall.
    for name, body in data.items():
        path = dest / name
        path.parent.mkdir(parents=True, exist_ok=True)
        with path.open("xb") as out:
            out.write(body)
        path.chmod(modes[name])


def fetch(dest):
    lock = read_lock(ROOT)
    tag = "v" + lock["version"]
    repo = lock["repository"]
    names = (archive_name(lock), "SHA256SUMS")
    with tempfile.TemporaryDirectory(dir=dest.parent) as tmp:
        folder = Path(tmp)
        subprocess.run(["gh", "release", "download", tag, "-R", repo, "-D", tmp,
                        "-p", names[0], "-p", names[1]], check=True)
        for name in names:
            subprocess.run(["gh", "attestation", "verify", folder / name, "-R", repo,
                            "--signer-workflow", repo + "/" + lock["workflow"], "--source-ref", "refs/tags/" + tag,
                            "--source-digest", lock["commit"], "--signer-digest", lock["commit"],
                            "--deny-self-hosted-runners"], check=True)
        consume(ROOT, lock, folder)
        dest.mkdir()
        for name in names:
            (folder / name).rename(dest / name)
            print("Verified", name, sha((dest / name).read_bytes()))


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--fetch", type=Path, required=True, help="new cache directory")
    args = parser.parse_args()
    try:
        fetch(args.fetch)
    except (ValueError, KeyError, TypeError, OSError, tarfile.TarError, subprocess.CalledProcessError) as exc:
        parser.error(str(exc))
