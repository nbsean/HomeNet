# SPDX-License-Identifier: GPL-3.0-or-later
"""Offline build and read-only transport checks. No device, service or client settings."""
from __future__ import annotations

from contextlib import redirect_stderr, redirect_stdout
import io
import json
import os
from pathlib import Path
import sys
import tempfile
import unittest
from unittest.mock import patch

sys.path.insert(0, str(Path(__file__).resolve().parents[1]))
from scripts.tools import offline_mrs as mrs
from scripts.qa.readonly import vps_transport_check as health


class OfflineMrs(unittest.TestCase):
    def test_provider_only(self):
        for raw in (b"bad.test.\n", b".ambiguous.test", b"#disabled.test", b"*.bad.*.test",
                    b"DOMAIN,example.test,REJECT", b"IP-CIDR,192.0.2.0/24,DIRECT,no-resolve",
                    b"api.test\n\nother.test", b"api.test\nAPI.test", b"user@host.test", b"/.*\\.test/",
                    b"192.0.2.1", b"a.test\rb.test", b"x" * 64 + b".test"):
            with self.subTest(raw=raw), self.assertRaises(ValueError):
                mrs.canonical("domain", raw)
        with self.assertRaises(ValueError):
            mrs.canonical("classical", b"DOMAIN,app.test")
        for raw in (b"10.0.0.1/24", b"10.0.0.1", b"::1/128,no-resolve", b"10.1.0.0/255.255.0.0"):
            with self.subTest(raw=raw), self.assertRaises(ValueError):
                mrs.canonical("ipcidr", raw)

    def test_normalization_preserves_distinctions(self):
        count, norm = mrs.canonical("domain", b"EXAMPLE.test\r\n+.suffix.test\r\n*.one.test\r\n")
        self.assertEqual(count, 3)
        self.assertEqual(norm, b"*.one.test\n+.suffix.test\nexample.test\n")
        self.assertNotEqual(mrs.canonical("domain", b"+.suffix.test")[1],
                            mrs.canonical("domain", b"*.suffix.test")[1])
        _, nets = mrs.canonical("ipcidr", b"192.0.2.0/25\n192.0.2.128/25\n192.0.2.3/32\n2001:db8::/32\n")
        self.assertEqual(nets, b"192.0.2.0/24\n2001:db8::/32\n")

    def test_gates(self):
        self.assertFalse(mrs.eligible(256, 1 << 20))
        self.assertFalse(mrs.eligible(9999, (256 << 10) - 1))
        self.assertTrue(mrs.eligible(10000, 120000))
        self.assertTrue(mrs.eligible(9000, 256 << 10))
        self.assertTrue(mrs.smaller(40960, 24576))
        self.assertFalse(mrs.smaller(40960, 24577))
        self.assertFalse(mrs.smaller(10000, 5500))
        with patch.object(mrs, "convert", side_effect=AssertionError):
            report, candidate = mrs.screen(b"example.test\n", "domain", None, "")
        self.assertEqual(report["decision"], "keep_text")
        self.assertIsNone(candidate)

    @unittest.skipUnless(sys.platform.startswith("linux"), "Linux converter sandbox")
    def test_cli_receipt_and_no_overwrite(self):
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            tool, src, dest = root / "tool", root / "source", root / "review"
            data = b"".join(f"d{i}.test\n".encode() for i in range(10000))
            src.write_bytes(data)
            # Synthetic converter, only for testing the CLI transaction.
            tool.write_bytes(b'#!/bin/sh\nif [ "$3" = text ]; then cp "$4" orig; '
                             b'printf "\\050\\265\\057\\375fixture-opaque" > "$5"; else cp orig "$5"; fi\n')
            argv = ["test", "--source", str(src), "--behavior", "domain", "--tool", str(tool),
                    "--tool-sha256", mrs.digest(tool.read_bytes()), "--out", str(dest)]
            with patch.object(sys, "argv", argv), redirect_stdout(io.StringIO()), redirect_stderr(io.StringIO()):
                mrs.main()
                receipt = json.loads((dest / "report.json").read_text())
                self.assertEqual(receipt["decision"], "review_mrs")
                self.assertEqual(receipt["mrs_sha256"], mrs.digest((dest / "provider.mrs").read_bytes()))
                self.assertEqual((dest / "source.txt").read_bytes(), data)
                self.assertEqual(os.stat(dest).st_mode & 0o077, 0)
                with self.assertRaises(SystemExit):
                    mrs.main()
                self.assertEqual((dest / "source.txt").read_bytes(), data)
                self.assertEqual(src.read_bytes(), data)

    def test_mismatch_and_inadequate_savings(self):
        data = b"".join(f"d{i}.test\n".encode() for i in range(10000))
        with tempfile.TemporaryDirectory() as tmp:
            tool = Path(tmp) / "tool"
            tool.write_bytes(b"not executable")
            expected = mrs.digest(tool.read_bytes())
            with self.assertRaises(ValueError):
                mrs.screen(data, "domain", tool, "0" * 64)
            mrs_bytes = b"\x28\xb5\x2f\xfd" + b"x" * len(data)
            with patch.object(mrs, "convert", side_effect=[mrs_bytes, b"other.test\n"]), self.assertRaises(ValueError):
                mrs.screen(data, "domain", tool, expected)
            with patch.object(mrs, "convert", side_effect=[mrs_bytes, data]):
                report, candidate = mrs.screen(data, "domain", tool, expected)
            self.assertEqual(report["reason"], "size")
            self.assertIsNone(candidate)

    @unittest.skipUnless(os.name == "posix", "Linux local file checks")
    def test_local_inputs_disallow_links_and_oversize(self):
        with tempfile.TemporaryDirectory() as tmp:
            src, alias = Path(tmp) / "original", Path(tmp) / "link"
            src.write_bytes(b"abc")
            alias.symlink_to(src)
            with self.assertRaises(ValueError):
                mrs.read_local(alias, 10)
            with self.assertRaises(ValueError):
                mrs.read_local(src, 2)


class TransportHealth(unittest.TestCase):
    def test_unknown_and_high_limits(self):
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            limits = root / "sys/net/core"
            limits.mkdir(parents=True)
            (limits / "rmem_max").write_text("4194304")
            (limits / "wmem_max").write_text("16777216")
            with patch.object(health, "udp_errors", side_effect=[
                    {"RcvbufErrors": 10, "SndbufErrors": 10}, {"RcvbufErrors": 8, "SndbufErrors": 14}]):
                result = health.report(root, 0)
            self.assertEqual(result["wmem_max"], {"status": "sufficient", "bytes": 16777216})
            self.assertEqual(result["rmem_max"]["status"], "below")
            self.assertEqual(result["tcp_default"], "unknown")
            self.assertEqual(result["RcvbufErrors_delta"], "unknown")
            self.assertEqual(result["SndbufErrors_delta"], 4)
            self.assertEqual((limits / "wmem_max").read_text(), "16777216")
        with patch.object(health.subprocess, "run", side_effect=AssertionError):
            self.assertEqual(health.qdisc("--help"), "unknown")

    def test_qdisc_reports_only_kind(self):
        with patch.object(health.shutil, "which", return_value="/usr/bin/tc"), patch.object(health.subprocess, "run") as call:
            call.return_value.stdout = b'[{"kind":"mq","extra":42},{"kind":"fq"}]'
            self.assertEqual(health.qdisc("eth0"), ["fq", "mq"])
            self.assertEqual(call.call_args.args[0], ["/usr/bin/tc", "-j", "qdisc", "show", "dev", "eth0"])
