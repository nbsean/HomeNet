# SPDX-License-Identifier: GPL-3.0-or-later
"""Build host budgets. Reject ambiguous shell/Python interpretations."""
from __future__ import annotations

from pathlib import Path
import re

KEYS = frozenset(("WARN_FREE_BYTES", "GO_BIN_HARD", "GO_BIN_WARN_AMD64",
                  "GO_BIN_WARN_ARM64", "WWW_SHIPPED_CAP",
                  "WWW_SOURCE_CAP", "KEEPER_WARN_BYTES"))


def parse_limits(text, keys=KEYS):
    result = {}
    for number, line in enumerate(text.splitlines(), 1):
        if not line.strip() or line.startswith("#"):
            continue
        match = re.fullmatch(r"([A-Z0-9_]+)=([1-9][0-9]{0,8})", line)
        if not match or match[1] not in keys or match[1] in result:
            raise ValueError(f"Invalid or duplicate size limit on line {number}")
        result[match[1]] = int(match[2])
    if result.keys() != keys:
        raise ValueError("Missing size limit: " + ", ".join(sorted(keys - result.keys())))
    return result


def limits():
    return parse_limits(Path(__file__).with_name("size-limits.conf").read_text(encoding="ascii"))


def package_limits(backend):
    from scripts.packages.catalog import backend as lookup
    key = "HOMENET_" + lookup(backend).FORMAT + "_MAX"
    path = Path(__file__).resolve().parents[1] / "packages" / backend / "limits.conf"
    return parse_limits(path.read_text(encoding="ascii"), {key})[key]


if __name__ == "__main__":
    limits()
