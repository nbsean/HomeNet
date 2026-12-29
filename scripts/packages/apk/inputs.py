#!/usr/bin/env python3
# SPDX-License-Identifier: GPL-3.0-or-later
"""Bind the public rebuild to the signer, exact unsigned bytes and source commit."""
from __future__ import annotations

import hashlib
import json
import os
from pathlib import Path
import re
import sys

sys.path.insert(0, str(Path(__file__).resolve().parents[3]))
from scripts.packages.catalog import ROOT, VERSION, matrix

PIN = "2b9d3ca5296e156fd4d6e2fd977ffc379792f44b249d469995dc0a9ea8c836b3"


def sha(path):
    if path.is_symlink() or not path.is_file():
        raise ValueError("Missing regular file")
    return hashlib.sha256(path.read_bytes()).hexdigest()


def trusted():
    key = ROOT / "packaging/apk/keys/homenet.pub"
    if sha(key) != PIN:
        raise ValueError("Repository public key mismatch")
    return key


def proof(out):
    commit = os.environ.get("HN_BUILD_COMMIT", "")
    keys = Path(os.environ["HN_APK_KEYS"])
    key, = keys.glob("*.pub")
    if commit and (not re.fullmatch("[0-9a-f]{40}", commit) or sha(key) != sha(trusted())
                   or os.environ.get("HN_APK_TEST_KEY")):
        raise ValueError("Release requires the pinned public key and signed inputs")
    (out / "homenet.pub").write_bytes(key.read_bytes())
    signed = {a.filename: sha(out / a.filename) for a in matrix() if a.backend == "apk"}
    rows = (out / "unsigned.txt").read_text().splitlines()
    unsigned = {name: digest for digest, name in (r.split("  ") for r in rows)}
    if (len(rows) != len(signed) or signed.keys() != unsigned.keys() or
            not all(re.fullmatch("[0-9a-f]{64}", d) for d in unsigned.values())):
        raise ValueError("Incomplete unsigned proof")
    obj = dict(tag="v" + VERSION, commit=commit, key_sha256=sha(key), unsigned=unsigned, signed=signed)
    (out / "release-proof.json").write_text(json.dumps(obj, sort_keys=True, indent=2) + "\n")


if __name__ == "__main__":
    trusted()
    if os.environ.get("HN_KEY_SHA256") != PIN:
        raise SystemExit("Environment key pin mismatch")
