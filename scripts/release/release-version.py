#!/usr/bin/env python3
# SPDX-License-Identifier: GPL-3.0-or-later
"""Refresh package versions, release documentation, service relationships (Node) and screenshots (Docker)."""
from __future__ import annotations

import argparse
import ast
import base64
from collections import Counter
import hashlib
import json
import re
import socket
import ssl
import struct
import subprocess
import sys
import tempfile
import time
import urllib.error
import urllib.parse
import urllib.request
import zlib
from pathlib import Path

ROOT = Path(__file__).resolve().parents[2]
sys.path.insert(0, str(ROOT))
from scripts.ci.size_limits import parse_limits
from scripts.release import prepare
from scripts.release.release_docs import PACKAGES, documentation


def generated():
    return prepare.stage(ROOT, "web")


NUMBER = r"\d+\.\d+\.\d+"
FAMILIES = "internal/intent/service_families.txt"
CATALOG = "internal/intent/service_catalog.gz"
LOCK = "scripts/release/service-families.lock.json"
UPSTREAM = "MetaCubeX/meta-rules-dat"


def fetch(url, source=None):
    request = urllib.request.Request(url, headers={"User-Agent": "HomeNet-release"})
    for attempt in range(3):
        delay = 2 ** (attempt + 1)
        try:
            with urllib.request.urlopen(request, timeout=30) as response:
                data = response.read(16 * 1024 * 1024 + 1)
            break
        except urllib.error.HTTPError as exc:
            with exc:
                limited = exc.code == 429 or exc.code == 403 and (
                    exc.headers.get("X-RateLimit-Remaining") == "0" or "Retry-After" in exc.headers)
                if not limited and exc.code not in (502, 503, 504):
                    raise
                retry = exc.headers.get("Retry-After")
                reset = exc.headers.get("X-RateLimit-Reset")
                if retry is not None:
                    delay = max(delay, int(retry)) if retry.isdecimal() else 31
                elif limited and reset and reset.isdecimal():
                    delay = max(delay, int(reset) - int(time.time()) + 1)
                if attempt == 2 or delay > 30:
                    raise SystemExit(f"Upstream HTTP {exc.code}. Retry later. No rule update applied.") from None
        except OSError as exc:
            # urlopen wraps connection errors, but a response read can fail directly.
            reason = exc.reason if isinstance(exc, urllib.error.URLError) and isinstance(exc.reason, OSError) else exc
            dns = isinstance(reason, socket.gaierror)
            transient = isinstance(reason, ssl.SSLEOFError) or (dns and reason.errno == socket.EAI_AGAIN)
            if not transient or attempt == 2:
                name = source or urllib.parse.urlsplit(url).hostname
                issue = f"DNS lookup failed ({reason.errno})" if dns else type(reason).__name__
                raise SystemExit(f"Upstream fetch {name}: {issue} (attempt {attempt + 1}). "
                                 "No rule update applied.") from None
        time.sleep(delay)
    if not data or len(data) > 16 * 1024 * 1024:
        raise SystemExit("Empty or oversized service input")
    return data


def digest(data):
    return hashlib.sha256(data).hexdigest()


NAMES = "internal/intent/service_names.txt"
REVISION = "internal/compiler/service_revision.txt"
ROUTES = "homenet-web/assets/services.json"
BUNDLE = "homenet-web/www/lang-en.js"
STATIC = "homenet-web/www/static.bin"
INDEX = "homenet-web/www/index.html"
ASSET_ID = "homenet-web/www/asset.txt"
API = f"https://api.github.com/repos/{UPSTREAM}"


def revision(value):
    if not isinstance(value, str) or not re.fullmatch("[0-9a-f]{40}", value):
        raise SystemExit("Invalid upstream revision")
    return value


def catalog(meta):
    tree = meta
    for part in ("geo", "geosite", None):
        result = json.loads(fetch(f"{API}/git/trees/{revision(tree)}"))
        if result.get("truncated") is not False:
            raise SystemExit("Incomplete service directory")
        if part is None:
            break
        tree = next((x["sha"] for x in result["tree"]
                     if x["path"] == part and x["type"] == "tree"), None)
    names = set()
    for row in result["tree"]:
        if row["type"] != "blob" or not row["path"].endswith(".mrs"):
            continue
        key = row["path"][:-4]
        if ("@" in key or key.startswith(("category-", "geolocation-", "tld-"))
                or key in {"cn", "gfw", "greatfire", "private"}):
            continue
        if not re.fullmatch("[a-z0-9][a-z0-9_!.-]*", key) or key in {"constructor", "prototype"}:
            raise SystemExit("Unsupported service identifier")
        names.add(key)
    if not names:
        raise SystemExit("Empty service directory")
    return ("\n".join(sorted(names)) + "\n").encode()


def web_catalog(names):
    source = (ROOT / ROUTES).read_bytes()
    groups = json.loads(source)
    old = [name for _, row in groups for name in row.split()]
    new = set(names.decode().split())
    if len(set(old)) != len(old) or set(old) - new:
        raise SystemExit("Duplicate or removed service in Web, review saved routes first")
    added = new - set(old)
    if not added:
        return source
    extra = next((row for row in groups if row[0] == "新增服务"), None)
    if extra is None:
        extra = ["新增服务", ""]
        groups.append(extra)
    extra[1] = " ".join(sorted(added.union(extra[1].split())))
    return (json.dumps(groups, ensure_ascii=False, indent=2) + "\n").encode()


