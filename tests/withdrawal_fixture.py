# SPDX-License-Identifier: GPL-3.0-or-later
"""Withdraw materialized changes using only the retained local proof."""
from __future__ import annotations

from public_fixture import ADS, HOST, TG


def exercise(ctx, mode):
    step, cli = ctx["step"], ctx["cli"]
    live, run, etc = ctx["live"], ctx["run"], ctx["etc"]
    if mode=="retire":
        return retire(ctx)
    grant=None
    if mode in ("withdraw-all","withdraw-limit"):
        grant, _ = retire(ctx, True)
    private = (etc/"intent.json").read_bytes()
    ctx["env"]["HOMENET_HOT_RELOAD"] = "0"
    original = live.read_bytes()
    root = ctx["roots"][1]
    directory = ctx["providers"]/("hn5-"+root)
    state = step("read")
    pending = state["draft"]
    first, second, *others = pending["proposal"]["exceptions"]
    order = pending["proposal"]["preserve"]
    ids = {state["active_generation"]}

    def query(domain):
        return step("review_saved", domain=domain)["comparison"]["query"]["after"]

    def prepare(remove, domain):
        r = step("review_withdraw", domain=domain, remove=remove)
        assert r["state"] == "reviewable" and r["scope"] == "active_withdrawal", r.get("state")
        q = r["comparison"]["query"]
        args = dict(remove=remove, confirm=True, window_confirmed=True, fingerprint=r["fingerprint"],
                    challenge=r["challenge"], restore_ads=r["requires_restore_ads"],
                    restore_download=r["requires_restore_download"],
                    permission=r["comparison"]["requires_permission"],
                    order_permission=r["requires_order_confirmation"],
                    accept_scope_change=r["requires_scope_confirmation"])
        assert q["before"] != q["after"] == q["uncorrected"]
        assert step("read")["head"] == r["head"]
        return q, args

    def commit(args):
        for key in ("restore_ads","restore_download","window_confirmed","confirm","order_permission",
                    "permission","accept_scope_change"):
            if args[key]:
                step("withdraw",False,**dict(args, **{key:False}))
        out = step("withdraw", **args)
        assert out["draft"] == pending and out["active_index"] == root and out["applied"]
        assert out["active_generation"] not in ids and out.get("grant")==state.get("grant")
        ids.add(out["active_generation"])
        step("withdraw",False,**args)
        assert live.read_bytes() == run.read_bytes() and (etc/"intent.json").read_bytes() == private
        cli("rollback", success=False)
        assert live.read_bytes() == run.read_bytes() and step("read")["head"] == out["head"]
        return out

    def denied(name):
        answer = query(name)
        assert (answer["traffic"]["target"], answer["dns"]["target"]) == ("REJECT","BLOCK")
        assert answer["traffic"]["source"] == answer["dns"]["source"] == ADS

    one = dict(exceptions=[first])
    both = dict(exceptions=[first,second],preserve=order)
    for bad in ({},dict(exceptions=[second,second]),dict(exceptions=[dict(first,owner="other")]),
                dict(preserve=dict(order,domain="temporary.msg.example"))):
        r = step("review_withdraw",False,remove=bad) if not bad else step("review_withdraw",remove=bad)
        assert "challenge" not in r
    q, a = prepare(one,HOST)
    assert q["before"]["traffic"]["source"] == TG and q["after"]["dns"]["target"] == "BLOCK"
    step("withdraw",False,**dict(a,remove=dict(exceptions=[second])))
    assert step("read")["head"] == state["head"]
    if mode=="withdraw-limit":
        assert len(others)==4
        out=commit(a)
        assert len(out["active_recipe"]["cuts"])==5
        def snapshot():
            return (step("read"),live.read_bytes(),run.read_bytes(),
                    {f.name:f.read_bytes() for f in directory.iterdir()},
                    (etc/"intent.json").read_bytes(),(ctx["tmp"]/"init.log").read_bytes())
        before=snapshot()
        blocked=step("review_withdraw",remove=dict(exceptions=[second]),domain=second["domain"])
        assert blocked["state"]=="derived_limit" and "challenge" not in blocked
        assert blocked["comparison"]["query"]["after"]["dns"]["target"]=="BLOCK"
        assert snapshot()==before
        assert len(list(directory.glob("*-cut-*.txt")))==2
        denied(HOST)
        assert query(second["domain"])["dns"]["source"]==second["owner"]
        for action in others:
            assert query(action["domain"])["traffic"]["source"]==TG
        q,a=prepare(dict(preserve=order),"sibling.msg.example")
        assert len(commit(a)["active_recipe"]["cuts"])==5
        assert query("sibling.msg.example")["traffic"]["source"]=="sk_download"
        q,a=prepare(dict(exceptions=[second]+others),second["domain"])
        print("6 -> 5 -> 4 blocked, draft, unused grant, live files and init calls unchanged; order withdrawn")
    elif mode == "withdrawal":
        # An extra file that looks like a cut remains untouched even at
        # the two-file limit. Only the test that created it may remove it.
        foreign=directory/("ads_domain-cut-"+"0"*64+".txt")
        foreign.write_bytes(b"manual")
        full=step("withdraw",False,**a)
        assert full["code"]=="E_DERIVED_LIMIT" and foreign.read_bytes()==b"manual"
        assert live.read_bytes()==original and step("read")["head"]==state["head"]
        foreign.unlink()
        r = step("withdraw",False,case="start_error",**a)
        assert r["code"] == "E_ACTIVATION_RESTORED" and original == live.read_bytes() == run.read_bytes(), r
        assert query(HOST)["traffic"]["source"] == TG
        step("withdraw",False,**a)
        q, a = prepare(one,HOST)
        assert commit(a)["modified"]
        denied(HOST)
        assert query(second["domain"])["traffic"]["source"] == second["owner"]
        assert query("sibling.msg.example")["dns"]["source"] == TG
        files=list(directory.glob("*-cut-*.txt"))
        assert len(files)==2 and sum(HOST in p.read_text().splitlines() for p in files)==1
        q,a = prepare(dict(exceptions=[second]),second["domain"])
        assert q["before"]["traffic"]["source"] == second["owner"] and commit(a)["modified"]
        denied(HOST)
        denied(second["domain"])
        q,a = prepare(dict(preserve=order),"sibling.msg.example")
        assert q["before"]["dns"]["source"]==TG and q["after"]["dns"]["source"]=="sk_download"
    else:
        q,a = prepare(both,HOST)
    final = commit(a)
    if grant:
        step("review_grant",False)
        step("activate",False,**grant)
        assert step("read")["grant"]==state["grant"]
    assert not final["modified"] and "cuts" not in final["active_recipe"] and "order" not in final["active_recipe"]
    denied(HOST)
    denied(second["domain"])
    denied("x.other.example")
    for item in others:
        denied(item["domain"])
    assert query("another.msg.example")["traffic"]["source"] == "sk_download"
    text=live.read_text()
    assert "ads_domain-cut-" not in text and text.index("RULE-SET,sk_download,") < text.index("RULE-SET,telegram_domain,")
    step("activate",False,**ctx["arg"])
    print(mode,"IDs",len(ids),"derived",len(list(directory.glob("*-cut-*.txt"))),
          "ledger",next((etc/"public-plan").iterdir()).stat().st_size,"OK")


