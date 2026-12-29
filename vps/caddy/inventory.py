#!/usr/bin/env python3
# SPDX-License-Identifier: GPL-3.0-or-later
"""Use only the verified module archives and actual linked module records."""
from __future__ import annotations

import base64
import hashlib
import io
import json
from pathlib import Path
import re
import shutil
import sys
import tarfile
import zipfile

src = Path(__file__).resolve().parent
cache, out = map(Path, sys.argv[1:])
locked = json.loads((src / "sources.json").read_text())
for filename, expected in locked["sha256"].items():
    binary = out / filename
    if hashlib.sha256(binary.read_bytes()).hexdigest() != expected:
        raise SystemExit("unexpected executable digest")
    if not (out / (filename + ".modules")).is_file():
        raise SystemExit("missing executable module report")
libs = set()
for report in out.glob("*.modules"):
    for line in report.read_text().splitlines():
        fields = line.split()
        if len(fields) == 4 and fields[0] in {"dep", "=>"} and fields[3].startswith("h1:"):
            libs.add(tuple(fields[1:]))
if not libs:
    raise SystemExit("missing linked module reports")
licenses = out / "licenses"
licenses.mkdir(exist_ok=True)
components = []
with tarfile.open(cache) as tar:
    for name, version, checksum in sorted(libs):
        if f"{name} {version} {checksum}" not in (src / "go.sum").read_text().splitlines():
            raise SystemExit("linked module outside go.sum")
        key = re.sub("[A-Z]", lambda m: "!" + m[0].lower(), name)
        member = "cache/download/" + key + "/@v/" + version + ".zip"
        with zipfile.ZipFile(io.BytesIO(tar.extractfile(member).read())) as archive:
            # Recompute Go's h1 hash over all archive members before copying
            # notices. No archive-defined path is extracted.
            h = hashlib.sha256()
            for path in sorted(archive.namelist()):
                data = archive.read(path)
                h.update((hashlib.sha256(data).hexdigest() + "  " + path + "\n").encode())
                base = path.rsplit("/", 1)[-1]
                if re.fullmatch(r"(LICENSE|COPYING|NOTICE|COPYRIGHT)([._-][A-Za-z0-9.-]+)?", base, re.I):
                    dest = licenses / name.replace("/", "_")
                    dest.mkdir(exist_ok=True)
                    (dest / (hashlib.sha256(path.encode()).hexdigest()[:12] + "-" + base)).write_bytes(data)
            if checksum != "h1:" + base64.b64encode(h.digest()).decode():
                raise SystemExit("module archive checksum mismatch")
        components.append({"type": "library", "name": name, "version": version,
                           "purl": f"pkg:golang/{name}@{version}",
                           "properties": [{"name": "go:checksum", "value": checksum}]})
for name in ("go.mod", "go.sum", "sources.json", "modules.txt", "main.go", "build.sh", "fetch.sh"):
    shutil.copyfile(src / name, out / name)
shutil.copyfile(src / "check/main.go", out / "naive-check.go")
shutil.copyfile(src.parents[1] / "LICENSE", licenses / "HomeNet-LICENSE")
(out / "sbom.cdx.json").write_text(json.dumps({
    "bomFormat": "CycloneDX", "specVersion": "1.5", "version": 1, "components": components
}, indent=2) + "\n")
with (out / "SHA256SUMS").open("w") as manifest:
    for path in sorted(out.rglob("*")):
        if path.is_file() and path != out / "SHA256SUMS":
            print(hashlib.sha256(path.read_bytes()).hexdigest(), " " + path.relative_to(out).as_posix(), file=manifest)