CSS = "homenet-web/www/app.css"


def compact_css():
    """Only trim declaration separators, never selectors or quoted values."""
    source = "\n".join((ROOT / "homenet-web/assets" / name).read_text(encoding="utf-8")
                       for name in ("app.css", "business-review.css", "business-editor.css", "business-page.css"))
    lines = [source.splitlines()[0] + "\n"]
    for line in re.sub(r"/\*.*?\*/", "", source, flags=re.S).splitlines():
        line = line.strip()
        if not line:
            continue
        if not line.endswith(("{", "}", ";", ",")):
            raise SystemExit("Unrecognized CSS continuation")
        if line.endswith(";"):
            line = re.sub(r"^([-a-z]+): +", r"\1:", line)
        if line == "}" and lines[-1].endswith(";"):
            lines[-1] = lines[-1][:-1]
        if line.endswith(" {"):
            line = line[:-2] + "{"
        if line.endswith("}") and line.count("{") == 1 and not any(
                token in line for token in ("'", '"', "url(", "\\")):
            selector, body = line[:-1].split("{")
            # Also compact single-line rules. Avoid at-rules and nested blocks.
            if "}" not in body and not selector.startswith("@"):
                body = re.sub(r"(^|;)\s*([-a-z]+):\s+", r"\1\2:", body.strip().rstrip(";"))
                line = selector.rstrip() + "{" + body + "}"
        lines.append(line + ("\n" if line.endswith("}") else ""))
    return "".join(lines).encode()


def pack_css():
    # Keep the theme and initial layout in the blocking stylesheet.
    return compact_css().split(b".topbar{", 1)[0]


def style_rules():
    """Group complete CSSOM rules, retaining nested media/keyframes blocks."""
    css = compact_css()[len(pack_css()):].decode()
    if not css.startswith(".topbar{"):
        raise SystemExit("Missing CSS split point")
    rules = []
    depth = start = 0
    for match in re.finditer(r"""'(?:\\.|[^'\\])*'|"(?:\\.|[^"\\])*"|[{}]""", css):
        if match[0] == "{":
            depth += 1
        elif match[0] == "}":
            depth -= 1
            if not depth:
                rules.append(css[start:match.end()].strip())
                start = match.end()
    if depth or css[start:].strip():
        raise SystemExit("Incomplete CSS rule")
    return rules


def web_labels(messages, fragments, en):
    """Share static phrases with the dictionary, including those inside markup.

    Replace substrings in serialized JSON and restore them before parsing. The
    first occurrences of single-use keys need no index if we store them in
    reading order. Only repeated keys consume a numbered marker. The page
    hashes still cover the original strings, independently of this encoding.
    """
    raw = json.dumps([messages, fragments], ensure_ascii=False, separators=(",", ":"))
    # JSON already escapes control characters. Escape literal private-use
    # markers too, so every original character round-trips unambiguously.
    raw = re.sub(r"[\ue000-\uf8ff]", lambda m: "\\u%04x" % ord(m[0]), raw)
    phrases = re.compile("|".join(map(re.escape, sorted(en, key=len, reverse=True))))
    counts = Counter(phrases.findall(raw))
    repeats = [key for key, n in counts.most_common() if n > 1]
    if len(repeats) > 0xf8ff - 0xe000:
        raise ValueError("Too many repeated Web phrases")
    markers = {key: chr(0xe001 + i) for i, key in enumerate(repeats)}
    keys = repeats.copy()

    def substitute(match):
        key = match[0]
        if key in markers:
            return markers[key]
        keys.append(key)
        return "\ue000"

    text = phrases.sub(substitute, raw).replace('","', "\x01").replace('\\"', "\x02")
    keys.extend(sorted(en.keys() - counts.keys(), key=lambda key: key[::-1]))
    return text + "\0" + "\0".join(keys), keys, len(repeats)


def compact_labels(raw: str):
    """Encode text in UTF-16 code units, including both halves of astral characters.

    ASCII is literal. Give frequent non-ASCII units one byte and the rest
    two. Store differences between adjacent table entries as little-endian
    words. Sorting each range keeps the differences small for DEFLATE.
    """
    units = [v for v, in struct.iter_unpack("<H", raw.encode("utf-16le"))]
    freq = Counter(v for v in units if v >= 128)
    # Reserve one lead byte per 256 table entries. Both forms index
    # the same table so a full two-byte reference needs no adjustment.
    split = 256 - (len(freq) + 255) // 256
    if split < 128:
        raise ValueError("Too many distinct characters in the Web label table")
    common = [v for v, _ in freq.most_common(split - 128)]
    alphabet = sorted(common) + sorted(freq.keys() - set(common))
    index = {v: i for i, v in enumerate(alphabet)}
    buf = bytearray()
    keys_at = None
    for v in units:
        if v == 0 and keys_at is None:
            keys_at = len(buf)
        if v < 128:
            buf.append(v)
        elif index[v] < split - 128:
            buf.append(128 + index[v])
        else:
            buf.extend((split + (index[v] >> 8), index[v] & 255))
    length = len(buf)
    previous = 0
    for unit in alphabet:
        buf.extend(struct.pack("<H", (unit - previous) & 0xffff))
        previous = unit
    return buf, length, len(units) * 2, split, keys_at


