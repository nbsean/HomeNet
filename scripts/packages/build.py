#!/usr/bin/env python3
# SPDX-License-Identifier: GPL-3.0-or-later
"""Package release phases and independently reconstructible installed inventory."""
from __future__ import annotations

import os
import hashlib
import json
from pathlib import Path
import re
import sys

sys.path.insert(0, str(Path(__file__).resolve().parents[2]))
from scripts.packages import catalog
from scripts.release.prepare import installers
from packaging.common.files import build, payload

PRIVATE = re.compile(rb"-----BEGIN (?:[A-Z0-9]+ )*PRIVATE KEY-----|(?<![A-Za-z0-9_-])(?:gh[pousr]_[A-Za-z0-9]{24,}|nzp_[a-zA-Z0-9_-]{16,}|github_pat_[a-zA-Z0-9_]{42,})")


def sha(data):
    return hashlib.sha256(data).hexdigest()


def pin(asset, path, files, size):
    if not (0 < size <= 32 << 20 and 0 < path.stat().st_size <= 8 << 20):
        raise ValueError("Invalid companion size")
    fields = (asset.backend, asset.version, asset.native, asset.revision, asset.arch,
              asset.filename, path.stat().st_size, size, sha(path.read_bytes()),
              sha(files["usr/bin/homenet-access"][2]), sha(files["etc/init.d/homenet-access"][2]))
    return ",".join(map(str, fields)) + ";"


def inventory(a, files, scripts):
    rows = {"/" + k: v for k, v in files.items()}
    rows.update({k: ("hook", 0o755, v) for k, v in scripts.items()})
    return "".join(f"{a.filename}\t{kind}\t{name}\t{mode:04o}\t{sha(data)}\n"
                   for name, (kind, mode, data) in sorted(rows.items()))


def inspect(a, path):
    files, scripts, installed, times, stamps = a.handler.inspect(a, path)
    program = files["usr/bin/" + a.package][2] if a.description["binary"] else None
    expected = payload(a.description, program)
    a.handler.prepare(a, expected)
    if files != expected:
        raise ValueError("Unexpected payload, permissions or link: " + a.filename)
    if any(PRIVATE.search(data) for _, _, data in files.values()) or any(PRIVATE.search(v) for v in scripts.values()):
        raise ValueError("Credential marker: " + a.filename)
    return files, scripts, installed, times, stamps


def evidence(a, files, scripts, size, times, stamps, digest):
    def summary(rows, dates):
        return {"files": sha(rows), "times": sha(json.dumps(dates, sort_keys=True).encode())}
    return {"sha256": digest, "installed": size, "native": a.native,
            "data": summary(inventory(a, files, {}).encode(), times),
            "control": summary(inventory(a, {}, scripts).encode(), stamps)}


def phase(phase, out, work):
    pins = ""
    rows = []
    for a in catalog.matrix():
        access = a.package == "homenet-access"
        if access:
            path = out / a.filename
            if phase == "access":
                build(a, out)
        elif phase == "remaining":
            binary = work / ("homenet-" + a.cpu) if a.package == "homenet" else None
            path = build(a, out, binary)
        else:
            continue
        if os.environ.get("HN_UNSIGNED_STAGE") == phase and (phase == "access") == access:
            continue
        files, scripts, size, _, _ = inspect(a, path)
        if access:
            pins += pin(a, path, files, size)
        if a.package == "homenet" and files["usr/bin/homenet"][2].count(pins.encode() + b"\0") != 1:
            raise ValueError("Companion pins mismatch")
        rows.append(inventory(a, files, scripts))
    if phase == "access":
        print(pins)
        return
    if os.environ.get("HN_UNSIGNED_STAGE"):
        return
    (out / "payloads.tsv").write_bytes("".join(rows).encode())
    if "apk" in catalog.BACKENDS:
        from scripts.packages.apk.inputs import proof
        proof(out)
    for name, data in installers(catalog.ROOT).items():
        (out / name).write_bytes(data)
    manifest = "".join(sha((out / name).read_bytes()) + "  " + name + "\n" for name in sorted(catalog.assets()))
    (out / "sha256sums").write_bytes(manifest.encode())


if __name__ == "__main__":
    mode, out, work = sys.argv[1:]
    if mode == "program":
        # The caller already verified the build. Only its local program is exercised.
        asset = next(a for a in catalog.matrix() if a.package == "homenet" and a.arch == "x86_64")
        Path(work).write_bytes(asset.handler.program(Path(out) / asset.filename, asset.package))
    elif mode in ("access", "remaining"):
        phase(mode, Path(out), Path(work))
    else:
        raise SystemExit("Unexpected release phase")
