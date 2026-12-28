# SPDX-License-Identifier: GPL-3.0-or-later
"""Offline paired comparison through public_switch_linux.py, never a device."""
from __future__ import annotations

import json
import math
import statistics
import subprocess
import time

from edit_fixture import confirmation


def populate(changes, ads, scale):
    n = {"small": 12000, "large": 100000, "edge": 199000}[scale]
    prefix = "blockgroup-" if scale == "large" else "block"
    changes[ads] = "\n".join(changes[ads].splitlines()[:3] + [f"{prefix}{i:06}.example" for i in range(n)])
    if scale == "edge":
        changes["google_domain"] = "src-google-domain.example\n" + "\n".join(f"second{i:026}.example" for i in range(n))


def run(ctx, args):
    scale, other, rounds = args
    rpc, step, tmp = ctx["rpc"], ctx["step"], ctx["tmp"]
    current = rpc("intent_get", {})
    doc = current["intent"]
    doc["service_routes"] = {"telegram": "pool:fixed"}
    doc["business"]["rules"] = [
        dict(id=f"g{i}", owner="personal", kind="personal", enabled=True,
             domain=f"part{i}.audit.example", match="exact", exit="LOW_COST",
             dns="DIRECT" if i == 16 else "follow", priority=20+i)
        for i in range(18)] if scale != "large" else []
    rpc("intent_set", confirmation(rpc, doc, current["revision"]))
    status = step("read")
    assert status["saved_prefix"] == rpc("intent_get", {})["sha256_prefix"]
    query = dict(action="review_saved", head=status["head"], domain="one.msg.example")
    timing = tmp/"times"
    results = {}
    for i in range(int(rounds)):
        reference = {}
        for side in ([0, 1] if i % 2 == 0 else [1, 0]):
            core = [other, ctx["core"]][side]
            req = query.copy()
            for page in (("first",) if scale=="large" else ("first", "personal-16")):
                start = time.monotonic()
                proc = subprocess.run(["/usr/bin/time", "-f", "%U %S %M", "-o", str(timing),
                                       core, "sync", "--public-plan"], env=ctx["env"], timeout=20,
                                      input=json.dumps(req).encode(), capture_output=True, check=True)
                ms = 1000*(time.monotonic()-start)
                u, s, mem = map(float, timing.read_text().split())
                results.setdefault((side, page), []).append((ms, 1000*(u+s), int(mem)))
                assert len(proc.stdout) <= 48 << 10
                r = json.loads(proc.stdout)
                assert r["state"] == "reviewable" and r["challenge"] and not r["verified"]
                if page == "personal-16":
                    assert r["personal"]["offset"] == 16 and r["personal"]["business_review"]["changes"]
                    assert r["fingerprint"] == req["fingerprint"]
                req.update(personal_offset=16, fingerprint=r["fingerprint"])
                q = r["comparison"]["query"]
                for lane in ("dns", "traffic"):
                    assert [q[end][lane]["target"] for end in ("before", "after")] == ["PROXY", "pool:fixed"]
                # Physical read counters may differ. All decisions and both
                # registration and execution bindings must agree.
                for ev in r["comparison"]["evidence"]:
                    assert ev["verified_domain_stream"]
                    ev.pop("pages_read")
                # 09f omitted correction witnesses and left-hand paths.
                assert q.get("before_reorder", {}).get("traffic", {}).get("source") == "sk_download" or side == 0
                for key in ("uncorrected", "before_reorder"):
                    q.pop(key, None)
                paths = r["comparison"]["configured_paths"]
                if side:
                    assert "PROXY" in paths and "pool:fixed" in paths
                paths.pop("PROXY", None)
                # 10a adds display-only metadata. Check it against the saved
                # input separately, then compare every shared decision field.
                if side or "saved_prefix" in r:
                    assert r.pop("saved_prefix") == status["saved_prefix"]
                    sections = r["personal"].pop("changed_sections")
                    assert "service_routes" in sections and "credentials" not in sections
                assert reference.setdefault(page, r) == r, (page, list(r))
    assert status == step("read")
    for (side, page), samples in sorted(results.items()):
        ms, cpu, mem = zip(*samples)
        print(json.dumps(dict(scale=scale, index=len(ctx["next_bytes"]), side=side, page=page,
                              n=len(ms), p50=round(statistics.median(ms),2),
                              p95=round(sorted(ms)[math.ceil(len(ms)*.95)-1],2),
                              cpu_ms=round(statistics.median(cpu),2), peak_kib=max(mem),
                              first_ms=round(ms[0],2))), flush=True)