def pack_catalog(names, families):
    """Bounded, deterministic gzip resource for the router. Text remains authoritative."""
    raw = names + b"\0" + families
    if not names or raw.count(b"\0") != 1 or len(raw) > 65536:
        raise ValueError("Invalid or oversized service catalog")
    encoder = zlib.compressobj(9, wbits=31)
    data = encoder.compress(raw) + encoder.flush()
    # Normalize the OS byte so the artifact is portable across build hosts.
    return data[:9] + b"\xff" + data[10:]


def pack_web(groups):
    """Only static JSON is compressed. No code generation from service names."""
    assets = ROOT / "homenet-web/assets"
    messages = json.loads((assets / "messages.json").read_bytes())
    en = json.loads((assets / "en.json").read_bytes())
    intermediate = generated() / "homenet-web/assets"
    fragments = json.loads((intermediate / "markup.json").read_bytes())

    # The two startup streams share one decode buffer. Keep translations
    # separate for the first English lookup, without a second HTTP request.
    def dump(data):
        return json.dumps(data, ensure_ascii=False, separators=(",", ":"))

    def compress(buf, *boundaries, mem=6):
        # Start a fresh Huffman block when the alphabet changes, without
        # discarding the 32 KiB history or adding another browser stream.
        encoder = zlib.compressobj(9, wbits=-15, memLevel=mem)
        encoded = bytearray()
        start = 0
        for end in boundaries:
            if start < end < len(buf):
                encoded.extend(encoder.compress(buf[start:end]))
                encoded.extend(encoder.flush(zlib.Z_BLOCK))
                start = end
        return bytes(encoded) + encoder.compress(buf[start:]) + encoder.flush()

    if not en or any(not isinstance(v, str) or not v or "\0" in v
                     for pair in en.items() for v in pair):
        raise ValueError("Invalid Web translation")
    text, keys, repeats = web_labels(messages, fragments, en)
    translations = "\0".join(en[k] for k in keys).encode()
    catalog = dump(json.loads(groups)).encode()
    brands = dump(json.loads((assets / "brands.json").read_bytes())).encode()
    assets_json = b"[" + catalog + b"," + brands + b"," + dump(style_rules()).encode() + b"]"
    labels, end, length, split, keys_at = compact_labels(text)
    first = compress(assets_json, len(catalog) + 2, len(catalog) + len(brands) + 3)
    binary = first + compress(labels, keys_at, end)
    english = compress(translations, sum(len(en[key].encode()) + 1 for key in keys[:repeats]), mem=8)
    params = [len(binary), len(first), len(assets_json), len(labels), end, length, split,
              len(english), len(translations), repeats, zlib.adler32(binary + english)]
    license_text, decoder = (assets / "inflate.min.js").read_text(encoding="utf-8").split("*/", 1)
    notice = " ".join(license_text[2:].split())
    loader = (intermediate / "loader.min.js").read_text(encoding="utf-8")
    loader = loader.replace("DATA_PARAMS", json.dumps(params))
    script = (f"// SPDX-License-Identifier: GPL-3.0-or-later AND MIT | {notice}\n"
            "(function (g) {\n'use strict';\n" + decoder.strip() + "\n"
            + loader
            + "})(globalThis);\n").encode()
    outputs = {BUNDLE: script, STATIC: binary + english, CSS: pack_css()}
    # Hash the index template and loader before inserting the shared ID. Include
    # the deferred scripts too, even when only one editor changed.
    template = (assets / "index.html").read_bytes()
    refs = rb'((?:href|src)="([a-z][a-z-]*\.(?:css|js)))"'
    scripts = [name.decode() for _, name in re.findall(refs, template) if name.endswith(b".js")]
    parts = {Path(name).name: data for name, data in outputs.items()}
    parts["index.html"] = template
    deferred = ["qr.js", "page-inbound.js", "page-routes.js", "page-vps.js", "page-maintenance.js"]
    for name in scripts + deferred:
        if name != "lang-en.js":
            parts[name] = (generated() / "homenet-web/www" / name).read_bytes()
    key = digest(b"".join(name.encode() + b"\0" + digest(data).encode()
                          for name, data in sorted(parts.items())))[:16].encode()
    if script.count(b"ASSET_ID") != 1 or script.count(b"DEFERRED_HASHES") != 1:
        raise ValueError("Missing Web asset ID or integrity placeholder")
    # Integrity is over the executable bytes. test_strip_www also checks
    # the staged scripts to detect any future package transform here.
    hashes = {name: "sha256-" + base64.b64encode(hashlib.sha256(parts[name]).digest()).decode()
              for name in deferred}
    outputs[BUNDLE] = script.replace(b"ASSET_ID", b'"' + key + b'"').replace(b"DEFERRED_HASHES", dump(hashes).encode())
    outputs[INDEX] = re.sub(refs, lambda match: match[1] + b'?v=' + key + b'"', template)
    outputs[ASSET_ID] = key
    return outputs


