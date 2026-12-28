# SPDX-License-Identifier: GPL-3.0-or-later
"""Offline F06. Real CLI, or restricted detached task in public_task_fixture."""
from __future__ import annotations

from edit_fixture import confirmation
from subgroup_fixture import ROOT

PREVIEW = "preview_predecessor"
EXECUTE = "rollback_predecessor"


def approval(q):
    assert q["state"] == "reviewable", (q["state"], q.get("reason"), q.get("after", {}).get("reason"))
    return dict(head=q["head"], fingerprint=q["fingerprint"], challenge=q["challenge"],
                generation_id=q["after"]["generation_id"], confirm=True, window_confirmed=True,
                permission=q["requires_permission"], personal_permission=q["requires_personal_permission"],
                order_permission=q["requires_order_confirmation"],
                exception_permission=q["requires_exception_confirmation"])


def positions(c, args):
    step, rpc = c["step"], c["rpc"]
    saved = c["etc"] / "intent.json"
    start = step("read")
    # The two indices deliberately cover different floating download caches.
    q = step(PREVIEW, domain=ROOT)
    assert q["state"] == "needs_review" and "challenge" not in q, (q.get("reason"),q.get("state"))
    assert q["after"]["reason"] == "floating_cache_mismatch"
    assert q["before"]["inputs_match"] and step("read") == start
    print("floating_cache_mismatch, no permission or cache mutation", flush=True)
    priority = 11 if "11" in args else 10
    v = rpc("intent_get", {})
    doc = v["intent"]
    row = next(r for r in doc["business"]["rules"] if r["id"] == "G.download")
    row.update(layer=6,priority=priority)
    rpc("intent_set",confirmation(rpc,doc,v["revision"]))
    r = step("review_saved",domain=ROOT)
    step("apply_saved",confirm=True,window_confirmed=True,permission=True,order_permission=True,
         accept_scope_change=r["requires_scope_confirmation"],personal_permission=r["requires_personal_permission"],
         fingerprint=r["fingerprint"],challenge=r["challenge"])
    live = step("read")
    raw = saved.read_bytes()
    assert step("history")["history"] == []
    q = step(PREVIEW,domain=ROOT)
    params = approval(q)
    for side, declared, active in (("before",(6,priority),priority),("after",(9,20),10)):
        assert q[side]["declared_position"] == dict(layer=declared[0],priority=declared[1])
        assert q[side]["effective_position"] == dict(layer=6,priority=active)
        hit=q["comparison"]["query"][side]
        assert hit["traffic"]["target"]=="pool:fixed" and hit["dns"]["target"]=="DIRECT"
    assert q["after"]["generation_id"] == start["active_generation"]
    assert q["before"]["generation_id"] == live["active_generation"]
    assert q["before"]["index"] == q["after"]["index"]
    for k in ("confirm","window_confirmed","order_permission","permission"):
        assert params[k]
        step(EXECUTE, False, **dict(params,**{k:False}))
    step(EXECUTE, False, **dict(params,generation_id=live["active_generation"]))
    assert step("read")==live and saved.read_bytes()==raw
    log = c["tmp"] / "restore-check"
    before = log.stat().st_size if log.exists() else 0
    result = step(EXECUTE,**params)
    assert log.stat().st_size > before  # the noisy core really ran
    assert result["rolled_back"] and not result["pending"] and result["runtime"]=="verified_at_rollback"
    assert result["active_generation"]==start["active_generation"] and result["saved_differs"]
    assert result["declared_position"]==dict(layer=9,priority=20)
    assert result["effective_position"]==dict(layer=6,priority=10)
    assert saved.read_bytes()==raw and step("read")["saved_differs"]
    assert step("history")["history"][0]["generation_id"]==live["active_generation"]
    assert step(PREVIEW)["state"]=="unavailable"
    step(EXECUTE,False,**params)
    print("F06 retained saved 6/%d, registered 9/20->6/10, no second rollback or replay" % priority)


