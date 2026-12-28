# SPDX-License-Identifier: GPL-3.0-or-later
"""Run exclusively through the synthetic CLI fixture, no device or network."""
from __future__ import annotations

import io
import json
import subprocess
import sys
import tempfile
import time

from scripts.public_rules.bundle import emit_batch
from scripts.public_rules.stage import stage_locked
from test_public_rules import ADS, TG


def stage(ctx, keeper=None):
    tmp, root, etc = ctx["tmp"], ctx["gen"], ctx["etc"]
    with tempfile.TemporaryDirectory(dir=tmp) as out:
        stage_locked(tmp, ctx["key"], out, root, **ctx["inputs"])
        buf = io.BytesIO()
        emit_batch(out, root, buf)
    (tmp/"backups").mkdir(exist_ok=True)
    (etc/"public-review.lock").write_text("\n".join(ctx["roots"])+"\n")
    for expect in ("STAGED","REUSED"):
        proc = subprocess.run([keeper or sys.argv[3],"--stage"],input=buf.getvalue(),env=dict(ctx["env"],BACKUP_DIR=str(tmp/"backups")),
                              capture_output=True,timeout=30)
        assert json.loads(proc.stdout)["Code"]==expect,(proc.stdout,proc.stderr)
    print("managed stage and reuse OK")


