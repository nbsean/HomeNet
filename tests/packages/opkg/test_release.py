# SPDX-License-Identifier: GPL-3.0-or-later
"""Rehashing a malformed package must never make it valid."""
from __future__ import annotations
import io
import os
from pathlib import Path
import subprocess
import tarfile
import tempfile
import unittest
from unittest.mock import patch

from packaging.common.files import build, hooks, stage
from scripts.packages import catalog
from scripts.packages.build import inspect
from scripts.packages.opkg import release


class NativeRelease(unittest.TestCase):
    def test_media_postinst(self):
        script = hooks("homenet")["postinst"].decode()
        script = script.replace("/etc/init.d/homenet-recover", "true")
        script = script.replace("/etc/init.d/homenet-media", "media")
        script = script.replace("/etc/homenet/data-refresh-off", "/dev/null")
        fixture = """media() {
            echo "$1" >&2
            case "$1" in
                status) return "$status" ;;
                start|restart) return "$result" ;;
            esac
        }
        """
        for status, action in ((3, "start"), (0, "restart"), (1, None)):
            for result in (0, 1):
                with self.subTest(status=status, result=result):
                    proc = subprocess.run(["sh"], input=fixture + script, text=True, capture_output=True,
                                          env={"status": str(status), "result": str(result)})
                    self.assertEqual(proc.stderr.splitlines(), ["enable", "status"] + ([action] if action else []))
                    self.assertEqual(proc.returncode, result if action else 1)

    def test_core_directory_modes(self):
        asset = catalog.Asset("opkg", "homenet", "x86_64")
        with tempfile.TemporaryDirectory() as temp, patch.dict(os.environ, SOURCE_DATE_EPOCH="1700000000"):
            root = Path(temp)
            binary = root / "program"
            binary.write_bytes(b"fixture")
            path = build(asset, root / "packages", binary)
            files, *_ = inspect(asset, path)
            outer, _, _ = release.unpack(path.read_bytes())
            with tarfile.open(fileobj=io.BytesIO(outer["data.tar.gz"][2])) as archive:
                modes = {m.name.removeprefix("./"): m.mode for m in archive if m.isdir()}
            private = {"etc/homenet", "etc/homenet/keys.d"}
            self.assertEqual({d for d in modes if modes[d] != 0o755}, private)
            for name in private:
                self.assertEqual(modes[name], 0o700)
            for name, wrong in (("etc/homenet", 0o755), ("etc/homenet/keys.d", 0o750), ("etc", 0o700)):
                with self.subTest(name=name):
                    job = root / name.replace("/", "-")
                    job.mkdir()
                    stage(job / "data", files, 1700000000)
                    (job / "data" / name).chmod(wrong)
                    release.build(asset, job, path)
                    with self.assertRaisesRegex(ValueError, "Unexpected directory mode"):
                        inspect(asset, path)

    def test_version_and_tampering(self):
        a = catalog.Asset("opkg", "homenet-access", "x86_64", "1.0.0-rc.4", 1)
        self.assertEqual(a.native, "1.0.0~rc4-1")
        with tempfile.TemporaryDirectory() as temp, patch.dict(os.environ, SOURCE_DATE_EPOCH="1700000000"):
            root = Path(temp)
            binary = root / "program"
            binary.write_bytes(b"fixture")
            path = build(a, root / "packages", binary)
            _, _, size, _, _ = inspect(a, path)
            outer, _, _ = release.unpack(path.read_bytes())
            fields = release.metadata(a, size)
            for name in ("prerm", "postinst", "control"):
                for mod in ("delete", "permission", "content"):
                    job = root / (name + mod)
                    job.mkdir()
                    changed = fields.copy()
                    kind, mode, data = changed[name]
                    if mod == "delete":
                        del changed[name]
                    elif mod == "permission":
                        changed[name] = kind, mode ^ 1, data
                    else:
                        changed[name] = kind, mode, data + b"\n"
                    stage(job / "control", changed, 1700000000)
                    release.pack(job / "control", job / "control.tar.gz", sorted(changed))
                    for member in ("debian-binary", "data.tar.gz"):
                        (job / member).write_bytes(outer[member][2])
                    release.pack(job, path, release.OUTER)
                    with self.assertRaises(ValueError):
                        inspect(a, path)
