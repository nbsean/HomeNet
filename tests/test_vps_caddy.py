# SPDX-License-Identifier: GPL-3.0-or-later
"""Exercise the detached producer and the independent consumer without downloads."""
from __future__ import annotations

import base64
import hashlib
import io
import importlib.util
import json
from pathlib import Path
import shutil
import subprocess
import sys
import tarfile
import tempfile
import unittest
import zipfile


VPS = Path(__file__).resolve().parents[1]/"vps"


def sha(data):
    return hashlib.sha256(data).hexdigest()


class CaddyDelivery(unittest.TestCase):
    def setUp(self):
        work = tempfile.TemporaryDirectory()
        self.addCleanup(work.cleanup)
        self.root = Path(work.name)
        self.src = self.root/"producer"
        shutil.copytree(VPS/"caddy", self.src)
        self.lock = json.loads((VPS/"caddy.lock.json").read_bytes())

    def test_isolated_inventory_and_reproducible_archive(self):
        # Tiny Go zip and linked-module record exercise the real h1 and notice paths.
        spec = json.loads((self.src/"sources.json").read_bytes())
        self.assertEqual(spec["sha256"], self.lock["sha256"])
        self.assertEqual(spec["version"], self.lock["version"])
        self.assertEqual((self.src/"LICENSE").read_bytes(), (VPS.parent/"LICENSE").read_bytes())
        path, notice = "example.org/m@v1.0.0/sub/LICENSE", b"test"
        checksum = "h1:" + base64.b64encode(hashlib.sha256(
            f"{sha(notice)}  {path}\n".encode()).digest()).decode()
        record = f"example.org/m v1.0.0 {checksum}\n"
        (self.src/"go.sum").write_bytes(record.encode())
        buf = io.BytesIO()
        with zipfile.ZipFile(buf, "w") as z:
            z.writestr(path, notice)
        cache = self.root/"modules.tar"
        with tarfile.open(cache, "w") as tar:
            member = tarfile.TarInfo("cache/download/example.org/m/@v/v1.0.0.zip")
            member.size = buf.tell()
            buf.seek(0)
            tar.addfile(member, buf)
        for name in spec["sha256"]:
            spec["sha256"][name] = sha(name.encode())
        (self.src/"sources.json").write_bytes(json.dumps(spec).encode())
        archives = []
        for i in range(2):
            out, dest = self.root/f"out{i}", self.root/f"delivery{i}"
            out.mkdir()
            (out/"Go-LICENSE").write_bytes(notice)
            for name in spec["sha256"]:
                (out/name).write_bytes(name.encode())
                (out/name).chmod(0o600 if i else 0o755)
                (out/(name+".modules")).write_bytes(("dep "+record).encode())
            subprocess.run([sys.executable, "-B", "inventory.py", cache, out, dest],
                           cwd=self.src, check=True)
            archive = dest/f"vps-caddy-{spec['version']}.tar"
            archives.append(archive.read_bytes())
            with tarfile.open(archive) as tar:
                sums = (dest/"SHA256SUMS").read_bytes()
                self.assertEqual(sums, tar.extractfile("SHA256SUMS").read())
                self.assertIn("licenses/HomeNet-LICENSE", tar.getnames())
                self.assertIn(b"licenses/example.org_m/", sums)
                self.assertTrue(json.load(tar.extractfile("sbom.cdx.json"))["components"])
                for row in sums.decode().splitlines():
                    expected, name = row.split("  ", 1)
                    self.assertEqual(expected, sha(tar.extractfile(name).read()))
                    self.assertEqual(tar.getmember(name).mode, 0o755 if name in spec["sha256"] else 0o644)
        self.assertEqual(*archives)

        # Pin the tiny test archive independently, then tamper with each layer.
        loader = importlib.util.spec_from_file_location("manager_build", VPS/"node-manager/build.py")
        manager = importlib.util.module_from_spec(loader)
        loader.loader.exec_module(manager)
        manager.SOURCE = self.root/"consumer"
        manager.SOURCE.mkdir()
        self.lock.update(archive_sha256=sha(archive.read_bytes()), manifest_sha256=sha(sums),
                         sha256=spec["sha256"])
        (self.root/"caddy.lock.json").write_text(json.dumps(self.lock))
        identity = self.lock["repository"], self.lock["workflow"]
        manager.verify_delivery(dest, *identity)
        archive.write_bytes(archives[0]+b"x")
        with self.assertRaisesRegex(SystemExit, "delivery digest"):
            manager.verify_delivery(dest, *identity)
        self.lock["archive_sha256"] = sha(archive.read_bytes())
        self.lock["sha256"]["caddy-linux-arm64"] = "0"*64
        (self.root/"caddy.lock.json").write_text(json.dumps(self.lock))
        with self.assertRaisesRegex(SystemExit, "producer pins"):
            manager.verify_delivery(dest, *identity)

    def test_consumer_rejects_wrong_identity_and_bytes(self):
        repo, workflow = self.lock["repository"], self.lock["workflow"]
        (self.root/"SHA256SUMS").write_bytes(b"unexpected\n")
        (self.root/f"vps-caddy-{self.lock['version']}.tar").write_bytes(b"unexpected")
        for owner, job, reason in [(repo+"-other", workflow, "source"),
                                   (repo, workflow+".bak", "source"), (repo, workflow, "digest")]:
            with self.subTest(owner=owner, job=job):
                proc = subprocess.run([sys.executable, "-B", VPS/"node-manager/build.py",
                                       "--verify-delivery", self.root, owner, job], capture_output=True)
                self.assertNotEqual(proc.returncode, 0)
                self.assertIn("Unexpected Caddy delivery "+reason, proc.stderr.decode())
                self.assertEqual(proc.stdout, b"")
