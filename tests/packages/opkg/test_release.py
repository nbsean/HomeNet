# SPDX-License-Identifier: GPL-3.0-or-later
"""Rehashing a malformed package must never make it valid."""
from __future__ import annotations
import os
from pathlib import Path
import tempfile
import unittest
from unittest.mock import patch

from packaging.common.files import build, stage
from scripts.packages import catalog
from scripts.packages.build import inspect
from scripts.packages.opkg import release


class NativeRelease(unittest.TestCase):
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
