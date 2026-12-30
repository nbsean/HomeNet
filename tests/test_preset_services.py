# SPDX-License-Identifier: GPL-3.0-or-later
"""Compare the catalog contracts at repository level, outside either package."""
from __future__ import annotations

import gzip
import json
import re
import subprocess
import unittest
from pathlib import Path

from helpers import homenet_bin


ROOT = Path(__file__).resolve().parents[1]


class TestServicePresets(unittest.TestCase):
    def test_preview_suppresses_every_implicit_planner_owner(self):
        go = (ROOT / "internal/compiler/business_plan.go").read_text(encoding="utf-8")
        table = go.split("var presetServices =", 1)[1].split("\n}", 1)[0]
        rows = re.findall(r'\{"([^"]+)",\s*"([^"]+)",\s*"([^"]+)"\}', table)
        self.assertEqual(len(rows), 9)
        go = (ROOT / "internal/intent/services.go").read_text(encoding="utf-8")
        table = go.split("var serviceDefaults =", 1)[1].split("\n}", 1)[0]
        base = dict(re.findall(r'\{"([^"]+)",\s*"([^"]+)"\}', table))
        extras = go.split("var businessServices =", 1)[1].split("\n}", 1)[0]
        parts = dict(re.findall(r'"([^"]+)":\s*"([^"]+)"', extras))
        self.assertTrue(base and parts)
        groups = json.loads((ROOT / "internal/intent/services.json").read_text(encoding="utf-8"))
        catalog = {key for _, ids in groups for key in ids.split()}
        raw = gzip.decompress((ROOT / "internal/intent/service_catalog.gz").read_bytes())
        self.assertEqual(catalog, set(raw.split(b"\0", 1)[0].decode().splitlines()))

        # Exercise the public service_rules input for both compiler presets.
        # Source-level UI tests run in HomeNet-web.
        for index, preset in enumerate(("balanced", "dedicated"), 1):
            routes = {row[0]: row[index] for row in rows}
            self.assertLessEqual(set(base) | set(parts) | set(routes), catalog)
            for profile in ("standard", "minimal"):
                for choice in ("default", "override", "off"):
                    with self.subTest(preset=preset, profile=profile, choice=choice):
                        plan = dict(business=True, target="DIRECT", parent="google", profile=profile,
                                    routes={**routes, "google": "DIRECT"}, pools=[])
                        if choice == "override":
                            plan["routes"]["youtube"] = "DIRECT"
                        if choice == "off":
                            plan["disabled"] = {"youtube": True}
                        result = subprocess.run(
                            [homenet_bin.go_binary(), "__rpcd", "call", "service_rules"],
                            input=json.dumps({"plan": plan}), capture_output=True, text=True,
                            check=True, timeout=10,
                        )
                        answer = json.loads(result.stdout)
                        self.assertTrue(answer["ok"])
                        take = profile == "standard" and choice == "default"
                        self.assertEqual(answer["conflicts"], {"youtube": "google"} if take else {})
                        self.assertEqual(answer["take"], {"youtube": "DIRECT"} if take else {})


if __name__ == "__main__":
    unittest.main()
