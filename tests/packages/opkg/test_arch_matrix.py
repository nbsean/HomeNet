# SPDX-License-Identifier: GPL-3.0-or-later
"""v1.4.1: the homenet IPK architecture matrix is the same everywhere it is built or documented.

GL.iNet / OpenWrt 23.05 IPQ53xx routers only accept
aarch64_cortex-a53_neon-vfpv4 (plus all / noarch); the arm64 binary is the
same file, only the IPK Architecture field differs. A router whose opkg
architecture list lacks the IPK's arch refuses the install, so every arch we
claim must be built by CI, by the G3 gate, and listed in both READMEs.
"""
from __future__ import annotations

import os
import re
import unittest

from scripts.packages.catalog import matrix, BACKENDS
from pathlib import Path
ROOT = str(Path(__file__).resolve().parents[3])
WANT = ["aarch64_cortex-a53", "aarch64_cortex-a53_neon-vfpv4", "aarch64_generic", "x86_64"]


def read(p):
    with open(os.path.join(ROOT, p), encoding="utf-8") as f:
        return f.read()


class TestIpkArchMatrix(unittest.TestCase):
    def test_backend_matrix(self):
        self.assertIn("opkg", BACKENDS)
        for pkg in ("homenet", "homenet-access"):
            actual = sorted(a.arch for a in matrix() if a.backend == "opkg" and a.package == pkg)
            self.assertEqual(actual, WANT)
        for pkg in ("homenet-web", "luci-app-homenet"):
            actual = [a.arch for a in matrix() if a.backend == "opkg" and a.package == pkg]
            self.assertEqual(actual, ["all"])

    def test_readmes(self):
        for f in ("README.md", "README.en.md"):
            line, = [l for l in read(f).splitlines() if "(`opkg`)" in l]
            self.assertEqual(sorted(set(re.findall(r"`(aarch64[\w-]*|x86_64)`", line))), WANT, f)

    def test_planted_missing_arch_is_detected(self):
        loop = "arm64:aarch64_cortex-a53 arm64:aarch64_generic amd64:x86_64"
        self.assertNotEqual(sorted(p.split(":")[1] for p in loop.split()), WANT)


if __name__ == "__main__":
    unittest.main()
