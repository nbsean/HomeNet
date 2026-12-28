# SPDX-License-Identifier: GPL-3.0-or-later
"""Trusted offline side only. Emit public MRS bytes; no paths or private data."""
from __future__ import annotations

from pathlib import Path
import re
import struct
import sys

from .match import Pause, digest, require
from .local_index import local_catalog
from .pack import read


def emit_batch(stage, expected, output, *, services=()):
    """Use a successful stage_locked result from a private scratch tree."""
    require(re.fullmatch("[0-9a-f]{64}", expected), "BAD_RECEIPT")
    root = Path(stage)/"rule_provider"/("hn5-"+expected)
    require(not root.is_symlink() and root.is_dir(), "UNSAFE_DIRECTORY")
    rows = []
    for key, spec in sorted(local_catalog(services)["sources"].items()):
        if spec["origin"] != "meta" or spec["format"] != "domain":
            continue
        choices = list(root.glob(key+"-*.mrs"))
        require(len(choices) == 1, "INCOMPLETE_META")
        path = choices[0]
        info = path.lstat()
        require(path.is_file() and not path.is_symlink() and info.st_nlink == 1
                and 0 < info.st_size <= 8 << 20, "UNSAFE_GENERATION")
        rows.append((path, info.st_size, key))
    expected_files = {p for p, _, _ in rows}
    require(all(p in expected_files for p in root.glob("*.mrs")), "GENERATION_CONTENT")
    require(rows and sum(n for _, n, _ in rows) <= 16 << 20, "STAGE_BUDGET")
    output.write(b"HNR1"+expected.encode("ascii"))
    for _, n, _ in rows:
        output.write(struct.pack(">I", n))
    for path, n, key in rows:
        data = read(path, 8 << 20)
        require(len(data) == n and path.name == f"{key}-{digest(data)}.mrs", "CONTENT_CHANGED")
        output.write(data)


def main(argv, source, output):
    if len(argv) not in (2, 3) or len(argv) == 3 and argv[2] != "--services-stdin":
        raise SystemExit("usage: python3 -m scripts.public_rules.bundle SCRATCH_OPENCLASH RECEIPT [--services-stdin]")
    services = ()
    if len(argv) == 3:
        raw = source.read(97)
        require(len(raw) <= 96 and raw.isascii(), "OPTIONAL_SERVICE")
        services = raw.decode("ascii").split()
    emit_batch(argv[0], argv[1], output, services=services)


if __name__ == "__main__":
    try:
        main(sys.argv[1:], sys.stdin.buffer, sys.stdout.buffer)
    except (Pause, OSError):
        raise SystemExit("Cannot verify local batch. Discard partial output and check the locked sources.")
