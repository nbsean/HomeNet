# SPDX-License-Identifier: GPL-3.0-or-later
"""Read-only VPS transport diagnostics on synthetic counters."""
from __future__ import annotations
from pathlib import Path
import tempfile
import unittest
from unittest.mock import patch

from scripts.qa.readonly import vps_transport_check as health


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
