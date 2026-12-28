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
ROUTES = ROOT / "homenet-web" / "assets" / "routes"


class TestServicePresets(unittest.TestCase):
    def test_compiler_columns_match_web(self):
        go = (ROOT / "internal/compiler/business_plan.go").read_text(encoding="utf-8")
        web = (ROUTES / "sources.js").read_text(encoding="utf-8")
        table = go.split("var presetServices =", 1)[1].split("\n}", 1)[0]
        rows = re.findall(r'\{"([^"]+)",\s*"([^"]+)",\s*"([^"]+)"\}', table)
        literal = web.split("const presetServices =", 1)[1].split("};", 1)[0]
        columns = re.findall(r"(\w+):\s*\['([^']+)',\s*'([^']+)'\]", literal)
        self.assertTrue(rows)
        self.assertEqual(columns, rows)

    def test_preview_suppresses_every_implicit_planner_owner(self):
        # Execute the production view and planner. Do not derive assignments
        # from localized titles or turn Go's implicit owners into overrides.
        go = (ROOT / "internal/intent/services.go").read_text(encoding="utf-8")
        table = go.split("var serviceDefaults =", 1)[1].split("\n}", 1)[0]
        base = dict(re.findall(r'\{"([^"]+)",\s*"([^"]+)"\}', table))
        extras = go.split("var businessServices =", 1)[1].split("\n}", 1)[0]
        parts = dict(re.findall(r'"([^"]+)":\s*"([^"]+)"', extras))
        self.assertTrue(base and parts)
        groups = json.loads((ROUTES.parent / "services.json").read_text(encoding="utf-8"))
        catalog = {key for _, ids in groups for key in ids.split()}
        raw = gzip.decompress((ROOT / "internal/intent/service_catalog.gz").read_bytes())
        self.assertEqual(catalog, set(raw.split(b"\0", 1)[0].decode().splitlines()))

        script = r"""
const fs=require('node:fs'), vm=require('node:vm');
const H={api:{query:async (method,{plan})=>({method,plan,take:{},conflicts:{}})}};
const context={H,hasCap:()=>true,pathsEnabled:()=>false,
  window:{HomeNetServiceData:{},HomeNetMessages:{serviceTitles:{}}}};
const src=['services','sources'].map(k=>fs.readFileSync(k+'.js','utf8')).join('\n');
vm.runInNewContext(src+'\nObject.assign(H,{serviceBases,defaults,servicePlan,assignedServices})',context);
(async()=>{
  const out={};
  for(const preset of ['balanced','dedicated','blank']){
    const d={business:{preset},general:{},service_routes:{},self_pools:[]};
    const row=out[preset]={base:H.serviceBases(d),preset:H.defaults(d),plans:[]};
    if(preset==='blank')continue;
    for(const profile of ['standard','minimal']){
      d.general.rule_profile=profile;
      for(const choice of ['default','override','off']){
        d.general.disabled_rules=choice==='off'?{youtube:true}:{};
        const routes={google:'DIRECT'};
        if(choice==='override') routes.youtube='DIRECT';
        d.service_routes=routes;
        const {method,plan}=await H.servicePlan(d,'DIRECT',routes,'google');
        row.plans.push({profile,choice,method,plan,active:H.assignedServices(d,'active').map(x=>x[0])});
      }
    }
  }
  console.log(JSON.stringify(out));
})();
"""
        views = json.loads(subprocess.check_output(["node", "-e", script], cwd=ROUTES, timeout=15))
        self.assertEqual(views["blank"], {"base": {}, "preset": {}, "plans": []})
        for preset in ("balanced", "dedicated"):
            view = views[preset]
            self.assertEqual(len(view["preset"]), 9)
            self.assertEqual(view["base"], {**base, **parts, **view["preset"]})
            self.assertLessEqual(set(view["base"]), catalog)
            for row in view["plans"]:
                with self.subTest(preset=preset, profile=row["profile"], choice=row["choice"]):
                    plan = row["plan"]
                    self.assertEqual(row["method"], "service_rules")
                    expected = {**view["preset"], "google": "DIRECT"}
                    if row["choice"] == "override":
                        expected["youtube"] = "DIRECT"
                    self.assertEqual(plan["routes"], expected)
                    active = row["profile"] == "standard" and row["choice"] != "off"
                    self.assertEqual("youtube" in row["active"], active)
                    result = subprocess.run(
                        [homenet_bin.go_binary(), "__rpcd", "call", "service_rules"],
                        input=json.dumps({"plan": plan}), capture_output=True, text=True,
                        check=True, timeout=10,
                    )
                    answer = json.loads(result.stdout)
                    self.assertTrue(answer["ok"])
                    take = active and row["choice"] == "default"
                    self.assertEqual(answer["conflicts"], {"youtube": "google"} if take else {})
                    self.assertEqual(answer["take"], {"youtube": "DIRECT"} if take else {})


if __name__ == "__main__":
    unittest.main()