def public(c, a, b, opts):
    step = c["step"]
    case = c["sys"].argv[3:]
    initial = step("read")
    assert initial["active_generation"] == b
    q = step(PREVIEW, domain="new-block.example")
    assert q["after"]["generation_id"] == a and not q["can_restore"]
    credentials = approval(q)
    assert credentials["exception_permission"] and credentials["order_permission"]
    hit = q["comparison"]["query"]
    assert hit["before"]["traffic"]["target"] == "REJECT" and hit["before"]["dns"]["target"] == "BLOCK"
    assert step("read") == initial
    if case[0] == "previous-cost":
        return measure(c, q)
    tmp = c["tmp"]
    if case[0] == "barrier":
        c["env"]["HOMENET_HOT_RELOAD"]="0"
        remove = dict(exceptions=opts["exceptions"][:1])
        r = step("review_withdraw",remove=remove)
        form = dict(remove=remove,confirm=True,window_confirmed=True,permission=r["comparison"]["requires_permission"],
                    restore_ads=r["requires_restore_ads"], restore_download=r["requires_restore_download"],
                    challenge=r["challenge"], fingerprint=r["fingerprint"], order_permission=r["requires_order_confirmation"],
                    accept_scope_change=r["requires_scope_confirmation"])
        (tmp/"failed-start").unlink(missing_ok=True)
        assert step("withdraw",False,case="start_error",**form)["code"]=="E_ACTIVATION_RESTORED"
        st = step("read")
        assert st["active_generation"]==b and st["generation_id"]!=b
        q = step(PREVIEW)
        assert q["after"]["generation_id"]==a
        if "failed" in case:
            step(EXECUTE,**approval(q))
            assert step("read")["active_generation"] == a
            print("failed withdrawal cannot mask the previous successful edge")
            return
        r = step("review_withdraw",remove=remove)
        step("withdraw",**dict(form,challenge=r["challenge"],fingerprint=r["fingerprint"]))
        assert step(PREVIEW)["reason"]=="withdrawal_barrier"
        from edit_fixture import confirmation
        v=c["rpc"]("intent_get",{})
        d=v["intent"]
        d["service_routes"]={"telegram":"pool:fixed"}
        c["rpc"]("intent_set",confirmation(c["rpc"],d,v["revision"]))
        r=step("review_saved")
        (tmp/"failed-start").unlink(missing_ok=True)
        f=dict(confirm=True,window_confirmed=True,permission=True,order_permission=True,
               personal_permission=r["requires_personal_permission"],accept_scope_change=r["requires_scope_confirmation"],
               fingerprint=r["fingerprint"],challenge=r["challenge"])
        assert step("apply_saved",False,case="start_error",**f)["code"]=="E_ACTIVATION_RESTORED"
        assert step(PREVIEW)["reason"]=="withdrawal_barrier"
        print("successful withdrawal remains fenced through failed personal application")
        return
    archive = tmp/"backups"/(tmp/"backups"/"last").read_text().strip()
    before = archive.read_bytes()
    archive.write_bytes(before[:160])
    assert step(PREVIEW)["reason"]=="invalid_snapshot"
    step(EXECUTE,False,**credentials)
    archive.write_bytes(before)
    run = c["run"]
    good = run.read_bytes()
    run.write_bytes(b"invalid: true")
    drift = step(PREVIEW)
    assert drift["reason"]=="runtime_unverified" and "challenge" not in drift
    step(EXECUTE,False,**credentials)
    run.write_bytes(good)
    assert step("read")==initial and not (tmp/"backups"/"pending").exists()
    credentials = approval(step(PREVIEW))
    step(EXECUTE,False,**dict(credentials,exception_permission=False))
    if "drift" in case:
        flag=tmp/"drift-runtime"
        flag.touch()
        assert step(EXECUTE,False,**credentials)["code"]=="E_RECOVERY_REQUIRED"
        pending=tmp/"backups"/"pending"
        assert pending.exists()
        c["cli"]("rollback",success=False)
        assert pending.exists() and step("read")["baseline"]=="recovery_required"
        flag.unlink()
        c["cli"]("rollback")
    elif "pending" in case:
        err=step(EXECUTE,False,case="double_error",**credentials)
        assert err["code"]=="E_RECOVERY_REQUIRED" and (tmp/"backups"/"pending").exists()
        assert step("read")["baseline"]=="recovery_required"
        step(EXECUTE,False,**credentials)
        c["cli"]("rollback")
    else:
        out=step(EXECUTE,**credentials)
        assert out["rolled_back"] and not out["applied"]
    end = step("read")
    assert end["active_generation"] == a and end["baseline"]=="registered"
    assert not (tmp/"backups"/"pending").exists()
    assert step("history")["history"][0]["generation_id"]==b
    assert step(PREVIEW)["state"]=="unavailable"
    print("F06 two corrected packages, damaged archive, runtime drift and manual rollback",case)


