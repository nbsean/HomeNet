#!/usr/bin/env python3
# SPDX-License-Identifier: GPL-3.0-or-later
"""Rehearse retirement in a brand new source tree. Never remove files in the checkout."""
from __future__ import annotations
import os
from pathlib import Path
import re
import shutil
import subprocess
import sys

ROOT = Path(__file__).resolve().parents[3]
REMOVE = (
    "internal/pkgmgr/opkg", "scripts/packages/opkg", "packaging/opkg", "tests/packages/opkg",
    "packaging/homenet/build-ipk.sh", "packaging/homenet-access/build-ipk.sh",
    "luci-app-homenet/build-ipk.sh", "homenet-web/build-ipk.sh",
    ".github/workflows/validate-ipk.yml", ".github/workflows/validate-opkg.yml",
    "docs/legacy-opkg.md",
)
HISTORY = {"CHANGELOG.md", "tests/go_port_map.tsv"}
LEGACY = re.compile(r"(?<![a-z])opkg\b|\.ipk\b|~rc|/opkg/|ipk_max|build-ipk", re.I)


def main():
    dest = Path(sys.argv[1]).resolve()
    if dest.exists() or ROOT in dest.parents or any(not (ROOT / p).exists() for p in REMOVE):
        raise SystemExit("Need a new sibling tree and a current retirement manifest")
    os.environ.pop("HN_PACKAGE_BACKENDS", None)
    os.environ.pop("HN_GENERATED_ROOT", None)
    shutil.copytree(ROOT, dest, symlinks=True, ignore=shutil.ignore_patterns(
        ".git", "node_modules", "dist", "__pycache__", ".pytest_cache", ".venv", "test-results"))
    for name in REMOVE:
        path = dest / name
        if dest not in path.resolve().parents or path.is_symlink():
            raise SystemExit("Unsafe temporary path")
        if path.is_dir():
            shutil.rmtree(path)
        else:
            path.unlink()
    # The disposable tree drops the legacy guide. Preserve the historical
    # wording while removing the link to the deliberately retired page.
    log = dest / "CHANGELOG.md"
    log.write_text(re.sub(r"\[([^\]]+)\]\(docs/legacy-opkg\.md\)", r"\1", log.read_text()))
    catalog = dest / "scripts/packages/catalog.py"
    text = catalog.read_text()
    old = 'BACKENDS = ("apk", "opkg")'
    if text.count(old) != 1:
        raise SystemExit("Check backend registration")
    catalog.write_text(text.replace(old, 'BACKENDS = ("apk",)'))
    for args in (("packages/assemble.py", "--write"), ("release-version.py", "--write-docs"),
                 ("packages/assemble.py", "--check"), ("release-version.py",)):
        subprocess.run([sys.executable, "-B", "scripts/" + args[0], *args[1:]], cwd=dest, check=True)
    found = []
    for p in dest.rglob("*"):
        name = p.relative_to(dest).as_posix()
        if p.is_symlink() or not p.is_file() or name in HISTORY:
            continue
        try:
            text = p.read_text()
        except UnicodeError:
            continue
        if LEGACY.search(text):
            found.append(name)
    if found:
        raise SystemExit("Legacy references: " + ", ".join(sorted(found)))
    print("Single backend source verified")


if __name__ == "__main__":
    main()
