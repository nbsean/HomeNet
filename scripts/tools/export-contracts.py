#!/usr/bin/env python3
# SPDX-License-Identifier: GPL-3.0-or-later
"""Export only immutable Git objects. The candidate mode never claims a commit."""
from __future__ import annotations

import argparse
import hashlib
import json
from pathlib import Path
import re
import subprocess
import zipfile

ROOT = Path(__file__).resolve().parents[2]


def git(*args):
    return subprocess.check_output(["git", *args], cwd=ROOT)


def export(target, commit):
    if commit:
        if not re.fullmatch("[a-f0-9]{40}", commit) or git("cat-file", "-t", commit) != b"commit\n":
            raise ValueError("Expected full commit id")
        names = git("ls-tree", "--name-only", commit + ":contracts").decode().splitlines()
        def read(name):
            return git("show", commit + ":" + name)
    else:
        names = [p.name for p in (ROOT / "contracts").iterdir()]
        def read(name):
            return (ROOT / name).read_bytes()
    data = {"VERSION": read("VERSION"), "services.json": read("homenet-web/assets/services.json")}
    for name in names:
        if name != "README.md" and not re.fullmatch(r"[a-z0-9_.-]+\.json", name):
            raise ValueError("Unexpected contract " + name)
        path = "contracts/" + name
        data[path] = read(path)
    manifest = {"commit": commit, "sha256": {n: hashlib.sha256(v).hexdigest() for n, v in data.items()},
                "contract": json.loads(data["contracts/status.schema.json"])["properties"]["contract"]["const"],
                "compatibility": json.loads(data.get("contracts/compatibility.json", b"null"))}
    data["manifest.json"] = json.dumps(manifest, sort_keys=True, indent=2).encode()
    with zipfile.ZipFile(target, "x") as archive:
        for name, content in sorted(data.items()):
            info = zipfile.ZipInfo(name)
            info.create_system = 3
            info.external_attr = 0o100444 << 16
            archive.writestr(info, content)
    print(hashlib.sha256(target.read_bytes()).hexdigest())


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    mode = parser.add_mutually_exclusive_group(required=True)
    mode.add_argument("--commit")
    mode.add_argument("--candidate", action="store_true", help="local uncommitted rehearsal only")
    parser.add_argument("output", type=Path)
    args = parser.parse_args()
    export(args.output, args.commit)