def retire(ctx, grant_only=False):
    from scripts.public_rules.local_index import project_locked, receipt_digest
    from scripts.public_rules.stage import stage_locked
    from public_fixture import fixture
    from public_replay import capture

    step, trial, etc, model, tmp = (ctx[k] for k in ("step","trial","etc","model","tmp"))
    before = ctx["roots"][1]
    ctx["current"].write_bytes(ctx["next_bytes"])
    opts = ctx["pending"]["proposal"]
    keep = dict(preserve=opts["preserve"],exceptions=opts["exceptions"][1:],retire_obsolete=True)
    def stage(data,rev):
        key = capture(model,rev*40,fixture(model,data),tmp).stem
        raw, _ = project_locked(tmp,key,**ctx["inputs"])
        root = receipt_digest(raw)
        stage_locked(tmp,key,ctx["oc"],root,**ctx["inputs"])
        ctx["candidate"].write_bytes(raw)
        ctx["receipt"].write_text(before+"\n"+root+"\n")
        return root
    raw = ctx["changes"]
    if grant_only:
        stage(dict(raw, **{ADS:raw[ADS]+"\nz.example"}),"5")
        step("cancel")
        grant = ctx["auth"](opts)
        draft = step("save",proposal=opts,fingerprint=trial("",opts)["fingerprint"])["draft"]
        return grant,draft
    stage(dict(raw, **{ADS:raw[ADS]+"\n+."+HOST}),"5")
    assert trial(HOST,keep)["state"]=="correction_recheck_required"
    future=stage(dict(raw, **{ADS:raw[ADS].replace(HOST+"\n","")}),"6")
    assert trial(HOST,opts)["state"]=="correction_recheck_required"
    r=trial(HOST, keep)
    assert r["state"]=="reviewable",r["state"]
    c=r["comparison"]
    assert c["retire_obsolete"] and c["continuity"][0]["state"]=="retire_obsolete"
    assert c["query"]["before"]==c["query"]["uncorrected"]==c["query"]["after"]
    step("save", replace_draft=True,proposal=keep,fingerprint=r["fingerprint"])
    review=step("review",domain="pay.audit.example")
    q=review["comparison"]["query"]
    assert q["before"]==q["after"] and q["uncorrected"]["dns"]["target"]=="BLOCK"
    args=dict(challenge=review["challenge"],confirm=True,permission=True,order_permission=True,accept_scope_change=True)
    step("approve",False,**args)
    approval=step("approve",confirm_retirement=True,**args)
    arg=dict(grant_sequence=approval["grant"]["sequence"],initialize=False,confirm=True,window_confirmed=True)
    out=step("activate",**arg)
    assert out["active_index"]==future and out["active_recipe"]["cuts"]==keep["exceptions"]
    assert step("review_saved",domain=HOST)["comparison"]["query"]["after"]["traffic"]["source"]==TG
    ctx["cli"]("rollback")
    assert step("read")["active_index"]==before
    step("activate",False,**arg)
    print("obsolete upstream ad retired, renewal separated, rollback and spent authorization OK")
