# SPDX-License-Identifier: GPL-3.0-or-later
"""v2.4.0: Installed-Size of every router package is the uncompressed byte size
of its data.tar.gz, as OpenWrt's scripts/ipkg-build writes it (opkg divides it
by 1024 for its free-space check). The scripts wrote the disk usage in KiB before, so opkg
saw a 5 MiB package as 5 KiB, and the value depended on the build filesystem."""

from __future__ import annotations

import gzip
import io
import os
import shutil
import subprocess
import tarfile
import tempfile
import unittest
from pathlib import Path

ROOT = os.path.dirname(os.path.dirname(os.path.abspath(__file__)))
ACCESS = "packaging/homenet-access/build-ipk.sh"
WEB = ("homenet-web/build-ipk.sh", "luci-app-homenet/build-ipk.sh")
SCRIPTS = ("packaging/homenet/build-ipk.sh", ACCESS, *WEB)


def _member(tar: tarfile.TarFile, name: str) -> bytes:
    for cand in (name, "./" + name):
        try:
            f = tar.extractfile(cand)
        except KeyError:
            continue
        if f is not None:
            return f.read()
    raise KeyError(name)


class TestInstalledSize(unittest.TestCase):
    def test_scripts_follow_ipkg_build(self) -> None:
        for rel in SCRIPTS:
            with self.subTest(script=rel):
                s = Path(ROOT, rel).read_text(encoding="utf-8")
                self.assertNotIn("du -s", s)
                data = s.find('pack "$work_dir/data.tar.gz"')
                size = s.find('installed_size=$(gzip -dc "$work_dir/data.tar.gz" | wc -c')
                control = s.find('pack "$work_dir/control.tar.gz"')
                self.assertTrue(0 <= data < size < control, "data.tar.gz, then its size, then control.tar.gz")

    def test_embedded_acl_matches_lf_contract(self) -> None:
        attrs = Path(ROOT, ".gitattributes").read_text(encoding="utf-8").splitlines()
        contract = Path(ROOT, "contracts/acl-groups.json").read_bytes()
        self.assertNotIn(b"\r", contract)
        for rel in ("contracts/acl-groups.json", "cmd/homenet-serve/acl-groups.json"):
            self.assertIn(rel + " text eol=lf", attrs)
            self.assertEqual(Path(ROOT, rel).read_bytes(), contract)

    def test_built_packages_carry_the_uncompressed_data_size(self) -> None:
        for rel in WEB:
            with self.subTest(script=rel):
                self.check_package(rel)

    @unittest.skipUnless(shutil.which("go"), "Go is required to build the access companion")
    def test_access_package_size(self) -> None:
        self.check_package(ACCESS, "x86_64")

    def test_core_package_size(self) -> None:
        self.check_package(SCRIPTS[0], "x86_64", str(Path(ROOT, "LICENSE")))

    def check_package(self, rel: str, *args: str) -> None:
        if not shutil.which("sh") or not shutil.which("tar") or not shutil.which("gzip"):
            self.skipTest("sh, tar and gzip are required")
        with tempfile.TemporaryDirectory() as out:
            p = subprocess.run(
                ["sh", os.path.join(ROOT, rel), *args, out], capture_output=True, text=True,
                timeout=180, cwd=ROOT, env=dict(os.environ, GOTOOLCHAIN="local", GOPROXY="off"),
            )
            self.assertEqual(p.returncode, 0, p.stdout + p.stderr)
            ipk = [f for f in os.listdir(out) if f.endswith(".ipk")]
            self.assertEqual(len(ipk), 1)
            with tarfile.open(os.path.join(out, ipk[0]), "r:gz") as outer:
                control_gz, data_gz = _member(outer, "control.tar.gz"), _member(outer, "data.tar.gz")
            if rel == SCRIPTS[0]:
                self.assertEqual(data_gz[:8], b"\x1f\x8b\x08\x00" + bytes(4))
                with tarfile.open(fileobj=io.BytesIO(data_gz), mode="r:gz") as data:
                    self.assertEqual(_member(data, "usr/bin/homenet"), Path(args[1]).read_bytes())
            with tarfile.open(fileobj=io.BytesIO(control_gz), mode="r:gz") as ctl:
                control = _member(ctl, "control").decode("utf-8")
            size = len(gzip.decompress(data_gz))
            fields = [line for line in control.splitlines() if line.startswith("Installed-Size:")]
            self.assertEqual(fields, [f"Installed-Size: {size}"])
            self.assertGreater(size, 10240, "bytes, not KiB")


if __name__ == "__main__":
    unittest.main()
