# SPDX-License-Identifier: GPL-3.0-or-later
"""Cross-check both compiled allowlists and the installed bytes against review."""
from __future__ import annotations

import io
import json
import tarfile
import os
import shutil
from pathlib import Path
import re
import subprocess
import sys
import tempfile
import unittest
import zipfile
from unittest.mock import patch

ROOT = Path(__file__).resolve().parents[1]
sys.path.insert(0, str(ROOT))
from scripts.release import frontend as web
from packaging.common import files


class Boundary(unittest.TestCase):
    def setUp(self):
        self.stage = Path(os.environ["HN_GENERATED_ROOT"])
        self.lock = web.read_lock(ROOT)
        self.cache = Path(os.environ["HN_FRONTEND_CACHE"])

    def test_lock_rejects_substituted_producer(self):
        with tempfile.TemporaryDirectory() as tmp:
            for field in ("repository", "workflow", "commit", "version", "archive_sha256"):
                (Path(tmp) / "frontend.lock.json").write_text(json.dumps({**self.lock, field: "../other"}))
                shutil.copyfile(ROOT / "VERSION", Path(tmp) / "VERSION")
                with self.subTest(field=field), self.assertRaises(ValueError):
                    web.read_lock(Path(tmp))

    def test_lock_allows_independent_core_version(self):
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            (root / "frontend.lock.json").write_text(json.dumps(self.lock))
            (root / "VERSION").write_text("1.0.0-rc.7\n")
            (root / "internal/intent").mkdir(parents=True)
            shutil.copyfile(ROOT / "internal/intent/services.json", root / "internal/intent/services.json")
            self.assertEqual(web.read_lock(root), self.lock)
            (root / "internal/intent/services.json").write_text("{}\n")
            with self.assertRaisesRegex(ValueError, "Service catalog changed"):
                web.read_lock(root)

    def test_source_constraints_and_both_attestations(self):
        with tempfile.TemporaryDirectory() as tmp:
            def gh(args, check):
                self.assertTrue(check)
                if args[1] == "release":
                    for name in (web.archive_name(self.lock), "SHA256SUMS"):
                        shutil.copyfile(self.cache / name, Path(args[args.index("-D") + 1]) / name)
            with patch.object(web.subprocess, "run", side_effect=gh) as run:
                web.fetch(Path(tmp) / "verified")
            download, *checks = [c.args[0] for c in run.call_args_list]
            self.assertEqual(download[:4], ["gh", "release", "download", "v" + self.lock["version"]])
            self.assertCountEqual([a[3].name for a in checks], ["SHA256SUMS", web.archive_name(self.lock)])
            for cmd in checks:
                self.assertEqual(cmd[:3], ["gh", "attestation", "verify"])
                for flag, value in (("-R", "nbsean/HomeNet-web"),
                                    ("--source-ref", "refs/tags/v" + self.lock["version"]),
                                    ("--source-digest", self.lock["commit"]),
                                    ("--signer-workflow", "nbsean/HomeNet-web/.github/workflows/release-frontend.yml")):
                    self.assertEqual(cmd[cmd.index(flag) + 1], value)

    def test_bad_digests_and_offline_only(self):
        with patch.object(web.subprocess, "run", side_effect=AssertionError("network")):
            web.consume(ROOT, self.lock, self.cache)
            for field in ("archive", "manifest", "inventory", "web", "static", "contracts"):
                bad = dict(self.lock, **{field + "_sha256": "0" * 64})
                with self.subTest(field=field), self.assertRaises(ValueError):
                    web.consume(ROOT, bad, self.cache)
            with patch.dict(os.environ, HN_FRONTEND_CACHE=""):
                with self.assertRaisesRegex(ValueError, "HN_FRONTEND_CACHE"):
                    web.unpack(ROOT, self.stage)

    def test_rehashed_archive_still_rejects_bad_members(self):
        # Re-pin the outer bytes so each case reaches the member checks.
        name = web.archive_name(self.lock)
        hook = "luci-app-homenet/hooks/postinst"
        acl = "luci-app-homenet/installed/usr/share/rpcd/acl.d/luci-app-homenet.json"
        cases = (("mode", hook, None, "permissions"), ("link", hook, None, "Unsafe"),
                 ("tamper", hook, b"changed", "digest"), ("mock", hook, b"hn-mock", "marker"),
                 ("credential", hook, b"sk-" + b"x" * 24, "marker"), ("acl", acl, b"{}", "ACL mismatch"))
        for case, target, replacement, reason in cases:
            with self.subTest(case=case), tempfile.TemporaryDirectory() as tmp:
                root = Path(tmp)
                lock = self.lock.copy()
                with tarfile.open(self.cache / name) as src, tarfile.open(root / name, "w") as dst:
                    for member in src:
                        body = src.extractfile(member).read()
                        if member.name == target:
                            if case == "mode":
                                member.mode = 0o777
                            elif case == "link":
                                member.type, member.linkname = tarfile.SYMTYPE, "/etc/passwd"
                                body = b""
                            else:
                                body = replacement
                        if member.name == "manifest.json" and replacement and case != "tamper":
                            doc = json.loads(body)
                            doc["files"][target].update(size=len(replacement), sha256=web.sha(replacement))
                            body = json.dumps(doc).encode()
                            lock["inventory_sha256"] = web.sha(body)
                        member.size = len(body)
                        dst.addfile(member, io.BytesIO(body))
                lock["archive_sha256"] = web.sha((root / name).read_bytes())
                sums = f"{lock['archive_sha256']}  {name}\n".encode()
                (root / "SHA256SUMS").write_bytes(sums)
                lock["manifest_sha256"] = web.sha(sums)
                with self.assertRaisesRegex(ValueError, reason):
                    web.consume(ROOT, lock, root)

    def test_staged_payload_mode_symlink_and_hook_drift(self):
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp) / "stage"
            shutil.copytree(self.stage, root)
            with patch.dict(os.environ, HN_GENERATED_ROOT=str(root)):
                for package in web.CLIENTS:
                    spec = files.catalog.spec(package)
                    for name, data in files.hooks(package).items():
                        path = root / package / "hooks" / name
                        self.assertEqual(data, path.read_bytes())
                        path.chmod(0o644)
                        with self.assertRaises(ValueError):
                            files.hooks(package)
                        path.chmod(0o755)
                    target = root / next(row.split()[2] for row in spec["files"] if row.startswith("0644"))
                    saved = target.read_bytes()
                    target.write_bytes(saved + b"!")
                    with self.assertRaisesRegex(ValueError, "digest"):
                        files.payload(spec, None)
                    target.unlink()
                    target.symlink_to(ROOT / "LICENSE")
                    with self.assertRaises(ValueError):
                        files.payload(spec, None)
                    target.unlink()
                    target.write_bytes(saved)

    def test_installed_allowlists(self):
        rows = json.loads((self.stage / web.STATIC).read_bytes())["files"]
        spec = files.catalog.spec("homenet-web")
        payload = files.payload(spec, None)
        self.assertEqual(payload.keys(), {r["path"] for r in rows})
        for row in rows:
            kind, mode, data = payload[row["path"]]
            self.assertEqual((kind, mode, web.sha(data)), ("file", int(row["mode"], 8), row["sha256"]))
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

    def test_exported_service_contract(self):
        with tempfile.TemporaryDirectory() as tmp:
            archive = Path(tmp) / "inputs.zip"
            digest = subprocess.check_output([sys.executable, ROOT / "scripts/tools/export-contracts.py",
                                              "--candidate", archive], text=True).strip()
            self.assertEqual(digest, web.sha(archive.read_bytes()))
            with zipfile.ZipFile(archive) as z:
                manifest = json.loads(z.read("manifest.json"))
                self.assertIsNone(manifest["commit"])
                self.assertEqual(z.read("services.json"), (ROOT / "internal/intent/services.json").read_bytes())
                self.assertEqual(manifest["sha256"], {n: web.sha(z.read(n)) for n in z.namelist()
                                                       if n != "manifest.json"})
