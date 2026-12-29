#!/usr/bin/env python3
# SPDX-License-Identifier: GPL-3.0-or-later
"""Exercise the exact shared staging path twice, independent of native tooling."""
from __future__ import annotations
import os
from pathlib import Path
import sys
import tempfile

sys.path.insert(0, str(Path(__file__).resolve().parents[2]))
from packaging.common.files import catalog, payload, stage


def snapshot(root):
    result = {}
    for path in root.rglob("*"):
        name = str(path.relative_to(root))
        if path.is_symlink():
            value = ("link", os.readlink(path).encode())
        elif path.is_file():
            value = ("file", path.read_bytes())
        else:
            continue
        result[name] = value[0], path.lstat().st_mode & 0o7777, value[1]
    return result


def main(package, dest, binary=None):
    spec = catalog.spec(package)
    program = Path(binary).read_bytes() if binary else None
    epoch = int(os.environ.get("SOURCE_DATE_EPOCH", "1767225600"))
    with tempfile.TemporaryDirectory() as secondary:
        reference = payload(spec, program)
        for folder in (Path(dest), Path(secondary) / "tree"):
            stage(folder, payload(spec, program), epoch)
            if snapshot(folder) != reference:
                raise SystemExit("Staging differs from the shared package definition")
    print(f"{package} payload reproducible: {len(reference)} installed members")


if __name__ == "__main__":
    main(*sys.argv[1:])
