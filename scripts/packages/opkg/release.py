# SPDX-License-Identifier: GPL-3.0-or-later
"""Build and validate the nested GNU tar archives used by opkg."""
from __future__ import annotations
import gzip
import io
import os
from pathlib import Path
import subprocess
import tarfile

from packaging.common.files import directory_mode, hooks, stage
from scripts.packages.catalog import minimum

OUTER = ("debian-binary", "control.tar.gz", "data.tar.gz")


def prepare(asset, files):
    pass


def metadata(asset, size):
    spec = asset.description
    deps = [p if p != "homenet" else f"homenet (>= {minimum(asset.backend, asset.version)})"
            for p in spec["depends"]]
    fields = {"Package": asset.package, "Version": asset.native, "Architecture": asset.arch}
    if deps:
        fields["Depends"] = ", ".join(deps)
    fields.update(Section=spec["section"], Maintainer="HomeNet", License="GPL-3.0-or-later",
                  Description=spec["description"])
    fields["Installed-Size"] = str(size)
    text = "".join(f"{k}: {v}\n" for k, v in fields.items())
    result = {"control": ("file", 0o644, text.encode())}
    if spec["config"]:
        result["conffiles"] = ("file", 0o644, ("\n".join(spec["config"]) + "\n").encode())
    result.update({n: ("file", 0o755, body) for n, body in hooks(asset.package).items()})
    return result


def pack(src, dst, names):
    raw = subprocess.check_output(["tar", "--format=gnu", "--sort=name",
        "--mtime=@" + os.environ["SOURCE_DATE_EPOCH"], "--owner=0", "--group=0", "--numeric-owner",
        "-cf", "-", *("./" + name for name in names)], cwd=src)
    with dst.open("wb") as out:
        subprocess.run(["gzip", "-n", "-9", "-c"], input=raw, stdout=out, check=True)
    return len(raw)


def build(asset, job, target):
    data = job / "data"
    size = pack(data, job / "data.tar.gz", sorted(p.name for p in data.iterdir()))
    fields = metadata(asset, size)
    stage(job / "control", fields, int(os.environ["SOURCE_DATE_EPOCH"]))
    pack(job / "control", job / "control.tar.gz", sorted(fields))
    (job / "debian-binary").write_bytes(b"2.0\n")
    pack(job, target, OUTER)


def unpack(raw, links=False):
    with gzip.GzipFile(fileobj=io.BytesIO(raw)) as stream:
        blob = stream.read((32 << 20) + 1)
    if len(blob) > 32 << 20:
        raise ValueError("Oversized package")
    result = {}
    seen = set()
    times = {}
    with tarfile.open(fileobj=io.BytesIO(blob), mode="r:") as archive:
        for entry in archive:
            path = entry.name.removeprefix("./")
            if (path in seen or entry.uid or entry.gid or entry.size > 16 << 20 or
                    not entry.name.startswith("./") or any(p in ("", ".", "..") for p in path.split("/"))):
                raise ValueError("Invalid archive path, owner or size")
            seen.add(path)
            times[path] = entry.mtime
            if entry.isdir() and links:
                if entry.mode != directory_mode(path):
                    raise ValueError("Unexpected directory mode: " + path)
                continue
            if entry.isfile() and not entry.mode & 0o7000:
                result[path] = ("file", entry.mode, archive.extractfile(entry).read())
            elif entry.issym() and not entry.size and links:
                result[path] = ("link", entry.mode, entry.linkname.encode())
            else:
                raise ValueError("Unexpected link or permissions")
    if links:
        expected_dirs = {str(d) for p in result for d in Path(p).parents if str(d) != "."}
        if seen != result.keys() | expected_dirs:
            raise ValueError("Unexpected directories")
    return result, len(blob), times


def inspect(asset, path):
    outer, _, _ = unpack(path.read_bytes())
    if (tuple(outer) != OUTER or outer["debian-binary"][2] != b"2.0\n" or
            any(v[:2] != ("file", 0o644) for v in outer.values())):
        raise ValueError("Invalid outer archive")
    files, size, times = unpack(outer["data.tar.gz"][2], True)
    control, _, stamps = unpack(outer["control.tar.gz"][2])
    if metadata(asset, size) != control:
        raise ValueError("Unexpected control, dependency or hook: " + asset.filename)
    scripts = {name: control[name][2] for name in asset.description["hooks"]}
    return files, scripts, size, times, stamps


def program(path, package):
    # Input is an already audited build or a checksum-pinned historical package.
    with tarfile.open(path) as outer:
        data = outer.extractfile("./data.tar.gz").read()
    with tarfile.open(fileobj=io.BytesIO(data)) as tar:
        entry = tar.getmember("./usr/bin/" + package)
        if not entry.isfile() or not 0 < entry.size <= 16 << 20:
            raise ValueError("Invalid previous binary")
        return tar.extractfile(entry).read()
