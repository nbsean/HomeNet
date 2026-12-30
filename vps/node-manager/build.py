#!/usr/bin/env python3
# SPDX-License-Identifier: GPL-3.0-or-later
"""Assemble the offline VPS script and renewal template. Only --write changes the tree."""
from __future__ import annotations
import argparse
import ast
import hashlib
import io
import json
import tokenize
from pathlib import Path
import re
import sys
import tarfile


SOURCE = Path(__file__).resolve().parent
PARTS = (
    "base", "state", "naive", "artifacts", "containers", "host", "front", "firewall", "docker_install",
    "owners", "exports", "changes", "transactions", "actions", "upgrade", "main",
)
# Strip the per-module preamble before joining sections. Future imports
# cannot occur in the middle of the deployed, annotation-free script.
HEADER = "# SPDX-License-Identifier: GPL-3.0-or-later\nfrom __future__ import annotations\n"
MARKER = "#@NODE_MANAGER_BODY@\n"
SOURCE_HASH = "@NODE_MANAGER_SOURCE_SHA256@"
UPLOAD_LIMIT = 128 << 10  # internal/nezha/deploy.go: MaxScriptBytes
WARN_FREE_BYTES = 1024


def strip_python(source):
    # Use token coordinates rather than reformatting code. Only NL tokens on
    # empty lines are separators. Blank lines inside strings belong to the value.
    lines = source.splitlines(keepends=True)
    blanks = set()
    for token in tokenize.generate_tokens(io.StringIO(source).readline):
        row, column = token.start
        if token.type == tokenize.COMMENT:
            code = lines[row - 1][:column].rstrip()
            lines[row - 1] = code + "\n" if code else ""
        elif token.type == tokenize.NL and not token.line.strip():
            blanks.add(row)

    result = []
    for row, line in enumerate(lines, 1):
        if row in blanks:
            if result and result[-1] != "\n":
                result.append("\n")
        elif line:
            result.append(line)
    body = "".join(result)
    # Compare every AST field, including docstrings, ignoring only locations.
    if ast.dump(ast.parse(source)) != ast.dump(ast.parse(body)):
        raise SystemExit("Stripping changed the node-manager AST")
    return body


def assemble():
    # Do not silently omit a new source file or let filesystem order affect
    # the upload. All sections execute in the same Python namespace.
    names = {p.stem for p in SOURCE.glob("*.py") if p.name != "build.py"}
    if names != set(PARTS) or len(names) != len(PARTS):
        raise SystemExit("Update PARTS to list each node-manager module exactly once")
    wrapper = (SOURCE / "wrapper.sh.in").read_text(encoding="ascii")
    if (wrapper.count(MARKER) != 1 or wrapper.count(SOURCE_HASH) != 1
            or not wrapper.endswith("<<'PY'\n" + MARKER + "PY\n")):
        raise SystemExit("Invalid node-manager wrapper")
    sections = []
    for name in PARTS:
        path = SOURCE / (name + ".py")
        text = path.read_text(encoding="ascii")
        if not text.startswith(HEADER) or not text.endswith("\n"):
            raise SystemExit(f"Missing module header or final newline in {path.name}")
        sections.append(text[len(HEADER):])
    body = "\n\n".join(sections)
    if re.search(r"[^\t\n -~]", body):
        raise SystemExit("Invalid source character")
    # Staged uploads must still detect source edits that only change comments.
    wrapper = wrapper.replace(SOURCE_HASH, hashlib.sha256(body.encode("ascii")).hexdigest())
    body = strip_python(body)
    if "PY" in body.splitlines():
        raise SystemExit("Unexpected end of Python block")
    compile(body, "node-manager.sh", "exec")  # never run the node manager during a build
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


def delivery_lock():
    lock = json.loads((SOURCE.parent / "caddy.lock.json").read_bytes(), object_pairs_hook=unique)
    tools = {f"{tool}-linux-{arch}" for tool in ("caddy", "naive-check") for arch in ("amd64", "arm64")}
    if (set(lock) != {"schema", "version", "repository", "workflow", "archive_sha256", "manifest_sha256", "sha256"}
            or lock["schema"] != 1 or not re.fullmatch(r"\d+\.\d+\.\d+-\d+", lock["version"])
            or lock["repository"] != "nbsean/HomeNet-vps-caddy"
            or lock["workflow"] != ".github/workflows/vps-caddy.yml"
            or set(lock["sha256"]) != tools
            or not all(re.fullmatch("[0-9a-f]{64}", value)
                       for value in (lock["archive_sha256"], lock["manifest_sha256"], *lock["sha256"].values()))):
        raise SystemExit("Invalid vps/caddy.lock.json")
    return lock


