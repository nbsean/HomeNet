# SPDX-License-Identifier: GPL-3.0-or-later
"""F03 through the actual CLI. Only called from the disposable Linux fixture."""
from __future__ import annotations

import sys, resource, subprocess
from edit_fixture import confirmation
from test_public_rules import HOST,TG

def exercise(ctx):
    if sys.argv[3:4]==["isolated-slot"]:
        return isolated_branch(ctx)
    step,cli,rpc,env,etc,providers,receipt,download,current,candidate,live,run=(
        ctx[k] for k in ("step","cli","rpc","env","etc","providers","receipt",
                         "download","current","candidate","live","run"))
    a,b=ctx["a"],ctx["x"]
    gen=b["generation_id"]
    def preview(host=HOST,**opts):
        return step("preview_history",generation_id=gen,domain=host,**opts)
    assert step("history")["history"]==[]
    case=sys.argv[3] if len(sys.argv)>3 else "ok"
    if case in ("raw","cut"):
        mark="*.mrs" if case=="raw" else "*-cut-*.txt"
        file=next((providers/("hn5-"+b["active_index"])).glob(mark))
        broken=b"!"*file.stat().st_size
        file.write_bytes(broken)
    # Restore A's mutable input independently of any damaged B files.
    incoming=download.read_bytes()
    download.write_bytes(b"+.files.example")
    cli("rollback")
    step("read")
    entry,=step("history")["history"]
    assert entry["generation_id"]==gen
    def save(target):
        got=rpc("intent_get",{})
        doc=got["intent"]
        doc["service_routes"]={"telegram":target}
        if case=="ok":
            doc["business"]["rules"]=[dict(id=f"g{i}",kind="personal",owner="game",priority=i+1,
                enabled=True,match="exact",domain=f"m{i}.example",exit="PROXY",dns="DIRECT") for i in range(19)]
        req=dict(base_revision=got["revision"],intent=doc,business_review={"mode":"preview"})
        rev=rpc("intent_set",req)["business_review"]
        req["business_review"]=dict(mode="confirm",changes=True,
            permission=rev["requires_permission"],fingerprint=rev["fingerprint"])
        assert rpc("intent_set",req)["revision"]==got["revision"]+1
    env["MIN_FREE_MIB"]=str(1<<30)
    save("LOW_COST")
    r=step("review_saved")
    if case=="ok":
        state=step("read")
        assert r["requires_personal_permission"]
        args=dict(confirm=True,window_confirmed=True,challenge=r["challenge"],fingerprint=r["fingerprint"])
        assert step("apply_saved",False,**args)["code"]=="E_CONFLICT"
        assert step("apply_saved",False,personal_permission=True,**args)["code"]!="E_CONFLICT"
        assert step("read")==state and step("history")["history"]==[entry]
    env["MIN_FREE_MIB"]="0"
    p=step("apply_saved",personal_permission=r["requires_personal_permission"],confirm=True,window_confirmed=True,challenge=r["challenge"],fingerprint=r["fingerprint"])
    assert len({a["generation_id"],gen,p["generation_id"]})==3 and p["active_index"]==a["active_index"]
    assert step("history")["history"]==[entry]
    assert p["draft"]==b["draft"]
    for f in current,candidate,receipt:
        f.write_bytes(b"replacement")
    assert step("history")["history"]==[entry]
    print("B retained after rollback, independent P and slot replacement",flush=True)
    vault_free=[f for f in etc.glob("public-history-*") if f.name[-1] not in "01"]
    assert len(vault_free)==2 # one copy for A+B, one for P
    assert all(f.stat().st_mode & 0o777==0o600 for f in vault_free)
    if case in ("raw","cut"):
        assert preview()["state"]=="record_only"
        assert file.read_bytes()==broken
        print(case,"damaged endpoint stayed record-only, rollback and personal submit OK")
        return
    if case=="pending":
        previous=preview()["fingerprint"]
        before=step("read")
        marker=ctx["tmp"]/"backups"/"pending"
        old=(ctx["tmp"]/"init.log").read_bytes()
        def limit():
            resource.setrlimit(resource.RLIMIT_FSIZE,(0,0))
        proc=subprocess.run([ctx["core"],"rollback"],capture_output=True,env=env,preexec_fn=limit)
        assert proc.returncode!=0 and not marker.exists() and step("read")==before
        assert (ctx["tmp"]/"init.log").read_bytes()==old
        assert step("history")["history"]==[entry]
        print("pending write failure",proc.returncode,"no history or runtime change")
        # Simulate interruption immediately after a successful pin before
        # either the history commit or service stop.
        marker.write_bytes((marker.parent/"last").read_bytes())
        cli("rollback")
        assert step("read")["active_generation"]==a["active_generation"]
        assert step("history")["history"][0]["generation_id"]==p["generation_id"]
        stale=step("preview_history",False,generation_id=gen,personal_offset=16,fingerprint=previous)
        assert stale["code"]=="E_CONFLICT"
        print("restart after pin kept P, target A verified, stale pagination refused")
        return
    if case=="slot":
        original=next(f for f in etc.glob("public-history-*") if ctx["digest"](f.read_bytes())==entry["intent_digest"])
        # B shares A's document. A manual P -> A rollback must not
        # start without the intent needed to verify A after restart.
        raw=original.read_bytes()
        original.write_bytes(b"damaged")
        assert step("history",False)["code"]=="E_HISTORY_INCOMPLETE"
        assert step("preview_predecessor",False)["code"]=="E_HISTORY_INCOMPLETE"
        before=step("read"),live.read_bytes(),run.read_bytes()
        cli("rollback",success=False)
        assert before==(step("read"),live.read_bytes(),run.read_bytes())
        assert not (ctx["tmp"]/"backups"/"pending").exists()
        assert original.read_bytes()==b"damaged"
        original.write_bytes(raw)
        cli("rollback")
        assert step("read")["active_generation"]==a["active_generation"]
        assert step("history")["history"][0]["generation_id"]==p["generation_id"]
        print("missing target intent stopped before rollback; recovered A and retained P after repair")
        return

    def contents():
        return [(f,f.stat().st_mtime_ns,ctx["digest"](f.read_bytes())) for root in (etc,providers,ctx["state"],ctx["tmp"]/"backups")
                for f in sorted(root.rglob("*")) if f.is_file()]+[live.read_bytes(),run.read_bytes()]
    initial=contents()
    data=preview()
    assert data["state"]=="needs_review" and data["before"]["inputs_match"] and not data["after"]["inputs_match"]
    assert data["after"]["source"]=="sk_download" and data["after"]["reason"]=="floating_cache_mismatch"
    assert data["personal"]["change_count"]>16 and not data["can_restore"]
    assert data["comparison"]["change_count"]>=12000 and data["requires_permission"]
    assert data["requires_order_confirmation"] and data["window_required"]
    assert len(data["after"]["recipe"]["cuts"])==2 and data["after"]["recipe"]["order"]==ctx["move"]
    def deny(body):
        assert not body.get("can_request_restore") and "challenge" not in body
        err=step("restore_history",False,generation_id=gen,fingerprint=body["fingerprint"],
                 challenge="f"*64,confirm=True,window_confirmed=True,permission=True,
                 exception_permission=True,order_permission=True,personal_permission=True)
        assert err["code"]=="E_HISTORY_RECHECK_REQUIRED",err
    deny(data)
    def assert_chat(body):
        pair=body["comparison"]["query"]
        for lane in ("traffic","dns"):
            assert pair["before"][lane]["target"]=="LOW_COST" and pair["after"][lane]["target"]=="PROXY"
            assert pair["after"][lane]["source"]==TG
    assert_chat(data)
    token=data["fingerprint"]
    personal=preview("sibling.msg.example",personal_offset=16,fingerprint=token)
    assert_chat(personal)
    assert personal["personal"]["offset"]==16 and personal["personal"]["business_review"]["changes"]
    assert data["personal"]["business_review"]["changes"]!=personal["personal"]["business_review"]["changes"]
    public=preview("block11999.example",offset=6,fingerprint=token)
    assert public["offset"]==6 and public["comparison"]["query"]["after"]["dns"]["target"]=="BLOCK"
    assert public["comparison"]["query"]["after"]["traffic"]["target"]=="REJECT"
    assert public["comparison"]["changes"]!=data["comparison"]["changes"]
    def reject(**opts):
        return step("preview_history",False,generation_id=gen,**opts)
    reject(personal_offset=16)
    reject(offset=6)
    reject(confirm=True)
    step("preview_history",False,generation_id=p["generation_id"])
    assert contents()==initial
    print("verified 17th personal change, full public sweep and sibling DNS, read only",flush=True)
    download.write_bytes(incoming)
    assert reject(fingerprint=token,offset=6)["code"]=="E_CONFLICT"
    changed=preview()
    assert changed["after"]["inputs_match"] and not changed["before"]["inputs_match"]
    download.write_bytes(b"+.unknown.example")
    stale=preview()
    assert not stale["after"]["inputs_match"] and not stale["before"]["inputs_match"]
    download.write_bytes(b"+.unrelated.example")
    reject(fingerprint=stale["fingerprint"],personal_offset=16)
    download.write_bytes(b"+.files.example")
    fresh=preview()
    save("DIRECT")
    reject(fingerprint=fresh["fingerprint"],personal_offset=16)
    dirty=preview()
    assert dirty["saved_differs"] and dirty["before"]["revision"]==p.get("saved_revision",2)
    assert_chat(dirty)
    assert dirty["reason"]=="unapplied_intent"
    deny(dirty)
    assert step("read")["draft"]==b["draft"]
    print("A/B cache identities, drift and saved-only intent reject stale paging",flush=True)
    rpc("secret_set",dict(ref="unrelated",type="url",value="https://sub.example.invalid/other"))
    assert preview()["state"]=="record_only"
    for f in etc.glob("public-history-*"):
        assert f.stat().st_mode & 0o777==0o600
        assert b"sub.example.invalid" not in f.read_bytes()
    print("credential changes refused, history vault-free")


