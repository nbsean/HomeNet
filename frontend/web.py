# SPDX-License-Identifier: GPL-3.0-or-later
"""Offline Web compiler shared by the assembly and standalone builds."""
from __future__ import annotations

import base64
from collections import Counter
import hashlib
import json
from pathlib import Path
import re
import shutil
import struct
import subprocess
import tempfile
import zlib

WEB = "homenet-web"
INTERMEDIATE = ("loader.min.js", "markup.json")


def digest(data):
    return hashlib.sha256(data).hexdigest()


BUNDLE = "homenet-web/www/lang-en.js"
STATIC = "homenet-web/www/static.bin"
INDEX = "homenet-web/www/index.html"
ASSET_ID = "homenet-web/www/asset.txt"

CSS = "homenet-web/www/app.css"


def compact_css(source):
    """Only trim declaration separators, never selectors or quoted values."""
    source = "\n".join((source / "homenet-web/assets" / name).read_text(encoding="utf-8")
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


def pack_css(source):
    # Keep the theme and initial layout in the blocking stylesheet.
    return compact_css(source).split(b".topbar{", 1)[0]


def style_rules(source):
    """Group complete CSSOM rules, retaining nested media/keyframes blocks."""
    css = compact_css(source)[len(pack_css(source)):].decode()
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


def pack_web(source, generated, groups):
    """Only static JSON is compressed. No code generation from service names."""
    assets = source / "homenet-web/assets"
    messages = json.loads((assets / "messages.json").read_bytes())
    en = json.loads((assets / "en.json").read_bytes())
    intermediate = generated / "homenet-web/assets"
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
    assets_json = b"[" + catalog + b"," + brands + b"," + dump(style_rules(source)).encode() + b"]"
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
    outputs = {BUNDLE: script, STATIC: binary + english, CSS: pack_css(source)}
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
            parts[name] = (generated / "homenet-web/www" / name).read_bytes()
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


def build_web(source, dest, groups):
    # Copy only sources. npm verifies every tarball against the lock, even offline.
    with tempfile.TemporaryDirectory() as work:
        assets = Path(work) / WEB / "assets"
        shutil.copytree(source / WEB / "assets", assets,
                        ignore=shutil.ignore_patterns("node_modules", *INTERMEDIATE))
        www = assets.parent / "www"
        www.mkdir()
        subprocess.run(["npm", "ci", "--offline", "--ignore-scripts", "--no-audit", "--no-fund"],
                       cwd=assets, check=True)
        subprocess.run(["node", "build-offline.cjs"], cwd=assets, check=True)
        (dest / WEB / "assets").mkdir(parents=True)
        shutil.copytree(www, dest / WEB / "www")
        for name in INTERMEDIATE:
            shutil.copyfile(assets / name, dest / WEB / "assets" / name)
    for name, data in pack_web(source, dest, groups).items():
        (dest / name).write_bytes(data)
