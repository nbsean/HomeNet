# SPDX-License-Identifier: GPL-3.0-or-later
"""Build host budgets. Reject ambiguous shell/Python interpretations."""
from __future__ import annotations

from pathlib import Path
import re

KEYS = frozenset(("WARN_FREE_BYTES", "GO_BIN_HARD", "GO_BIN_WARN_AMD64",
                  "GO_BIN_WARN_ARM64", "HOMENET_IPK_MAX", "WWW_SHIPPED_CAP",
                  "WWW_SOURCE_CAP", "KEEPER_WARN_BYTES"))


def parse_limits(text):
    result = {}
    for number, line in enumerate(text.splitlines(), 1):
        if not line.strip() or line.startswith("#"):
            continue
        match = re.fullmatch(r"([A-Z0-9_]+)=([1-9][0-9]{0,8})", line)
        if not match or match[1] not in KEYS or match[1] in result:
            raise ValueError(f"Invalid or duplicate size limit on line {number}")
        result[match[1]] = int(match[2])
    if result.keys() != KEYS:
        raise ValueError("Missing size limit: " + ", ".join(sorted(KEYS - result.keys())))
    return result


def limits():
    return parse_limits(Path(__file__).with_name("size-limits.conf").read_text(encoding="ascii"))


if __name__ == "__main__":
    limits()
