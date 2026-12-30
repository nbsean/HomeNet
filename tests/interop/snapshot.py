#!/usr/bin/env python3
# SPDX-License-Identifier: GPL-3.0-or-later
"""Seal reviewed local test inputs for route-b.cjs. The digest travels separately."""
from __future__ import annotations

import argparse
import hashlib
import json
from pathlib import Path
import shutil


def digest(path):
    return hashlib.sha256(path.read_bytes()).hexdigest()


def seal(args):
    root = args.output
    root.mkdir()
    for name in ("core", "serve"):
        shutil.copy(getattr(args, name), root / name)
    for name in ("contracts", "www"):
        source = getattr(args, name)
        if any(p.is_symlink() or not p.is_file() for p in source.iterdir()):
            raise ValueError("Unexpected snapshot entry")
        shutil.copytree(source, root / name)
    shutil.copy(args.services, root / "services.json")
    files = {p.relative_to(root).as_posix(): digest(p) for p in root.rglob("*") if p.is_file()}
    lock = root / "lock.json"
    lock.write_text(json.dumps({"label": args.label, "files": files}, sort_keys=True))
    print(digest(lock))


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--label", required=True)
    for flag in ("core", "serve", "www", "contracts", "services", "output"):
        parser.add_argument("--" + flag, type=Path, required=True)
    seal(parser.parse_args())
