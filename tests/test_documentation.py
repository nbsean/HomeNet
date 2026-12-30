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
        for guide in ("README.md", "README.en.md", "docs/index.md"):
            with self.subTest(guide=guide):
                files = set(re.findall(r"assets/(console-[a-z-]+\.png)", read(guide)))
                self.assertEqual(files, screens)
                for name in files:
                    self.assertTrue((ROOT / "docs/assets" / name).is_file())
        for guide in ("README.md", "README.en.md", "docs/vps-nodes.md"):
            with self.subTest(guide=guide):
                self.assertIn("homenet-web.md#web-package", read(guide))
                self.assertNotIn("homenet (>= 4.0.0)", read(guide))

    def test_clean_install_or_same_series_upgrade(self):
        for path in ("README.md", "README.en.md", "docs/getting-started.md"):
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
        for path in ("docs/getting-started.md", "scripts/README.md"):
            with self.subTest(path=path):
                self.assertIn(f"`{digest}`", read(path))
        names = assets()
        notes = release_notes.render(ROOT, "example/project", "".join("0"*64+"  "+n+"\n" for n in names))
        for name in ("homenet.pub", "release-proof.json", "install-openwrt.sh", "bootstrap-openclash.sh"):
            self.assertIn(name, names)
            self.assertIn(name, notes)

    def test_install_examples(self):
        version = read("VERSION").strip()
        for path in ("README.md", "README.en.md", "docs/getting-started.md"):
            with self.subTest(path=path):
                # Include escaped grep expressions, which the release updater cannot rewrite.
                text = read(path).replace(r"\.", ".")
                for item in matrix(version):
                    if item.package != "homenet-access" and item.arch in {"x86_64","all","noarch"}:
                        self.assertIn(item.filename, text)
                self.assertIn("--version v" + version, text)

    def test_contract_version(self):
        version = json.loads(read("contracts/acl-groups.json"))["x-contract-version"]
        for path in ("README.md", "README.en.md", "luci-app-homenet/README.md"):
            with self.subTest(path=path):
                versions = re.findall(r"(?:契约|Contract)\s+(\d+)", read(path))
                self.assertEqual(set(versions), {str(version)})

    def test_web_permissions(self):
        acl = json.loads(read("contracts/acl-groups.json"))
        doc = read("docs/homenet-web.md")
        total = sum(len(group["methods"]) for group in acl["groups"].values())
        self.assertIn(f"共 {total} 个", doc)
        for key, name in acl["packages"]["homenet-web"]["group_names"].items():
            with self.subTest(group=key):
                methods = acl["groups"][key]["methods"]
                rows = [line for line in doc.splitlines() if line.startswith(f"| `{name}`（")]
                self.assertEqual(len(rows), 1)
                self.assertIn(f"{len(methods)}）", rows[0])
                # session.* entries are package extras, not methods of the homenet object.
                actual = re.findall(r"`([a-z_0-9]+)`", rows[0].split("|")[2])
                self.assertCountEqual(actual, methods)

class ReleaseDocumentationTest(unittest.TestCase):
    packages = ("packaging/homenet", "homenet-web", "luci-app-homenet")

    def setUp(self):
        tmp = tempfile.TemporaryDirectory()
        self.addCleanup(tmp.cleanup)
        self.root = Path(tmp.name)
        self.acl = "contracts/acl-groups.json"
        for name in (*docs.INSTALL, docs.CONSOLE, docs.HOME, docs.FEATURES, self.acl,
                     "luci-app-homenet/README.md"):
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
        major, minor, patch = docs.version_key(current)[:3]
        next_version = f"{major}.{minor}.{patch+1}"
        features = self.root / docs.FEATURES
        rows = json.loads(features.read_bytes())
        rows[-1].pop("since", None)
        rows[-1]["after"] = current
        features.write_bytes(json.dumps(rows).encode())
        self.assertIn("待发布", self.render(current)[docs.CONSOLE].decode())
        after = self.render(next_version)
        for path in docs.INSTALL:
            page = after[path].decode()
            self.assertIn("--version v" + next_version, page)
            for item in matrix(next_version):
                if item.package != "homenet-access" and item.arch in {"x86_64","all","noarch"}:
                    self.assertIn(item.filename, page)
        self.assertIn("v" + next_version, after[docs.HOME].decode())
        self.assertNotIn("待发布", after[docs.CONSOLE].decode())
        for name, data in after.items():
            (self.root / name).write_bytes(data)
        self.assertNotIn(docs.FEATURES, self.render(next_version))
        later = self.render(f"{major}.{minor}.{patch+2}")
        self.assertEqual(after[docs.CONSOLE], later[docs.CONSOLE])

    def test_permission_change_and_conflict(self):
        version = read("VERSION").strip()
        path = self.root / self.acl
        acl = json.loads(path.read_bytes())
        acl["groups"]["read"]["methods"].append("demo_method")
        path.write_bytes(json.dumps(acl).encode())
        changed = self.render(version)
        self.assertIn(b"`demo_method`", changed[docs.CONSOLE])
        self.assertEqual([n for n, b in changed.items() if b != (self.root / n).read_bytes()], [docs.CONSOLE])
        acl["groups"]["admin"]["methods"].append("demo_method")
        path.write_bytes(json.dumps(acl).encode())
        with self.assertRaisesRegex(ValueError, "duplicate method"):
            self.render(version)

    def test_missing_or_nested_markers_stop_generation(self):
        for body in ("", "<!-- release:acl -->", "<!-- release:acl --><!-- release:install --><!-- /release:acl -->",
                     "<!-- release:acl --><!-- /release:acl -->" * 2):
            with self.assertRaises(ValueError):
                docs.block(body, "acl", "new")