def verify_business_sources():
    """Check public provider formats without bundling the downloaded lists."""
    source = (ROOT / "internal/compiler/business.go").read_text(encoding="utf-8")
    base = "https://ruleset.skk.moe/Clash/"
    # Read only the compiler's providerTable. Reject unfamiliar entries before
    # fetching anything, even if the five expected rows are also present.
    tables = re.findall(r"^var sukka = providerTable\{\n(.*?)^\}$", source, re.M | re.S)
    if len(tables) != 1 or source.splitlines().count(f'const sukkaBase = "{base}"') != 1:
        raise SystemExit("Review business provider catalog")
    rows = []
    for line in tables[0].splitlines():
        row = re.fullmatch(r'\{"(sk_[a-z_]+)", "(domain|classical)", "([a-z_]+/[a-z_]+)"\},', line.strip())
        if not row:
            raise SystemExit("Review business provider catalog")
        rows.append(row.groups())
    required = {"sk_download", "sk_download_extra", "sk_apple", "sk_microsoft", "sk_reject"}
    if len(rows) != len(required) or {k for k, _, _ in rows} != required:
        raise SystemExit("Review business provider catalog")
    for name, behavior, path in rows:
        raw = fetch(base + path + ".txt", name).decode("utf-8-sig")
        count = 0
        for line in raw.splitlines():
            line = line.strip()
            if not line or line.startswith("#"):
                continue
            if behavior == "classical":
                kind, _, line = line.partition(",")
                if kind not in ("DOMAIN", "DOMAIN-SUFFIX", "DOMAIN-WILDCARD"):
                    raise SystemExit(f"Non-domain predicate in {name}")
            if not line or re.search(r'[\s,<>]', line):
                raise SystemExit(f"Invalid domain entry in {name}")
            count += 1
        if count < 2:
            raise SystemExit(f"Empty or incomplete business provider: {name}")
    steam = fetch("https://fastly.jsdelivr.net/gh/MetaCubeX/meta-rules-dat@meta/geo/geosite/steam@cn.mrs", "steam_cn")
    if len(steam) < 16 or not steam.startswith(bytes.fromhex("28b52ffd")):
        raise SystemExit("Invalid Steam China MRS header")


def service_lock(path):
    lock = json.loads(path.read_bytes())
    if not isinstance(lock, dict) or not all(
        isinstance(lock.get(k), str) and re.fullmatch(pattern, lock[k])
        for k, pattern in (("meta_commit", "[0-9a-f]{40}"), ("catalog_sha256", "[0-9a-f]{64}"),
                           ("commit", "[0-9a-f]{40}"), ("source_sha256", "[0-9a-f]{64}"),
                           ("output_sha256", "[0-9a-f]{64}"))
    ):
        raise SystemExit(f"Invalid service snapshot in {LOCK}")
    return lock


# Fixed public IDs only. Never inspect a router, draft, or local rule cache.
FOCUS = frozenset("telegram openai anthropic google-gemini youtube netflix spotify "
                  "github google apple microsoft steam".split())
SUMMARY_TITLE = "## 重点服务域名变化"


def service_delta(base, names, data, selected=None):
    """Compare public snapshots. No personal rules or device settings are inputs."""
    old = service_lock(base / LOCK)
    prior = (base / NAMES).read_bytes()
    if digest(prior) != old["catalog_sha256"]:
        raise SystemExit("Base service directory SHA-256 mismatch")
    if set(prior.split()) - set(names.split()):
        raise SystemExit("Removed service, review saved routes before migration")
    available = set(prior.decode().split())
    ids = sorted(FOCUS & available if selected is None else selected)
    if len(ids) > 32 or len(ids) != len(set(ids)) or any(i not in available or len(i) > 96 for i in ids):
        raise SystemExit("Choose up to 32 distinct services in the pinned catalog")
    after = digest(data)
    if after == old["source_sha256"] or not ids:
        return {"version": 2, "before": old["source_sha256"], "after": after, "changes": []}
    previous = fetch(f"https://raw.githubusercontent.com/{UPSTREAM}/{old['commit']}/geosite.dat")
    if digest(previous) != old["source_sha256"]:
        raise SystemExit("Base service input SHA-256 mismatch")
    with tempfile.TemporaryDirectory() as tmp:
        first, last, catalog = (Path(tmp) / k for k in ("old.dat", "new.dat", "ids.txt"))
        first.write_bytes(previous)
        last.write_bytes(data)
        catalog.write_text("\n".join(ids), encoding="ascii")
        out = json.loads(subprocess.check_output(
            ["node", "scripts/release/service-families.cjs", str(first), "--domain-diff",
             str(catalog), str(last), *ids], cwd=ROOT, timeout=90))
    if (out["version"] != 2 or out["before"] != old["source_sha256"] or out["after"] != after
            or [row["id"] for row in out["changes"]] != ids):
        raise SystemExit("Unexpected domain comparison")
    for row in out["changes"]:
        for direction in ("added", "removed"):
            n, examples = row[direction]["count"], row[direction]["examples"]
            if type(n) is not int or n < 0 or not isinstance(examples, list) or len(examples) > min(10, n):
                raise SystemExit("Invalid domain counts")
            if any(not isinstance(s, str) or not re.fullmatch(r"[.=][a-zA-Z0-9_.-]{1,253}", s) for s in examples):
                raise SystemExit("Invalid domain example")
    return out


