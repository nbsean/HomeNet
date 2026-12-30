#!/usr/bin/env python3
# SPDX-License-Identifier: GPL-3.0-or-later
"""Deterministic release containers. Never extract paths supplied by an archive."""
from __future__ import annotations

from contextlib import contextmanager
import gzip
import hashlib
import io
from pathlib import Path
import sys
import tarfile
import tempfile
import zlib

from scripts.packages import catalog

SUMS = "sha256sums"
LIMIT = 32 << 20


def digest(data):
    return hashlib.sha256(data).hexdigest()


def manifest(files):
    return "".join(f"{digest(data)}  {name}\n" for name, data in sorted(files.items())).encode()


def header(name, size, epoch):
    entry = tarfile.TarInfo(name)
    entry.size = size
    entry.mode = 0o755 if name.startswith("homenet-serve_linux_") else 0o644
    entry.mtime = epoch
    return entry


def encode(name, files, epoch):
    if not name.endswith("-audit.tar"):
        files = dict(files, sha256sums=manifest(files))
    stream = io.BytesIO()
    with tarfile.open(fileobj=stream, mode="w:", format=tarfile.USTAR_FORMAT) as tar:
        for member, data in sorted(files.items()):
            tar.addfile(header(member, len(data), epoch), io.BytesIO(data))
    if not name.endswith(".gz"):
        return stream.getvalue()
    result = io.BytesIO()
    with gzip.GzipFile(fileobj=result, mode="wb", mtime=0, compresslevel=9) as compressed:
        compressed.write(stream.getvalue())
    return result.getvalue()


def pack(folder, epoch, version=catalog.VERSION):
    loose = set()
    for name, members in catalog.archives(version):
        files = {m: (folder / m).read_bytes() for m in members}
        (folder / name).write_bytes(encode(name, files, epoch))
        loose.update(members)
    for name in loose:
        (folder / name).unlink()
    (folder / SUMS).write_bytes(manifest({n: (folder / n).read_bytes() for n in catalog.assets(version)}))


def decode(name, raw, members, epoch=None):
    if name.endswith(".gz"):
        if raw[:8] != b"\x1f\x8b\x08\0\0\0\0\0":
            raise ValueError("Noncanonical gzip header")
        try:
            with gzip.GzipFile(fileobj=io.BytesIO(raw)) as stream:
                raw = stream.read(LIMIT + 1)
        except (OSError, EOFError, zlib.error) as exc:
            raise ValueError("Invalid gzip stream") from exc
    if len(raw) > LIMIT:
        raise ValueError("Oversized archive")
    checked = not name.endswith("-audit.tar")
    expected = sorted((*members, SUMS) if checked else members)
    files = {}
    offset = 0
    # Compare raw USTAR headers too. No hidden PAX paths, GNU extensions,
    # links, duplicate entries or nonzero padding may reach a consumer.
    for member in expected:
        block = raw[offset:offset + 512]
        if len(block) != 512:
            raise ValueError("Short archive")
        size = int(block[124:135], 8)
        if epoch is None:
            epoch = int(block[136:147], 8)
        if size <= 0 or block != header(member, size, epoch).tobuf(tarfile.USTAR_FORMAT):
            raise ValueError("Invalid USTAR entry: " + member)
        start = offset + 512
        end = start + size
        offset = end + (-size % 512)
        if offset > len(raw) or any(raw[end:offset]):
            raise ValueError("Invalid member length")
        files[member] = raw[start:end]
    if not 1024 <= len(raw) - offset < 1024 + tarfile.RECORDSIZE or len(raw) % tarfile.RECORDSIZE or any(raw[offset:]):
        raise ValueError("Unexpected archive trailer")
    if checked and files.pop(SUMS) != manifest(files):
        raise ValueError("Inner checksum mismatch")
    return files, epoch


def expand(folder, dest, version=catalog.VERSION, apk_only=False):
    lines = (folder / SUMS).read_bytes().splitlines()
    epoch = None
    for name, members in catalog.archives(version):
        if apk_only and "-openwrt-apk-" not in name:
            continue
        path = folder / name
        if path.is_symlink() or not path.is_file() or not 0 < path.stat().st_size <= LIMIT:
            raise ValueError("Invalid container: " + name)
        raw = path.read_bytes()
        rows = [line for line in lines if line.endswith(b"  " + name.encode())]
        if rows != [f"{digest(raw)}  {name}".encode()]:
            raise ValueError("Outer checksum mismatch: " + name)
        files, epoch = decode(name, raw, members, epoch)
        for member, data in files.items():
            target = dest / member
            if target.exists():
                if target.read_bytes() != data:
                    raise ValueError("Shared member differs: " + member)
            else:
                target.write_bytes(data)


@contextmanager
def unpacked(folder, version=catalog.VERSION):
    with tempfile.TemporaryDirectory() as tmp:
        dest = Path(tmp)
        expand(folder, dest, version)
        yield dest


if __name__ == "__main__":
    source, target = map(Path, sys.argv[1:])
    expand(source, target, apk_only=True)
