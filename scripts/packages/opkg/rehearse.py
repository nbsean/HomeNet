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
    "tests/interop/openwrt.sh", "tests/interop/restore.sh",
)
LEGACY = re.compile(r"(?<![a-z])opkg\b|\.ipk\b|~rc|/opkg/|ipk_max|build-ipk|homenet-ipk-rootfs", re.I)


def select_package_jobs(text):
    """Keep the APK job verbatim. Fail closed if the job inventory changes."""
    retired = {"legacy", "installer", "homenet-ipk-rootfs", "openwrt-rootfs"}
    header, jobs = re.split(r"(?m)^jobs:\n", text)
    # Split only at job boundaries, never inside env, matrices or run blocks.
    blocks = re.split(r"(?m)(?=^  \S)", jobs)
    selected = {}
    for block in blocks:
        if not block:
            continue
        match = re.match(r"  ([\w-]+):\n", block)
        if not match or match[1] in selected:
            raise SystemExit("Invalid or duplicate package job")
        selected[match[1]] = block
    if selected.keys() != retired | {"native"}:
        raise SystemExit("Check package workflow jobs")
    native = selected["native"]
    for marker in ("HN_APK_TEST_KEY=", "tests/packages/apk/rootfs.sh", "if: always()"):
        if marker not in native:
            raise SystemExit("Missing APK check: " + marker)
    return header + "jobs:\n" + native.rstrip() + "\n"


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
    workflow = dest / ".github/workflows/validate-packages.yml"
    if workflow.resolve() != workflow:
        raise SystemExit("Unsafe workflow path")
    workflow.write_text(select_package_jobs(workflow.read_text()))
    catalog = dest / "scripts/packages/catalog.py"
    text = catalog.read_text()
    old = 'BACKENDS = ("apk", "opkg")'
    if text.count(old) != 1:
        raise SystemExit("Check backend registration")
    catalog.write_text(text.replace(old, 'BACKENDS = ("apk",)'))
    for args in (("packages/assemble.py", "--write"), ("release/release-version.py", "--write-docs"),
                 ("packages/assemble.py", "--check"), ("release/release-version.py",)):
        subprocess.run([sys.executable, "-B", "scripts/" + args[0], *args[1:]], cwd=dest, check=True)
    assets = subprocess.check_output([sys.executable, "-B", "scripts/packages/catalog.py", "assets"],
                                     cwd=dest, text=True).splitlines()
    expected = {"install-openwrt.sh", "bootstrap-openclash.sh", "homenet.pub",
                f"homenet-v{(dest / 'VERSION').read_text().strip()}-audit.tar"}
    routers = {name for name in assets if "-openwrt-apk-" in name}
    if len(routers) != 3 or len(assets) != 7 or set(assets) != routers | expected:
        raise SystemExit("Expected three APK bundles, audit archive, installers and public key")
    found = []
    for p in dest.rglob("*"):
        name = p.relative_to(dest).as_posix()
        if p.is_symlink() or not p.is_file() or name == "CHANGELOG.md":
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