def service_summary(base, names, data, pinned):
    """CI publishes only the counts, never the example domains."""
    rows = []
    for row in service_delta(base, names, data)["changes"]:
        added, removed = row["added"]["count"], row["removed"]["count"]
        if added or removed:
            rows.append(f"| {row['id']} | {added} | {removed} |")
    if not rows:
        return ""
    status = "本次锁定的公开快照" if pinned else "上游预览，服务目录及包含关系未变，本次未更新锁定快照"
    return "\n".join([SUMMARY_TITLE, "", status, "", "| 服务 | 新增 | 移除 |", "|---|---:|---:|", *rows,
                      "", "仅统计完整域名和域名后缀。请单独核对个人例外、出口及 DNS。", ""])


def service_inputs(refresh, preview=False):
    """Refresh from a single revision, or reproduce the reviewed revision."""
    lock = service_lock(ROOT / LOCK)
    commit = lock["commit"]
    meta = lock["meta_commit"]
    if refresh:
        dat, mrs = (json.loads(fetch(f"{API}/commits/{branch}")) for branch in ("release", "meta"))
        message = dat["commit"]["message"]
        if not message or message != mrs["commit"]["message"]:
            raise SystemExit("Upstream DAT and MRS builds differ, retry after publication")
        commit, meta = revision(dat["sha"]), revision(mrs["sha"])
    names = catalog(meta)
    if meta == lock["meta_commit"] and digest(names) != lock["catalog_sha256"]:
        raise SystemExit("Service directory SHA-256 mismatch")
    if not preview and set((ROOT / NAMES).read_bytes().split()) - set(names.split()):
        raise SystemExit("Removed service, review saved routes before migration")
    data = fetch(f"https://raw.githubusercontent.com/{UPSTREAM}/{commit}/geosite.dat")
    if commit == lock["commit"] and digest(data) != lock["source_sha256"]:
        raise SystemExit("Service input SHA-256 mismatch")
    return lock, commit, meta, names, data


def service_files(refresh, *, preview=False, base=None):
    lock, commit, meta, names, data = service_inputs(refresh, preview)
    with tempfile.TemporaryDirectory() as tmp:
        path = Path(tmp) / "geosite.dat"
        path.write_bytes(data)
        proposed = Path(tmp) / "names.txt"
        proposed.write_bytes(names)
        output = subprocess.check_output(
            ["node", "scripts/release/service-families.cjs", str(path), "--stdout", str(proposed)],
            cwd=ROOT, timeout=90,
        )
    # A read-only comparison needs the complete, validated source even when
    # membership shrinks. Never offer a writable Web catalog or lock here.
    if preview:
        return {FAMILIES: output, NAMES: names}, ""
    result = {FAMILIES: output, NAMES: names, ROUTES: web_catalog(names)}
    source = digest(data)
    if digest(output) != lock["output_sha256"] or digest(names) != lock["catalog_sha256"]:
        if not refresh:
            raise SystemExit("Generated relationships differ from the pinned snapshot; run --write")
        pin = {"commit": commit, "source_sha256": source, "output_sha256": digest(output),
               "meta_commit": meta, "catalog_sha256": digest(names)}
        result[LOCK] = (json.dumps(pin, indent=2) + "\n").encode()
        lock = pin
    result[REVISION] = (lock["meta_commit"] + "\n").encode()
    summary = service_summary(base, names, data, lock["source_sha256"] == source) if base else ""
    return result, summary


RELEASE = r"(?:0|[1-9][0-9]*)(?:[.](?:0|[1-9][0-9]*)){2}(?:-rc[.][1-9][0-9]*)?"


def targets(version):
    # Keep the offline rescue instructions aligned with the checked-out tag.
    for script in ("scripts/installer/common.sh",
                   "luci-app-homenet/htdocs/luci-static/resources/view/homenet/console.js",
                   "luci-app-homenet/root/usr/lib/lua/luci/view/homenet/overview.htm"):
        prefix = r"(?<=v)" if script.startswith("scripts/") else r"(?<=--version v)"
        yield script, prefix + RELEASE, version
    # Native package metadata is rendered on demand from VERSION.
    yield ".github/ISSUE_TEMPLATE/bug_report.yml", rf"(?<=homenet ){RELEASE}|(?<=homenet-web ){RELEASE}", version


LIMITS = "scripts/ci/size-limits.conf"


