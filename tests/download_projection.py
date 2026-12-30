# SPDX-License-Identifier: GPL-3.0-or-later
"""Local cross-language proof. No provider URLs, files or helpers from the host."""
from __future__ import annotations

import os
from pathlib import Path
import subprocess
import sys
import tempfile
from unittest.mock import patch

sys.path.insert(0, str(Path.cwd()))
from scripts.public_rules.local_index import _key, project_index
from scripts.public_rules.match import Pause, digest, parse
from public_fixture import OLD, NEW, TG, fixture, decode
from public_replay import capture, catalog

MAIN, EXTRA = "sk_download", "sk_download_extra"


def oracle(text, fmt):
    terms = parse(text, fmt)
    def key(term):
        return (".".join(reversed(term.removeprefix("+.").split(".")))+".",
                term.startswith("+."))
    def encode(term):
        if fmt == "domain":
            return term
        if term.startswith("+."):
            return "DOMAIN-SUFFIX," + term[2:]
        return "DOMAIN," + term
    out = "".join(encode(term)+"\n" for term in sorted(terms, key=key)).encode()
    assert parse(out, fmt) == terms
    return out


def generate(root, count=2513):
    model = catalog()
    main = b"dual.example\n+.dual.example\n"+b"".join(
        f"{i:06d}.filler.example\n".encode() for i in range(count))
    extra = b"DOMAIN,dual.example\nDOMAIN-SUFFIX,dual.example\nDOMAIN-SUFFIX,tail.example\n"
    new = main+b"call.msg.example\n"
    single = extra+b"DOMAIN,call.msg.example\n"
    fallback = fixture(model, {TG: "+.msg.example"})
    geo = b"geo.example\n"
    def build(label, first, second):
        raw = {MAIN: first, EXTRA: second}
        paths = {model["sources"][k]["path"]: v for k,v in raw.items()}
        def fetch(spec, rev):
            if spec["path"] in paths:
                return paths[spec["path"]]
            return fallback(spec, rev)
        lock = capture(model, OLD if label=="old" else NEW, fetch, root).stem
        data, gaps = project_index(root, lock, decode, converter_sha256=digest(b"fixture"),
                                   geosite=(geo, digest(geo)))
        (root/label).write_bytes(data)
        print(label, len(data), "bytes", data.count(b"\nP\t"), "pages", gaps.get(MAIN), gaps.get(EXTRA), flush=True)
        if label in ("variant","new"):
            for name, content in raw.items():
                (root/(label+name)).write_bytes(content)
        return data, gaps
    build("old",main,extra)
    build("new",new,extra)
    if count != 2513:
        return
    build("variant",b"# local variant\r\n"+new+b"DUAL.example\n",extra)
    bad = b"DOMAIN-KEYWORD,invalid\n"
    data, gaps = build("gap",new,extra+bad)
    assert gaps[EXTRA] == "UNSUPPORTED_PREDICATE" and b"example.tail." not in data
    invalid = new+b"x.1-2\n"
    try:
        build("invalid", invalid, extra)
    except Pause as err:
        assert str(err) == "INDEX_DOMAIN"
        print("Python refused x.1-2:", err, flush=True)
    else:
        raise AssertionError("invalid final label reached a generated index")
    # Feed the independent Go reader a malformed domain with otherwise
    # valid ordering, lengths and hashes. Inject only this test row.
    def invalid_key(term, *, meta=False):
        return "1-2.x." if term == "x.1-2" else _key(term, meta=meta)
    with patch("scripts.public_rules.local_index._key", invalid_key):
        data, _ = build("invalid", invalid, extra)
    assert b"\n1-2.x.\t" in data
    build("single",b"*.bad.example\n",single)
    for name, text, fmt in [(MAIN,new,"domain"),(EXTRA,extra,"classical"),("Single",single,"classical")]:
        (root/("expected"+name)).write_bytes(oracle(text,fmt))


if __name__ == "__main__":
    with tempfile.TemporaryDirectory() as tmp:
        generate(Path(tmp))
        subprocess.run(["go","test","-count=1","-v","-run","^TestPublicDownloadPython$",
                        "./internal/compiler"], check=True,env=dict(os.environ,HN_TEST_DOWNLOAD_FIXTURE=tmp))
