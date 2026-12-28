# SPDX-License-Identifier: GPL-3.0-or-later
"""Offline-only continuation of the isolated public_switch_linux fixture."""
from __future__ import annotations

import json
import re
import statistics
import time


def exercise(ctx):
    step, cli, rpc = (ctx[k] for k in ("step", "cli", "rpc"))
    live, run, etc, env = (ctx[k] for k in ("live", "run", "etc", "env"))
    base = ctx["roots"][1]
    initial = live.read_bytes()
    pending = ctx["pending"]
    assert len(pending["proposal"]["exceptions"]) == 2
    files = [ctx[k] for k in ("current", "candidate", "receipt")]
    for item in files:
        item.write_bytes(b"not the applied index")
    cut = next((ctx["providers"]/("hn5-"+base)).glob("*-cut-*.txt"))
    stamp = cut.stat().st_ino, cut.read_bytes()
    assert b"pay.audit.example" not in stamp[1] and ctx["HOST"].encode() not in stamp[1]
    assert b"+.other.example" in stamp[1]
    ledger_sizes = []

    def verify():
        ledger = next((etc/"public-plan").iterdir()).read_bytes()
        ledger_sizes.append(len(ledger))
        saved = json.loads(ledger)
        assert "grant" not in saved and len(saved["claim"]["recipes"]) == 1
        assert step("read")["draft"] == pending
        assert all(f.read_bytes() == b"not the applied index" for f in files)
        assert (cut.stat().st_ino, cut.read_bytes()) == stamp
        assert base.encode() in live.read_bytes() and live.read_bytes() == run.read_bytes()
        yaml = live.read_text()
        assert yaml.count(cut.name) == 1
        assert yaml.index("RULE-SET,telegram_domain,") < yaml.index("RULE-SET,sk_download,")
        # Equal resolver targets may share one ordered policy key.
        ids = [item for group in re.findall(r"rule-set:([a-z0-9_,.-]+)", yaml) for item in group.split(",")]
        assert ids.index("telegram_domain") < ids.index("sk_download")

    def check(host, owner, traffic=None, dns=None):
        reply = step("review_saved", domain=host)
        report = reply["comparison"]
        assert report["replay"] and report["requires_permission"]
        assert "replaced_keep" not in report["preserve"] and report["correction"]["form"]=="text"
        result = report["query"]["after"]
        assert result["traffic"]["source"] == owner, (host, result)
        if traffic:
            assert result["traffic"]["target"] == traffic, result
        if dns:
            assert result["dns"]["target"] == dns, result
        return reply

    def edit(target, rename=False):
        v = rpc("intent_get", {})
        doc = v["intent"]
        doc["service_routes"] = {"telegram": target}
        doc["business"]["rules"] = [
            dict(id=id, owner="game", kind="personal", domain=id+".local.example", match="exact",
                 exit=out, dns=dns, priority=i, enabled=True, confirmed=True, template=template)
            for i, (id, template, out, dns) in enumerate((
                ("voice", "call", "PROXY", "DIRECT"), ("game", "game", "PROXY", "follow"),
                ("wallet", "payment", "LOW_COST", "DIRECT"), ("deny", "service", "REJECT", "follow")), 1)
        ]
        if rename:
            doc["business"]["rules"][0]["name"] = "Voice (local)"
        req = dict(base_revision=v["revision"], intent=doc, business_review=dict(mode="preview"))
        review = rpc("intent_set", req)["business_review"]
        req["business_review"] = dict(mode="confirm", changes=True, permission=review["requires_permission"],
                                      fingerprint=review["fingerprint"])
        assert rpc("intent_set", req)["revision"] == v["revision"]+1

    def request(target):
        r = check("sibling.msg.example", "telegram_domain", target, target)
        assert r["requires_order_confirmation"] and r["requires_scope_confirmation"]
        assert r["precheck"] == "not_run" and r["runtime"] == "unverified"
        return dict(challenge=r["challenge"], fingerprint=r["fingerprint"], confirm=True,
                    personal_permission=r["requires_personal_permission"],
                    window_confirmed=True, permission=True, order_permission=True, accept_scope_change=True)

    verify()
    for host, owner in ((ctx["HOST"], "telegram_domain"), ("pay.audit.example", "paypal_domain"),
                        ("x.files.example", "sk_download"), ("x.other.example", "ads_domain")):
        assert "challenge" not in check(host, owner)
    edit("LOW_COST")
    assert live.read_bytes() == initial
    form = request("LOW_COST")
    # The first edit introduces a direct resolver. The domain sweep
    # detects an expansion not covered by the narrower authored edit.
    assert form["personal_permission"]
    for key in ("personal_permission", "confirm", "window_confirmed", "permission", "order_permission", "accept_scope_change"):
        assert step("apply_saved", False, **dict(form, **{key: False}))["code"] == "E_CONFLICT"
    assert step("apply_saved", False, case="fail", **form)["code"] == "E_PRECHECK_FAILED"
    assert live.read_bytes() == initial
    out = step("apply_saved", **form)
    assert out["active_index"] == base and out["modified"] and out["active_generation"] != ctx["x"]["generation_id"]
    assert step("apply_saved", False, **form)["code"] in ("E_CONFLICT","E_NO_CHANGES")
    verify()
    for host, traffic, dns in (("voice", "PROXY", "DIRECT"), ("game", "PROXY", "PROXY"),
                               ("wallet", "LOW_COST", "DIRECT"), ("deny", "REJECT", "BLOCK")):
        check(host+".local.example", "rule:"+host, traffic, dns)
    second = live.read_bytes()
    assert second != initial and b"wallet.local.example" in second
    edit("PROXY")
    old = request("PROXY")
    env["HOMENET_HOT_RELOAD"]="0"
    assert step("apply_saved", False, case="start_error", **old)["code"] == "E_ACTIVATION_RESTORED"
    assert live.read_bytes() == second
    verify()
    cli("rollback")
    assert live.read_bytes() == initial
    verify()
    step("activate", False, **ctx["arg"])
    step("apply_saved", False, **old)
    # Fresh processes rebuild the older corrected endpoint with its own
    # effective targets. The once-consumed grant remains inaccessible.
    edit("LOW_COST")
    again = step("apply_saved", **request("LOW_COST"))
    assert again["applied"] and again["active_generation"]!=out["active_generation"]
    verify()
    edit("LOW_COST", rename=True)
    times, rss = [], []
    for _ in range(12):
        start = time.monotonic()
        review = check("pay.audit.example", "paypal_domain")
        times.append((time.monotonic()-start)*1000)
        rss.append(int((ctx["tmp"]/"perf-ok").read_text().split()[-1]))
        assert not review["requires_scope_confirmation"]
        assert review["requires_order_confirmation"]
    print("rename review n=12 median/max ms, peak KiB", round(statistics.median(times), 2),
          round(max(times), 2), max(rss))
    args = dict(challenge=review["challenge"], fingerprint=review["fingerprint"], confirm=True,
                window_confirmed=True, permission=True, order_permission=True)
    assert step("apply_saved", False, **args, accept_scope_change=True)["code"] == "E_CONFLICT"
    assert step("apply_saved", **args)["applied"]
    verify()
    print("corrected replay, isolated draft, failed restart and prior rollback, reapply OK", ledger_sizes)