def isolated_branch(c):
    step,cli,rpc=(c[k] for k in ("step","cli","rpc"))
    def edit(target):
        v=rpc("intent_get",{})
        d=v["intent"]
        d["service_routes"]={"telegram":target}
        rpc("intent_set",confirmation(rpc,d,v["revision"]))
        view=step("review_saved")
        return step("apply_saved",permission=view["comparison"]["requires_permission"],
                    order_permission=view["requires_order_confirmation"],
                    accept_scope_change=view["requires_scope_confirmation"],
                    personal_permission=view["requires_personal_permission"],
                    confirm=True,window_confirmed=True,fingerprint=view["fingerprint"],challenge=view["challenge"])
    initial=step("read")
    former=edit("LOW_COST")
    cli("rollback")
    assert step("read")["active_generation"]==initial["active_generation"]
    branch,=step("history")["history"]
    assert branch["generation_id"]==former["active_generation"]
    p=edit("DIRECT")
    ident=p["active_generation"]
    assert ident not in (initial["active_generation"],former["active_generation"])
    etc=c["etc"]
    def preview():
        return step("preview_history",generation_id=branch["generation_id"],domain=HOST)
    data=preview()
    assert data["after"]["inputs_match"] and data["before"]["inputs_match"]
    assert data["state"]=="reviewable" and not data["can_restore"]
    assert data["requires_permission"] and data["requires_order_confirmation"]
    assert data["comparison"]["query"]["before"]["traffic"]["target"]=="DIRECT"
    # Only the historical branch uses this slot. Target and source stay intact.
    slots={c["digest"](f.read_bytes()):f for f in etc.glob("public-history-[23456]")}
    assert len(slots)==3
    bad=slots[branch["intent_digest"]]
    bad.write_bytes(b"broken")
    assert step("history",False)["code"]=="E_HISTORY_INCOMPLETE"
    cli("rollback")
    now=step("read")
    assert now["active_generation"]==initial["active_generation"] and now["draft"]==initial["draft"]
    departing,=step("history")["history"]
    assert departing["generation_id"]==ident
    assert bad.read_bytes()==b"broken"
    step("preview_history", False, generation_id=branch["generation_id"], fingerprint=data["fingerprint"],offset=6)
    next_preview=step("preview_history",generation_id=ident,domain=HOST)
    assert next_preview["after"]["inputs_match"] and next_preview["saved_differs"]
    print("isolated damaged B intent, P to healthy endpoint OK; P previewable, B displaced, outstanding draft preserved")