def sha256(stream):
    digest = hashlib.sha256()
    for block in iter(lambda: stream.read(1 << 20), b""):
        digest.update(block)
    return digest.hexdigest()


def verify_delivery(directory, repository, workflow):
    # Identity comes from the workflow context or independently verified
    # attestation, never from the archive. Do not extract any candidate.
    lock = delivery_lock()
    if (repository, workflow) != (lock["repository"], lock["workflow"]):
        raise SystemExit("Unexpected Caddy delivery source")
    root = Path(directory)
    archive = root / ("vps-caddy-" + lock["version"] + ".tar")
    sums = (root / "SHA256SUMS").read_bytes()
    if hashlib.sha256(sums).hexdigest() != lock["manifest_sha256"]:
        raise SystemExit("Unexpected Caddy delivery digest")
    with archive.open("rb") as stream:
        if sha256(stream) != lock["archive_sha256"]:
            raise SystemExit("Unexpected Caddy delivery digest")
        stream.seek(0)
        with tarfile.open(fileobj=stream, mode="r:") as tar:
            verify_payload(tar, sums, lock)


def verify_payload(tar, sums, lock):
    if tar.extractfile("SHA256SUMS").read() != sums:
        raise SystemExit("Unexpected Caddy manifest")
    source = json.load(tar.extractfile("sources.json"), object_pairs_hook=unique)
    if source["version"] != lock["version"] or source["sha256"] != lock["sha256"]:
        raise SystemExit("Unexpected Caddy producer pins")
    for name, expected in lock["sha256"].items():
        if (sha256(tar.extractfile(name)) != expected
                or f"{expected}  {name}".encode() not in sums.splitlines()):
            raise SystemExit("Unexpected Caddy executable digest")


def renewal_template(text):
    # Renewal runs independently of the node manager. Package the canonical
    # configuration renderer and binary pins in both single-file uploads.
    renderer = (SOURCE / "naive.py").read_text(encoding="ascii")[len(HEADER):]
    artifacts = (SOURCE / "artifacts.py").read_text(encoding="ascii")
    lock = delivery_lock()["sha256"]
    pins = []
    for name, tool in (("CADDY_SHA", "caddy"), ("PROBE_SHA", "naive-check")):
        # Preserve the literal formatting used by both uploads. Never import the installer.
        matches = re.findall(rf"^{name} = (\{{[^}}]+\}})$", artifacts, re.M)
        if len(matches) != 1 or len(re.findall(rf"^{name}\s*=", artifacts, re.M)) != 1:
            raise SystemExit("Missing or ambiguous " + name)
        expected = {"x86_64": lock[tool + "-linux-amd64"], "aarch64": lock[tool + "-linux-arm64"]}
        if (json.loads(matches[0], object_pairs_hook=unique) != expected or
                not all(re.fullmatch("[0-9a-f]{64}", value) for value in expected.values())):
            raise SystemExit(name + " differs from vps/caddy.lock.json")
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
    mode.add_argument("--write", action="store_true", help="sync the managed section of acme-renew.sh")
    mode.add_argument("--stdout", action="store_true", help="return bytes to the release checks")
    mode.add_argument("--verify-delivery", nargs=3, metavar=("DIRECTORY", "REPOSITORY", "WORKFLOW"))
    args = parser.parse_args()
    data = assemble()
    acme = SOURCE.parent / "acme-renew.sh"
    text = acme.read_bytes().decode("ascii")
    synced = renewal_template(text)
    if args.verify_delivery:
        verify_delivery(*args.verify_delivery)
    if text != synced and not args.write:
        raise SystemExit("Stale acme-renew.sh. Run python3 vps/node-manager/build.py --write")
    if args.stdout:
        sys.stdout.buffer.write(data)
        return
    if text != synced:
        acme.write_bytes(synced.encode("ascii"))
        print("Updated vps/acme-renew.sh")


if __name__ == "__main__":
    main()
