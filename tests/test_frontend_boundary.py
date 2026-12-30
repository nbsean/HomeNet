# SPDX-License-Identifier: GPL-3.0-or-later
"""Cross-check both compiled allowlists and the installed bytes against review."""
from __future__ import annotations

import hashlib
import json
import os
import shutil
from pathlib import Path
import re
import subprocess
import sys
import tempfile
import unittest
import zipfile

ROOT = Path(__file__).resolve().parents[1]
sys.path.insert(0, str(ROOT))
from frontend.build import consume, verify_static
from packaging.common import files


class Boundary(unittest.TestCase):
    def test_maintainer_scripts_identical(self) -> None:
        mk = (ROOT / "homenet-web/Makefile").read_text()
        scripts = files.hooks("homenet-web")
        for name in ("postinst", "prerm"):
            m = re.search(r"define Package/homenet-web/%s\n(.*?)\nendef" % name, mk, re.S)
            self.assertIsNotNone(m)
            self.assertEqual(m.group(1).replace("$$", "$") + "\n", scripts[name].decode())
        self.assertIn(b"/etc/init.d/rpcd reload", scripts["postinst"])

    def test_package_counts_raw_data_and_refuses_one_extra_byte(self) -> None:
        PKG = ROOT / "homenet-web"
        GENERATED = Path(os.environ["HN_GENERATED_ROOT"]) / "homenet-web"
        SHIPPED_CAP = files.limits()["WWW_SHIPPED_CAP"]
        with tempfile.TemporaryDirectory() as tmp:
            root = os.path.join(tmp, "homenet-web")
            os.mkdir(root)
            for name in ("root", "www"):
                shutil.copytree(os.path.join(GENERATED if name == "www" else PKG, name), os.path.join(root, name))
            os.mkdir(os.path.join(root, "assets"))
            for name in ("assets/NOTICE.md", "Makefile", "strip-www.awk"):
                shutil.copyfile(os.path.join(PKG, name), os.path.join(root, name))
            data = os.path.join(root, "www", "static.bin")
            from unittest.mock import patch
            spec = files.catalog.spec("homenet-web")
            with patch.object(files, "ROOT", Path(tmp)), patch.object(files, "web_root", return_value=Path(tmp)):
                normal = files.payload(spec, None)
                size = sum(len(v[2]) for k, v in normal.items() if k.startswith("usr/share/homenet/www/"))
                with open(data, "ab") as out:
                    out.write(bytes(SHIPPED_CAP - size))
                files.payload(spec, None)
                with open(data, "ab") as out:
                    out.write(b"x")
                with self.assertRaisesRegex(ValueError, str(SHIPPED_CAP + 1)):
                    files.payload(spec, None)

    def test_installed_allowlists(self):
        rows = json.loads((ROOT / "frontend/static.json").read_bytes())["files"]
        self.assertIn("strip-www.awk", Path(files.__file__).read_text())
        spec = files.catalog.spec("homenet-web")
        self.assertEqual([" ".join([r["mode"], r["path"], r["source"]]) for r in rows], spec["files"])
        mime = {}
        for row in rows:
            if row["mime"]:
                name = Path(row["path"]).name
                self.assertEqual(row["path"], "usr/share/homenet/www/" + name)
                self.assertEqual(row["source"], "homenet-web/www/" + name)
                self.assertEqual(row["mode"], "0644")
                mime[name] = row["mime"]
        self.assertEqual(len(mime), 14)
        surface = (ROOT / "internal/surface/rpcd_cfg_web.go").read_text()
        names = surface.split("var webAssets = [...]string{")[1].split("}")[0]
        self.assertCountEqual(re.findall(r'"([^"]+)"', names), list(mime))
        server = (ROOT / "internal/serve/serve.go").read_text()
        types = server.split("staticFiles = map[string]string{")[1].split("}")[0]
        self.assertEqual(dict(re.findall(r'"([^"]+)":\s*"([^"]+)"', types)), mime)
        with tempfile.TemporaryDirectory() as tmp:
            dest = Path(tmp) / "stage"
            files.stage(dest, files.payload(spec, None), 1767225600)
            verify_static(ROOT, dest)
            asset = dest / "usr/share/homenet/www/app.js"
            asset.write_bytes(b"drift")
            with self.assertRaisesRegex(ValueError, "digest"):
                verify_static(ROOT, dest)

    def test_archive_rejects_drift(self):
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            archive = root / "inputs.zip"
            digest = subprocess.check_output([sys.executable, ROOT / "scripts/tools/export-contracts.py",
                                              "--candidate", archive], text=True).strip()
            with self.assertRaisesRegex(ValueError, "Archive digest"):
                consume(archive, "0" * 64, root)
            out = root / "verified"
            out.mkdir()
            lock = consume(archive, digest, out)
            self.assertIsNone(lock["commit"])
            self.assertEqual(lock["compatibility"]["read"], [4, 4])
            self.assertEqual(lock["compatibility"]["write"], [4, 4])
            for p in (ROOT / "contracts").iterdir():
                self.assertEqual(p.read_bytes(), (out / "contracts" / p.name).read_bytes())
            with zipfile.ZipFile(archive) as z:
                data = {name: z.read(name) for name in z.namelist()}
            for name in ("services.json", "contracts/acl-groups.json", "contracts/rpc-methods.json"):
                bad = root / Path(name).name
                with zipfile.ZipFile(bad, "w") as z:
                    for key, body in data.items():
                        z.writestr(key, b"{}" if name == key else body)
                folder = bad.with_suffix(".bad")
                folder.mkdir()
                with self.assertRaisesRegex(ValueError, "Member digest"):
                    consume(bad, hashlib.sha256(bad.read_bytes()).hexdigest(), folder)
