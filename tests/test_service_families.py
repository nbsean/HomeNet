# SPDX-License-Identifier: GPL-3.0-or-later
"""Offline release checks with synthetic GeoSiteList messages and no router data."""
from __future__ import annotations

import gzip
import hashlib
import importlib.util
import io
import json
import os
import shutil
import socket
import ssl
import subprocess
import sys
import tempfile
import unittest
from pathlib import Path
from unittest.mock import MagicMock, call, patch

ROOT = Path(__file__).resolve().parents[1]
SPEC = importlib.util.spec_from_file_location("release_version", ROOT / "scripts/release/release-version.py")
release = importlib.util.module_from_spec(SPEC)
SPEC.loader.exec_module(release)


def field(tag, data):
    # All fields in these tiny fixtures fit in one length byte.
    assert len(data) < 128
    return bytes([tag * 8 + 2, len(data)]) + data


def site(name, *domains):
    payload = field(1, name.encode())
    for domain in domains:
        payload += field(2, b"\x08\x02" + field(2, domain.encode()))
    return field(1, payload)


def snapshot(*extra):
    return (site("google", "google.example", "parent.example", "third.example")
            + site("google-gemini", "ai.google.example", *extra)
            + site("category-ads-all", "ads.example"))


def copy_preflight(root):
    for script in ("release/release-version.py", "release/release_docs.py", "release/release_notes.py",
                   "ci/size_limits.py", "release/audit-release.py", "release/release-metrics.py",
                   "release/prepare.py", "release/frontend.py", "packages/bundles.py"):
        (root / "scripts" / script).parent.mkdir(parents=True, exist_ok=True)
        shutil.copyfile(ROOT / "scripts" / script, root / "scripts" / script)


