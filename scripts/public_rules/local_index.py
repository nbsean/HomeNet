# SPDX-License-Identifier: GPL-3.0-or-later
"""Produce an authenticated directory of sorted domain pages, offline only.

The caller pins the directory in a private local receipt; it never accepts a
repository verdict or a client-provided URL in place of the input locks.
"""
from __future__ import annotations

import re

from .match import digest, fingerprint, index_key as _key, parse, require
from .pack import ROOT, catalog, convert, load, open_lock

GAPS = frozenset((ROOT / "internal/compiler/public_gaps.txt").read_text(encoding="ascii").split())


# The watcher can inspect existing public tree metadata for this fixed list.
# Only offline selection adds provider bytes to a private batch.
OPTIONAL_SERVICES = ("gitlab", "line", "notion", "signal", "slack", "whatsapp")
OPTIONAL_SOURCES = {name+"_domain": "geo/geosite/"+name+".mrs" for name in OPTIONAL_SERVICES}


def _extend(model, services):
    require(isinstance(services, (tuple, list)) and
            len(services) <= len(OPTIONAL_SERVICES), "OPTIONAL_SERVICE")
    if not services:
        return model
    names = (ROOT/"internal/intent/service_names.txt").read_text("ascii").splitlines()
    sources = model["sources"]
    paths = {spec["path"] for spec in sources.values()}
    for name in services:
        require(name in OPTIONAL_SERVICES and name in names, "OPTIONAL_SERVICE")
        key = name+"_domain"
        path = OPTIONAL_SOURCES[key]
        require(key not in sources and path not in paths, "SOURCE_ALIAS")
        sources[key] = dict(origin="meta", format="domain", path=path)
    return model


def local_catalog(services=()):
    """Use this private catalog only with locally available, revision-bound inputs."""
    return _extend(catalog(), services)


def receipt_digest(raw):
    """SHA-256 of the length prefix and directory, including all page hashes."""
    size = int(raw[:8], 16)
    require(0 < size <= 384*1024 and len(raw) >= size+8, "INDEX_DIRECTORY")
    return digest(raw[:8+size])


def project_locked(root, key, *, tool=None, checksum=None, geosite=None, services=()):
    """Production entry. Verify the authorized local tool for every MRS read.
    Absent tools yield explicit gaps without hiding text-only evidence.
    """
    return project_index(root, key, lambda raw: convert(tool, checksum, raw),
                         converter_sha256=checksum if tool and checksum else "-",
                         geosite=geosite, services=services)


def project_index(root, key, decoder, *, converter_sha256, geosite=None, services=()):
    """decoder must be the verified converter matching converter_sha256.
    geosite is (normalized bytes, independently confirmed digest).
    Only the repository tool assembles the complete projection in memory.
    """
    require(converter_sha256 == "-" or re.fullmatch("[0-9a-f]{64}", converter_sha256 or ""),
            "CONVERTER_ID")
    model = catalog()
    # The shared compiler tables remain fixed. The content-addressed input
    # lock and HND2 receipt bind the extra sources for this generation.
    base = fingerprint(model)
    _extend(model, services)
    lock = open_lock(root, key, model)
    content, gaps = load(model, root, lock, decoder)
    geo = "GEOSITE:paypal@cn"
    if geosite is not None:
        data, expected = geosite
        require(digest(data) == expected, "GEOSITE_CHANGED")
        content[geo] = parse(data, "domain")
        del gaps[geo]

    for name, reason in gaps.items():
        if name in content or reason in GAPS:
            continue
        # IP_SCOPE describes coverage, never a fetch or conversion error.
        # Runtime literals are catalog entries without external blobs.
        spec = model["sources"][name]
        if reason == "IP_SCOPE" and (
                (spec["origin"] == "runtime" and spec["format"] == "IP-CIDR") or
                (spec["format"] == "ipcidr" and "sha256" in lock["sources"].get(name, {}))):
            continue
        gaps[name] = "UNAVAILABLE"
    header = ["\t".join(("HND2", key, lock["revision"], base, converter_sha256))]
    rows = {}
    count = bit = 0
    for name, spec in sorted(model["sources"].items()):
        if spec["origin"] == "project" or name.startswith("IP-CIDR"):
            continue
        info = lock["sources"].get(name, {})
        sha = geosite[1] if name == geo and geosite else info.get("sha256", "-")
        if spec["format"] == "ipcidr":
            header.append("\t".join(("I", name, spec["path"], sha, gaps[name])))
            continue
        terms = content.get(name, ())
        require(not terms or spec["origin"] != "meta" or converter_sha256 != "-", "CONVERTER_ID")
        count += len(terms)
        require(count <= 400_000 and bit < 64, "INDEX_TERMS")
        projection = {}
        for term in terms:
            k = _key(term, meta=spec["origin"] == "meta")
            mode = int(term.startswith("+."))
            rows.setdefault(k, [0, 0])[mode] |= 1 << bit
            projection[k] = projection.get(k, 0) | (1 << mode)
        pin = digest("".join(f"{k}\t{v}\n" for k, v in sorted(projection.items())).encode()) if terms else "-"
        status = gaps.get(name, "RUNTIME" if name == geo else "META")
        header.append("\t".join(("S", name, spec["path"], sha, status, str(len(terms)), pin)))
        bit += 1

    pages = []
    page = bytearray()
    first = ""

    def flush():
        if page:
            pages.append(bytes(page))
            header.append(f"P\t{first}\t{len(page)}\t{digest(page)}")
            page.clear()
    for k, (exact, suffix) in sorted(rows.items()):
        line = f"{k}\t{exact:x}\t{suffix:x}\n".encode()
        if len(page)+len(line) > 16384:
            flush()
        if not page:
            first = k
        page.extend(line)
    flush()
    directory = ("\n".join(header)+"\n").encode("ascii")
    require(len(directory) <= 384*1024 and len(pages) <= 1024, "INDEX_DIRECTORY")
    raw = f"{len(directory):08x}".encode()+directory+b"".join(pages)
    require(len(raw) <= 16*1024*1024, "INDEX_BYTES")
    return raw, gaps
