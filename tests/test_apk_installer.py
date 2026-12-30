# SPDX-License-Identifier: GPL-3.0-or-later
"""Exercise trust selection in the distributed installer, without a router or network."""
from __future__ import annotations

import os
from pathlib import Path
import subprocess
import tempfile
import unittest


from scripts.release.prepare import installers

ROOT = Path(__file__).resolve().parents[1]
KEY = ROOT / "packaging/apk/keys/homenet.pub"


class InstallerTrust(unittest.TestCase):
    def setUp(self):
        tmp = tempfile.TemporaryDirectory()
        self.addCleanup(tmp.cleanup)
        self.root = root = Path(tmp.name)
        (root / "lib/apk/db").mkdir(parents=True)
        (root / "test").mkdir()
        (root / "test/test.pub").write_text("fixture")
        for name, script in {
            "curl": "touch \"$FIXTURE/network\"; exit 1",
            "apk": """case "$*" in
  --print-arch) echo x86_64 ;;
  *" query --installed "*) echo '[]' ;;
  *) exit 1 ;;
esac""",
        }.items():
            path = root / name
            path.write_text("#!/bin/sh\n" + script + "\n")
            path.chmod(0o755)
        source = installers(ROOT)["install-openwrt.sh"].decode()
        # Stop after key setup and before staging, locking, or changing anything.
        prefix, marker, _ = source.partition("\ncopy_local() {")
        self.assertTrue(marker)
        self.script = prefix.replace("\nR=\n", '\nR="$FIXTURE"\n') + """
if [ "$keys_dir" = "$TMPDIR/keys.d" ]; then
  set -- "$keys_dir"/*
  [ "$#" = 1 ] && [ "$1" = "$keys_dir/homenet.pub" ] || exit 1
  cp "$1" "$FIXTURE/embedded"
else
  [ "$keys_dir" = "$FIXTURE/test" ] || exit 1
fi
"""

    def invoke(self, *opts, expected=0):
        env = dict(os.environ, FIXTURE=str(self.root), TMPDIR=str(self.root),
                   PATH=str(self.root) + os.pathsep + os.environ["PATH"])
        result = subprocess.run(["sh", "-s", "--", *opts], input=self.script, text=True,
                                env=env, capture_output=True)
        self.assertEqual(result.returncode, expected, result.stderr)
        self.assertFalse((self.root / "network").exists())
        self.assertFalse(list(self.root.glob("homenet-install.*")))

    def test_embedded_release_key(self):
        self.invoke("--version", "v1.2.3")
        self.assertEqual((self.root / "embedded").read_bytes(), KEY.read_bytes())
        self.script = self.script.replace("-----BEGIN PUBLIC KEY-----", "damaged")
        self.invoke("--version", "v1.2.3", expected=1)

    def test_overrides_require_local_sources(self):
        keys = ("--keys-dir", self.root / "test")
        local = (self.root, "a" * 64)
        for args in [(), ("--version", "v1.2.3"), ("--backup-only", self.root),
                     ("--version", "v1.2.3", "--protect", self.root, "--previous", *local)]:
            self.invoke(*args, *keys, expected=2)
        self.invoke("--version", "v1.2.3", "--offline", *local, *keys)
        self.invoke("--backup-only", self.root, "--previous", *local, *keys)
        self.invoke("--check-rollback", *local, *keys)
        self.assertFalse((self.root / "embedded").exists())