class Preflight(unittest.TestCase):
    def test_release_python_minimum(self):
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            copy_preflight(root)
            release.verify_release_python(root)
            path = root / "scripts/release/release_notes.py"
            path.write_text("x: str | None = None\n")
            with self.assertRaisesRegex(SystemExit, "annotations import in release_notes"):
                release.verify_release_python(root)
            path.write_text("from __future__ import annotations\nmatch x:\n    case _: pass\n")
            with self.assertRaisesRegex(SystemExit, "3.9 syntax"):
                release.verify_release_python(root)

    def test_only_transient_fetches_retry(self):
        def failure(code, headers):
            return release.urllib.error.HTTPError("https://example.org", code, "test", headers, None)
        with patch.object(release.time, "sleep") as delay:
            with patch.object(release.urllib.request, "urlopen", side_effect=[
                    failure(429, {"Retry-After": "3"}), io.BytesIO(b"verified later")]):
                self.assertEqual(release.fetch("https://example.org"), b"verified later")
                delay.assert_called_once_with(3)
            for status, headers, kind in [(403, {}, release.urllib.error.HTTPError),
                                          (403, {"X-RateLimit-Remaining": "0", "Retry-After": "90"}, SystemExit)]:
                with patch.object(release.urllib.request, "urlopen", side_effect=failure(status, headers)) as http:
                    with self.assertRaises(kind):
                        release.fetch("https://example.org")
                    self.assertEqual(http.call_count, 1)

    def test_fetch_retries_only_temporary_dns_and_tls_eof(self):
        url = "https://example.invalid/rules"
        temporary = socket.gaierror(socket.EAI_AGAIN, "try again")
        eof = ssl.SSLEOFError("unexpected EOF")
        interrupted = MagicMock()
        interrupted.__enter__.return_value.read.side_effect = eof
        for errors in ([release.urllib.error.URLError(temporary), interrupted],
                       [release.urllib.error.URLError(eof), temporary]):
            with self.subTest(errors=errors), patch.object(release.time, "sleep") as delay, \
                    patch.object(release.urllib.request, "urlopen", side_effect=[*errors, io.BytesIO(b"ok")]) as http:
                self.assertEqual(release.fetch(url), b"ok")
                self.assertEqual(delay.call_args_list, [call(2), call(4)])
                request = http.call_args.args[0]
                self.assertEqual(request.full_url, url)
                self.assertEqual(http.call_args_list, [call(request, timeout=30)] * 3)

    def test_fetch_shares_one_budget_and_identifies_the_provider(self):
        first = io.BytesIO(b"first.example\n+.second.example\n")
        errors = [release.urllib.error.HTTPError("https://example.invalid", 503, "test", {}, None),
                  socket.gaierror(socket.EAI_AGAIN, "try again"),
                  release.urllib.error.URLError(ssl.SSLEOFError("private"))]
        with patch.object(release.time, "sleep") as delay, \
                patch.object(release.urllib.request, "urlopen", side_effect=[first, *errors]) as http:
            with self.assertRaisesRegex(SystemExit, "sk_download_extra.*SSLEOFError") as error:
                release.verify_business_sources()
            self.assertNotIn("private", str(error.exception))
            self.assertEqual(delay.call_args_list, [call(2), call(4)])
            self.assertEqual(http.call_count, 4)

    def test_fetch_permanent_failures_do_not_retry_or_disclose_the_url(self):
        url = "https://private:private@example.invalid/private?key=private"
        for failure, text in [(socket.gaierror(11001, "private"), "DNS.*11001"),
                              (ssl.SSLCertVerificationError("private"), "SSLCertVerificationError"),
                              (ssl.SSLError("unexpected EOF private"), "SSLError"),
                              (ConnectionRefusedError("private"), "ConnectionRefusedError")]:
            wrapped = release.urllib.error.URLError(failure)
            with self.subTest(failure=failure), patch.object(release.time, "sleep") as delay, \
                    patch.object(release.urllib.request, "urlopen", side_effect=wrapped) as http:
                with self.assertRaisesRegex(SystemExit, "example.invalid.*" + text) as error:
                    release.fetch(url)
                self.assertNotIn("private", str(error.exception))
                self.assertEqual(http.call_count, 1)
                delay.assert_not_called()

    def test_fetch_does_not_retry_invalid_rules_or_digest(self):
        with patch.object(release.time, "sleep") as delay, \
                patch.object(release.urllib.request, "urlopen", return_value=io.BytesIO(b"<html>")) as http:
            with self.assertRaisesRegex(SystemExit, "Invalid domain entry"):
                release.verify_business_sources()
            self.assertEqual(http.call_count, 1)
            http.return_value = io.BytesIO(b"wrong digest")
            with patch.object(release, "catalog", return_value=(ROOT / release.NAMES).read_bytes()), \
                    self.assertRaisesRegex(SystemExit, "Service input SHA-256 mismatch"):
                release.service_inputs(False)
            self.assertEqual(http.call_count, 2)
            delay.assert_not_called()


class AssetNotices(unittest.TestCase):
    def test_packaged_asset_notices_match_release(self):
        notices = (ROOT / "THIRD_PARTY_NOTICES.md").read_bytes()
        heading = b"## Service selector assets"
        self.assertEqual(notices.count(heading), 1)
        self.assertEqual((release.prepare.web_root(ROOT) / "homenet-web/installed/usr/share/doc/homenet-web/NOTICE.md").read_bytes(),
                         notices[notices.index(heading):])


