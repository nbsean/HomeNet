# SPDX-License-Identifier: GPL-3.0-or-later
"""Compare operator-facing examples against the checkout, without network access."""
from __future__ import annotations

import hashlib
import json
import re
import shutil
import tempfile
import unittest
from pathlib import Path

from scripts.release import release_docs as docs
from scripts.packages.catalog import assets, matrix, BACKENDS

ROOT = Path(__file__).resolve().parents[1]


def read(name):
    return (ROOT / name).read_text(encoding="utf-8")


class DocumentationTest(unittest.TestCase):
    def test_console_walkthrough(self):
        screens = {f"console-{page}.png" for page in
                   ("overview", "overview-dark", "biz", "routes", "maintenance", "inbound")}
        for guide in ("README.md", "README.en.md"):
            with self.subTest(guide=guide):
                files = set(re.findall(r"assets/(console-[a-z-]+\.png)", read(guide)))
                self.assertEqual(files, screens)
                for name in files:
                    self.assertIn("HomeNet-docs/main/docs/assets/" + name, read(guide))
        for guide in ("README.md", "README.en.md"):
            with self.subTest(guide=guide):
                self.assertIn("homenet-web.md#web-package", read(guide))
                self.assertNotIn("homenet (>= 4.0.0)", read(guide))

    def test_clean_install_or_same_series_upgrade(self):
        for path in ("README.md", "README.en.md"):
            with self.subTest(path=path):
                text = read(path)
                for word in ("25.12.7", *BACKENDS):
                    self.assertIn(word, text)
                self.assertNotIn("直接升级基础组件", text)
                self.assertNotIn("4.x to 5.x", text)
        from scripts.release import release_notes
        names = assets()
        notes = release_notes.render(ROOT, "example/toolkit", "".join("0"*64+"  "+n+"\n" for n in names))
        section = notes.split("### 安装与升级", 1)[1]
        for backend in BACKENDS:
            self.assertIn(backend, section)
        self.assertIn("--protect", section)
        self.assertNotIn("直接升级基础组件", section)

    @unittest.skipUnless("apk" in BACKENDS, "APK backend disabled")
    def test_public_key_and_release_evidence(self):
        from scripts.release import release_notes
        key = ROOT / "packaging/apk/keys/homenet.pub"
        digest = hashlib.sha256(key.read_bytes()).hexdigest()
        self.assertIn(f"`{digest}`", read("scripts/README.md"))
        names = assets()
        notes = release_notes.render(ROOT, "example/project", "".join("0"*64+"  "+n+"\n" for n in names))
        for name in ("homenet.pub", "release-proof.json", "install-openwrt.sh", "bootstrap-openclash.sh"):
            self.assertIn(name, names)
            self.assertIn(name, notes)

    def test_install_examples(self):
        version = read("VERSION").strip()
        for path in ("README.md", "README.en.md"):
            with self.subTest(path=path):
                # Include escaped grep expressions, which the release updater cannot rewrite.
                text = read(path).replace(r"\.", ".")
                for item in matrix(version):
                    if item.package != "homenet-access" and item.arch in {"x86_64","all","noarch"}:
                        self.assertIn(item.filename, text)
                self.assertIn("--version v" + version, text)

    def test_contract_version(self):
        version = json.loads(read("contracts/acl-groups.json"))["x-contract-version"]
        for path in ("README.md", "README.en.md"):
            with self.subTest(path=path):
                versions = re.findall(r"(?:契约|Contract)\s+(\d+)", read(path))
                self.assertEqual(set(versions), {str(version)})


class ReleaseDocumentationTest(unittest.TestCase):
    packages = ("packaging/homenet", "homenet-web", "luci-app-homenet")

    def setUp(self):
        tmp = tempfile.TemporaryDirectory()
        self.addCleanup(tmp.cleanup)
        self.root = Path(tmp.name)
        self.acl = "contracts/acl-groups.json"
        for name in (*docs.INSTALL, self.acl):
            target = self.root / name
            target.parent.mkdir(parents=True, exist_ok=True)
            shutil.copyfile(ROOT / name, target)

    def render(self, version):
        return docs.documentation(self.root, self.packages, version)

    def test_release_and_repeated_render(self):
        current = read("VERSION").strip()
        before = self.render(current)
        for name, data in before.items():
            self.assertEqual(data, (self.root / name).read_bytes())
        next_version = "8.9.10"
        after = self.render(next_version)
        for path in docs.INSTALL:
            page = after[path].decode()
            self.assertIn("--version v" + next_version, page)
            for item in matrix(next_version):
                if item.package != "homenet-access" and item.arch in {"x86_64","all","noarch"}:
                    self.assertIn(item.filename, page)
        for name, data in after.items():
            (self.root / name).write_bytes(data)
        self.assertEqual(after, self.render(next_version))

    def test_missing_or_nested_markers_stop_generation(self):
        for body in ("", "<!-- release:acl -->", "<!-- release:acl --><!-- release:install --><!-- /release:acl -->",
                     "<!-- release:acl --><!-- /release:acl -->" * 2):
            with self.assertRaises(ValueError):
                docs.block(body, "acl", "new")
