#!/usr/bin/env python3
# SPDX-License-Identifier: GPL-3.0-or-later
"""Generate offline payloads outside the checkout, preserving package paths."""
from __future__ import annotations

import argparse
import os
from pathlib import Path
import re
import subprocess
import sys
import tempfile
from functools import lru_cache

MANAGER = "vps/node-manager.sh"
SENSITIVE = re.compile(
    rb"-----BEGIN [A-Z0-9 ]*PRIVATE KEY-----|\b(?:gh[pousr]_|github_pat_|sk-|nzp_)[A-Za-z0-9_-]{16,}"
    rb"|\bAIza[0-9A-Za-z_-]{20,}|\b[0-9a-f]{8}-(?:[0-9a-f]{4}-){3}[0-9a-f]{12}\b"
    rb"|(?:vless|vmess|trojan|ssr?|hysteria2?|tuic|anytls|naive(?:\+(?:https|quic))?)://[^\s<]+", re.I)


def independent_root(source, dest):
    root = dest.resolve()
    if dest.is_symlink() or root == source or source in root.parents or root in source.parents:
        raise ValueError("Generated root must be separate from source")
    return root


def selected_root(source):
    dest = Path(os.environ["HN_GENERATED_ROOT"])
    if not dest.is_absolute():
        raise ValueError("HN_GENERATED_ROOT must be absolute")
    return independent_root(source, dest)


def render_manager(source):
    return subprocess.check_output(
        [sys.executable, "-B", source / "vps/node-manager/build.py", "--stdout"], cwd=source)


@lru_cache(maxsize=None)
def automatic(source, only):
    # Standalone commands own their stage until the process exits.
    tmp = tempfile.TemporaryDirectory(prefix="homenet-")
    prepare(source, Path(tmp.name), only)
    return tmp


def stage(source, only):
    if "HN_GENERATED_ROOT" in os.environ:
        return selected_root(source)
    return Path(automatic(source, only).name)


def checked(root, name, expected=None):
    path = root / name
    if (path.resolve() != path or path.is_symlink() or not path.is_file()
            or path.stat().st_nlink != 1 or path.stat().st_mode & 0o022):
        raise ValueError("Missing or unsafe staged " + name)
    data = path.read_bytes()
    if not data or expected is not None and data != expected:
        raise ValueError("Empty or stale staged " + name)
    return data


def manager_path(source):
    root = stage(source, "vps")
    checked(root, MANAGER, render_manager(source))
    return root / MANAGER


def installers(source):
    from scripts.packages.assemble import shell_outputs
    root = stage(source, "scripts")
    return {name: checked(root, "scripts/" + name, text.encode()) for name, text in shell_outputs()}


def web_root(source):
    from scripts.release.frontend import verify_stage
    root = stage(source, "web")
    verify_stage(source, root)
    return root


def prepare(source, output, only=None):
    source = source.resolve(strict=True)
    dest = independent_root(source, output)
    dest.mkdir(parents=True, exist_ok=True)
    if any(dest.iterdir()):
        raise ValueError("Expected an empty generated root")
    if only in (None, "vps"):
        data = render_manager(source)
        (dest / "vps").mkdir()
        (dest / MANAGER).write_bytes(data)
    if only in (None, "scripts"):
        assemble = [sys.executable, "-B", "scripts/packages/assemble.py"]
        subprocess.run([*assemble, "--check"], cwd=source, check=True)
        subprocess.run([*assemble, "--shell-root", dest], cwd=source, check=True)
    for path in dest.rglob("*"):
        if path.is_symlink():
            raise ValueError("Unexpected generated symlink")
        if path.is_file():
            path.chmod(0o644)
            data = checked(dest, path.relative_to(dest).as_posix())
            if path.suffix in (".js", ".sh") and b"SPDX-License-Identifier:" not in data[:512]:
                raise ValueError("Missing generated license: " + path.name)
            if SENSITIVE.search(data):
                raise ValueError("Credential marker: " + path.name)
    if only in (None, "web"):
        from scripts.release.frontend import unpack
        unpack(source, dest)
        print("Web SHA-256:", (dest / "homenet-web/assets/web.sha256").read_text().strip())


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--source-root", type=Path, required=True)
    parser.add_argument("--output-root", type=Path, required=True)
    parser.add_argument("--only", choices=("vps", "scripts", "web"))
    args = parser.parse_args()
    sys.path.insert(0, str(args.source_root.resolve()))
    try:
        prepare(args.source_root, args.output_root, args.only)
    except (ValueError, OSError, subprocess.CalledProcessError) as exc:
        parser.error(str(exc))
