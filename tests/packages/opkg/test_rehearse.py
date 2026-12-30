# SPDX-License-Identifier: GPL-3.0-or-later
"""The single-driver exercise must preserve signing and scan the retained job."""
from __future__ import annotations

from pathlib import Path
import unittest

from scripts.packages.opkg.rehearse import LEGACY, select_package_jobs


class PackageJobs(unittest.TestCase):
    workflow = (Path(__file__).resolve().parents[3] / ".github/workflows/validate-packages.yml").read_text()

    def test_keep_native_and_scan_it(self):
        reduced = select_package_jobs(self.workflow)
        self.assertEqual(reduced, self.workflow.split("\n  legacy:\n")[0].rstrip() + "\n")
        self.assertNotRegex(reduced, LEGACY)
        contaminated = self.workflow.replace("  native:\n", "  native:\n    name: opkg\n")
        self.assertRegex(select_package_jobs(contaminated), LEGACY)

    def test_reject_unknown_duplicate_or_missing_jobs_and_lost_checks(self):
        for bad in (self.workflow + "  extra: {}\n", self.workflow + "  native:\n",
                    self.workflow.replace("  installer:", "  renamed:"),
                    self.workflow.replace("HN_APK_TEST_KEY=", ""),
                    self.workflow.replace("tests/packages/apk/rootfs.sh", "")):
            with self.assertRaises(SystemExit):
                select_package_jobs(bad)
