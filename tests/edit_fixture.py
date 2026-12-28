# SPDX-License-Identifier: GPL-3.0-or-later
"""Cross-event reviews via actual rpcd and CLI in the offline restore fixture."""
from __future__ import annotations

import json
import subprocess


def confirmation(rpc, doc, rev):
    body = dict(base_revision=rev, intent=doc)
    r = rpc("intent_set", dict(body, business_review=dict(mode="preview")))["business_review"]
    assert not r["blocked"]
    return dict(body, business_review=dict(mode="confirm", changes=True, permission=r["requires_permission"],
                                             fingerprint=r["fingerprint"]))


def bind(ctx):
    rpc, step = ctx["rpc"], ctx["step"]
    v = rpc("intent_get", {})
    doc = v["intent"]
    doc["service_routes"] = {"telegram":"pool:fixed"}
    old = confirmation(rpc, doc, v["revision"])
    saved = (ctx["etc"]/"intent.json").read_bytes()
    # Editing/cancelling a separate, unused proposal is not a runtime switch.
    start = step("read")
    proposal = ctx["pending"]["proposal"]
    step("save", proposal=proposal, fingerprint=ctx["trial"]("", proposal)["fingerprint"])
    after = step("cancel")
    assert after["activation"] == start["activation"]
    assert after["active_generation"] == start["active_generation"]
    assert old == confirmation(rpc, doc, v["revision"])
    stamps = [old]
    def check():
        state = step("read")
        fresh = confirmation(rpc, doc, v["revision"])
        for pending in stamps:
            result = subprocess.run([ctx["core"], "__rpcd", "call", "intent_set"], input=json.dumps(pending).encode(),
                                    capture_output=True, env=ctx["env"], check=True, timeout=5)
            reply = json.loads(result.stdout)
            print("changed event, stale confirm", reply.get("code"), fresh != pending, flush=True)
            assert fresh != pending and reply["code"] == "E_CONFLICT"
        assert saved == (ctx["etc"]/"intent.json").read_bytes() and state == step("read")
        stamps.append(fresh)
    return check


def carry(ctx, p, published):
    rpc, cli, step = ctx["rpc"], ctx["cli"], ctx["step"]
    v = rpc("intent_get", {})
    doc = v["intent"]
    rules = doc["business"].setdefault("rules", [])
    rules.append(dict(id="wallet", owner="game", kind="personal", enabled=True, confirmed=True, template="payment",
                      domain="wallet.audit.example", match="exact", exit="LOW_COST", dns="DIRECT", priority=12))
    for i in range(19):
        rules.append(dict(id=f"g{i}", owner="game", kind="personal", enabled=True,
                          domain=f"part{i}.audit.example", match="exact", exit="LOW_COST", dns="follow", priority=20+i))
    rpc("intent_set", confirmation(rpc, doc, v["revision"]))
    saved = rpc("intent_get", {})
    cli("rollback")
    state = step("read")
    assert state["active_generation"] == p["active_generation"] and published == ctx["live"].read_bytes()
    assert saved == rpc("intent_get", {})

    def review():
        r = step("review_saved", domain="one.msg.example")
        q = r["comparison"]["query"]
        pairs = [(q["before"][lane]["target"], q["after"][lane]["target"]) for lane in ("traffic","dns")]
        assert q["uncorrected"]["traffic"]["source"] == q["before_reorder"]["traffic"]["source"] == "sk_download"
        assert q["before_reorder"]["dns"]["source"] == "sk_download"
        assert "pool:fixed" in r["comparison"]["configured_paths"] and "PROXY" in r["comparison"]["configured_paths"]
        pay = step("review_saved", domain="pay.audit.example")
        assert pay["challenge"] == r["challenge"] and pay["fingerprint"] == r["fingerprint"]
        before_cut = pay["comparison"]["query"]["uncorrected"]
        assert (before_cut["traffic"]["target"], before_cut["dns"]["target"]) == ("REJECT", "BLOCK")
        assert pay["comparison"]["evidence"][0] == pay["comparison"]["evidence"][1]
        print("carried draft, actual -> saved", pairs, r.get("requires_personal_permission"), flush=True)
        assert pairs == [("pool:fixed","PROXY")]*2
        assert r["requires_personal_permission"] and r["personal"]["business_review"]["requires_permission"]
        page = step("review_saved", personal_offset=16, fingerprint=r["fingerprint"])
        assert page["personal"]["offset"] == 16 and page["personal"]["business_review"]["changes"]
        assert page["challenge"] == r["challenge"]
        assert step("review_saved", False, personal_offset=16)["code"] == "E_CONFLICT"
        assert step("review_saved", False, offset=1, fingerprint="e"*64)["code"] == "E_CONFLICT"
        wallet = step("review_saved", domain="wallet.audit.example")
        assert wallet["comparison"]["query"]["after"]["dns"]["target"] == "DIRECT"
        assert r["challenge"] == wallet["challenge"]
        return dict(confirm=True, window_confirmed=True, permission=True, order_permission=True,
                    accept_scope_change=r["requires_scope_confirmation"], challenge=r["challenge"],
                    fingerprint=r["fingerprint"])

    form = review()
    assert step("apply_saved", False, **form)["code"] == "E_CONFLICT"
    assert step("read") == state and published == ctx["live"].read_bytes()
    (ctx["tmp"]/"failed-start").unlink(missing_ok=True)
    ctx["env"]["HOMENET_HOT_RELOAD"] = "0"
    form["personal_permission"] = True
    assert step("apply_saved", False, case="start_error", **form)["code"] == "E_ACTIVATION_RESTORED"
    assert saved == rpc("intent_get", {}) and published == ctx["live"].read_bytes()
    step("read")
    step("apply_saved", False, **form)
    new = review()
    assert new["challenge"] != form["challenge"]
    restored = step("apply_saved", personal_permission=True, **new)
    assert restored["draft"] == state["draft"] and restored["grant"] == state["grant"]
    assert step("review_saved", False)["code"] == "E_NO_CHANGES"
    q = step("review_saved", domain="one.msg.example")["comparison"]["query"]
    for lane in ("traffic", "dns"):
        assert q["after"][lane]["target"] == "PROXY"
    print("reapproved after failure, saved draft applied independently")


def source_flags(ctx):
    rpc, step = ctx["rpc"], ctx["step"]
    current = rpc("intent_get", {})
    doc = current["intent"]
    doc.setdefault("general", {})["rule_profile"] = "no_adblock"
    rpc("intent_set", confirmation(rpc, doc, current["revision"]))
    r = step("review_saved", domain="src-ads-domain.example")
    assert r["state"] == "reviewable" and not r["verified"]
    delta = r["comparison"]
    sources = [next(row for row in ev["sources"] if row["id"] == "ads_domain") for ev in delta["evidence"]]
    assert [x.get("active", False) for x in sources] == [True, False]
    q = delta["query"]
    assert q["before"]["traffic"]["target"] == "REJECT" and q["before"]["dns"]["target"] == "BLOCK"
    assert "RELEASE" in q["risks"] and "DNS_RELEASE" in q["risks"]
    assert r["requires_personal_permission"]
    print("Active ad source vs no_adblock saved, traffic and DNS permissions preserved")
