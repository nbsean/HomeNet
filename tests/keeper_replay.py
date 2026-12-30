# SPDX-License-Identifier: GPL-3.0-or-later
"""Independent HND2/HNR1 vectors for the Keeper CLI. Synthetic bytes only."""
from __future__ import annotations

import hashlib
import json
from pathlib import Path
import struct

from public_fixture import fixture, decode

# Frozen wire inputs. test_local_index compares them with the offline producer.
CATALOG = "78350b39b03a33ebb4018f3e4e19cd290a77276500f4eb24cda78f2574e202c3"
PATHS = {
    "GEOSITE:paypal@cn": "paypal@cn",
    "ads_domain": "geo/geosite/category-ads-all.mrs",
    "anthropic_domain": "geo/geosite/anthropic.mrs",
    "apple-cn_domain": "geo/geosite/apple-cn.mrs",
    "apple-update_domain": "geo/geosite/apple-update.mrs",
    "apple_domain": "geo/geosite/apple.mrs",
    "bilibili_domain": "geo/geosite/bilibili.mrs",
    "cn_domain": "geo/geosite/cn.mrs",
    "cn_ip": "geo/geoip/cn.mrs",
    "discord_domain": "geo/geosite/discord.mrs",
    "docker_domain": "geo/geosite/docker.mrs",
    "github_domain": "geo/geosite/github.mrs",
    "google_domain": "geo/geosite/google.mrs",
    "microsoft_domain": "geo/geosite/microsoft.mrs",
    "netflix_domain": "geo/geosite/netflix.mrs",
    "openai_domain": "geo/geosite/openai.mrs",
    "paypal_domain": "geo/geosite/paypal.mrs",
    "private_domain": "geo/geosite/private.mrs",
    "sk_apple": "domainset/apple_cdn.txt",
    "sk_download": "domainset/download.txt",
    "sk_download_extra": "non_ip/download.txt",
    "sk_microsoft": "non_ip/microsoft_cdn.txt",
    "sk_reject": "domainset/reject.txt",
    "spotify_domain": "geo/geosite/spotify.mrs",
    "steam_cn": "geo/geosite/steam@cn.mrs",
    "telegram_domain": "geo/geosite/telegram.mrs",
    "telegram_ip": "geo/geoip/telegram.mrs",
    "win-update_domain": "geo/geosite/win-update.mrs",
    "youtube_domain": "geo/geosite/youtube.mrs"
}


def digest(data):
    return hashlib.sha256(data).hexdigest()


def receipt_digest(raw):
    return digest(raw[:8+int(raw[:8], 16)])


def catalog():
    sources = {}
    for name, path in PATHS.items():
        if path.endswith(".mrs"):
            origin, fmt = "meta", "ipcidr" if name.endswith("_ip") else "domain"
        elif name.startswith("sk_"):
            origin, fmt = "sukka", "classical" if path.startswith("non_ip/") else "domain"
        else:
            origin, fmt = "runtime", "GEOSITE"
        sources[name] = dict(path=path, origin=origin, format=fmt)
    return dict(sources=sources)


def capture(model, revision, get, root):
    blobs = root/"blobs"
    blobs.mkdir(exist_ok=True)
    sources = {}
    for name, spec in model["sources"].items():
        if spec["origin"] == "runtime":
            continue
        data = get(spec, revision)
        sha = digest(data)
        (blobs/sha).write_bytes(data)
        sources[name] = dict(origin=spec["origin"], path=spec["path"], sha256=sha, size=len(data))
    obj = dict(schema=2, catalog=CATALOG, revision=revision, sources=sources)
    raw = (json.dumps(obj, sort_keys=True, indent=2)+"\n").encode()
    path = root/(digest(raw)+".json")
    path.write_bytes(raw)
    return path


def open_lock(root, key, model):
    data = (root/(key+".json")).read_bytes()
    assert digest(data) == key
    return json.loads(data)


def project_locked(root, key, *, tool, checksum, geosite):
    model = catalog()
    lock = open_lock(root, key, model)
    assert digest(tool.read_bytes()) == checksum
    header = ["\t".join(("HND2", key, lock["revision"], CATALOG, checksum))]
    rows = {}
    bit = 1
    for name, spec in model["sources"].items():
        path = spec["path"]
        if spec["origin"] == "runtime":
            data, sha = geosite
            status = "RUNTIME"
        else:
            sha = lock["sources"][name]["sha256"]
            data = (root/"blobs"/sha).read_bytes()
            assert digest(data) == sha
            if spec["format"] == "ipcidr":
                header.append(f"I\t{name}\t{path}\t{sha}\tIP_SCOPE")
                continue
            status = "META" if spec["origin"] == "meta" else "FLOATING_REFERENCE"
            data = decode(data) if status == "META" else data.removeprefix(b"DOMAIN,")
        terms = set(data.decode().splitlines())
        projection = {}
        for term in terms:
            k = ".".join(reversed(term.removeprefix("+.").split(".")))+"."
            mode = int(term.startswith("+."))
            rows.setdefault(k, [0, 0])[mode] |= bit
            projection[k] = projection.get(k, 0) | (1 << mode)
        pin = digest("".join(f"{k}\t{v}\n" for k, v in sorted(projection.items())).encode())
        header.append(f"S\t{name}\t{path}\t{sha}\t{status}\t{len(terms)}\t{pin}")
        bit <<= 1
    pages = []
    for k, (exact, suffix) in sorted(rows.items()):
        line = f"{k}\t{exact:x}\t{suffix:x}\n".encode()
        if not pages or len(pages[-1])+len(line) > 16384:
            pages.append(bytearray())
        pages[-1].extend(line)
    for page in pages:
        first = page.partition(b"\t")[0].decode()
        header.append(f"P\t{first}\t{len(page)}\t{digest(page)}")
    directory = ("\n".join(header)+"\n").encode()
    return f"{len(directory):08x}".encode()+directory+b"".join(pages), {}


def providers(root, key):
    for name, rec in sorted(open_lock(root, key, None)["sources"].items()):
        if rec["path"].startswith("geo/geosite/"):
            sha = rec["sha256"]
            data = (root/"blobs"/sha).read_bytes()
            assert digest(data) == sha
            yield f"{name}-{sha}.mrs", data


def stage_locked(root, key, oc, gen, **inputs):
    assert receipt_digest(project_locked(root, key, **inputs)[0]) == gen
    dest = Path(oc)/"rule_provider"/("hn5-"+gen)
    dest.mkdir(mode=0o700, parents=True, exist_ok=True)
    files = dict(providers(root, key))
    for name, data in files.items():
        path = dest/name
        if not path.exists():
            path.write_bytes(data)
            path.chmod(0o600)
        assert path.read_bytes() == data
    return dict(files=len(files), bytes=sum(map(len, files.values())), controlled=False,
                scope=dict(personal="local_only"))


def batch(root, changes, revision, inputs):
    model = catalog()
    key = capture(model, revision, fixture(model, changes), root).stem
    source, _ = project_locked(root, key, **inputs)
    gen = receipt_digest(source)
    data = [raw for _, raw in providers(root, key)]
    sizes = b"".join(struct.pack(">I", len(raw)) for raw in data)
    return source, gen, b"HNR1"+gen.encode()+sizes+b"".join(data)
