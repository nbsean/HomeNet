# SPDX-License-Identifier: GPL-3.0-or-later
"""Distribution format contracts, kept apart from frontend tests."""
from __future__ import annotations
import importlib.util
import io
import os
import shutil
import subprocess
import sys
import tarfile
import tempfile
import unittest
from pathlib import Path

BASE = Path(__file__).resolve().parents[3]
sys.path.insert(0, str(BASE))
from scripts.packages import catalog


def load_test(name, path):
    spec = importlib.util.spec_from_file_location(name, BASE / path)
    module = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(module)
    return vars(module)


for name, path, fields in (
    ("web", "homenet-web/tests/test_homenet_web_pkg.py", ("PKG", "WWW", "_read", "_sh", "_gnu_tar", "EXPECTED_PAYLOAD")),
    ("luci", "tests/test_luci_app_homenet.py", ("APP_DIR", "EXPECTED_INSTALL", "RPCD_ENTRY", "EXPECTED_LINKS")),
    ("lua", "tests/test_luci1_controller_lua.py", ("SH", "_makefile_define", "_staged_hook")),
):
    test = load_test(name, path)
    globals().update({k: test[k] for k in fields})

BUILD = os.path.join(PKG, "build-ipk.sh")
BUILD_SCRIPT = os.path.join(APP_DIR, "build-ipk.sh")


