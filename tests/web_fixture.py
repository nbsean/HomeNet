# SPDX-License-Identifier: GPL-3.0-or-later
"""JSON-lines bridge for isolated browser tests. Synthetic tree from public_switch_linux."""
from __future__ import annotations

import json
import subprocess
import sys
from edit_fixture import confirmation


def serve(c, packages=False):
    env, rpc = c["env"], c["rpc"]
    env["HOMENET_RUN_DIR"] = str(c["tmp"] / "web-run")
    c["program"]("pgrep", "exit 0")
    if packages:
        env["HOMENET_HOT_RELOAD"]="0"
        return bridge(c, env, rpc)
    v = rpc("intent_get", {})
    doc = v["intent"]
    row = next(x for x in doc["business"]["rules"] if x["id"] == "G.download")
    row.update(layer=6, priority=10 if "explicit10" in sys.argv else 11)
    if "pages" in sys.argv:
        for entry in doc["business"]["rules"]:
            if entry["id"].startswith("extra"):
                entry["exit"]="pool:fixed"
    doc["service_routes"] = {"telegram": "pool:fixed"}
    rpc("intent_set", confirmation(rpc, doc, v["revision"]))
    bridge(c, env, rpc)


def bridge(c, env, rpc):
    for line in sys.stdin:
        method, args = line.strip().split(" ", 1)
        if method == "drift":
            flag = c["tmp"] / "drift-runtime"
            if json.loads(args):
                flag.touch()
            else:
                flag.unlink(missing_ok=True)
            print("@@" + "{}", flush=True)
            continue
        if method == "back":
            c["cli"]("rollback")
            print("@@" + "{}", flush=True)
            continue
        if method == "many":
            v = rpc("intent_get", {})
            doc = v["intent"]
            for i in range(18):
                doc["business"]["rules"].append(dict(id=f"extra{i}", owner="G",
                    kind="personal", match="exact", domain=f"extra{i}.example", enabled=True,
                    exit="pool:fixed", dns="DIRECT", layer=9, priority=200+i))
            rpc("intent_set", confirmation(rpc, doc, v["revision"]))
            print("@@" + "{}", flush=True)
            continue
        if method == "case":
            if env["CASE"] == "receipt_failure":
                (c["tmp"] / "web-run" / "tasks" / "public.detail").rmdir()
            env["CASE"] = json.loads(args)
            if env["CASE"] == "start_error":
                (c["tmp"] / "failed-start").unlink(missing_ok=True)
            print("@@" + "{}", flush=True)
            continue
        p = subprocess.run([c["core"], "__rpcd", "call", method], env=env,
                           input=args.encode(), capture_output=True, timeout=8, check=True)
        print("@@" + json.dumps(json.loads(p.stdout)), flush=True)
