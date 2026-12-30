# SPDX-License-Identifier: GPL-3.0-or-later
"""Native ADB build, offline public rebuild, key rotation and refusal cases."""
from __future__ import annotations
import os
from pathlib import Path
import subprocess
import tempfile
import unittest
from unittest.mock import patch

from scripts.packages import catalog
from scripts.packages.apk import release
from scripts.packages.build import inspect
from packaging.common.files import build, stage


class NativeRelease(unittest.TestCase):
    def test_arch_and_version(self):
        self.assertEqual(catalog.native("apk", "1.0.0-rc.4", 1), "1.0.0_rc4-r1")
        self.assertEqual(catalog.native("apk", "1.0.0", 2), "1.0.0-r2")
        assets = [a for a in catalog.matrix() if a.backend == "apk"]
        self.assertEqual(len(assets), 8)  # Native APKs, including the shared packages.
        if catalog.BACKENDS == ("apk",):
            self.assertEqual(len(catalog.assets()), 7)  # Bundled attachments before sha256sums.
        for pkg in catalog.PACKAGES:
            want = {"aarch64_cortex-a53", "aarch64_generic", "x86_64"} if catalog.spec(pkg)["binary"] else {"noarch"}
            self.assertEqual({a.arch for a in assets if a.package == pkg}, want)
            scripts = release.lifecycle(pkg)
            self.assertEqual(set(scripts), {f"{p}-{op}" for p in ("pre", "post")
                                          for op in ("install", "upgrade", "deinstall")})
            for name, script in scripts.items():
                if name.endswith("-upgrade"):
                    self.assertIn(b"export PKG_UPGRADE=1", script)
                subprocess.run(["sh", "-n"], input=script, check=True)

    @unittest.skipUnless(os.environ.get("HN_APK") and os.geteuid() == 0, "requires isolated ImageBuilder")
    def test_signed_rebuild_and_rejections(self):
        a = catalog.Asset("apk", "homenet", "x86_64")
        with tempfile.TemporaryDirectory() as temp, patch.dict(os.environ, SOURCE_DATE_EPOCH="1700000000"):
            base = Path(temp)
            for suffix in ("a", "b"):
                keys = base / suffix
                keys.mkdir()
                key = base / ("private-" + suffix)
                subprocess.run(["openssl", "genrsa", "-out", key, "2048"], check=True, stderr=subprocess.DEVNULL)
                subprocess.run(["openssl", "rsa", "-in", key, "-pubout", "-out", keys / "key.pub"],
                               check=True, stderr=subprocess.DEVNULL)
            os.environ.pop("HN_SIGNED_INPUTS", None)
            os.environ.update(HN_APK_TEST_KEY=str(base / "private-a"), HN_APK_KEYS=str(base / "a"))
            binary = base / "binary"
            binary.write_bytes(b"test program")
            proof = base / "unsigned"
            os.environ["HN_UNSIGNED_PROOF"] = str(proof)
            path = build(a, base / "first", binary)
            copy = build(a, base / "second", binary)
            self.assertEqual(path.read_bytes(), copy.read_bytes())
            self.assertEqual(len(proof.read_text().splitlines()), 2)
            self.assertEqual(len(set(proof.read_text().splitlines())), 1)
            files, scripts, size, _, _ = inspect(a, path)
            modes = {d.get("name", ""): d["acl"]["mode"] for d in release.dump(path)["paths"]}
            private = {"etc/homenet", "etc/homenet/keys.d"}
            self.assertEqual({d for d in modes if modes[d] != 0o755}, private)
            for name in private:
                self.assertEqual(modes[name], 0o700)
            # Sign the malformed payload too, so signature verification is not the reason for rejection.
            for name, wrong in (("etc/homenet", 0o755), ("etc/homenet/keys.d", 0o750), ("etc", 0o700)):
                with self.subTest(name=name):
                    job = base / name.replace("/", "-")
                    job.mkdir()
                    stage(job / "data", files, 1700000000)
                    (job / "data" / name).chmod(wrong)
                    bad = job / a.filename
                    release.build(a, job, bad)
                    with self.assertRaisesRegex(ValueError, "Unexpected directory or owner"):
                        inspect(a, bad)
            self.assertEqual(scripts, release.lifecycle(a.package))
            self.assertGreater(size, len(binary.read_bytes()))
            self.assertEqual(files["usr/libexec/rpcd/homenet"], ("link", 0o777, b"/usr/bin/homenet"))
            with self.assertRaises(ValueError):
                inspect(a._replace(arch="aarch64_generic"), path)
            with self.assertRaises(ValueError):
                inspect(a._replace(revision=2), path)
            for length in (16, len(path.read_bytes()) // 2):
                copy.write_bytes(path.read_bytes()[:-length])
                with self.assertRaises(subprocess.CalledProcessError):
                    release.verify(copy)
            os.environ["HN_APK_KEYS"] = str(base / "b")
            with self.assertRaises(subprocess.CalledProcessError):
                release.verify(path)
            os.environ["HN_APK_TEST_KEY"] = str(base / "private-b")
            other = build(a, base / "rotation", binary)
            self.assertNotEqual(other.read_bytes(), path.read_bytes())
            self.assertEqual(release.dump(other), release.dump(path))
            (base / "b/old.pub").write_bytes((base / "a/key.pub").read_bytes())
            release.verify(path)
            release.verify(other)
            os.environ.pop("HN_APK_TEST_KEY")
            with self.assertRaises(ValueError):
                build(a, base / "missing", binary)
            os.environ["HN_SIGNED_INPUTS"] = str(path.parent)
            rebuilt = build(a, base / "public", binary)
            self.assertEqual(path.read_bytes(), rebuilt.read_bytes())
            binary.write_bytes(b"different")
            with self.assertRaisesRegex(ValueError, "Signing changed"):
                build(a, base / "stale", binary)
