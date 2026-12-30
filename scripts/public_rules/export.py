# SPDX-License-Identifier: GPL-3.0-or-later
"""Core-only producer. Export the reviewed public catalog and a detached observer."""
from __future__ import annotations

import json
from pathlib import Path
import shutil
import sys

from .groups import render
from .interface import load_export, validate_model
from .match import digest, fingerprint, require
from .pack import read, unique, version

ROOT = Path(__file__).resolve().parents[2]
PUBLIC = ROOT / "rules/public"
OBSERVER = ("watch", "history", "pages", "summary", "interface", "pack", "groups",
            "match", "observed", "partition")


def catalog(inventory=None, source=None):
    model = json.loads(inventory or read(PUBLIC / "inventory.json"), object_pairs_hook=unique)
    lock = json.loads(read(ROOT / "scripts/release/service-families.lock.json"), object_pairs_hook=unique)
    names = read(ROOT / "internal/intent/service_names.txt")
    require(model["schema"] == 1 and version(model["revision"]) == lock["meta_commit"]
            and digest(names) == lock["catalog_sha256"], "INVENTORY_DRIFT")
    model["catalog_sha256"] = digest(names)
    model["optional_catalog_count"] = len(names.splitlines())
    groups = json.loads(read(PUBLIC / "packages.json"), object_pairs_hook=unique)
    if source is None:
        source = read(ROOT / "internal/compiler/tables.go").decode()
    require(render(groups, source) == source, "LITERAL_DRIFT")
    model["packages"] = groups["packages"]
    model["suites"] = json.loads(read(PUBLIC / "profiles.json"), object_pairs_hook=unique)
    return validate_model(model)


def export(directory):
    model = catalog()
    tag = fingerprint(model)
    require(f'const PublicCatalog = "{tag}"' in read(ROOT/"internal/compiler/public_catalog.go").decode().splitlines(),
            "COMPILER_DRIFT")
    names = read(ROOT/"internal/intent/service_names.txt").decode("ascii").splitlines()
    gaps = read(ROOT/"internal/compiler/public_gaps.txt").decode("ascii").split()
    lock = json.loads(read(ROOT/"scripts/release/service-families.lock.json"), object_pairs_hook=unique)
    doc = dict(schema="homenet.public.v1", model=model, services=names, gaps=gaps,
               sources=dict(compiler=tag, families=lock["source_sha256"], gaps=fingerprint(gaps)))
    data = (json.dumps(doc, separators=(",", ":")) + "\n").encode()
    directory.mkdir()
    path = directory/"public-v1.json"
    path.write_bytes(data)
    load_export(path, digest(data))
    return path, digest(data)


if __name__ == "__main__":
    path, sha = export(Path(sys.argv[1]))
    package = path.parent/"scripts/public_rules"
    package.mkdir(parents=True)
    for name in OBSERVER:
        shutil.copyfile(Path(__file__).with_name(name+".py"), package/(name+".py"))
    print(sha)
