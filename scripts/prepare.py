#!/usr/bin/env python3
# SPDX-License-Identifier: GPL-3.0-or-later
"""Build offline payloads outside the checkout, preserving their package paths."""
from __future__ import annotations

import argparse
import os
from pathlib import Path
import subprocess
import sys


MANAGER = "vps/node-manager.sh"


def render_manager(source):
    return subprocess.check_output(
        [sys.executable, "-B", source / "vps/node-manager/build.py", "--stdout"], cwd=source)


def independent_root(source, dest):
    root = dest.resolve()
    if dest.is_symlink() or root == source or source in root.parents or root in source.parents:
        raise ValueError("Generated root must be separate from source")
    return root


def manager_path(source):
    """An explicit stage is authoritative. Never retry with the tracked comparison copy."""
    if "HN_GENERATED_ROOT" not in os.environ:
        return source / MANAGER  # Transitional checkout-only callers, until untracking.
    dest = Path(os.environ["HN_GENERATED_ROOT"])
    if not dest.is_absolute():
        raise ValueError("HN_GENERATED_ROOT must be absolute")
    path = independent_root(source, dest) / MANAGER
    if (path.parent.is_symlink() or path.is_symlink() or not path.is_file()
            or path.read_bytes() != render_manager(source)):
        raise ValueError("Missing or stale staged " + MANAGER)
    return path


def prepare(source, output):
    source = source.resolve(strict=True)
    dest = independent_root(source, output)
    dest.mkdir(parents=True, exist_ok=True)
    if any(dest.iterdir()):
        raise ValueError("Expected an empty generated root")
    data = render_manager(source)
    target = dest / MANAGER
    target.parent.mkdir()
    with target.open("xb") as stream:
        stream.write(data)


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--source-root", type=Path, required=True)
    parser.add_argument("--output-root", type=Path, required=True)
    args = parser.parse_args()
    try:
        prepare(args.source_root, args.output_root)
    except (ValueError, OSError, subprocess.CalledProcessError) as exc:
        parser.error(str(exc))