def exercise(ctx):
    from withdrawal_fixture import retire
    step, cli, env, tmp = (ctx[k] for k in ("step","cli","env","tmp"))
    live, run, etc, root = ctx["live"], ctx["run"], ctx["etc"], ctx["roots"][1]
    store = etc/"public-rule-tickets"
    tree = ctx["providers"]/("hn5-"+root)
    env["HOMENET_HOT_RELOAD"]="0"
    # A personal save creates a separate restorable generation sharing
    # the same text. After withdrawal the last marker moves to the barrier.
    rpc = ctx["rpc"]
    v = rpc("intent_get", {})
    doc = v["intent"]
    doc["service_routes"] = {"telegram":"LOW_COST"}
    req = dict(base_revision=v["revision"],intent=doc,business_review=dict(mode="preview"))
    review = rpc("intent_set",req)["business_review"]
    req["business_review"] = dict(mode="confirm", changes=True, permission=review["requires_permission"],
                                  fingerprint=review["fingerprint"])
    rpc("intent_set",req)
    saved = step("review_saved",domain="pay.audit.example")
    step("apply_saved", confirm=True, permission=True, order_permission=True, accept_scope_change=True,
         challenge=saved["challenge"], fingerprint=saved["fingerprint"], window_confirmed=True)
    if sys.argv[2]=="cut-rotate":
        p=step("read")
        cli("rollback")
        step("read")
        branch,=step("history")["history"]
        assert branch["generation_id"]==p["active_generation"]
        saved=step("review_saved")
        step("apply_saved",personal_permission=saved["requires_personal_permission"],confirm=True,permission=True,order_permission=True,accept_scope_change=True,
             challenge=saved["challenge"],fingerprint=saved["fingerprint"],window_confirmed=True)
    grant, draft=retire(ctx, True)
    initial=step("read")
    remaining=draft["proposal"]["exceptions"].copy()
    assert len(remaining)==6
    retired=[]
    order=draft["proposal"]["preserve"]
    generations=set()
    intent=(etc/"intent.json").read_bytes()
    samples=[]
    def snapshot():
        return (live.read_bytes(),run.read_bytes(),(tmp/"init.log").read_bytes(),step("read"))
    def files():
        return {p.name:p.read_bytes() for p in tree.glob("*-cut-*.txt")}
    def keeper(expect):
        before=snapshot()
        data=files()
        start=time.monotonic()
        p=subprocess.run(["/usr/bin/time","-f","%M","-o",str(tmp/"krss"),sys.argv[3],"--rotate-cut"],
                         env=env,stdin=subprocess.DEVNULL,capture_output=True,timeout=30)
        elapsed=round((time.monotonic()-start)*1000,2)
        assert json.loads(p.stdout)["Code"]==expect,(expect,p.stdout,p.stderr)
        assert snapshot()==before
        if expect=="CUT_ROTATED":
            samples.append((elapsed,int((tmp/"krss").read_text())))
            assert len(data) in (1,2) and len(files())==1
            assert next(iter(files())) in live.read_text()
            print("cut rotation", elapsed, "ms, peak KiB",samples[-1][1],
                  "history",len(list((tmp/"backups").glob("*.applied.json"))))
        else:
            assert files()==data
    def verify():
        status=step("read")
        assert status["grant"]==initial["grant"] and status["draft"]==draft
        assert status["active_index"]==root and (etc/"intent.json").read_bytes()==intent
        assert run.read_bytes()==live.read_bytes()
        assert len(files())<=2
        recipe=status["active_recipe"]
        assert recipe.get("cuts",[])==remaining and recipe.get("order")==order
        def result(host):
            return step("review_saved", domain=host)["comparison"]["query"]["after"]
        for x in remaining+retired:
            ans=result(x["domain"])
            a,d=ans["traffic"],ans["dns"]
            if x in remaining:
                assert a["source"]==d["source"]==x["owner"]
            else:
                assert a["source"]==d["source"]==ADS and a["target"]=="REJECT" and d["target"]=="BLOCK"
        yaml=live.read_text()
        if remaining:
            name,= [n for n in files() if n in yaml]
            terms=set(files()[name].decode().splitlines())
            assert all((x["domain"] in terms)==(x in retired) for x in remaining+retired)
        else:
            assert "ads_domain-cut-" not in yaml
        host=result("unlisted.msg.example")
        assert host["traffic"]["source"]==host["dns"]["source"]==(TG if order else "sk_download")
        assert (yaml.index("RULE-SET,telegram_domain,")<yaml.index("RULE-SET,sk_download,"))==bool(order)
        print("verified cuts",len(remaining),"order",bool(order),"derived",len(files()),sum(map(len,files().values())),flush=True)
    def review(x):
        remove=dict(preserve=x) if x==order else dict(exceptions=[x])
        params=dict(domain=x["domain"],remove=remove)
        r=step("review_withdraw",**params)
        if r["state"]=="derived_limit":
            assert "challenge" not in r
            keeper("CUT_ROTATED")
            r=step("review_withdraw",**params)
        assert r["state"]=="reviewable",r["state"]
        return dict(remove=remove,confirm=True,window_confirmed=True,fingerprint=r["fingerprint"],
                    challenge=r["challenge"],permission=r["comparison"]["requires_permission"],
                    order_permission=r["requires_order_confirmation"],accept_scope_change=r["requires_scope_confirmation"],
                    restore_ads=r["requires_restore_ads"],restore_download=r["requires_restore_download"])
    def apply(x):
        nonlocal order
        args=review(x)
        out=step("withdraw",**args)
        assert out["active_generation"] not in generations
        generations.add(out["active_generation"])
        if x==order:
            order=None
        else:
            remaining.remove(x)
            retired.append(x)
        step("withdraw",False,**args)
        cli("rollback",success=False)
        verify()
    verify()
    fail_first=review(remaining[0])
    assert step("withdraw",False,case="start_error",**fail_first)["code"]=="E_ACTIVATION_RESTORED"
    (tmp/"failed-start").unlink()
    step("withdraw",False,**fail_first)
    verify()
    apply(remaining[0])
    def inactive():
        item, = [tree/n for n in files() if n not in live.read_text()]
        digest=item.stem.split("-")[-1]
        marker=store/(root+"."+digest)
        return item,marker,store/(marker.name+".dropping")
    if sys.argv[2]=="cut-guards":
        import fcntl
        import os
        inactive_file,receipt,journal=inactive()
        fd=os.open(tree.parent,os.O_DIRECTORY)
        try:
            fcntl.flock(fd,fcntl.LOCK_EX)
            keeper("E_BUSY")
        finally:
            os.close(fd)
        other=tree/"manual"
        other.write_bytes(b"keep")
        keeper("E_TREE")
        assert other.read_bytes()==b"keep"
        other.unlink()
        backup=tmp/"backups"
        # Both stored snapshots refer to the same six-exception text.
        archives=[p for p in backup.glob("*.applied.json")
                  if inactive_file.stem.split("-")[-1] in p.read_text()]
        assert len(archives)>=2, len(archives)
        for p in archives:
            archive=backup/p.name.removesuffix(".applied.json")
            raw=archive.read_bytes()
            archive.write_bytes(b"not an archive")
            keeper("E_CUT_PINNED")
            archive.write_bytes(raw)
        # Reproduce both crash windows, only in the private test directory.
        receipt.rename(journal)
        keeper("CUT_ROTATED")
        assert not journal.exists()
        bad=review(remaining[0])
        assert step("withdraw",False,case="start_error",**bad)["code"]=="E_ACTIVATION_RESTORED"
        inactive_file,receipt,journal=inactive()
        receipt.rename(journal)
        inactive_file.unlink()
        keeper("CUT_ROTATED")
        assert not journal.exists()
        apply(remaining[1])
        inactive_file,receipt,journal=inactive()
        other.write_bytes(inactive_file.read_bytes())
        other.chmod(0o600)
        other.replace(inactive_file)
        keeper("E_CUT_UNOWNED")
        assert receipt.exists() and not journal.exists()
        verify()
        print("guards: lock, foreign, duplicate archive integrity, pre/post-unlink recovery, replaced inode OK")
        return
    bad=review(remaining[0])
    fail=step("withdraw",False,case="start_error",**bad)
    assert fail["code"]=="E_ACTIVATION_RESTORED"
    step("withdraw",False,**bad)
    verify()
    apply(remaining[1])
    if sys.argv[2]=="cut-rotate":
        state=step("history")["history"][0]
        assert state["generation_id"]==branch["generation_id"] and state["rebuild_required"]
        result=step("preview_history",generation_id=branch["generation_id"],domain=retired[0]["domain"])
        q=result["comparison"]["query"]
        assert q["before"]["dns"]["target"]=="BLOCK" and q["after"]["traffic"]["source"]==retired[0]["owner"]
        assert not result["can_restore"] and result["requires_permission"]
        print("F03 same cut history after rotation, retained exact projection without approval")
    apply(order)
    while remaining:
        apply(remaining[0])
    step("activate",False,**grant)
    assert len(generations)==7
    print("managed rotations OK ms/RSS", samples, "ticket bytes",sum(p.stat().st_size for p in store.iterdir()))
