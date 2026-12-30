#!/usr/bin/env python3
# SPDX-License-Identifier: GPL-3.0-or-later
"""Read Linux transport settings and UDP errors, without opening a connection."""
from __future__ import annotations

import argparse
import json
from pathlib import Path
import re
import shutil
import subprocess
import time

SUGGESTED = 7 << 20
UNKNOWN = "unknown"


def read(path):
    try:
        return path.read_text(encoding="ascii").strip()
    except (OSError, UnicodeError):
        return ""


def udp_errors(proc):
    lines = [s.split() for s in read(proc / "net/snmp").splitlines() if s.startswith("Udp:")]
    if len(lines) != 2:
        return {}
    fields = dict(zip(*lines))
    return {k: int(fields[k]) for k in ("RcvbufErrors", "SndbufErrors") if fields.get(k, "").isdigit()}


def qdisc(interface):
    tool = shutil.which("tc")
    if not tool or not interface or not re.fullmatch(r"[A-Za-z0-9][A-Za-z0-9_.:-]{0,14}", interface):
        return UNKNOWN
    try:
        result = subprocess.run([tool, "-j", "qdisc", "show", "dev", interface], timeout=3, check=True,
                                stdin=subprocess.DEVNULL, stdout=subprocess.PIPE, stderr=subprocess.DEVNULL)
        return sorted({entry["kind"] for entry in json.loads(result.stdout)
                       if re.fullmatch(r"[a-zA-Z0-9_-]{1,32}", entry["kind"])}) or UNKNOWN
    except (OSError, ValueError, TypeError, KeyError, subprocess.SubprocessError):
        return UNKNOWN


def report(proc, seconds, interface=None):
    settings = proc / "sys/net"
    result = {"udp_suggested_limit_bytes": SUGGESTED, "sample_seconds": seconds}
    for key in ("rmem_max", "wmem_max"):
        value = read(settings / "core" / key)
        result[key] = ({"bytes": int(value), "status": "below" if int(value) < SUGGESTED else "sufficient"}
                       if value.isdigit() else {"status": UNKNOWN})
    result["tcp_available"] = read(settings / "ipv4/tcp_available_congestion_control").split() or UNKNOWN
    result["tcp_default"] = read(settings / "ipv4/tcp_congestion_control") or UNKNOWN
    result["qdisc_default"] = read(settings / "core/default_qdisc") or UNKNOWN
    result["qdisc_interface"] = qdisc(interface)
    before = udp_errors(proc)
    time.sleep(seconds)
    after = udp_errors(proc)
    for name in ("RcvbufErrors", "SndbufErrors"):
        result[name + "_delta"] = (after[name] - before[name] if name in before and name in after
                                   and after[name] >= before[name] else UNKNOWN)
    return result


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--interface", help="optional local egress device for tc qdisc show")
    parser.add_argument("--seconds", type=int, choices=range(1, 31), default=1)
    args = parser.parse_args()
    print(json.dumps(report(Path("/proc"), args.seconds, args.interface), sort_keys=True))