def arm64_limits(text, tag, previous=None):
    """Only a published predecessor can move the offline warning, never the candidate."""
    caps = parse_limits(text)
    marker = re.compile(r"^# (?:(v[0-9.]+) shipped|Initial baseline) ([\d,]+) B\. Update the baseline only at release\.$", re.M)
    history = marker.findall(text)
    if len(history) != 1 or len(re.findall(r"^GO_BIN_WARN_ARM64=\d+$", text, re.M)) != 1:
        raise SystemExit("Invalid ARM64 release baseline")
    if not re.fullmatch("v" + NUMBER, tag):
        raise SystemExit("Invalid previous release")
    if history[0][0] and tuple(map(int, tag[1:].split("."))) < tuple(map(int, history[0][0][1:].split("."))):
        raise SystemExit("Stale tag history would roll back the ARM64 baseline")
    if tag == history[0][0] and previous is None:
        size = int(history[0][1].replace(",", ""))
    else:
        from scripts.packages.catalog import matrix
        candidates = [a for a in matrix(tag[1:]) if a.package == "homenet" and a.arch == "aarch64_generic"]
        def read(file):
            if previous is None:
                return fetch(f"https://github.com/nbsean/HomeNet/releases/download/{tag}/{file}")
            path = previous / file
            if path.is_symlink() or not path.is_file() or not 0 < path.stat().st_size <= 16 << 20:
                raise SystemExit("Invalid previous build input: " + file)
            return path.read_bytes()
        manifest = read("sha256sums").decode().splitlines()
        selected = next((a for a in candidates if any(row.endswith("  " + a.filename) for row in manifest)), None)
        if selected is None:
            raise SystemExit("ARM64 baseline package checksum missing")
        raw = read(selected.filename)
        if [line for line in manifest if line.endswith("  " + selected.filename)] != [digest(raw) + "  " + selected.filename]:
            raise SystemExit("ARM64 baseline package checksum mismatch")
        with tempfile.TemporaryDirectory() as tmp:
            path = Path(tmp) / selected.filename
            path.write_bytes(raw)
            size = len(selected.handler.program(path, "homenet"))
    if not 0 < size <= caps["GO_BIN_HARD"]:
        raise SystemExit("Invalid previous ARM64 size")
    updated = marker.sub(f"# {tag} shipped {size:,} B. Update the baseline only at release.", text)
    warn = size + caps["WARN_FREE_BYTES"]
    return re.sub(r"^GO_BIN_WARN_ARM64=\d+$", f"GO_BIN_WARN_ARM64={warn}", updated, flags=re.M)


def verify_browser(root):
    image = (root / "scripts/docs/doc-screenshots.Dockerfile").read_text(encoding="utf-8")
    versions = re.findall(r"^FROM mcr\.microsoft\.com/playwright:v([0-9.]+)-noble@sha256:[0-9a-f]{64}$", image, re.M)
    for directory in ("homenet-web/tests/ui", "tests/ui"):
        ui = root / directory
        version = json.loads((ui / "package.json").read_bytes())["devDependencies"]["@playwright/test"]
        packages = json.loads((ui / "package-lock.json").read_bytes())["packages"]
        if (not re.fullmatch(NUMBER, version) or versions != [version] or
                packages[""]["devDependencies"]["@playwright/test"] != version or
                any(packages.get("node_modules/" + p, {}).get("version") != version
                    for p in ("@playwright/test", "playwright", "playwright-core"))):
            raise SystemExit(f"Playwright version mismatch in {directory}. Update both UI manifests, locks and the pinned screenshot image together.")


def verify_release_python(root):
    """Catch unsupported syntax and eagerly evaluated annotations before release preparation."""
    if sys.version_info < (3, 9):
        raise SystemExit("Release preparation requires Python 3.9 or newer")
    for relative in ("release/release-version.py", "release/release_docs.py", "release/release_notes.py",
                     "ci/size_limits.py", "release/audit-release.py", "release/release-metrics.py",
                     "release/prepare.py"):
        src = root / "scripts" / relative
        script = src.name
        try:
            tree = ast.parse(src.read_text(encoding="utf-8"), filename=script, feature_version=(3, 9))
        except SyntaxError as exc:
            raise SystemExit(f"Python 3.9 syntax check failed in {script} on line {exc.lineno}") from exc
        if not any(isinstance(n, ast.ImportFrom) and n.module == "__future__"
                   and any(a.name == "annotations" for a in n.names) for n in tree.body):
            raise SystemExit(f"Missing Python 3.9 annotations import in {script}")


def screenshots(web):
    """Return a complete set before modifying the checkout. Pin fonts, browser and architecture."""
    image = subprocess.check_output([
        "docker", "build", "--platform", "linux/amd64", "--quiet", "-f",
        str(ROOT / "scripts/docs/doc-screenshots.Dockerfile"), str(ROOT / "homenet-web/tests/ui"),
    ], text=True).strip()
    with tempfile.TemporaryDirectory() as out:
        command = ["docker", "run", "--rm", "--network", "none", "--platform", "linux/amd64", "-e", "HN_GENERATED_ROOT=/repo"]
        for item in ("VERSION", "contracts/README.md", "homenet-web/www", "homenet-web/tests/paths.js",
                     "homenet-web/tests/ui/stub", "homenet-web/tests/ui/package-lock.json",
                     "scripts/docs/capture-doc-screenshots.js"):
            root = generated() if item == "homenet-web/www" else ROOT
            command.extend(["--mount", f"type=bind,source={root / item},target=/repo/{item},readonly"])
        for name, content in web.items():
            if content is not None and content != (generated() / name).read_bytes():
                proposed = Path(out) / Path(name).name
                proposed.write_bytes(content)
                command.extend(["--mount", f"type=bind,source={proposed},target=/repo/{name},readonly"])
        subprocess.run(command + [
            "--mount", f"type=bind,source={out},target=/output", image,
            "node", "/repo/scripts/docs/capture-doc-screenshots.js",
        ], check=True)
        names = ("overview", "overview-dark", "biz", "routes", "inbound", "maintenance")
        return {f"docs/assets/console-{name}.png": (Path(out) / f"console-{name}.png").read_bytes()
                for name in names}


