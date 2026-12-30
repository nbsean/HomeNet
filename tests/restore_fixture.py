# SPDX-License-Identifier: GPL-3.0-or-later
"""Restore a corrected historical generation after a private edit. Synthetic only."""
from __future__ import annotations


from scripts.public_rules.local_index import project_locked, receipt_digest
from scripts.public_rules.stage import stage_locked
from public_fixture import ADS, HOST, TG, fixture
from public_replay import capture


def exercise(ctx):
    step, cli, rpc, trial = (ctx[k] for k in ("step", "cli", "rpc", "trial"))
    live, etc = ctx["live"], ctx["etc"]
    tmp, model, inputs = (ctx[k] for k in ("tmp", "model", "inputs"))
    current, candidate, receipt = (ctx[k] for k in ("current", "candidate", "receipt"))
    before = ctx["roots"][1]
    before_id = ctx["x"]["generation_id"]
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
    step("cancel")
    extra = ["new-block.example"]
    if ctx["sys"].argv[3:4] == ["previous-cost"]:
        extra += ["fresh%d.example" % i for i in range(38)]
    target = stage(dict(raw, **{ADS: raw[ADS]+"\n"+"\n".join(extra)}), "6")
    auth = ctx["auth"]
    grant = auth(opts)
    from edit_fixture import bind, carry
    verify = bind(ctx) if ctx["sys"].argv[3:] == ["bind"] else None
    b = step("activate", **grant)
    if verify:
        verify()
    gen = b["generation_id"]
    assert gen != before_id and b["active_index"] == target
    historic=live.read_bytes()
    if ctx["sys"].argv[3:4] in (["predecessor"],["barrier"],["previous-cost"]):
        from predecessor_fixture import public
        return public(ctx, before_id, gen, opts)
    cli("rollback")
    step("read")
    if verify:
        verify()
        return
    auth(opts)
    step("save",proposal=opts,fingerprint=trial("",opts)["fingerprint"])
    state=step("read")
    assert state["grant"] and state["draft"]
    v = rpc("intent_get", {})
    doc = v["intent"]
    doc["service_routes"] = {"telegram":"pool:fixed"}
    req = dict(base_revision=v["revision"],intent=doc,business_review=dict(mode="preview"))
    review = rpc("intent_set",req)["business_review"]
    req["business_review"] = dict(mode="confirm", changes=True, permission=review["requires_permission"],
                                  fingerprint=review["fingerprint"])
    rpc("intent_set",req)
    saved = step("review_saved",domain="pay.audit.example")
    step("apply_saved", confirm=True, permission=True, order_permission=True, accept_scope_change=True,
         challenge=saved["challenge"], fingerprint=saved["fingerprint"], window_confirmed=True)
    p=step("read")
    v_revision=rpc("intent_get",{})["revision"]
    current_doc=(etc/"intent.json").read_bytes()
    published=live.read_bytes()
    def preview(domain=HOST):
        return step("preview_history",generation_id=gen,domain=domain)
    def request(v):
        assert v["state"]=="reviewable", (v.get("reason"),v["comparison"].get("state"))
        return dict(generation_id=gen,challenge=v["challenge"],fingerprint=v["fingerprint"],
                    confirm=True,window_confirmed=True,permission=v["requires_permission"],
                    exception_permission=True,order_permission=True,
                    personal_permission=v["requires_personal_permission"])
    def unchanged():
        status=step("read")
        assert status["draft"]==state["draft"] and status["grant"]==state["grant"]
        assert status["active_generation"]==p["active_generation"]
        assert current_doc==(etc/"intent.json").read_bytes() and published==live.read_bytes()
    for name in (HOST,"sibling.msg.example","pay.audit.example","new-block.example"):
        v=preview(name)
        assert v["can_request_restore"] and not v["can_restore"]
        q=v["comparison"]["query"]
        for lane in ("traffic","dns"):
            if name in (HOST,"sibling.msg.example"):
                assert q["before"][lane]["target"]=="pool:fixed" and q["after"][lane]["target"]=="PROXY"
            if name=="new-block.example":
                assert q["after"][lane]["target"]==("REJECT" if lane=="traffic" else "BLOCK")
    req=request(preview())
    assert req["personal_permission"] and req["permission"]
    for k in ("confirm","window_confirmed","permission","exception_permission","order_permission","personal_permission","challenge"):
        invalid=req.copy()
        invalid[k]="x"*64 if k=="challenge" else not req[k]
        assert step("restore_history",False,**invalid)["code"]=="E_CONFLICT"
    assert step("read")==p
    unchanged()
    print("preview and invalid approvals unchanged, requires personal permission",req["personal_permission"])
    # A content-identical replacement must also invalidate the old challenge.
    path=ctx["download"]
    path.write_bytes(path.read_bytes())
    assert step("restore_history",False,**req)["code"]=="E_CONFLICT"
    unchanged()
    req=request(preview())
    assert step("restore_history",False,case="double_error",**req)["code"]=="E_RECOVERY_REQUIRED"
    assert (tmp/"backups"/"pending").exists()
    from pending_fixture import check
    check(ctx,v_revision,current_doc)
    if ctx["sys"].argv[3:]==["collision"]:
        from pending_fixture import collision
        collision(ctx,v_revision,p)
        assert published==live.read_bytes()
        return
    cli("rollback")
    unchanged()
    step("restore_history",False,**req)
    req=request(preview())
    failed=step("restore_history",False,case="start_error",**req)
    assert failed["code"]=="E_ACTIVATION_RESTORED", failed
    assert (etc/"intent.json").read_bytes()==current_doc and published==live.read_bytes()
    step("read")
    step("restore_history",False,**req)
    result=step("restore_history",**request(preview()))
    assert result["original_generation_id"]==gen and result["generation_id"]!=gen
    assert result["draft"]==state["draft"] and result["grant"]==state["grant"]
    assert historic==live.read_bytes() and result["active_index"]==target
    assert preview()["reason"]=="already_restored"
    restored=rpc("intent_get",{})
    assert restored["revision"]==v_revision+1 and restored["intent"].get("service_routes",{}).get("telegram")!="pool:fixed"
    step("restore_history",False,**req)
    assert step("review_saved",False)["code"]=="E_NO_CHANGES"
    if ctx["sys"].argv[3:4]==["previous-event"]:
        from predecessor_fixture import event
        return event(ctx, p, v_revision, state)
    if ctx["sys"].argv[3:] == ["carry"]:
        return carry(ctx, p, published)
    cli("rollback")
    step("read")
    assert step("review_saved",False)["code"]=="E_NO_CHANGES"
    current=rpc("intent_get",{})
    assert current["revision"]==v_revision+2 and current["intent"]["service_routes"]["telegram"]=="pool:fixed"
    assert published==live.read_bytes()
    assert step("history")["history"][0]["original_generation_id"]==gen
    print("corrected B restored with new ID after interrupted and failed starts, P rollback verified")
