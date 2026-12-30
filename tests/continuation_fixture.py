# SPDX-License-Identifier: GPL-3.0-or-later
"""Corrections carried across a *new* controlled package. Synthetic only."""
from __future__ import annotations

import statistics
import time

from scripts.public_rules.local_index import project_locked, receipt_digest
from scripts.public_rules.stage import stage_locked
from public_fixture import ADS, HOST, TG, fixture
from public_replay import capture


def exercise(ctx):
    step, cli, rpc, trial = (ctx[k] for k in ("step", "cli", "rpc", "trial"))
    live, run, etc, env = (ctx[k] for k in ("live", "run", "etc", "env"))
    tmp, model, inputs, providers = (ctx[k] for k in ("tmp", "model", "inputs", "providers"))
    current, candidate, receipt = (ctx[k] for k in ("current", "candidate", "receipt"))
    before = ctx["roots"][1]
    original = live.read_bytes()
    before_id = ctx["x"]["generation_id"]
    private = (etc/"intent.json").read_bytes()
    opts = ctx["pending"]["proposal"]
    assert len(opts["exceptions"]) == 2
    assert trial(HOST, opts)["state"] == "unproven_baseline"  # A/B cannot impersonate B/C.
    current.write_bytes(ctx["next_bytes"])

    def stage(changes, revision):
        key = capture(model, revision*40, fixture(model, changes), tmp).stem
        raw, _ = project_locked(tmp, key, **inputs)
        target = receipt_digest(raw)
        stage_locked(tmp, key, ctx["oc"], target, **inputs)
        candidate.write_bytes(raw)
        receipt.write_text(before+"\n"+target+"\n")
        return target

    raw = ctx["changes"].copy()
    for rev, value, expected in [
        ("4", raw[ADS].replace(HOST+"\n", ""), "no_longer_needed"),
        ("5", raw[ADS]+"\n+."+HOST, "suffix_coverage"),
    ]:
        stage(dict(raw, **{ADS:value}), rev)
        r = trial(HOST, opts)
        assert r["state"] == "correction_recheck_required", r["state"]
        record = next(a for a in r["comparison"]["continuity"] if a["domain"] == HOST)
        assert record["state"] == expected, record
        assert r["comparison"]["query"]["before"]["traffic"]["source"] == TG
        step("save", False, proposal=opts, fingerprint=r["fingerprint"], replace_draft=True)
        assert live.read_bytes() == original and step("read")["draft"] == ctx["pending"]

    # A new boundary under the corrected suffix needs separate scope
    # consent even though the named example still selects Telegram.
    step("cancel")
    stage(dict(raw, **{TG:raw[TG]+"\nnamed.msg.example"}), "7")
    expanded = trial(HOST, opts)
    assert expanded["comparison"]["corrected_scope_changed"]
    step("save", proposal=opts, fingerprint=expanded["fingerprint"])
    approval = dict(challenge=step("review")["challenge"], confirm=True, permission=True, order_permission=True)
    step("approve", False, **approval)
    assert step("approve", **approval, accept_scope_change=True)["grant"]["accept_scope_change"]
    step("revoke")
    future = stage(dict(raw, **{ADS:raw[ADS]+"\nnew-block.example"}), "6")
    blocked = trial(HOST, {})
    assert blocked["state"] == "correction_recheck_required"
    assert blocked["comparison"]["query"]["before"]["traffic"]["source"] == TG
    assert blocked["comparison"]["query"]["after"]["traffic"]["target"] == "REJECT"
    samples, peaks = [], []
    for host, source in ((HOST,TG), ("pay.audit.example","paypal_domain"),
                         ("sibling.msg.example",TG), ("x.files.example","sk_download"),
                         ("a.other.example",ADS), ("new-block.example",ADS)):
        r = trial(host, opts)
        assert r["state"] == "reviewable", (r["state"],r.get("comparison",{}).get("continuity"))
        assert r["active_generation"] == before_id
        q = r["comparison"]["query"]
        if host != "new-block.example":
            assert q["before"] == q["after"], (host,q)
        else:
            assert q["before"] != q["after"]
        assert q["after"]["traffic"]["source"] == q["after"]["dns"]["source"] == source
        if source == ADS:
            assert (q["after"]["traffic"]["target"], q["after"]["dns"]["target"]) == ("REJECT","BLOCK")
    baseline = r["fingerprint"]
    live.write_bytes(original+b"# changed\n")
    assert trial(HOST, opts)["state"] == "unproven_baseline"
    live.write_bytes(original)
    env["HOMENET_HOT_RELOAD"] = "0"

    def authorize():
        step("save", proposal=opts, fingerprint=baseline)
        for _ in range(6):
            start = time.monotonic()
            review = step("review", domain=HOST)
            samples.append((time.monotonic()-start)*1000)
            peaks.append(int((tmp/"perf-ok").read_text().split()[-1]))
        assert review["comparison"]["query"]["before"]["traffic"]["source"] == TG
        assert not review["comparison"].get("corrected_scope_changed")
        require = dict(confirm=True, permission=True, order_permission=True, challenge=review["challenge"])
        for key in ("confirm", "permission", "order_permission"):
            step("approve", False, **dict(require, **{key:False}))
        approved = step("approve", **require)
        assert step("review_grant")["grant_state"] == "revalidated"
        return dict(grant_sequence=approved["grant"]["sequence"], confirm=True, window_confirmed=True, initialize=False)

    failed = authorize()
    fail = step("activate", False, case="start_error", **failed)
    assert fail["code"] == "E_ACTIVATION_RESTORED" and fail["active_index"] == before, fail
    assert original == live.read_bytes() == run.read_bytes()
    step("activate", False, **failed)
    new = authorize()
    assert new["grant_sequence"] > failed["grant_sequence"]
    keep = step("save", proposal=opts, fingerprint=baseline)["draft"]
    out = step("activate", **new)
    assert out["active_index"] == future and out["modified"] and out["draft"] == keep
    assert (etc/"intent.json").read_bytes() == private
    yaml = live.read_text()
    assert future in yaml and before not in yaml and run.read_text() == yaml
    cut = next((providers/("hn5-"+future)).glob("*-cut-*.txt"))
    data = cut.read_text().splitlines()
    assert cut.name in yaml and "new-block.example" in data and HOST not in data and "pay.audit.example" not in data
    assert yaml.index("RULE-SET,telegram_domain,") < yaml.index("RULE-SET,sk_download,")
    assert step("review_saved", domain="new-block.example")["comparison"]["query"]["after"]["dns"]["target"] == "BLOCK"
    cli("rollback")
    assert live.read_bytes() == original == run.read_bytes()
    state = step("read")
    assert state["active_index"] == before and state["draft"] == keep and "grant" not in state
    for old in (ctx["arg"], failed, new):
        step("activate", False, **old)
    v = rpc("intent_get", {})
    doc = v["intent"]
    doc["service_routes"] = {"telegram":"LOW_COST"}
    req = dict(base_revision=v["revision"],intent=doc,business_review=dict(mode="preview"))
    review = rpc("intent_set",req)["business_review"]
    req["business_review"] = dict(mode="confirm", changes=True, permission=review["requires_permission"],
                                  fingerprint=review["fingerprint"])
    rpc("intent_set",req)
    assert trial(HOST,opts)["state"] == "unproven_baseline"
    step("review",False)
    saved = step("review_saved",domain=HOST)
    assert saved["requires_scope_confirmation"] and saved["comparison"]["query"]["after"]["dns"]["target"] == "LOW_COST"
    edited = step("apply_saved", confirm=True, permission=True, order_permission=True, accept_scope_change=True,
                  challenge=saved["challenge"], fingerprint=saved["fingerprint"], window_confirmed=True)
    assert edited["active_index"] == before and edited["draft"] == keep
    assert edited["active_generation"] != before_id
    step("review",False)
    assert trial(HOST, opts)["comparison"]["query"]["before"]["traffic"]["target"] == "LOW_COST"
    print("continuation review n=12 median/max ms, peak KiB", round(statistics.median(samples), 2),
          round(max(samples), 2), max(peaks))
    print("B/C corrected, failed C, fresh consent, C, rollback B, edit B, stale draft isolated OK")
