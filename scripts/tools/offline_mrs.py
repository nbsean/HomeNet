#!/usr/bin/env python3
# SPDX-License-Identifier: GPL-3.0-or-later
"""Screen one homogeneous text provider on an offline Linux build machine.

No config parsing, network fetch, installation or URL editing. Use the target
Mihomo binary and an independently verified SHA-256. Output is a new, private
review directory. Only provider.mrs is a possible deployment candidate.
"""
from __future__ import annotations

import argparse
import hashlib
import ipaddress
import json
import os
from pathlib import Path
import re
import stat
import subprocess
import tempfile

MAX_BYTES = 4 << 20
MAX_ROWS = 200_000
LABEL = re.compile(r"[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?")


def digest(data):
    return hashlib.sha256(data).hexdigest()


def read_local(path, limit):
    path = Path(path).absolute()
    if path.resolve() != path:
        raise ValueError("unsafe or oversized input")
    before = path.lstat()
    if not stat.S_ISREG(before.st_mode) or not 0 < before.st_size <= limit:
        raise ValueError("unsafe or oversized input")

    def unchanged(info):
        return (os.path.samestat(before, info) and before.st_size == info.st_size
                and before.st_mtime_ns == info.st_mtime_ns and before.st_ctime_ns == info.st_ctime_ns)

    with os.fdopen(os.open(path, os.O_RDONLY | os.O_NOFOLLOW | os.O_NONBLOCK), "rb") as f:
        if not unchanged(os.fstat(f.fileno())):
            raise ValueError("input replaced")
        data = f.read(before.st_size + 1)
        if len(data) != before.st_size or not unchanged(os.fstat(f.fileno())) or not unchanged(path.lstat()):
            raise ValueError("input changed")
    return data


def canonical(behavior, data):
    """Compare exact domain patterns, or address unions within each family."""
    if behavior not in ("domain", "ipcidr") or not 0 < len(data) <= MAX_BYTES:
        raise ValueError("unsupported provider")
    text = data.decode("ascii").replace("\r\n", "\n")
    if "\r" in text or text.count("\n") > MAX_ROWS:
        raise ValueError("invalid provider")
    rows = text.removesuffix("\n").split("\n")
    if len(rows) > MAX_ROWS:
        raise ValueError("too many rows")
    if behavior == "domain":
        values = set()
        for raw in rows:
            row = raw.lower()
            name = row[2:] if row.startswith(("+.", "*.")) else row
            labels = name.split(".")
            if (len(name) > 253 or len(labels) < 2 or labels[-1].isdigit()
                    or not all(LABEL.fullmatch(x) for x in labels) or row in values):
                raise ValueError("invalid, ambiguous or duplicate domain")
            values.add(row)
        normalized = sorted(values)
    else:
        families = {4: [], 6: []}
        for row in rows:
            if not re.fullmatch(r"[0-9a-fA-F:.]+/(?:0|[1-9][0-9]{0,2})", row):
                raise ValueError("invalid prefix")
            network = ipaddress.ip_network(row, strict=True)
            families[network.version].append(network)
        normalized = [str(net) for nets in families.values() for net in ipaddress.collapse_addresses(nets)]
    return len(rows), ("\n".join(normalized) + "\n").encode()


def eligible(count, size):
    return count > 256 and (count >= 10_000 or size >= 256 << 10)


def smaller(before, after):
    # Check both raw bytes and conservative 4 KiB allocation rounding.
    return all(5 * ((after + k - 1) // k) <= 3 * ((before + k - 1) // k) for k in (1, 4096))


def limits():
    import resource
    resource.setrlimit(resource.RLIMIT_FSIZE, (MAX_BYTES, MAX_BYTES))
    resource.setrlimit(resource.RLIMIT_AS, (2 << 30, 2 << 30))


def convert(work, behavior, fmt, src, dst):
    subprocess.run([work / "mihomo", "convert-ruleset", behavior, fmt, src, dst],
                   cwd=work, env={"HOME": str(work), "GOMEMLIMIT": "256MiB", "GOMAXPROCS": "2"},
                   stdin=subprocess.DEVNULL, stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL,
                   check=True, timeout=20, preexec_fn=limits)
    return read_local(dst, MAX_BYTES)


def screen(source, behavior, tool, checksum):
    count, expected = canonical(behavior, source)
    report = dict(behavior=behavior, rows=count, source_bytes=len(source), source_sha256=digest(source),
                  normalized_sha256=digest(expected), decision="keep_text", reason="small")
    if not eligible(count, len(source)):
        return report, None
    binary = read_local(tool, 96 << 20)
    if digest(binary) != checksum:
        raise ValueError("untrusted converter")
    report["tool_sha256"] = checksum
    with tempfile.TemporaryDirectory(prefix="hn-mrs-") as tmp:
        work = Path(tmp)
        exe = work / "mihomo"
        exe.write_bytes(binary)
        exe.chmod(0o700)
        src, candidate = work / "input.txt", work / "output.mrs"
        src.write_bytes(source)
        mrs = convert(work, behavior, "text", src, candidate)
        if len(mrs) < 16 or not mrs.startswith(b"\x28\xb5\x2f\xfd"):
            raise ValueError("invalid MRS")
        decoded = convert(work, behavior, "mrs", candidate, work / "decoded.txt")
        _, actual = canonical(behavior, decoded)
        if expected != actual:
            raise ValueError("round trip changed semantics")
    report.update(decoded_sha256=digest(decoded), round_trip=True,
                  mrs_bytes=len(mrs), mrs_sha256=digest(mrs))
    if not smaller(len(source), len(mrs)):
        report["reason"] = "size"
        return report, None
    report.update(decision="review_mrs", reason="size_and_round_trip")
    return report, mrs


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--source", required=True, type=Path)
    parser.add_argument("--behavior", required=True, choices=("domain", "ipcidr"))
    parser.add_argument("--tool", required=True, type=Path)
    parser.add_argument("--tool-sha256", required=True)
    parser.add_argument("--out", required=True, type=Path)
    args = parser.parse_args()
    try:
        data = read_local(args.source, MAX_BYTES)
        report, mrs = screen(data, args.behavior, args.tool, args.tool_sha256)
        dest = args.out.absolute()
        if dest.parent.resolve() != dest.parent:
            raise ValueError("unsafe output")
        dest.mkdir(mode=0o700)
        (dest / "source.txt").write_bytes(data)
        if mrs is not None:
            (dest / "provider.mrs").write_bytes(mrs)
        (dest / "report.json").write_text(json.dumps(report, indent=2, sort_keys=True) + "\n", encoding="ascii")
        print(report["decision"])
    except (ValueError, OSError, RuntimeError, subprocess.SubprocessError):
        parser.exit(1, "Screening failed. Keep the original provider and cache.\n")


if __name__ == "__main__":
    main()