class FrontendPackages(unittest.TestCase):
    def setUp(self):
        from unittest.mock import patch
        driver = patch.dict(os.environ, HN_IPK_DRIVER=str(BASE / "packaging/opkg/build.sh"))
        driver.start()
        self.addCleanup(driver.stop)

    def _require_sh(self):
        if not SH or os.name == "nt":
            self.skipTest("POSIX sh required")

    def test_web_build(self) -> None:
        sh = _sh()
        if not sh or not _gnu_tar() or not shutil.which("gzip"):
            self.skipTest("POSIX sh, GNU tar and gzip are required for the IPK build check")
        env = dict(os.environ, SOURCE_DATE_EPOCH="1767225600")
        with tempfile.TemporaryDirectory() as base:
            digests = []
            for sub in ("a", "b"):
                out = os.path.join(base, sub)
                proc = subprocess.run([sh, BUILD, out], capture_output=True, text=True, timeout=120, env=env)
                self.assertEqual(proc.returncode, 0, proc.stdout + proc.stderr)
                ipk = os.path.join(out, catalog.Asset("opkg", "homenet-web", "all").filename)
                with open(ipk, "rb") as payload:
                    digests.append(payload.read())
            self.assertEqual(digests[0], digests[1], "IPK build is not reproducible")
            with tarfile.open(fileobj=io.BytesIO(digests[0]), mode="r:gz") as outer:
                names = sorted(n[2:] if n.startswith("./") else n for n in outer.getnames())
                self.assertEqual(names, ["control.tar.gz", "data.tar.gz", "debian-binary"])
                control_bytes = outer.extractfile("./control.tar.gz").read()
                data_bytes = outer.extractfile("./data.tar.gz").read()
            with tarfile.open(fileobj=io.BytesIO(control_bytes), mode="r:gz") as control:
                ctl = control.extractfile("./control").read().decode()
                conff = control.extractfile("./conffiles").read().decode()
                self.assertEqual(control.getmember("./postinst").mode & 0o777, 0o755)
                self.assertEqual(control.getmember("./prerm").mode & 0o777, 0o755)
            self.assertIn("Package: homenet-web\n", ctl)
            pin = "Version: " + catalog.native("opkg")
            self.assertEqual([line for line in ctl.splitlines() if line.startswith("Version:")], [pin])
            version = pin.removeprefix("Version: ").rsplit("-", 1)[0]
            core_min = version if "~rc" in version else version.split(".", 1)[0] + ".0.0"
            self.assertEqual([line for line in ctl.splitlines() if line.startswith("Depends:")],
                             [f"Depends: uhttpd, uhttpd-mod-ubus, rpcd, homenet (>= {core_min})"])
            self.assertIn("Architecture: all\n", ctl)
            self.assertIn("License: GPL-3.0-or-later\n", ctl)
            self.assertEqual(conff, "/etc/config/homenet_web\n")
            payload = {}
            with tarfile.open(fileobj=io.BytesIO(data_bytes), mode="r:gz") as data:
                for m in data.getmembers():
                    rel = m.name[2:] if m.name.startswith("./") else m.name
                    self.assertEqual((m.uid, m.gid), (0, 0), rel)
                    if m.isfile():
                        payload[rel] = format(m.mode & 0o777, "04o")
                        body = data.extractfile(m).read()
                        if rel == "usr/share/doc/homenet-web/NOTICE.md":
                            self.assertEqual(body, _read(os.path.join(PKG, "assets", "NOTICE.md")).encode())
                            self.assertIn(b"MIT License", body)
                        if rel.startswith("usr/share/homenet/www/"):
                            src = os.path.join(WWW, os.path.basename(rel))
                            if rel.endswith((".js", ".css")):  # shipped = strip-www.awk output
                                want = subprocess.run(["awk", "-v", "mode=" + rel.rsplit(".", 1)[1], "-v", "rel=www/" + os.path.basename(rel),
                                                       "-f", os.path.join(PKG, "strip-www.awk"), src], capture_output=True, check=True).stdout
                            else:
                                with open(src, "rb") as source:
                                    want = source.read()
                            self.assertEqual(body, want, rel)
                            self.assertNotRegex(body, rb"(?i)createMockTransport|mock=1|hn-mock")
                    else:
                        self.assertTrue(m.isdir(), rel)
            self.assertEqual(payload, EXPECTED_PAYLOAD)

    def test_luci_build(self) -> None:
        self._require_sh()
        if not shutil.which("tar") or not shutil.which("gzip"):
            self.skipTest("tar/gzip are required for the IPK build check")

        with tempfile.TemporaryDirectory() as base:
            out_dir = os.path.join(base, "out")
            proc = subprocess.run(
                [SH, BUILD_SCRIPT, out_dir],
                capture_output=True,
                text=True,
                timeout=120,
            )
            self.assertEqual(proc.returncode, 0, proc.stdout + proc.stderr)
            ipk = os.path.join(out_dir, catalog.Asset("opkg", "luci-app-homenet", "all").filename)
            self.assertTrue(os.path.isfile(ipk), proc.stdout)

            with tarfile.open(ipk, "r:gz") as outer:
                names = [member.name for member in outer.getmembers()]
                normalized = [name[2:] if name.startswith("./") else name for name in names]
                self.assertEqual(sorted(normalized), ["control.tar.gz", "data.tar.gz", "debian-binary"])
                self.assertEqual(outer.extractfile("./debian-binary").read(), b"2.0\n")
                control_bytes = outer.extractfile("./control.tar.gz").read()
                data_bytes = outer.extractfile("./data.tar.gz").read()

            with tarfile.open(fileobj=io.BytesIO(control_bytes), mode="r:gz") as control:
                member = control.extractfile("./control")
                self.assertIsNotNone(member)
                control_text = member.read().decode("utf-8")
                # The postinst script reloads rpcd.
                postinst = control.extractfile("./postinst")
                self.assertIsNotNone(postinst)
                postinst_text = postinst.read()
            self.assertIn("Package: luci-app-homenet", control_text)
            self.assertIn("Architecture: all", control_text)
            pin = "Version: " + catalog.native("opkg")
            self.assertEqual([line for line in control_text.splitlines() if line.startswith("Version:")], [pin])
            version = pin.removeprefix("Version: ").rsplit("-", 1)[0]
            core_min = version if "~rc" in version else version.split(".", 1)[0] + ".0.0"
            self.assertEqual([line for line in control_text.splitlines() if line.startswith("Depends:")],
                             [f"Depends: luci-base, rpcd, homenet (>= {core_min})"])
            self.assertIn(b"rpcd reload", postinst_text)

            with tarfile.open(fileobj=io.BytesIO(data_bytes), mode="r:gz") as data:
                payload = []
                links_seen = {}
                for member in data.getmembers():
                    rel = member.name[2:] if member.name.startswith("./") else member.name
                    if member.issym():
                        self.assertNotIn(rel, links_seen)
                        links_seen[rel] = member.linkname
                        continue
                    if not member.isfile():
                        continue
                    payload.append((rel, format(member.mode & 0o777, "04o")))
                    # www/ js are stripped at build time; no shipped
                    # JS keeps a whole-line // comment or an indented line.
                    if rel.startswith("www/") and rel.endswith((".js", ".css")):
                        body = data.extractfile(member).read().decode("utf-8")
                        if rel.endswith(".js"):
                            for line in body.split("\n"):
                                self.assertFalse(line.startswith("//"), rel + ": " + line)
                                self.assertEqual(line, line.strip(), rel)
            self.assertEqual(sorted(payload), sorted(EXPECTED_INSTALL))
            self.assertNotIn(RPCD_ENTRY, links_seen)
            self.assertEqual(links_seen, EXPECTED_LINKS)



    def test_ipk_ships_postinst_and_postrm_0755(self) -> None:
        if not SH or os.name == "nt" or not shutil.which("tar") or not shutil.which("gzip"):
            self.skipTest("sh/tar/gzip required")
        with tempfile.TemporaryDirectory() as base:
            out_dir = os.path.join(base, "out")
            proc = subprocess.run([SH, BUILD_SCRIPT, out_dir], capture_output=True, text=True, timeout=120)
            self.assertEqual(proc.returncode, 0, proc.stdout + proc.stderr)
            (ipk,) = [os.path.join(out_dir, f) for f in os.listdir(out_dir) if f.endswith(".ipk")]
            with tarfile.open(ipk, "r:gz") as outer:
                control_bytes = outer.extractfile("./control.tar.gz").read()
            with tarfile.open(fileobj=io.BytesIO(control_bytes), mode="r:gz") as control:
                names = sorted(m.name for m in control.getmembers() if m.isfile())
                self.assertEqual(names, ["./control", "./postinst", "./postrm", "./prerm"])
                for name in ("postinst", "prerm", "postrm"):
                    member = control.getmember("./" + name)
                    self.assertEqual(member.mode & 0o777, 0o755, name)
                    body = control.extractfile(member).read().decode("utf-8")
                    self.assertEqual(body, _staged_hook(name))
                    self.assertEqual(body, _makefile_define(name))
