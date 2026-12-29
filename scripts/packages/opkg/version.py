# SPDX-License-Identifier: GPL-3.0-or-later
from __future__ import annotations
FORMAT = "IPK"
ARCHES = ("aarch64_cortex-a53", "aarch64_generic", "aarch64_cortex-a53_neon-vfpv4", "x86_64")
INDEPENDENT = "all"
SDK = "legacy"
GUIDE = "legacy-opkg.md"


def upstream(version):
    return version.replace("-rc.", "~rc")


def native(version, revision):
    return f"{upstream(version)}-{revision}"


def filename(pkg, arch, version, revision):
    return f"{pkg}_{version}-{revision}_{arch}.ipk"
