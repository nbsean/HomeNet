# SPDX-License-Identifier: GPL-3.0-or-later
"""Verify the Caddy consumer against small offline deliveries."""
from __future__ import annotations

import hashlib
import io
import json
from pathlib import Path
import shutil
import subprocess
import sys
import tarfile
import tempfile
import unittest


VPS = Path(__file__).resolve().parents[1] / "vps"
REPO = "nbsean/HomeNet-vps-caddy"
WORKFLOW = ".github/workflows/vps-caddy.yml"


def sha(data):
    return hashlib.sha256(data).hexdigest()


class CaddyDelivery(unittest.TestCase):
    def setUp(self):
        work = tempfile.TemporaryDirectory()
        self.addCleanup(work.cleanup)
        self.root = Path(work.name)
        self.src = self.root / "node-manager"
        shutil.copytree(VPS / "node-manager", self.src)
        renewal = self.root / "acme-renew.sh"
        shutil.copyfile(VPS / renewal.name, renewal)
        self.lock = json.loads((VPS / "caddy.lock.json").read_bytes())
        self.archive = self.root / f"vps-caddy-{self.lock['version']}.tar"
        self.manifest = self.root / "SHA256SUMS"

        # The CLI checks both uploads against the lock before reading the delivery.
        self.tools = {name: name.encode() for name in self.lock["sha256"]}
        pins = {name: sha(data) for name, data in self.tools.items()}
        for path in (self.src / "artifacts.py", renewal):
            data = path.read_bytes()
            for name, digest in self.lock["sha256"].items():
                data = data.replace(digest.encode(), pins[name].encode())
            path.write_bytes(data)
        self.lock["sha256"] = pins

    def pack(self, *, wrong_pin=False, wrong_binary=False):
        pins = self.lock["sha256"].copy()
        if wrong_pin:
            pins["caddy-linux-arm64"] = "0" * 64
        files = self.tools.copy()
        if wrong_binary:
            files["naive-check-linux-amd64"] += b"x"
        files["sources.json"] = json.dumps({"version": self.lock["version"], "sha256": pins}).encode()
        sums = "".join(f"{sha(data)}  {name}\n" for name, data in files.items()).encode()
        self.manifest.write_bytes(sums)
        files["SHA256SUMS"] = sums
        with tarfile.open(self.archive, "w") as tar:
            for name, data in files.items():
                member = tarfile.TarInfo(name)
                member.size = len(data)
                tar.addfile(member, io.BytesIO(data))
        # Recompute outer digests even for invalid payloads to exercise the inner checks.
        self.lock.update(archive_sha256=sha(self.archive.read_bytes()), manifest_sha256=sha(sums))

    def verify(self, error=None, *, repo=REPO, workflow=WORKFLOW):
        (self.root / "caddy.lock.json").write_text(json.dumps(self.lock))
        proc = subprocess.run([sys.executable, "-B", self.src / "build.py", "--verify-delivery",
                               self.root, repo, workflow], capture_output=True, text=True, timeout=10)
        self.assertEqual(proc.stdout, "")
        if error is None:
            self.assertEqual(proc.returncode, 0, proc.stderr)
        else:
            self.assertNotEqual(proc.returncode, 0)
            self.assertIn(error, proc.stderr)

    def test_delivery_and_source_identity(self):
        self.pack()
        self.verify()
        self.verify("Unexpected Caddy delivery source", repo="nbsean/HomeNet")
        self.verify("Unexpected Caddy delivery source", workflow=WORKFLOW + ".bak")

    def test_invalid_lock(self):
        self.pack()
        for field, value in (("repository", "nbsean/HomeNet"), ("workflow", WORKFLOW + ".bak"),
                             ("schema", 2), ("version", "latest"), ("archive_sha256", "invalid"),
                             ("manifest_sha256", ""), ("sha256", {})):
            with self.subTest(field=field):
                original = self.lock[field]
                self.lock[field] = value
                self.verify("Invalid vps/caddy.lock.json")
                self.lock[field] = original

    def test_changed_delivery_bytes(self):
        for path in (self.archive, self.manifest):
            with self.subTest(file=path.name):
                self.pack()
                path.write_bytes(path.read_bytes() + b"x")
                self.verify("Unexpected Caddy delivery digest")

    def test_changed_payload(self):
        self.pack(wrong_pin=True)
        self.verify("Unexpected Caddy producer pins")
        self.pack(wrong_binary=True)
        self.verify("Unexpected Caddy executable digest")
