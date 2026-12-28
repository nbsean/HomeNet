# SPDX-License-Identifier: GPL-3.0-or-later
"""Offline, local preparation only. No API, fetching, or active pointer."""
from __future__ import annotations

import os
import re
import tempfile
import stat
from contextlib import contextmanager
from pathlib import Path

from .local_index import local_catalog, project_locked, receipt_digest
from .match import digest, require
from .pack import open_lock, read


def _directory(path):
    require(path.is_absolute() and ".." not in path.parts, "UNSAFE_DIRECTORY")
    for part in (*reversed(path.parents), path):
        require(not part.is_symlink() and part.is_dir(), "UNSAFE_DIRECTORY")


@contextmanager
def _stage_lock(parent):
    # The target is a local Linux OpenClash tree. The runtime writer of
    # derived text files flocks this same directory, without a lock file.
    require(os.name == "posix", "STAGE_LOCK_UNAVAILABLE")
    import fcntl
    fd = os.open(parent, os.O_DIRECTORY | os.O_NOFOLLOW | os.O_RDONLY)
    try:
        fcntl.flock(fd, fcntl.LOCK_EX)
        yield fd
    finally:
        os.close(fd)


def _capacity(parent, size, count):
    # Include interrupted stage directories and both private text cuts.
    # This is accounting only, never a reason to delete a directory.
    require(count <= 127, "STAGE_SCAN_LIMIT")
    dirs = 0
    total = size
    for i, path in enumerate(parent.iterdir()):
        require(i < 4095, "STAGE_SCAN_LIMIT")
        if not path.name.startswith(("hn5-", ".hn5-")):
            continue
        _directory(path)
        dirs += 1
        require(dirs < 16, "GENERATION_LIMIT")
        for j, item in enumerate(path.iterdir()):
            require(j < 127, "STAGE_SCAN_LIMIT")
            info = item.lstat()
            require(stat.S_ISREG(info.st_mode), "UNSAFE_GENERATION")
            total += info.st_size
    require(total <= 64 << 20, "GENERATION_BYTES")
    available = os.statvfs(parent)
    block = available.f_frsize or available.f_bsize or 4096
    reserve = max(2, int(os.environ.get("MIN_FREE_MIB", "8"))) << 20
    require(available.f_bavail * block >= size + (count + 8) * block + reserve,
            "GENERATION_SPACE")


def stage_locked(root, key, openclash, expected, *, tool, checksum, geosite=None, services=()):
    """Prepare immutable MRS bytes from the SAME trusted offline inputs as HND2.

    expected is the independently retained candidate directory receipt.
    Destination is the local OpenClash root, not a source URL or an RPC field.
    Both roots must be operator-owned. Only Meta domain blobs are eligible.
    """
    root, openclash = Path(root), Path(openclash)
    for path in (root/"locks", root/"blobs", openclash):
        _directory(path)
    raw, gaps = project_locked(root, key, tool=tool, checksum=checksum,
                               geosite=geosite, services=services)
    require(receipt_digest(raw) == expected, "STALE_PROJECTION")
    model = local_catalog(services)
    lock = open_lock(root, key, model)
    files = {}
    size = 0
    for name, spec in model["sources"].items():
        if spec["origin"] != "meta" or spec["format"] != "domain":
            continue
        require(name not in gaps and re.fullmatch(r"[a-z0-9_-]+", name), "INCOMPLETE_META")
        entry = lock["sources"][name]
        sha = entry["sha256"]
        files[f"{name}-{sha}.mrs"] = sha
        size += entry["size"]
    require(files and size <= 16 << 20, "STAGE_BUDGET")
    parent = openclash/"rule_provider"
    parent.mkdir(mode=0o700, exist_ok=True)
    _directory(parent)
    dest = parent/("hn5-"+expected)

    def verify():
        _directory(dest)
        info = dest.stat()
        require(os.name != "posix" or (info.st_uid == os.geteuid() and
                not info.st_mode & 0o022), "GENERATION_MODE")
        # Corrections are local artifacts, never part of the upstream lock.
        # A repeated stage validates but does not ingest or repair them.
        remaining = set(files)
        slots = {"ads_domain-cut": 2, "sk_download-local": 1, "sk_download_extra-local": 1}
        for item in dest.iterdir():
            if item.name in remaining:
                remaining.remove(item.name)
                continue
            hit = re.fullmatch(r"([a-z_-]+)-([0-9a-f]{64})\.txt", item.name)
            require(hit and slots.get(hit[1], 0) > 0, "GENERATION_CONTENT")
            slots[hit[1]] -= 1
            meta = item.lstat()
            require(item.is_file() and not item.is_symlink() and meta.st_nlink == 1
                    and (os.name != "posix" or (meta.st_uid == os.geteuid()
                         and meta.st_mode & 0o7777 == 0o600)), "GENERATION_MODE")
            require(digest(read(item, 8 << 20)) == hit[2], "GENERATION_CONTENT")
        require(not remaining, "GENERATION_CONTENT")
        for name, sha in files.items():
            info = (dest/name).lstat()
            require(info.st_nlink == 1 and (os.name != "posix" or
                    (info.st_uid == os.geteuid() and not info.st_mode & 0o022)), "GENERATION_MODE")
            require(digest(read(dest/name)) == sha, "GENERATION_CONTENT")

    with _stage_lock(parent) as fd:
        if not dest.exists():
            _capacity(parent, size, len(files))
            with tempfile.TemporaryDirectory(prefix=".hn5-", dir=parent) as tmp:
                for name, sha in files.items():
                    blob = read(root/"blobs"/sha)
                    require(digest(blob) == sha, "CONTENT_CHANGED")
                    with (Path(tmp)/name).open("xb") as out:
                        os.chmod(out.name, 0o600)
                        out.write(blob)
                        out.flush()
                        os.fsync(out.fileno())
                try:
                    os.rename(tmp, dest)
                except OSError:
                    if not dest.exists():
                        raise
            os.fsync(fd)
    verify()
    return {"receipt": expected, "files": len(files), "bytes": size,
            "scope": {"meta_domain": "staged", "floating": "observation_only",
                      "ip": "excluded", "runtime": "unverified", "personal": "local_only"},
            "controlled": False, "gaps": gaps}