class ServiceRelease(unittest.TestCase):
    def setUp(self):
        tmp = tempfile.TemporaryDirectory()
        self.addCleanup(tmp.cleanup)
        self.root = Path(tmp.name)
        copy_preflight(self.root)
        for name in ("scripts/release/service-families.cjs", release.LOCK, "internal/compiler/business.go", "internal/compiler/tables.go"):
            (self.root / name).parent.mkdir(parents=True, exist_ok=True)
            shutil.copyfile(ROOT / name, self.root / name)
        self.table = self.root / release.FAMILIES
        self.table.parent.mkdir(parents=True)
        (self.table.parent / "service_names.txt").write_bytes(b"google\ngoogle-gemini\n")
        (self.root / "VERSION").write_bytes(b"4.0.5\n")
        self.lock = self.root / release.LOCK
        self.commit = "1" * 40
        self.data = snapshot()
        self.snapshots = {}
        self.names = ["google", "google-gemini"]
        self.mismatch = False
        shutil.copytree(ROOT / "vps/node-manager", self.root / "vps/node-manager")
        shutil.copyfile(ROOT / "vps/caddy.lock.json", self.root / "vps/caddy.lock.json")
        shutil.copyfile(ROOT / "vps/acme-renew.sh", self.root / "vps/acme-renew.sh")
        web = self.root / release.ROUTES
        self.stage = Path(self.enterContext(tempfile.TemporaryDirectory()))
        self.enterContext(patch.dict(os.environ, HN_GENERATED_ROOT=str(self.stage)))
        self.enterContext(patch.object(release.prepare, "installers", return_value={}))
        (self.stage / "vps").mkdir()
        (self.stage / release.prepare.MANAGER).write_bytes(release.prepare.render_manager(self.root))
        web.write_text('[["test", "google google-gemini"]]')
        self.enterContext(patch.object(release.prepare, "web_root", return_value=self.stage))
        self.validation = self.enterContext(patch.object(release, "verify_business_sources", wraps=release.verify_business_sources))
        self.enterContext(patch.object(release, "ROOT", self.root))
        self.enterContext(patch.object(release, "targets", return_value=[]))
        self.enterContext(patch.object(release, "documentation", return_value={}))
        self.enterContext(patch.object(release, "fetch", side_effect=self.fetch))

    def fetch(self, url, source=None):
        if url.startswith("https://ruleset.skk.moe/Clash/"):
            if "/non_ip/" in url:
                return b"DOMAIN,first.example\nDOMAIN-SUFFIX,second.example\n"
            return b"first.example\n+.second.example\n"
        if url.endswith("/steam@cn.mrs"):
            return bytes.fromhex("28b52ffd") + bytes(24)

        if "/commits/" in url:
            version = "other" if self.mismatch and url.endswith("/meta") else "same"
            return json.dumps({"sha": self.commit, "commit": {"message": version}}).encode()
        if "/git/trees/" in url:
            rows = [{"path": k, "type": "tree", "sha": self.commit} for k in ("geo", "geosite")]
            rows.extend({"path": k + ".mrs", "type": "blob"}
                        for k in self.names + ["cn", "category-ads-all", "google@cn"])
            return json.dumps({"tree": rows, "truncated": False}).encode()
        self.assertTrue(url.endswith("/geosite.dat"))
        requested = url.split("/")[-2]
        if requested != self.commit:
            return self.snapshots[requested]
        self.snapshots.setdefault(requested, self.data)
        return self.data

    def invoke(self, *flags):
        with patch.object(sys, "argv", ["release-version.py", *map(str, flags)]):
            release.main()

    def test_arm64_warning_written_with_service_snapshot(self):
        limits = self.root / release.LIMITS
        limits.parent.mkdir(parents=True, exist_ok=True)
        limits.write_text("# v4.0.4 shipped 99 B. Update the baseline only at release.\n"
                          "WARN_FREE_BYTES=32\nGO_BIN_WARN_ARM64=101\nGO_BIN_HARD=200\n"
                          "GO_BIN_WARN_AMD64=120\nKEEPER_WARN_BYTES=110\n"
                          "WWW_SOURCE_CAP=85\nWWW_SHIPPED_CAP=80\n")
        (self.root / ".git").mkdir()
        run = subprocess.check_output

        def command(args, **kwargs):
            if args[-1] == "--base-tag":
                return "v4.0.4\n"
            return run(args, **kwargs)

        with patch.object(subprocess, "check_output", side_effect=command):
            self.invoke("--write")
            self.assertIn("GO_BIN_WARN_ARM64=131\nGO_BIN_HARD=200", limits.read_text())
            os.utime(limits, (1700000000, 1700000000))
            self.invoke("--write")
            self.assertEqual(limits.stat().st_mtime, 1700000000)
        with self.assertRaisesRegex(SystemExit, "roll back"):
            release.arm64_limits(limits.read_text(), "v4.0.2")
        with patch.object(release, "fetch", return_value=b"bad"):
            with self.assertRaisesRegex(SystemExit, "checksum"):
                release.arm64_limits(limits.read_text(), "v4.0.5")

    def test_manager_rebuild_changes_only_when_needed(self):
        self.invoke("--write")
        script = self.stage / "vps/node-manager.sh"
        os.utime(script, (1700000000, 1700000000))
        self.invoke("--write")
        self.assertEqual(script.stat().st_mtime, 1700000000)
        section = self.root / "vps/node-manager/exports.py"
        with section.open("ab") as f:
            f.write(b"# test assembly\n")
        with self.assertRaisesRegex(ValueError, "vps/node-manager.sh"):
            self.invoke()
        self.assertNotIn(b"# test assembly", script.read_bytes())
        self.assertFalse((self.root / "vps/node-manager.sh").exists())

    def test_public_preview_is_local_and_keeps_previous_report_on_error(self):
        self.invoke("--write")
        targets = [self.lock, self.table, self.root / release.NAMES, self.root / release.ROUTES]
        prior = [p.read_bytes() for p in targets]
        path = self.root / "preview.json"
        self.invoke("--service-preview", path)
        self.assertEqual(json.loads(path.read_bytes())["changes"], [])
        self.commit = "2" * 40
        self.data = snapshot("extra.google.example")
        self.invoke("--service-preview", path)
        report = json.loads(path.read_bytes())
        self.assertEqual(report["version"], 2)
        self.assertEqual(report["before"], json.loads(prior[0])["source_sha256"])
        self.assertEqual(report["after"], release.digest(self.data))
        self.assertEqual(report["changes"][1]["added"], {"count": 1, "examples": [".extra.google.example"]})
        self.invoke("--service-preview", path, "--services", "google-gemini")
        saved = path.read_bytes()
        self.assertEqual([r["id"] for r in json.loads(saved)["changes"]], ["google-gemini"])
        os.utime(path, (1700000000, 1700000000))
        self.invoke("--service-preview", path, "--services", "google-gemini")
        self.assertEqual(path.stat().st_mtime, 1700000000)
        for flags in [("--services", "missing"), ("--services", "google", "google"),
                      ("--write",), ("--check-services",)]:
            with self.assertRaises(SystemExit):
                self.invoke("--service-preview", path, *flags)
        self.snapshots["1" * 40] = b"damaged"
        with self.assertRaisesRegex(SystemExit, "Base service input SHA-256 mismatch"):
            self.invoke("--service-preview", path)
        self.assertEqual(path.read_bytes(), saved)
        self.assertEqual(prior, [p.read_bytes() for p in targets])

    def test_public_preview_refuses_other_files(self):
        for name in ("unrelated.json", "example.dat"):
            path = self.root / name
            path.write_bytes(b"{}")
            with self.assertRaises(SystemExit):
                self.invoke("--service-preview", path)
            self.assertEqual(path.read_bytes(), b"{}")

    def test_service_summary_at_write_and_pr_replay(self):
        self.invoke("--write")
        base, summary = self.root / "base", self.root / "summary.md"
        for name in (release.LOCK, release.NAMES):
            (base / name).parent.mkdir(parents=True, exist_ok=True)
            shutil.copyfile(self.root / name, base / name)
        old_lock = self.lock.read_bytes()
        self.commit = "2" * 40
        self.data = snapshot("extra.google.example")
        self.invoke("--write", "--service-summary", summary)
        self.assertEqual(old_lock, self.lock.read_bytes())
        self.assertIn("未更新锁定快照", summary.read_text(encoding="utf-8"))
        self.commit = "3" * 40
        self.data = snapshot("outside.example")
        (self.root / "VERSION").write_text("4.0.6\n")
        self.invoke("--write", "--service-summary", summary)
        text = summary.read_text(encoding="utf-8")
        self.assertIn("本次锁定", text)
        self.assertIn("| google-gemini | 1 | 0 |", text)
        self.assertNotIn(".example", text)
        self.assertNotIn("| google |", text)
        os.utime(summary, (1700000000, 1700000000))
        self.invoke("--check-services", "--service-base", base, "--service-summary", summary)
        self.assertEqual(summary.stat().st_mtime, 1700000000)
        self.invoke("--write", "--service-summary", summary)
        self.assertEqual(summary.stat().st_mtime, 1700000000)
        unchanged = self.root / "unchanged.md"
        self.invoke("--check-services", "--service-base", self.root, "--service-summary", unchanged)
        self.assertFalse(unchanged.exists())
        with self.assertRaisesRegex(SystemExit, "Removed service"):
            release.service_summary(base, b"google\n", snapshot(), True)
        self.snapshots["1" * 40] = b"corrupt"
        with self.assertRaisesRegex(SystemExit, "Base service input SHA-256"):
            self.invoke("--check-services", "--service-base", base, "--service-summary", summary)
        self.assertEqual(summary.stat().st_mtime, 1700000000)

    def test_service_summary_no_changes_or_failed_upgrade(self):
        self.invoke("--write")
        saved = self.table.read_bytes(), self.lock.read_bytes()
        report = self.root / "summary.md"
        self.commit = "2" * 40
        self.data = snapshot() + site("unrelated", "other.invalid")
        self.invoke("--write", "--service-summary", report)
        self.assertFalse(report.exists())
        self.commit = "3" * 40
        self.data = snapshot("outside.example")
        report.write_text("existing file")
        with self.assertRaisesRegex(SystemExit, "Refusing"):
            self.invoke("--write", "--service-summary", report)
        self.assertEqual(report.read_text(), "existing file")
        self.assertEqual(saved, (self.table.read_bytes(), self.lock.read_bytes()))
        self.validation.side_effect = RuntimeError("validation failed")
        with self.assertRaisesRegex(RuntimeError, "validation failed"):
            self.invoke("--write", "--service-summary", report)
        self.assertEqual(report.read_text(), "existing file")

    def test_business_catalog_only_accepts_the_complete_compiler_table(self):
        path = self.root / "internal/compiler/business.go"
        source = path.read_text(encoding="utf-8")
        row = '\t{"sk_reject", "domain", "domainset/reject"},\n'
        self.assertIn(row, source)
        with patch.object(release, "fetch", side_effect=self.fetch) as fetch:
            release.verify_business_sources()
            self.assertEqual(fetch.call_count, 6)  # Five Sukka lists and Steam China.
        for label, bad in {
            "missing": source.replace(row, ""),
            "duplicate": source.replace(row, row + row),
            "unknown": source.replace(row, row.replace("sk_reject", "sk_other")),
            "unparsed": source.replace(row, row + "\tunexpectedProvider,\n"),
            "outside table": source.replace(row, "") + row,
            "duplicate table": source + "\nvar sukka = providerTable{\n" + row + "}\n",
            "wrong base": source.replace("ruleset.skk.moe", "example.invalid"),
        }.items():
            with self.subTest(label=label), patch.object(release, "fetch") as fetch:
                path.write_text(bad, encoding="utf-8")
                with self.assertRaisesRegex(SystemExit, "Review business provider catalog"):
                    release.verify_business_sources()
                fetch.assert_not_called()

    def test_business_sources_reject_unsafe_or_empty_input(self):
        self.invoke("--write")
        before = self.table.read_bytes(), self.lock.read_bytes()
        for data in (b"IP-CIDR,192.0.2.0/24", b"# empty", b"<html>"):
            with patch.object(release, "fetch", return_value=data), self.assertRaises(SystemExit):
                release.verify_business_sources()
        self.assertEqual(before, (self.table.read_bytes(), self.lock.read_bytes()))

    def test_catalog_changes_are_coordinated(self):
        self.invoke("--write")
        self.commit = "2" * 40
        self.names.append("example")
        self.data += site("example", "example.org")
        self.invoke("--write")
        self.invoke("--check-services")
        self.assertIn(["新增服务", "example"], json.loads((self.root / release.ROUTES).read_bytes()))
        self.assertEqual((self.root / release.REVISION).read_text().strip(), self.commit)
        self.commit = "3" * 40
        self.mismatch = True
        with self.assertRaisesRegex(SystemExit, "builds differ"):
            self.invoke("--write")
        self.mismatch = False
        self.names.pop()
        with self.assertRaisesRegex(SystemExit, "Removed service"):
            self.invoke("--write")
        self.assertIn("example", (self.root / release.NAMES).read_text())

    def test_preview_removed_service_without_mutating_inputs(self):
        self.invoke("--write")
        inputs = [self.lock, self.table, *(self.root / name for name in (
            release.NAMES, release.REVISION, release.ROUTES, release.CATALOG))]
        before = [f.read_bytes() for f in inputs]
        self.commit = "2" * 40
        self.names = ["google", "replacement"]
        self.data = (site("google", "google.example", "parent.example", "third.example")
                     + site("replacement", "ai.google.example") + site("category-ads-all", "ads.example"))
        report = self.root / "impact.json"
        def preview(*extra):
            with patch.object(sys, "argv", ["release-version.py", "--rule-impact", str(report), *extra]):
                release.main()
        preview()
        data = json.loads(report.read_bytes())
        self.assertEqual(data["removed"], ["google-gemini"])
        self.assertEqual(data["added"], ["replacement"])
        self.assertEqual(data["related"], ["google", "google-gemini", "replacement"])
        stamp = report.stat().st_mtime_ns
        preview()
        self.assertEqual(report.stat().st_mtime_ns, stamp)
        with self.assertRaisesRegex(SystemExit, "Removed service"):
            preview("--write")
        self.mismatch = True
        with self.assertRaisesRegex(SystemExit, "builds differ"):
            preview()
        self.assertEqual([f.read_bytes() for f in inputs], before)
        self.assertEqual(report.stat().st_mtime_ns, stamp)

    def test_selected_domain_deltas_are_local_and_bounded(self):
        old, new = self.root / "base.dat", self.root / "candidate.dat"
        old.write_bytes(snapshot("old.example"))
        new.write_bytes(snapshot(*(chr(97+i) for i in range(11))))
        args = ["node", "scripts/release/service-families.cjs", str(old), "--domain-diff",
                release.NAMES, str(new), "google-gemini"]
        result = json.loads(subprocess.check_output(args, cwd=self.root))
        self.assertEqual(result["version"], 2)
        self.assertEqual(result["before"], hashlib.sha256(old.read_bytes()).hexdigest())
        row, = result["changes"]
        self.assertEqual(row["added"]["count"], 11)
        self.assertEqual(len(row["added"]["examples"]), 10)
        self.assertEqual(row["removed"], {"examples": [".old.example"], "count": 1})
        out = self.root / "delta.json"
        export = args[:-1] + ["--out", str(out), args[-1]]
        subprocess.check_call(export, cwd=self.root)
        self.assertEqual(json.loads(out.read_bytes()), result)
        stamp = out.stat().st_mtime_ns
        subprocess.check_call(export, cwd=self.root)
        self.assertEqual(out.stat().st_mtime_ns, stamp)
        self.assertNotEqual(subprocess.run(export + [args[-1]], cwd=self.root, capture_output=True).returncode, 0)
        new.write_bytes(snapshot("new.example") + site("google", "bad.example"))
        self.assertNotEqual(subprocess.run(export, cwd=self.root, capture_output=True).returncode, 0)
        new.write_bytes(site("google", "missing.example"))
        self.assertNotEqual(subprocess.run(export, cwd=self.root, capture_output=True).returncode, 0)
        self.assertEqual(json.loads(out.read_bytes()), result)
        new.write_bytes(old.read_bytes())
        subprocess.check_call(export, cwd=self.root)
        self.assertEqual(json.loads(out.read_bytes())["changes"][0]["removed"]["count"], 0)
        out.write_text("{}")
        self.assertNotEqual(subprocess.run(export, cwd=self.root, capture_output=True).returncode, 0)
        self.assertEqual(out.read_text(), "{}")
        self.assertFalse(self.table.exists())
        new.write_bytes(b"bad")
        self.assertNotEqual(subprocess.run(args, cwd=self.root, capture_output=True).returncode, 0)

    def test_rule_impact_is_read_only(self):
        self.invoke("--write")
        self.commit = "2" * 40
        self.names.append("example")
        self.data = snapshot("outside.example") + site("example","example.org")
        files = [self.table,self.lock,self.root / release.NAMES, self.root / release.ROUTES]
        before = [p.read_bytes() for p in files]
        out = self.root / "rules.json"
        with patch.object(sys, "argv", ["release-version.py", "--rule-impact", str(out)]):
            release.main()
        result = json.loads(out.read_bytes())
        self.assertIn("example", result["added"])
        self.assertIn("google-gemini", result["related"])
        affected = release.rule_impact((self.root / release.NAMES).read_bytes(),
                                       self.table.read_bytes() + b"\n!google @ads @domestic\n")
        self.assertEqual(affected["related"], ["@ads", "@domestic", "google"])
        self.assertEqual(before, [p.read_bytes() for p in files])

    def test_catalog_matches_both_sources_and_is_not_rewritten(self):
        self.invoke("--write")
        packed = self.root / release.CATALOG
        expected = (self.root / release.NAMES).read_bytes() + b"\0" + self.table.read_bytes()
        self.assertEqual(gzip.decompress(packed.read_bytes()), expected)
        stamp = packed.stat().st_mtime_ns
        self.invoke("--write")
        self.assertEqual(stamp, packed.stat().st_mtime_ns)
        packed.write_bytes(b"bad")
        with self.assertRaisesRegex(SystemExit, "service_catalog.gz"):
            self.invoke("--check-services")
        self.assertEqual(packed.read_bytes(), b"bad")
        for bad in (b"", b"x\0y", b"a" * 65536):
            with self.assertRaises(ValueError):
                release.pack_catalog(bad, b"x")

    def test_refresh_and_replay(self):
        self.invoke("--write")
        self.assertIn("google google-gemini\n", self.table.read_text())
        self.invoke("--check-services")
        before = self.lock.read_bytes()
        self.commit = "2" * 40
        self.data = snapshot("other.google.example")
        for path in (self.table, self.lock):
            os.utime(path, (1700000000, 1700000000))
        self.invoke("--write")
        for path in (self.table, self.lock):
            self.assertEqual(path.stat().st_mtime, 1700000000)
        self.assertEqual(before, self.lock.read_bytes())
        self.commit = "3" * 40
        self.data = snapshot("outside.example")
        self.invoke("--write")
        self.assertNotIn("google google-gemini", self.table.read_text())
        self.assertNotEqual(before, self.lock.read_bytes())
        self.invoke("--check-services")
        self.table.write_bytes(b"stale\n")
        with self.assertRaisesRegex(SystemExit, "service_families.txt"):
            self.invoke("--check-services")
        self.assertEqual(self.table.read_bytes(), b"stale\n")

    def test_invalid_input_and_validation_failure_leave_files_untouched(self):
        self.invoke("--write")
        files = [self.table, self.lock, self.root / release.ROUTES]
        before = [p.read_bytes() for p in files]
        self.data = b"bad"
        with self.assertRaisesRegex(SystemExit, "SHA-256"):
            self.invoke("--check-services")
        self.commit = "4" * 40
        self.data = site("google", "google.example")
        with self.assertRaises(subprocess.CalledProcessError):
            self.invoke("--write")
        self.data = snapshot("outside.example")
        self.validation.side_effect = RuntimeError("validation failed")
        with self.assertRaisesRegex(RuntimeError, "validation failed"):
            self.invoke("--write")
        self.assertEqual(before, [p.read_bytes() for p in files])
