# SPDX-License-Identifier: GPL-3.0-or-later
from __future__ import annotations
FORMAT = "APK"
ARCHES = ("aarch64_cortex-a53", "aarch64_generic", "x86_64")
INDEPENDENT = "noarch"
SDK = "modern"


def upstream(version):
    return version.replace("-rc.", "_rc")


def native(version, revision):
    return f"{upstream(version)}-r{revision}"


def filename(pkg, arch, version, revision):
    return f"{pkg}-{native(version, revision)}-{arch}.apk"
