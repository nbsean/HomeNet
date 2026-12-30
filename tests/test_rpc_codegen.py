#!/usr/bin/env python3
# SPDX-License-Identifier: GPL-3.0-or-later
"""Exercise the real CLI in a disposable source tree, without Go or Node."""
from __future__ import annotations

import json
import os
import shutil
import subprocess
import sys
import tempfile
import unittest
from pathlib import Path

ROOT = Path(__file__).resolve().parents[1]
SCRIPT = "scripts/tools/generate-rpc.py"
GO = "internal/surface/rpcd_contract_gen.go"
SERVE = "cmd/homenet-serve/acl-groups.json"


class TestRPCCodegen(unittest.TestCase):
    def setUp(self):
        temp = tempfile.TemporaryDirectory()
        self.addCleanup(temp.cleanup)
        self.root = Path(temp.name)
        self.contracts = self.root / "contracts"
        shutil.copytree(ROOT / "contracts", self.contracts)
        (self.root / SCRIPT).parent.mkdir(parents=True)
        shutil.copyfile(ROOT / SCRIPT, self.root / SCRIPT)
        acl = json.loads((self.contracts / "acl-groups.json").read_bytes())
        self.outputs = [GO, SERVE]
        self.clients = [p["acl_file"] for p in acl["packages"].values()]

    def run_cli(self, mode, *, success=True):
        proc = subprocess.run([sys.executable, "-B", str(self.root / SCRIPT), mode], cwd=self.contracts,
                              capture_output=True, text=True, timeout=15)
        self.assertEqual(proc.returncode == 0, success, proc.stdout + proc.stderr)
        self.assertNotIn("Traceback", proc.stderr)
        return proc

    def test_write_from_empty_tree_is_byte_exact_and_idempotent(self):
        self.run_cli("--write")
        before = {}
        for name in self.outputs:
            path = self.root / name
            self.assertEqual(path.read_bytes(), (ROOT / name).read_bytes(), name)
            before[name] = path.stat().st_mtime_ns
        self.assertIn("DO NOT EDIT", (self.root / GO).read_text(encoding="utf-8"))
        self.run_cli("--check")
        self.assertEqual(self.run_cli("--write").stdout, "")
        self.assertEqual(before, {name: (self.root / name).stat().st_mtime_ns for name in self.outputs})

    def test_isolated_targets(self):
        for target, output in zip(("core", "serve", "luci-app-homenet", "homenet-web"), self.outputs + self.clients):
            folder = self.root / target
            subprocess.run([sys.executable, "-B", self.root / SCRIPT, "--write", "--contracts", self.contracts,
                            "--output-root", folder, "--target", target], check=True)
            self.assertEqual([p for p in folder.rglob("*") if p.is_file()], [folder / output])
            if output in self.clients:
                installed = Path(os.environ["HN_GENERATED_ROOT"]) / output.replace("/root/", "/installed/")
                self.assertEqual(json.loads((folder / output).read_bytes()), json.loads(installed.read_bytes()))
            else:
                self.assertEqual((folder / output).read_bytes(), (ROOT / output).read_bytes())

    def test_check_reports_all_drift_without_repairing(self):
        self.run_cli("--write")
        for name in self.outputs:
            path = self.root / name
            if name == GO:
                path.unlink()
            else:
                path.write_bytes(path.read_bytes().replace(b"\n", b"\r\n"))
        error = self.run_cli("--check", success=False).stderr
        for name in self.outputs:
            self.assertIn(name, error)
        self.assertFalse((self.root / GO).exists())
        self.assertIn(b"\r\n", (self.root / SERVE).read_bytes())
        self.run_cli("--write")
        self.run_cli("--check")

    def test_valid_contract_edits_propagate(self):
        self.run_cli("--write")
        path = self.contracts / "rpc-methods.json"
        doc = json.loads(path.read_bytes())
        doc["methods"]["render_report"]["params"]["sample"] = {"type": "bool", "required": True}
        path.write_text(json.dumps(doc), encoding="utf-8")
        path = self.contracts / "capabilities.schema.json"
        doc = json.loads(path.read_bytes())
        doc["properties"]["sample_feature"] = {"type": "boolean"}
        path.write_text(json.dumps(doc), encoding="utf-8")
        self.assertIn(GO, self.run_cli("--check", success=False).stderr)
        self.run_cli("--write")
        go = (self.root / GO).read_text(encoding="utf-8")
        for literal in ('{"sample", kindBool, true}', '"sample":true', '"sample_feature":true'):
            self.assertIn(literal, go)
        self.run_cli("--check")

    def test_invalid_inputs_rejected_before_any_write(self):
        cases = {
            "acl-groups.json": (
                lambda d: d["groups"]["diag"]["methods"].append("status"),
                lambda d: d["groups"]["read"]["methods"].pop(),
                lambda d: d["groups"]["read"].update(acl_mode="write"),
                lambda d: d["groups"]["admin"]["methods"].append("*"),
                lambda d: d["package_extras"]["homenet-web"]["read"]["ubus"].update(file=["read"]),
                lambda d: d["packages"]["homenet-web"].update(acl_file="../outside.json"),
                lambda d: d["packages"]["homenet-web"]["descriptions"].pop("admin"),
            ),
            "rpc-methods.json": (
                lambda d: d["methods"]["intent_get"].update(write=True),
                lambda d: d["methods"]["secret_set"].update(binding="rotate"),
                lambda d: d["methods"]["task_status"]["params"].clear(),
                lambda d: d["methods"]["intent_get"].update(run="runIntentGet()"),
                lambda d: d["methods"]["secret_set"]["params"]["ref"].update(type="float"),
                lambda d: d["methods"]["secret_set"]["params"]["ref"].update(required=1),
                lambda d: d["methods"]["secret_set"]["params"].update(ubus_rpc_session={"type": "string", "required": False}),
                lambda d: d["public_request"]["variants"][0]["optional"].append("action"),
                lambda d: d["public_request"]["variants"][1]["actions"].append("read"),
            ),
            "capabilities.schema.json": (
                lambda d: d["properties"]["acme"].update(type="string"),
                lambda d: d["properties"].pop("vps_protocols"),
                lambda d: d["properties"]["ca_fingerprint_protocols"].update(type="boolean"),
            ),
            "status.schema.json": (lambda d: d["properties"]["contract_max"].update(const=0),),
        }
        for name, edits in cases.items():
            path = self.contracts / name
            original = path.read_bytes()
            for i, edit in enumerate(edits):
                with self.subTest(source=name, case=i):
                    doc = json.loads(original)
                    edit(doc)
                    path.write_text(json.dumps(doc), encoding="utf-8")
                    error = self.run_cli("--write", success=False).stderr
                    self.assertIn("Invalid RPC contract", error)
                    self.assertFalse(any((self.root / f).exists() for f in self.outputs))
            path.write_bytes(original)

    def test_duplicate_json_key(self):
        path = self.contracts / "rpc-methods.json"
        path.write_bytes(path.read_bytes().replace(b'"required": true', b'"required": false, "required": true', 1))
        self.assertIn("duplicate JSON key required", self.run_cli("--check", success=False).stderr)


if __name__ == "__main__":
    unittest.main()