def event(c,p,revision,state):
    step, rpc = c["step"], c["rpc"]
    carry = "carry" in c["sys"].argv
    old = approval(step(PREVIEW))
    if not carry:
        import json
        path = c["etc"] / "intent.json"
        original = path.read_bytes()
        stale = json.loads(original)
        stale["revision"] = revision
        stale.setdefault("service_routes", {})["telegram"] = "DIRECT"
        log = c["tmp"] / "init.log"
        before = log.read_bytes()
        path.write_text(json.dumps(stale))
        blocked = step(PREVIEW)
        assert blocked["reason"] == "saved_revision_conflict" and "challenge" not in blocked
        step(EXECUTE, False, **old)
        assert before == log.read_bytes() and not (c["tmp"] / "backups" / "pending").exists()
        path.write_bytes(original)
        print("older independent revision denied before pending and restart")
    if carry:
        v=rpc("intent_get",{})
        doc=v["intent"]
        doc["business"].setdefault("rules",[]).append(dict(id="wallet",owner="game",kind="personal",enabled=True,
            domain="wallet.audit.example",match="exact",exit="LOW_COST",dns="DIRECT",priority=12))
        rpc("intent_set",confirmation(rpc,doc,v["revision"]))
        original=rpc("intent_get",{})
        step(EXECUTE,False,**old)
    q = step(PREVIEW)
    assert q["saved_differs"]==carry and q["saved_action"]==("preserve" if carry else "restore_new_revision")
    out=step(EXECUTE,**approval(q))
    assert out["active_generation"]==p["active_generation"] and out["saved_differs"]==carry
    assert out["grant"]==state["grant"] and out["draft"]==state["draft"]
    active=rpc("intent_get",{})
    if carry:
        assert active==original
    else:
        assert active["revision"]==revision+2 and active["intent"]["service_routes"]["telegram"]=="pool:fixed"
    print("F06 historical activation reverted, independent grant, proposal and saved document",q["saved_action"])


def measure(c, q):
    import json
    import math
    import statistics
    import subprocess
    import time
    step = c["step"]
    status = step("read")
    count = q["comparison"]["change_count"]
    last = (count-1)//q["page_size"]*q["page_size"]
    assert last > 0
    timing = c["tmp"]/"measure-predecessor"
    results = {"first": [], "last": []}
    for n in range(12):
        for page in (("first","last") if n%2==0 else ("last","first")):
            form = dict(action=PREVIEW, head=q["head"], domain="new-block.example")
            if page=="last":
                form.update(offset=last,fingerprint=q["fingerprint"])
            start=time.monotonic()
            proc=subprocess.run(["/usr/bin/time","-f","%U %S %M","-o",str(timing),
                c["core"], "sync","--public-plan"], input=json.dumps(form).encode(),env=c["env"],
                timeout=30,capture_output=True,check=True)
            ms=1000*(time.monotonic()-start)
            u,s,mem=map(float,timing.read_text().split())
            assert len(proc.stdout)<=48<<10
            doc=json.loads(proc.stdout)
            assert doc["state"]=="reviewable" and doc["challenge"]==q["challenge"]
            assert doc["offset"]==form.get("offset",0)
            assert doc["comparison"]["query"]==q["comparison"]["query"]
            assert doc["comparison"]["change_count"]==count and doc["comparison"]["changes"]
            results[page].append((ms,1000*(u+s),int(mem),len(proc.stdout)))
    assert status==step("read")
    for page, samples in results.items():
        ms,cpu,mem,out=zip(*samples)
        print(json.dumps(dict(scale="predecessor",page=page,index=len(c["next_bytes"]),
            total=count,last_offset=last,n=len(samples),p50=round(statistics.median(ms),2),
            p95=round(sorted(ms)[math.ceil(len(ms)*.95)-1],2),
            cpu_ms=round(statistics.median(cpu),2),peak_kib=max(mem),bytes=max(out))))


def provider(c):
    step, rpc = c["step"], c["rpc"]
    c["env"]["HOMENET_HOT_RELOAD"]="0"
    v=rpc("intent_get",{})
    doc=v["intent"]
    # A replacement provider cannot reuse another subscription's live cache.
    # Seed an independently observed new owner as in a retried provider handoff.
    from hashlib import sha256
    owner=c["oc"]/"sec_providers/.lkg/sub_s1.owner"
    assert owner.read_text()==sha256(b"https://sub.example.invalid/synthetic-only").hexdigest()
    owner.write_text(sha256(b"https://sub.example.invalid/other").hexdigest())
    doc["airports"][0]["subscription_ref"]="sub_b"
    rpc("intent_set",confirmation(rpc,doc,v["revision"]))
    r=step("review_saved")
    assert r["state"]=="reviewable",r["state"]
    step("apply_saved",confirm=True,window_confirmed=True,permission=True,order_permission=True,
         accept_scope_change=r["requires_scope_confirmation"],personal_permission=r["requires_personal_permission"],
         fingerprint=r["fingerprint"],challenge=r["challenge"])
    log=c["tmp"]/"init.log"
    before=log.read_bytes()
    q=step(PREVIEW)
    assert q["state"]=="needs_review" and q["reason"]=="subscription_sources_changed" and "challenge" not in q,q.get("reason")
    assert log.read_bytes()==before and not (c["tmp"]/"backups"/"pending").exists()
    assert not list(owner.parent.glob("sub_s1.*.park"))
    print("unchanged vault, changed subscription owner paused before restart")
