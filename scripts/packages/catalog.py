#!/usr/bin/env python3
# SPDX-License-Identifier: GPL-3.0-or-later
"""Single registration point for the optional package backends."""
from __future__ import annotations
from importlib import import_module
import json
import os
from pathlib import Path
import re
import sys
from typing import NamedTuple

ROOT = Path(__file__).resolve().parents[2]
if str(ROOT) not in sys.path:
    sys.path.insert(0, str(ROOT))
BACKENDS = ("apk", "opkg")
selection = os.environ.get("HN_PACKAGE_BACKENDS")
if selection is not None:
    requested = selection.split(",")
    BACKENDS = tuple(b for b in BACKENDS if b in requested)
    if len(BACKENDS) != len(requested):
        raise ValueError("Unknown or duplicate package backend")
VERSION = (ROOT / "VERSION").read_text().strip()
REVISION = 1
PACKAGES = ("homenet-access", "homenet", "homenet-web", "luci-app-homenet")
INSTALLERS = ("install-openwrt.sh", "bootstrap-openclash.sh")
FIXED = INSTALLERS + ("LICENSE", "THIRD_PARTY_NOTICES.md", "payloads.tsv",
                      "homenet-serve_linux_arm64", "homenet-serve_linux_amd64")
if "apk" in BACKENDS:
    FIXED += ("homenet.pub", "release-proof.json")
VERSION_RE = r"(?:0|[1-9][0-9]*)(?:[.](?:0|[1-9][0-9]*)){2}(?:-rc[.][1-9][0-9]*)?"


def backend(name, module="version"):
    if name not in BACKENDS:
        raise ValueError("Backend disabled")
    return import_module(f"scripts.packages.{name}.{module}")


def spec(name):
    if name not in PACKAGES:
        raise ValueError("Unknown package")
    return json.loads((ROOT / "packaging/spec" / (name + ".json")).read_bytes())


def native(name, version=VERSION, revision=REVISION):
    if not re.fullmatch(VERSION_RE, version) or type(revision) != int or not 0 <= revision < 1000000:
        raise ValueError("Invalid version or revision")
    return backend(name).native(version, revision)


def minimum(name, version=VERSION):
    return backend(name).upstream(version) if "-rc." in version else version.split(".")[0] + ".0.0"


class Asset(NamedTuple):
    backend: str
    package: str
    arch: str
    version: str = VERSION
    revision: int = REVISION

    @property
    def native(self):
        return native(self.backend, self.version, self.revision)

    @property
    def filename(self):
        return backend(self.backend).filename(self.package, self.arch, self.version, self.revision)

    @property
    def cpu(self):
        if self.arch not in backend(self.backend).ARCHES:
            raise ValueError("Unknown CPU")
        return "amd64" if self.arch == "x86_64" else "arm64"

    @property
    def description(self):
        return spec(self.package)

    @property
    def handler(self):
        return backend(self.backend, "release")


def matrix(version=VERSION, revision=REVISION):
    for package in PACKAGES:
        for name in BACKENDS:
            b = backend(name)
            for arch in b.ARCHES if spec(package)["binary"] else (b.INDEPENDENT,):
                yield Asset(name, package, arch, version, revision)


def bundle(name, arch, version=VERSION):
    return f"homenet-v{version}-openwrt-{backend(name).FORMAT.lower()}-{arch}.tar"


def archives(version=VERSION):
    packages = list(matrix(version))
    for name in BACKENDS:
        driver = backend(name)
        for arch in driver.ARCHES:
            yield bundle(name, arch, version), tuple(
                a.filename for a in packages if a.backend == name and a.arch in (arch, driver.INDEPENDENT))
    licenses = ("LICENSE", "THIRD_PARTY_NOTICES.md")
    yield f"homenet-serve-v{version}-linux.tar.gz", licenses + (
        "homenet-serve_linux_arm64", "homenet-serve_linux_amd64")
    audit = licenses + ("payloads.tsv",)
    if "apk" in BACKENDS:
        audit += ("release-proof.json",)
    yield f"homenet-v{version}-audit.tar", audit


def assets(version=VERSION):
    return tuple(name for name, _ in archives(version)) + INSTALLERS + (
        ("homenet.pub",) if "apk" in BACKENDS else ())


if __name__ == "__main__":
    action = sys.argv[1]
    if action == "sdk":
        name, = [n for n in BACKENDS if backend(n).SDK == sys.argv[2]]
        native(name)
        print(backend(name).upstream(VERSION), REVISION, minimum(name))
    elif action == "assets":
        print(*assets(), sep="\n")
    elif action == "backends":
        print(*BACKENDS)
    elif action == "matrix":
        for a in matrix():
            print(a.backend, a.package, a.arch, a.native, a.filename)
    else:
        raise SystemExit("Unknown action")
