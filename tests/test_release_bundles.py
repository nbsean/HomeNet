# SPDX-License-Identifier: GPL-3.0-or-later
"""Release transport tests with small fixtures, independent of native toolchains."""
from __future__ import annotations

import io
from pathlib import Path
import runpy
import subprocess
import tarfile
import tempfile
import unittest
from unittest.mock import patch

from scripts.packages import bundles, catalog
from scripts.packages.assemble import shell_outputs


class ReleaseBundles(unittest.TestCase):
    def test_layout_and_public_rebuild(self):
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            signed = root / "signed"
            signed.mkdir()
            files = {a.filename: a.filename.encode() for a in catalog.matrix()}
            for name in (*catalog.FIXED, *files):
                (root / name).write_bytes(name.encode())
            bundles.pack(root, 12345)
            expected = set(catalog.assets())
            self.assertEqual(set(p.name for p in root.iterdir()), expected | {"signed", "sha256sums"})
            self.assertEqual(len(expected), 2 + len(catalog.INSTALLERS) + int("apk" in catalog.BACKENDS)
                             + sum(len(catalog.backend(b).ARCHES) for b in catalog.BACKENDS))
            for name, members in catalog.archives():
                raw = (root / name).read_bytes()
                unpacked, epoch = bundles.decode(name, raw, members)
                self.assertEqual(epoch, 12345)
                self.assertEqual(unpacked, {n: n.encode() for n in members})
                self.assertEqual(raw, bundles.encode(name, dict(reversed(list(unpacked.items()))), epoch))
                if name.endswith(".gz"):
                    self.assertEqual(raw[4:8], bytes(4))
                if "-openwrt-" in name:
                    self.assertEqual(len(members), 4)
                    with tarfile.open(fileobj=io.BytesIO(raw), mode="r:") as tar:
                        self.assertEqual(tar.getnames(), sorted([*members, "sha256sums"]))
                        self.assertTrue(all(m.isreg() and m.uid == m.gid == 0 for m in tar))
                        self.assertEqual(len(tar.extractfile("sha256sums").read().splitlines()), 4)
            bundles.expand(root, signed, apk_only=True)
            self.assertEqual({p.name: p.read_bytes() for p in signed.iterdir()},
                             {n: b for n, b in files.items() if n.endswith(".apk")})

    def test_previous_arm64_baseline(self):
        release = runpy.run_path(str(catalog.ROOT / "scripts/release/release-version.py"))
        limits = (catalog.ROOT / "scripts/ci/size-limits.conf").read_text()
        version = "9.8.7"
        core = next(a for a in catalog.matrix(version)
                    if a.package == "homenet" and a.arch == "aarch64_generic")
        archive = catalog.bundle(core.backend, core.arch, version)
        files = {m: m.encode() for m in dict(catalog.archives(version))[archive]}
        with tempfile.TemporaryDirectory() as tmp, patch.object(
                core.handler, "program", side_effect=lambda path, _: path.read_bytes()):
            folder = Path(tmp)
            for name, data in ((core.filename, files[core.filename]), (archive, bundles.encode(archive, files, 123))):
                (folder / name).write_bytes(data)
                (folder / "sha256sums").write_bytes(bundles.manifest({name: data}))
                updated = release["arm64_limits"](limits, "v" + version, folder)
                self.assertIn(f"v{version} shipped {len(core.filename)} B.", updated)
                (folder / name).write_bytes(b"corrupt")
                with self.assertRaisesRegex(SystemExit, "checksum mismatch"):
                    release["arm64_limits"](limits, "v" + version, folder)

    def test_unsafe_or_tampered_members(self):
        name, members = next(catalog.archives())
        raw = bundles.encode(name, dict.fromkeys(members, b"package"), 123)
        for path, kind in (("/absolute", tarfile.REGTYPE), ("../escape", tarfile.REGTYPE),
                           ("dir/file", tarfile.REGTYPE), (min(members), tarfile.SYMTYPE),
                           (min(members), tarfile.LNKTYPE)):
            header = bundles.header(path, 7, 123)
            header.type = kind
            with self.subTest(path=path, kind=kind), self.assertRaises(ValueError):
                bundles.decode(name, header.tobuf(tarfile.USTAR_FORMAT) + raw[512:], members)
        with self.assertRaisesRegex(ValueError, "Inner checksum"):
            bundles.decode(name, raw[:512] + b"X" + raw[513:], members)
        with self.assertRaises(ValueError):
            bundles.decode(name, raw + raw, members)

    @unittest.skipUnless("apk" in catalog.BACKENDS, "APK installer")
    def test_router_archive_reader(self):
        source = dict(shell_outputs())["install-openwrt.sh"]
        helpers = source[source.index("copy_local() {"):source.index("CONFIG_FILES=")]
        script = """set -eu
TMPDIR=$1
ASSET_VERSION=$2
ARCH=x86_64
""" + (catalog.ROOT / "scripts/packages/apk/install.sh").read_text() + helpers + """
set_package_names
stage_bundle "$ASSET_VERSION" "$TMPDIR/sha256sums" "$TMPDIR" "$TMPDIR" "$TMPDIR/selected" \\
  "$PKG_CORE" "$PKG_WEB" "$PKG_LUCI"
"""
        name = catalog.bundle("apk", "x86_64")
        members = dict(catalog.archives())[name]
        raw = bundles.encode(name, dict.fromkeys(members, b"package"), 123)
        for path in (None, "/" + min(members), "../" + min(members), "sub/" + min(members)):
            with self.subTest(path=path), tempfile.TemporaryDirectory() as tmp:
                folder = Path(tmp)
                data = raw
                if path:
                    data = bundles.header(path, 7, 123).tobuf(tarfile.USTAR_FORMAT) + raw[512:]
                (folder / name).write_bytes(data)
                (folder / "sha256sums").write_bytes(bundles.manifest({name: data}))
                result = subprocess.run(["sh", "-s", "--", tmp, catalog.VERSION],
                                        capture_output=True, text=True, input=script)
                self.assertEqual(result.returncode == 0, path is None, result.stderr)
                self.assertEqual(len(list(folder.glob("*.apk"))), 0 if path else 3)
                if not path:
                    self.assertFalse(list(folder.glob("bundle.*")))
                    self.assertFalse(list(folder.glob("homenet-access-*")))
