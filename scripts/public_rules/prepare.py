# SPDX-License-Identifier: GPL-3.0-or-later
"""Prepare an offline hand-off from two trusted local locks. Never install or approve."""
from __future__ import annotations

import argparse
import os
from pathlib import Path
import re
import sys
import tempfile

from .bundle import emit_batch
from .local_index import local_catalog, project_locked, receipt_digest
from .match import Pause, digest, require
from .pack import open_lock, read
from .stage import _directory, stage_locked


def _selection(path):
    if path is None:
        return ()
    raw = read(path, 96)
    require(raw.isascii(), "OPTIONAL_SERVICE")
    return tuple(raw.decode("ascii").split())


def _project(store, key, options):
    model = local_catalog(options["services"])
    sources = model["sources"]
    lock = open_lock(store, key, model)
    # A missing observation must never masquerade as an allowed scope marker.
    require(all("missing" not in item for item in lock["sources"].values()), "INCOMPLETE_BATCH")
    raw, gaps = project_locked(store, key, **options)
    allowed = {}
    for name, spec in sources.items():
        if spec["origin"] == "sukka":
            allowed[name] = "FLOATING_REFERENCE"
        elif spec["format"] in ("ipcidr", "IP-CIDR"):
            allowed[name] = "IP_SCOPE"
    require(gaps == allowed, "INCOMPLETE_PROJECTION")
    return raw, lock


def _pair(args):
    for child in ("locks", "blobs"):
        _directory(args.store/child)
    require(args.tool and args.tool_sha256, "CONVERTER_UNAVAILABLE")
    require(args.tool.is_absolute() and digest(read(args.tool, 96 << 20)) == args.tool_sha256,
            "CONVERTER_MISMATCH")
    require(args.geosite and args.geosite_sha256, "GEOSITE_REQUIRED")
    geo = read(args.geosite)
    require(digest(geo) == args.geosite_sha256, "GEOSITE_CHANGED")
    shared = dict(tool=args.tool, checksum=args.tool_sha256, geosite=(geo, args.geosite_sha256))
    old = dict(shared, services=_selection(args.current_services))
    new = dict(shared, services=_selection(args.candidate_services))
    first, a = _project(args.store, args.current, old)
    if args.current == args.candidate and old == new:
        second = first
    else:
        second, b = _project(args.store, args.candidate, new)
        if a["revision"] == b["revision"]:
            for name in a["sources"].keys() & b["sources"].keys():
                row = a["sources"][name]
                if row["origin"] == "meta":
                    require(row == b["sources"][name], "REVISION_MUTATED")
    receipts = (receipt_digest(first)+"\n"+receipt_digest(second)+"\n").encode("ascii")
    return first, second, receipts, new


def _private(folder, name):
    return os.fdopen(os.open(folder/name, os.O_WRONLY | os.O_CREAT | os.O_EXCL, 0o600), "wb")


def _expected(path):
    raw = read(path, 130)
    require(re.fullmatch(rb"(?:[a-f0-9]{64}\n){2}", raw), "BAD_RECEIPT")
    return raw


def _pack(args):
    # Reserve a fresh parent only at publication. An interrupted parent, even
    # if empty, must never be reused. Only its complete ready/ is consumable.
    out = args.out
    _directory(out.parent)
    require(not out.exists() and not out.is_symlink(), "OUTPUT_EXISTS")
    expected = _expected(args.expected)
    current, candidate, receipts, options = _pair(args)
    require(receipts == expected, "STALE_PROJECTION")
    target = expected[65:129].decode("ascii")
    with tempfile.TemporaryDirectory(dir=out.parent, prefix=".prepare-") as work:
        root = Path(work)
        stage_locked(args.store, args.candidate, root, target, **options)
        batch = root/"batch"
        batch.mkdir(mode=0o700)
        with _private(batch, "candidate.hnr1") as stream:
            emit_batch(root, target, stream, services=options["services"])
        for name, data in (("public-current.rules", current), ("public-candidate.rules", candidate),
                           ("public-review.lock", receipts)):
            with _private(batch, name) as f:
                f.write(data)
        require(_expected(args.expected) == expected, "STALE_PROJECTION")
        out.mkdir(mode=0o700)
        os.rename(batch, out/"ready")


def main(argv=None):
    parser = argparse.ArgumentParser(description=__doc__)
    commands = parser.add_subparsers(dest="action", required=True)
    for name in ("inspect", "pack"):
        command = commands.add_parser(name)
        command.add_argument("store", type=Path)
        command.add_argument("current")
        command.add_argument("candidate")
        for item in ("tool", "geosite"):
            command.add_argument("--"+item, type=Path)
            command.add_argument("--"+item+"-sha256")
        command.add_argument("--current-services", type=Path)
        command.add_argument("--candidate-services", type=Path)
        if name == "pack":
            command.add_argument("--expected", required=True, type=Path)
            command.add_argument("--out", required=True, type=Path)
    args = parser.parse_args(argv)
    try:
        require(sys.platform == "linux", "LINUX_REQUIRED")
        if args.action == "inspect":
            # Two lines in public-review.lock syntax. Private review only.
            sys.stdout.write(_pair(args)[2].decode("ascii"))
        else:
            _pack(args)
        print("Offline only. Floating and IP sources remain outside control. No approval or switch.",
              file=sys.stderr)
        return 0
    except Pause as exc:
        print("paused", str(exc), file=sys.stderr)
        return 2
    except (OSError, ValueError, TypeError, KeyError, IndexError, RecursionError):
        print("paused INPUT_OR_OUTPUT_FAILURE", file=sys.stderr)
        return 1


if __name__ == "__main__":
    sys.exit(main())
