# SPDX-License-Identifier: GPL-3.0-or-later
"""Synthetic F05 through real configuration, review, approval and activation."""
from __future__ import annotations

from edit_fixture import confirmation

ROOT = "dl.game.example"
MOVE = dict(domain=ROOT, source="sk_download", owner="rule:G.download")
OPTIONS = dict(preserve=MOVE)


def personal():
    def subgroup(name, domain, priority, target, dns="follow"):
        return dict(id="G."+name, owner="G", kind="personal", enabled=True,
                    domain=domain, match="suffix", exit=target, dns=dns, layer=9, priority=priority)
    return [subgroup("download", ROOT, 20, "pool:fixed", "DIRECT"),
            subgroup("pay", "pay.game.example", 10, "pool:fixed"),
            subgroup("call", "voice.game.example", 12, "PROXY", "DIRECT"),
            subgroup("main", "game.example", 40, "PROXY")]


def sources(role):
    down = "+.files.example"
    if role != "current":
        down += "\n+.dl.game.example\n+.patch.steam.example"
    return dict(ads_domain="blocked.audit.example", telegram_domain="+.msg.example",
                sk_download=down, paypal_domain="pay.audit.example")


def exercise(c, args):
    step, trial, cli, rpc = (c[k] for k in ("step","trial","cli","rpc"))
    live, run, etc = c["live"], c["run"], c["etc"]
    saved = etc/"intent.json"
    original = saved.read_bytes()
    a = live.read_bytes()
    base = step("read")["active_generation"]
    raw = trial(ROOT, {})
    assert raw["state"] == "blocked", raw["comparison"].get("missing",raw["state"])
    def check(name, opts=OPTIONS):
        r = trial(name, opts)
        assert r["state"] == "reviewable", (r["state"],r.get("comparison",{}).get("changes"))
        p = r["comparison"]["preserve"]
        assert p["subgroup"]["from"] == dict(layer=9, priority=20)
        assert p["subgroup"]["business"] == "G" and p["effective_position"] == dict(layer=6,priority=10)
        return r
    for name in (ROOT, "unseen."+ROOT, "child.sibling."+ROOT):
        q = check(name)["comparison"]["query"]
        assert q["after"] == q["before"] and q["after"]["traffic"]["target"] == "pool:fixed"
        assert q["after"]["dns"]["target"] == "DIRECT" and q["after"]["dns"]["dns_mode"] == "independent"
        for lane in ("traffic","dns"):
            assert q["uncorrected"][lane]["source"] == q["before_reorder"][lane]["source"] == "sk_download"
    for name,owner in (("cdn.game.example","rule:G.main"),("pay.game.example","rule:G.pay"),
                       ("voice.game.example","rule:G.call"),("blocked.audit.example","ads_domain"),
                       ("patch.steam.example","sk_download")):
        q = check(name)["comparison"]["query"]
        assert q["after"]["traffic"]["source"] == q["after"]["dns"]["source"] == owner
        if owner=="ads_domain":
            assert q["after"]["dns"]["target"] == "BLOCK"
    assert saved.read_bytes() == original and live.read_bytes() == a
    def approve():
        r = check(ROOT)
        step("save",proposal=OPTIONS,fingerprint=r["fingerprint"])
        review = step("review")
        auth = dict(confirm=True, challenge=review["challenge"], permission=True, order_permission=True)
        for k in ("permission","order_permission","confirm"):
            step("approve",False,**dict(auth,**{k:False}))
        g = step("approve",**auth)["grant"]
        return dict(confirm=True, window_confirmed=True, initialize=False, grant_sequence=g["sequence"])
    grant = approve()
    c["env"]["HOMENET_HOT_RELOAD"]="0"
    if args==["pending"]:
        r=step("activate",False,case="pending_left",**grant)
        assert r["code"]=="E_RECOVERY_REQUIRED" and r["exit_code"]==2,(r.get("code"),r.get("exit_code"))
        assert live.read_bytes()==run.read_bytes()==a
        assert step("read")["baseline"]=="recovery_required"
        assert step("activate",False,**grant)["code"]=="E_RECOVERY_REQUIRED"
        print("healthy fallback with uncleared pending: recovery required, not recovered")
        return
    assert step("activate",False,case="start_error",**grant)["activation"]=="previous"
    assert live.read_bytes()==run.read_bytes()==a and step("read")["active_generation"]==base
    step("activate",False,**grant)
    result=step("activate",**approve())
    assert result["applied"] and result["active_generation"]!=base
    b = live.read_bytes()
    def before_download(data):
        text=data.decode().split("\nrules:\n")[1]
        return text.index("DOMAIN-SUFFIX,"+ROOT+",") < text.index("RULE-SET,sk_download,")
    assert not before_download(a) and before_download(b)
    assert b==run.read_bytes() and original==saved.read_bytes()
    def active():
        doc=step("review_saved",domain=ROOT)
        assert doc["scope"]=="registered_intent",doc.get("state")
        q=doc["comparison"]["query"]
        assert q["after"]["dns"]["target"]=="DIRECT" and q["after"]["traffic"]["target"]=="pool:fixed"
        assert doc["comparison"]["preserve"]["effective_position"]==dict(layer=6,priority=10)
    active()
    print("A -> B fail, automatic recovery, new grant, fresh CLI reads both lanes and 6/10", flush=True)
    if args==["provider"]:
        from predecessor_fixture import provider
        return provider(c)
    if args and args[0]=="predecessor":
        from predecessor_fixture import positions
        return positions(c, args[1:])
    if args in (["web"], ["web", "explicit10"], ["web","pages"]):
        from web_fixture import serve
        return serve(c)
    if args==["rollback"]:
        c["download"].write_bytes(b"+.files.example")
        cli("rollback")
        assert live.read_bytes()==run.read_bytes()==a and saved.read_bytes()==original
        assert step("read")["active_generation"]==base
        step("activate",False,**grant)
        print("manual rollback A, grant cannot replay")
        return
    if args==["withdraw"]:
        rm=dict(preserve=MOVE)
        r=step("review_withdraw",remove=rm,domain=ROOT)
        assert r["state"]=="reviewable" and r["requires_restore_download"],r.get("state")
        params=dict(remove=rm,confirm=True,window_confirmed=True,fingerprint=r["fingerprint"],
                    challenge=r["challenge"],permission=r["comparison"]["requires_permission"],
                    order_permission=False,accept_scope_change=r["requires_scope_confirmation"])
        step("withdraw",False,**params)
        step("withdraw",restore_download=True,**params)
        assert not before_download(live.read_bytes()) and original==saved.read_bytes()
        cli("rollback",success=False)
        print("withdraw confirmed, no ordinary rollback resurrection")
        return

    if args==["renewal"]:
        delta=sources("candidate")
        delta["ads_domain"]+="\nextra-block.example"
        key=c["capture"](c["model"],"3"*40,c["fixture"](c["model"],delta),c["tmp"]).stem
        index,_=c["project_locked"](c["tmp"],key,**c["inputs"])
        gen=c["receipt_digest"](index)
        c["stage_locked"](c["tmp"],key,c["oc"],gen,**c["inputs"])
        c["current"].write_bytes(c["next_bytes"])
        c["candidate"].write_bytes(index)
        c["receipt"].write_text(c["roots"][1]+"\n"+gen+"\n")
        assert trial(ROOT,{})["state"]!="reviewable"
        q=check(ROOT)["comparison"]["query"]
        assert q["before"]==q["after"] and q["before"]["traffic"]["source"]==MOVE["owner"]
        assert check("extra-block.example")["comparison"]["query"]["after"]["dns"]["target"]=="BLOCK"
        step("activate",**c["auth"](OPTIONS))
        active()
        assert original==saved.read_bytes() and before_download(live.read_bytes())
        print("renewal retains subgroup binding and new unrelated ad block")
        return
    assert args==["personal"]
    import json
    import subprocess
    for layer,priority in ((9,25),(6,10),(6,11)):
        v=rpc("intent_get",{})
        doc=v["intent"]
        row=next(r for r in doc["business"]["rules"] if r["id"]=="G.download")
        row.update(layer=layer,priority=priority)
        doc["service_routes"]={"telegram":"pool:fixed"}
        if layer==9:
            req=dict(intent=doc,base_revision=v["revision"])
            report=rpc("intent_set",dict(req,business_review=dict(mode="preview")))["business_review"]
            assert report["blocked"] and any(x["code"]=="UPSTREAM_TAKEOVER" for x in report["issues"])
            for form in (req,dict(req,business_review=dict(mode="confirm",fingerprint=report["fingerprint"],
                                                          permission=True,changes=True))):
                p=subprocess.run([c["core"],"__rpcd","call","intent_set"],input=json.dumps(form).encode(),
                    env=c["env"],check=True,timeout=5,capture_output=True)
                assert not json.loads(p.stdout)["ok"]
            assert original==saved.read_bytes() and live.read_bytes()==b
            print("9/25 draft UPSTREAM_TAKEOVER; confirm and ordinary write refused")
            continue
        rpc("intent_set",confirmation(rpc,doc,v["revision"]))
        assert trial(ROOT,OPTIONS)["state"]!="reviewable"
        r=step("review_saved",domain=ROOT)
        assert r["state"]=="reviewable", r["state"]
        assert r["comparison"]["preserve"]["effective_position"]==dict(layer=layer,priority=priority)
        assert r["personal"]["subgroup_id"]=="G.download"
        assert r["personal"]["saved_declared_position"]==dict(layer=layer,priority=priority)
        assert r["personal"]["active_effective_position"]["layer"]==6
        form=dict(confirm=True,window_confirmed=True,permission=True,order_permission=True,
                  accept_scope_change=r["requires_scope_confirmation"],personal_permission=r["requires_personal_permission"],
                  fingerprint=r["fingerprint"],challenge=r["challenge"])
        result=step("apply_saved",**form)
        assert result["applied"] and before_download(live.read_bytes())
        after=step("review_saved",domain="one.msg.example")["comparison"]["query"]["after"]
        assert after["traffic"]["target"]==after["dns"]["target"]=="pool:fixed"
        r=step("review_withdraw",remove=OPTIONS,domain=ROOT)
        assert r["state"]=="correction_recheck_required" and r["reason"]=="personal_order_in_use" and "challenge" not in r,r["state"]
        print("saved then applied position",layer,priority,"and fixed Telegram; withdrawal fenced")
