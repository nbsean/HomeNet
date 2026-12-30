#!/usr/bin/env python3
# SPDX-License-Identifier: GPL-3.0-or-later
"""Assemble the offline VPS script and renewal template. Only --write changes the tree."""
from __future__ import annotations
import argparse
import io
import json
import tokenize
from pathlib import Path
import re
import sys


SOURCE = Path(__file__).resolve().parent
TARGET = SOURCE.parent / "node-manager.sh"
PARTS = (
    "base", "state", "naive", "artifacts", "containers", "host", "front", "firewall", "docker_install",
    "owners", "exports", "changes", "transactions", "actions", "upgrade", "main",
)
# Strip the per-module preamble before joining sections. Future imports
# cannot occur in the middle of the deployed, annotation-free script.
HEADER = "# SPDX-License-Identifier: GPL-3.0-or-later\nfrom __future__ import annotations\n"
MARKER = "#@NODE_MANAGER_BODY@\n"
UPLOAD_LIMIT = 128 << 10  # internal/nezha/deploy.go: MaxScriptBytes
WARN_FREE_BYTES = 1024


def assemble():
    # Do not silently omit a new source file or let filesystem order affect
    # the upload. All sections execute in the same Python namespace.
    names = {p.stem for p in SOURCE.glob("*.py") if p.name != "build.py"}
    if names != set(PARTS) or len(names) != len(PARTS):
        raise SystemExit("Update PARTS to list each node-manager module exactly once")
    wrapper = (SOURCE / "wrapper.sh.in").read_text(encoding="ascii")
    if wrapper.count(MARKER) != 1 or not wrapper.endswith("<<'PY'\n" + MARKER + "PY\n"):
        raise SystemExit("Invalid node-manager wrapper")
    sections = []
    for name in PARTS:
        path = SOURCE / (name + ".py")
        text = path.read_text(encoding="ascii")
        if not text.startswith(HEADER) or not text.endswith("\n"):
            raise SystemExit(f"Missing module header or final newline in {path.name}")
        sections.append(text[len(HEADER):])
    body = "\n\n".join(sections)
    if "PY" in body.splitlines():
        raise SystemExit("Unexpected end of Python block")
    # Keep the upload readable and under the fixed router limit. Only
    # full-line, indented comments are omitted from the deployed copy.
    if re.search(r"[^\t\n -~]", body):
        raise SystemExit("Invalid source character")
    comments = {t.start[0] for t in tokenize.generate_tokens(io.StringIO(body).readline)
                if t.type == tokenize.COMMENT and t.start[1] and not t.line[:t.start[1]].strip()}
    body = "".join(line for i, line in enumerate(body.splitlines(True), 1) if i not in comments)
    compile(body, str(TARGET), "exec")  # never run the node manager during a build
    data = wrapper.replace(MARKER, body).encode("ascii")
    free = UPLOAD_LIMIT - len(data)
    budget = f"node-manager.sh upload: {len(data)}/{UPLOAD_LIMIT} bytes, {free} bytes remaining"
    if free < 0:
        raise SystemExit(budget + " (limit exceeded)")
    if re.search(rb"[^\t\n -~]", data):
        raise SystemExit("Invalid node-manager upload character")
    if free < WARN_FREE_BYTES:
        budget = f"::warning::{budget} (less than {WARN_FREE_BYTES} bytes free)"
    print(budget, file=sys.stderr)
    return data


def unique(pairs):
    if len(dict(pairs)) != len(pairs):
        raise SystemExit("Duplicate key in VPS pins")
    return dict(pairs)


def renewal_template(text):
    # Renewal runs independently of the node manager. Package the canonical
    # configuration renderer and binary pins in both single-file uploads.
    renderer = (SOURCE / "naive.py").read_text(encoding="ascii")[len(HEADER):]
    artifacts = (SOURCE / "artifacts.py").read_text(encoding="ascii")
    lock = json.loads((SOURCE.parent / "caddy/sources.json").read_bytes(), object_pairs_hook=unique)["sha256"]
    pins = []
    for name, tool in (("CADDY_SHA", "caddy"), ("PROBE_SHA", "naive-check")):
        # Preserve the literal formatting used by both uploads. Never import the installer.
        matches = re.findall(rf"^{name} = (\{{[^}}]+\}})$", artifacts, re.M)
        if len(matches) != 1 or len(re.findall(rf"^{name}\s*=", artifacts, re.M)) != 1:
            raise SystemExit("Missing or ambiguous " + name)
        expected = {"x86_64": lock[tool + "-linux-amd64"], "aarch64": lock[tool + "-linux-arm64"]}
        if (json.loads(matches[0], object_pairs_hook=unique) != expected or
                not all(re.fullmatch("[0-9a-f]{64}", value) for value in expected.values())):
            raise SystemExit(name + " differs from vps/caddy/sources.json")
        pins.append(name + " = " + matches[0])
    payload = renderer + "\n".join(pins) + "\n"
    start, end = "# BEGIN MANAGED TEMPLATE\n", "# END MANAGED TEMPLATE\n"
    if text.count(start) != 1 or text.count(end) != 1:
        raise SystemExit("Missing ACME template markers")
    before, rest = text.split(start)
    if end not in rest:
        raise SystemExit("Reversed ACME template markers")
    return before + start + payload + end + rest.split(end)[1]


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    mode = parser.add_mutually_exclusive_group()
    mode.add_argument("--write", action="store_true", help="only update a changed script")
    mode.add_argument("--stdout", action="store_true", help="return bytes to the release checks")
    args = parser.parse_args()
    data = assemble()
    acme = SOURCE.parent / "acme-renew.sh"
    text = acme.read_bytes().decode("ascii")
    synced = renewal_template(text)
    if text != synced and not args.write:
        raise SystemExit("Stale acme-renew.sh. Run python3 vps/node-manager/build.py --write")
    if args.stdout:
        sys.stdout.buffer.write(data)
        return
    if not TARGET.exists() or TARGET.read_bytes() != data:
        if not args.write:
            raise SystemExit("Stale node-manager.sh. Run python3 vps/node-manager/build.py --write")
        TARGET.write_bytes(data)
        print("Updated vps/node-manager.sh")
    if text != synced:
        acme.write_bytes(synced.encode("ascii"))
        print("Updated vps/acme-renew.sh")


if __name__ == "__main__":
    main()
