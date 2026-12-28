#!/usr/bin/env python3
"""Stage 3 (9 core features) unit tests with synthetic credentials only."""

from __future__ import annotations

import hashlib
import io
import json
import os
from pathlib import Path
import tarfile
import subprocess
import tempfile
import unittest

from helpers import homenet_bin  # noqa: E402

REPO_ROOT = os.path.dirname(os.path.dirname(os.path.abspath(__file__)))
HOMENET = homenet_bin.go_binary()
TLS_MGR = os.path.join(REPO_ROOT, "security", "tls-cert-manager.sh")

SYNTH_UUID_A = "-".join(["aaaaaaaa", "1111", "4222", "8333", "bbbbbbbbbbbb"])
SYNTH_UUID_B = "-".join(["cccccccc", "2222", "4333", "8444", "dddddddddddd"])
SYNTH_PUBKEY = "E" * 43


def snapshot(path: Path, generation: int = 5) -> None:
    """One synthetic OpenClash file in a managed archive, checked by backup verify."""
    name = "etc/openclash/config/HomeNet-v4.yaml"
    payload = b"rules: []\n"
    info = {"type": "file", "sha256": hashlib.sha256(payload).hexdigest()}
    manifest = {
        "format": "homenet-managed-snapshot-v2", "schema_version": 2,
        "intent_schema_version": generation, "created_at_utc": "2026-01-01T00:00:00Z",
        "entries": [dict(info, path=name, size=len(payload), mode=0o600)],
        "managed_targets": {name: dict(info, state="present")},
    }
    with tarfile.open(path, "w:gz") as archive:
        for member, data in [(name, payload), (".homenet-manifest.json", json.dumps(manifest).encode())]:
            header = tarfile.TarInfo(member)
            header.mode = 0o600
            header.size = len(data)
            archive.addfile(header, io.BytesIO(data))
    path.chmod(0o600)
    sidecar = Path(str(path) + ".sha256")
    sidecar.write_text(hashlib.sha256(path.read_bytes()).hexdigest() + "\n", encoding="ascii")
    sidecar.chmod(0o600)


class TestStage3Features(unittest.TestCase):
    def test_tls_cert_manager_dry_run_and_status(self):
        p_dry = subprocess.run(["bash", TLS_MGR, "issue", "example.invalid", "--dry-run"], capture_output=True, text=True)
        self.assertEqual(p_dry.returncode, 0, p_dry.stderr)
        self.assertIn("dry-run", p_dry.stdout)

        # Generate a temporary self-signed cert to verify status expiry parsing
        with tempfile.TemporaryDirectory() as tmp:
            cdir = os.path.join(tmp, "example.invalid")
            os.makedirs(cdir, mode=0o700)
            subprocess.run(
                [
                    "openssl", "req", "-x509", "-newkey", "ec",
                    "-pkeyopt", "ec_paramgen_curve:prime256v1",
                    "-nodes", "-days", "60",
                    "-subj", "/CN=example.invalid",
                    "-keyout", os.path.join(cdir, "privkey.pem"),
                    "-out", os.path.join(cdir, "fullchain.pem"),
                ],
                check=True, capture_output=True,
            )
            os.chmod(os.path.join(cdir, "privkey.pem"), 0o600)
            env = os.environ.copy()
            env["CERT_BASE_DIR"] = tmp
            p_st = subprocess.run(["bash", TLS_MGR, "status", "example.invalid"], env=env, capture_output=True, text=True)
            self.assertEqual(p_st.returncode, 0, p_st.stderr)
            self.assertIn("剩余天数", p_st.stdout)

    def test_backup_prune_and_doctor_native(self):
        with tempfile.TemporaryDirectory() as tmp:
            bdir = os.path.join(tmp, "baks")
            os.makedirs(bdir, mode=0o700)
            env = dict(os.environ, BACKUP_DIR=bdir, HOMENET_ETC=os.path.join(tmp, "etc"))
            root = Path(bdir)

            def backup(*args):
                return subprocess.run([HOMENET, "backup", *args], env=env, capture_output=True,
                                      text=True, timeout=20)

            def files():
                return {f.name: f.read_bytes() for f in root.iterdir() if f.is_file()}

            protected, stale, old, newer, newest = [
                root / f"openclash-backup-2026010{i}-000000.tar.gz" for i in range(1, 6)
            ]
            for i, path in enumerate((protected, stale, old, newer, newest)):
                snapshot(path)
                stamp = 1700000000 + i * 10
                os.utime(path, (stamp, stamp))
                check = backup("verify", str(path))
                self.assertEqual(check.returncode, 0, check.stderr)
            (root / "last").write_text(protected.name + "\n", encoding="ascii")
            foreign = root / "manual.tar.gz"
            forged = root / "openclash-backup-other.tar.gz"
            damaged = root / "openclash-backup-bad.tar.gz"
            snapshot(foreign)
            snapshot(forged, generation=4)  # digest matches but provenance does not
            snapshot(damaged)
            damaged.write_bytes(b"damaged")
            for path in (foreign, forged, damaged):
                os.utime(path, (1600000000, 1600000000))
            for path in (forged, damaged):
                self.assertNotEqual(backup("verify", str(path)).returncode, 0)
            before = files()
            pr = backup("prune", "--keep", "2")
            self.assertEqual(pr.returncode, 0, pr.stderr)
            removed = {p.name + suffix for p in (stale, old) for suffix in ("", ".sha256")}
            expected = {k: v for k, v in before.items() if k not in removed}
            self.assertEqual(files(), {**expected, ".homenet.lock": b""})
            pd = subprocess.run([HOMENET, "doctor", "--offline"], env=env, capture_output=True, text=True)
            self.assertEqual(pd.returncode, 0, pd.stderr)
            self.assertIn("[安全]", pd.stdout + pd.stderr)
            for gone in ("diag", "audit"):
                self.assertEqual(subprocess.run([HOMENET, gone], env=env, capture_output=True, text=True).returncode, 1)


if __name__ == "__main__":
    unittest.main()