def rule_impact(names, families):
    """Describe only reviewed service IDs and changed containment edges."""
    def edges(data):
        return {(p[0], child) for row in data.decode().splitlines()
                if (p := row.split()) for child in p[1:]}
    old = set((ROOT / NAMES).read_text(encoding="utf-8").splitlines())
    new = set(names.decode().splitlines())
    delta = edges((ROOT / FAMILIES).read_bytes()) ^ edges(families)
    return {"version": 1, "added": sorted(new - old), "removed": sorted(old - new),
            # "!" marks partial coverage, not part of a service ID. Keep it
            # until after the delta so a change to full coverage still counts.
            "related": sorted({name.removeprefix("!") for edge in delta for name in edge})}


def write_impact(path, assets):
    preview = rule_impact(assets[NAMES], assets[FAMILIES])
    payload = (json.dumps(preview, ensure_ascii=False) + "\n").encode()
    if not path.exists() or path.read_bytes() != payload:
        path.write_bytes(payload)


def write_preview(path, selected):
    # This mode must never refresh the repository snapshot. Do not replace
    # an unrelated JSON file or leave a partial report after a failed read.
    if path.suffix.lower() != ".json" or path.is_symlink():
        raise SystemExit("Expected a local JSON preview file")
    prior = None
    if path.exists():
        if not path.is_file() or path.stat().st_nlink != 1 or path.stat().st_size > 262144:
            raise SystemExit("Invalid preview file")
        prior = path.read_bytes()
        try:
            previous = json.loads(prior)
        except ValueError:
            previous = None
        if not (isinstance(previous, dict) and previous.get("version") == 2 and
                isinstance(previous.get("changes"), list) and
                all(re.fullmatch("[0-9a-f]{64}", str(previous.get(k))) for k in ("before", "after"))):
            raise SystemExit("Refusing to overwrite an unrelated file")
    _, _, _, names, data = service_inputs(True)
    delta = service_delta(ROOT, names, data, selected)
    payload = (json.dumps(delta, separators=(",", ":")) + "\n").encode("ascii")
    if len(payload) > 262144:
        raise SystemExit("Preview exceeds the browser size limit")
    if prior == payload:
        return
    f = tempfile.NamedTemporaryFile(dir=path.parent, delete=False)
    tmp = Path(f.name)
    try:
        with f:
            f.write(payload)
        tmp.replace(path)
    finally:
        tmp.unlink(missing_ok=True)


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--check", action="store_true", help="verify without modifying sources (default)")
    parser.add_argument("--write", action="store_true", help="refresh all release inputs")
    parser.add_argument("--previous-build", type=Path, help="use the previous audited release directory for --write")
    parser.add_argument("--check-screenshots", action="store_true", help="also reproduce and verify screenshots")
    parser.add_argument("--check-services", action="store_true", help="reproduce pinned service relationships")
    parser.add_argument("--service-base", type=Path, help="compare with a base snapshot tree during --check-services")
    parser.add_argument("--service-summary", type=Path, help="save changed public service counts as Markdown")
    parser.add_argument("--service-preview", type=Path, help="compare the pinned and upstream public GeoSite snapshots locally")
    parser.add_argument("--services", nargs="+", help="choose up to 32 public catalog IDs for --service-preview")
    parser.add_argument("--write-docs", action="store_true", help="update only release documentation offline")
    parser.add_argument("--write-web", action="store_true", help="rebuild only offline Web assets")
    parser.add_argument("--screenshot-diff-dir", type=Path, help="Save changed mock screenshots when verification fails")
    parser.add_argument("--rule-impact", type=Path, help="write a service delta before changing files, or use with --write")
    parser.add_argument("--check-browser", action="store_true", help="check release Python compatibility, Playwright lock and image")
    args = parser.parse_args()
    if args.check and len(sys.argv) != 2:
        parser.error("--check must be used alone")
    if args.previous_build and not args.write:
        parser.error("--previous-build requires --write")
    if args.service_preview:
        if any(v for k, v in vars(args).items() if k not in ("service_preview", "services")):
            parser.error("--service-preview only accepts --services")
        write_preview(args.service_preview, args.services)
        return
    if args.services:
        parser.error("--services requires --service-preview")
    if args.service_base and not args.check_services:
        parser.error("--service-base requires --check-services")
    if args.service_summary and not (args.write or args.service_base):
        parser.error("--service-summary requires --write or --service-base")
    if args.service_summary and args.rule_impact and args.service_summary.resolve() == args.rule_impact.resolve():
        parser.error("use different files for --service-summary and --rule-impact")
    if args.check_browser:
        if len(sys.argv) != 2:
            parser.error("--check-browser must be used alone")
        verify_release_python(ROOT)
        verify_browser(ROOT)
        return
    if args.rule_impact and (args.write_web or args.write_docs or args.check_services or args.check_screenshots):
        parser.error("use --rule-impact alone or with --write")
    if args.rule_impact and not args.write:
        write_impact(args.rule_impact, service_files(True, preview=True)[0])
        return
    if args.write_docs and (args.write_web or args.write or args.check_services or args.check_screenshots):
        parser.error("--write-docs must be used alone")
    if args.write_web:
        if args.write or args.check_services or args.check_screenshots:
            parser.error("--write-web must be used alone")
        root = prepare.selected_root(ROOT)
        outputs = pack_web(web_catalog((ROOT / NAMES).read_bytes()))
        for name, data in outputs.items():
            target = root / name
            if target.resolve() != target or target.is_symlink() or (target.exists() and target.stat().st_nlink != 1):
                raise ValueError("Unsafe generated Web target")
            if not target.exists() or target.read_bytes() != data:
                target.write_bytes(data)
                print(f"Updated {name}")
        return
    if args.write and (args.check_screenshots or args.check_services):
        parser.error("--write cannot be combined with read-only checks")
    if args.write or args.check_screenshots:
        verify_release_python(ROOT)
        verify_browser(ROOT)
    version = (ROOT / "VERSION").read_text().strip()
    if not re.fullmatch(RELEASE, version):
        parser.error("expected X.Y.Z or X.Y.Z-rc.N in VERSION")
    docs = documentation(ROOT, PACKAGES, version)
    changes = {name: data for name, data in docs.items() if (ROOT / name).read_bytes() != data}
    if args.write_docs:
        write_changes(changes)
        return
    for name, pattern, value in targets(version):
        path = ROOT / name
        source = changes[name].decode() if name in changes else path.read_text(encoding="utf-8")
        updated, count = re.subn(pattern, value, source)
        if not count:
            raise SystemExit(f"missing version reference in {name}")
        if updated != source:
            changes[name] = updated.encode()
    assets, summary = {}, ""
    if args.write and ((ROOT / ".git").exists() or args.previous_build):
        tag = subprocess.check_output([sys.executable, str(ROOT / "scripts/release/release-metrics.py"), "--base-tag"],
                                      cwd=ROOT, text=True).strip()
        if tag and tag != "v" + version:
            assets[LIMITS] = arm64_limits((ROOT / LIMITS).read_text(), tag, args.previous_build).encode()
        elif args.previous_build:
            raise SystemExit("Need the previous stable tag. Check VERSION and the local tag history.")
        else:
            print("No earlier stable tag selected. Keeping the offline ARM64 baseline.")
    if args.write or args.check_services:
        base = ROOT if args.write and (ROOT / FAMILIES).is_file() else args.service_base
        service_assets, summary = service_files(args.write, base=base)
        assets.update(service_assets)
        verify_business_sources()
    else:
        # Tag builds stay offline. Full regeneration belongs to the preparation PR.
        lock = json.loads((ROOT / LOCK).read_bytes())
        names = (ROOT / NAMES).read_bytes()
        if (digest((ROOT / FAMILIES).read_bytes()) != lock["output_sha256"]
                or digest(names) != lock["catalog_sha256"]
                or web_catalog(names) != (ROOT / ROUTES).read_bytes()
                or (ROOT / REVISION).read_bytes() != (revision(lock["meta_commit"]) + "\n").encode()):
            raise SystemExit("Service snapshot mismatch")
    assets[CATALOG] = pack_catalog(
        assets[NAMES] if NAMES in assets else (ROOT / NAMES).read_bytes(),
        assets[FAMILIES] if FAMILIES in assets else (ROOT / FAMILIES).read_bytes())
    prepare.manager_path(ROOT)
    prepare.installers(ROOT)
    web = pack_web(assets.get(ROUTES) or (ROOT / ROUTES).read_bytes())
    for name, data in web.items():
        if not args.write and (generated() / name).read_bytes() != data:
            raise SystemExit("Stale generated " + name)
    assets[prepare.PIN] = prepare.web_digest(ROOT, generated(), web)
    if args.write or args.check_screenshots:
        assets.update(screenshots(web))
    for name, data in assets.items():
        target = ROOT / name
        if not target.exists() or target.read_bytes() != data:
            changes[name] = data
    if changes and not args.write:
        if args.check_screenshots and args.screenshot_diff_dir:
            for name, data in changes.items():
                if name.startswith("docs/assets/console-") and name.endswith(".png"):
                    args.screenshot_diff_dir.mkdir(parents=True, exist_ok=True)
                    (args.screenshot_diff_dir / Path(name).name).write_bytes(data)
        raise SystemExit("run python3 scripts/release/release-version.py --write for " + ", ".join(changes))
    if args.rule_impact:
        write_impact(args.rule_impact, assets)
    if summary:
        path = args.service_summary
        if path:
            if (path.suffix.lower() != ".md" or path.is_symlink() or path.exists() and
                    (not path.is_file() or path.stat().st_nlink != 1 or path.stat().st_size > 16384
                     or not path.read_bytes().startswith((SUMMARY_TITLE + "\n").encode()))):
                raise SystemExit("Refusing to overwrite an unrelated service summary")
            if not path.exists() or path.read_bytes() != summary.encode():
                path.write_bytes(summary.encode())
        print(summary)
    write_changes(changes)
    if args.write:
        for name, data in web.items():
            if (generated() / name).read_bytes() != data:
                (generated() / name).write_bytes(data)


def write_changes(changes):
    for name, data in changes.items():
        (ROOT / name).write_bytes(data)
        print(f"Updated {name}")


if __name__ == "__main__":
    main()
