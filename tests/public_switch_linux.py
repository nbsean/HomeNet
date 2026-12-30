# SPDX-License-Identifier: GPL-3.0-or-later
"""Run only in a disposable network-none Linux container with a local binary.

All config, init, CLI, controller and provider paths are private to this run.
No real traffic, service manager or real MRS files are involved.
"""
from __future__ import annotations

import json, os, subprocess, sys, tempfile, time
from pathlib import Path
from uuid import UUID

sys.path[:0] = [str(Path.cwd()), str(Path.cwd() / "tests")]
from public_fixture import OLD, NEW, ADS, HOST, TG, fixture

if sys.argv[2:3] in (["rotate"], ["http-rotate"]):
    from keeper_replay import catalog, capture, digest, open_lock, project_locked, receipt_digest, stage_locked
else:
    from public_replay import catalog, capture, digest, open_lock, project_locked, receipt_digest, stage_locked

core = Path(sys.argv[1]).resolve(strict=True)
async_test = sys.argv[-1:] == ["async"]
if async_test:
    sys.argv.pop()
model = catalog()
sealed_test = sys.argv[2:4]==["subgroup","exact"] and len(sys.argv)==5
corrected_rotation = sys.argv[2:3] == ["corrected-rotate"]
managed_cut = corrected_rotation or sys.argv[2:3] in (["cut-rotate"], ["cut-guards"])


def rpc(method, obj):
    cmd = [core, "__rpcd", "call", method]
    result = subprocess.run(cmd, input=json.dumps(obj).encode(), capture_output=True,
                            env=env, check=True, timeout=5)
    response = json.loads(result.stdout)
    assert response["ok"] and response["method"] == method, (method,response.get("code"),response.get("errors"))
    return response


def prepare():
    rpc("secret_set", dict(ref="sub_a", type="url", value="https://sub.example.invalid/synthetic-only"))
    if sys.argv[2:4]==["subgroup","provider"]:
        rpc("secret_set", dict(ref="sub_b",type="url",value="https://sub.example.invalid/other"))
    doc = dict(schema_version=5, airports=[dict(id="s1", role="standard", priority=1,
               subscription_ref="sub_a")], business=dict(preset="balanced", rules=[]))
    if sys.argv[2:3] in (["restore"],["subgroup"]):
        node_id = UUID(hex="1"*8 + "2"*4 + "3"*4 + "4"*4 + "5"*12, version=4)
        rpc("secret_set",dict(ref="node_b",type="node",fields=dict(protocol="vless-reality",
            server="198.51.100.8",port="443",uuid=str(node_id),public_key="A"*43)))
        doc.update(self_nodes=[dict(id="n1",region="US",node_ref="node_b",mode="direct",via=None)],
                   self_pools=[dict(id="fixed",members=["n1"])])
    if sys.argv[2:3] == ["subgroup"]:
        from subgroup_fixture import personal
        doc["business"]["rules"] = personal()
        if sys.argv[3:4] == ["exact"]:
            doc["business"]["standalone"] = [dict(domain="dns.game.example", exit="pool:fixed")]
        if "pages" in sys.argv:
            for i in range(18):
                doc["business"]["rules"].append(dict(id=f"extra{i}", owner="G",
                    kind="personal", match="exact", domain=f"extra{i}.example", enabled=True,
                    exit="PROXY", dns="DIRECT", layer=9, priority=200+i))
    req = dict(base_revision=0, intent=doc, business_review=dict(mode="preview"))
    rev = rpc("intent_set", req)["business_review"]
    req["business_review"] = dict(mode="confirm", changes=True, permission=rev["requires_permission"],
                                  fingerprint=rev["fingerprint"])
    assert rpc("intent_set",req)["revision"] == 1


with tempfile.TemporaryDirectory() as tmp:
    tmp = Path(tmp)
    etc, oc, work = tmp/"etc/homenet", tmp/"etc/openclash", tmp/"work"
    for path in (etc,oc,work,oc/"proxy_provider"):
        path.mkdir(mode=0o700, parents=True)
    stub = tmp/"test-core"
    stub.write_text("""#!/bin/sh
set -eu
if [ "$1" = -v ]; then echo 'Mihomo Meta v1.20.0 linux amd64'; exit 0; fi
if [ "$1" != -d ]; then exit 0; fi
if [ "$2" = "$OPENCLASH_DIR" ]; then
  echo private-canary:regular-core-output
  echo private-canary:regular-core-warning >&2
  echo checked >> "$TRIAL/restore-check"
  exit 0
fi
[ "$1" = -d ] && [ "$2" = "$PWD" ] && [ "$3" = -t ] && [ "$4" = -f ] && [ -s "$5" ]
if ! grep -q hn5- "$5";then exit 0;fi
[ -s "$PWD/proxy_provider/sub_s1.yaml" ]
[ -s "$PWD/GeoSite.dat" ]
test -s ./rule_provider/hn5-*/telegram_domain-*.mrs
echo run >> "$TRIAL/count"
echo private-canary >&2
case "$CASE" in
 record) cp -R "$2" "$TRIAL/saved" ;;
 corrupt) echo bad > "$(echo ./rule_provider/hn5-*/ads_domain-cut-*.txt)" ;;
 raw) echo bad > "$(echo ./rule_provider/hn5-*/ads_domain-*.mrs)" ;;
 change) echo bad >> "$5" ;;
 swap) echo bad > "$HOMENET_ETC/public-review.lock" ;;
 fail) exit 1 ;;
 hold) touch "$TRIAL/entered"; sleep 1 ;;
esac
exit 0
""")
    stub.chmod(0o700)
    env = dict(BACKUP_DIR=str(tmp/"backups"),HOMENET_ETC=str(etc),OPENCLASH_DIR=str(oc),HOMENET_SHARE_DIR=str(Path.cwd()),
               CORE_BIN=str(stub),TMPDIR=str(work),TRIAL=str(tmp),PATH="/bin:/usr/bin",GOMAXPROCS="2")
    prepare()
    tool = tmp/"converter"
    tool.write_bytes(b'#!/bin/sh\nset -eu\n[ "$1 $2 $3" = "convert-ruleset domain mrs" ]\ntail -n +2 "$4" > "$5"\n')
    tool.chmod(0o700)
    geo = b"region.example\n"
    inputs = dict(tool=tool,checksum=digest(tool.read_bytes()),geosite=(geo,digest(geo)))
    (oc/"GeoSite.dat").write_bytes(b"synthetic-only")
    (oc/"proxy_provider/sub_s1.yaml").write_bytes(b"proxies: []\n")
    measure = sys.argv[2:4] == ["restore", "measure"]
    roots = []
    for role, revision in (("current",OLD),("candidate",NEW)):
        # A new ad captures the default chat service.
        changes={"paypal_domain":"pay.audit.example",TG:"+.msg.example\n"+HOST,"sk_download":"+.files.example"}
        if managed_cut or sys.argv[2:]==["withdraw-limit"]:
            changes[TG]+="".join("\nextra%d.example"%i for i in range(4))
        if role=="candidate":
            changes["sk_download"]+="\n+.msg.example"
            changes[ADS]="pay.audit.example\n"+HOST+"\n+.other.example\n"+"\n".join(f"block{x:05}.example" for x in range(12 if corrected_rotation else 12000))
            if sys.argv[2:4] == ["restore","previous-cost"]:
                from saved_bench import populate
                populate(changes, ADS, "large")
            if measure:
                from saved_bench import populate
                populate(changes, ADS, sys.argv[4])
            if managed_cut or sys.argv[2:]==["withdraw-limit"]:
                changes[ADS]+="".join("\nextra%d.example"%i for i in range(4))
        if sys.argv[2:3] == ["subgroup"]:
            from subgroup_fixture import sources
            changes = sources(role)
            if sys.argv[3:4] == ["exact"] and role == "candidate":
                from download_fixture import CLAIMS
                changes["sk_download"] += "\n" + "\n".join(CLAIMS)
            if sys.argv[3:4]==["packages"] and role=="candidate":
                changes[ADS]+="\npay.audit.example\nad.msg.example"
        key = capture(model,revision,fixture(model,changes),tmp).stem
        source,gaps = project_locked(tmp,key,**inputs)
        gen = receipt_digest(source)
        roots.append(gen)
        (etc/f"public-{role}.rules").write_bytes(source)
        if corrected_rotation and role=="current":
            from cut_fixture import stage
            (etc/"public-candidate.rules").write_bytes(source)
            (oc/"rule_provider").mkdir(exist_ok=True)
            stage(dict(globals(), roots=[gen,gen]))
            continue
        if (managed_cut or sealed_test) and role=="candidate":
            from cut_fixture import stage
            stage(globals(),sys.argv[4] if sealed_test else None)
            continue
        staged = stage_locked(tmp,key,oc,gen,**inputs)
        print(role, staged["files"],staged["bytes"],"raw bytes",len(source),"HND2 bytes")
        assert not staged["controlled"] and staged["scope"]["personal"]=="local_only"
    receipt = etc/"public-review.lock"
    receipt.write_text("\n".join(roots)+"\n")
    providers=oc/"rule_provider"
    info=open_lock(tmp,key,model)["sources"]
    for name, rec in info.items():
        if rec["origin"]=="sukka" or model["sources"][name]["format"]=="ipcidr":
            ext = ".txt" if rec["origin"]=="sukka" else ".mrs"
            (providers/(name+ext)).write_bytes((tmp/"blobs"/rec["sha256"]).read_bytes())
    move=dict(domain="one.msg.example",owner=TG,source="sk_download")
    cut=dict(domain=HOST,owner=TG,source=ADS)
    def trial(host,opts,ok=True):
        query=dict(query="packages:"+host,draft=opts)
        if ok:
            body=rpc("network_review",query)
            assert not body["public_switch"] and not body["controlled"] and body["runtime"]=="unverified"
            return body
        p=subprocess.run([core,"__rpcd","call","network_review"],env=env,input=json.dumps(query).encode(),capture_output=True)
        assert json.loads(p.stdout)["ok"] is False
    # Run only in the throwaway network-none Linux fixture.
    binaries=tmp/"bin"
    binaries.mkdir()
    def program(name,body):
        p=binaries/name
        p.write_text("#!/bin/sh\nset -eu\n"+body+"\n")
        p.chmod(0o700)
        return str(p)
    live=oc/"config"/"HomeNet-v4.yaml"
    run=oc/live.name
    live.parent.mkdir()
    (tmp/"etc/config").mkdir(parents=True)
    (tmp/"etc/config/openclash").write_text("config openclash 'config'\n option enable '1'\n")
    init=program("oc-init",r'''
echo "$1" >> "$TRIAL/init.log"
if [ "$1" = start ] && [ -f "$LIVE" ];then
 if [ "$CASE" = double_error ];then exit 1; fi
 if [ "$CASE" = pending_left ]; then
   if [ ! -e "$TRIAL/failed-start" ]; then touch "$TRIAL/failed-start"; exit 1; fi
   mv "$BACKUP_DIR/tx-state.json" "$TRIAL/retained-marker"
   mkdir "$BACKUP_DIR/tx-state.json"
   touch "$BACKUP_DIR/tx-state.json/sentinel"
 fi
 if [ "$CASE" = start_error ] && [ ! -e "$TRIAL/failed-start" ];then
  touch "$TRIAL/failed-start"
  exit 1
 fi
 if [ "$CASE" = receipt_failure ]; then mkdir "$HOMENET_RUN_DIR/tasks/public.detail"; fi
 cp "$LIVE" "$RUNTIME_ACTIVE_CFG"
 if [ -e "$TRIAL/drift-runtime" ];then
   sed -i 's/RULE-SET,telegram_domain,[[:alnum:]_-]*/RULE-SET,telegram_domain,REJECT/' "$RUNTIME_ACTIVE_CFG"
 fi
 if [ "$CASE" = refresh ]; then
  printf '\ntrigger.msg.example\n' >> "$OPENCLASH_DIR/rule_provider/sk_download.txt"
 fi
 if [ "$CASE" = drift ] && [ ! -e "$TRIAL/drift" ];then
  touch "$TRIAL/drift"
  echo "# changed" >> "$LIVE"
 fi
fi
''')
    program("uci",r'''
st="$TRIAL/uci"
case "$1" in
-q) [ "$2" = get ] && { v=$(grep -F "$3=" "$st" 2>/dev/null | tail -n 1); [ -n "$v" ] && { echo "${v#*=}"; exit 0; }; exit 1; };;
set) echo "$2" >> "$st";;
esac
exit 0
''')
    program("curl",r'''
export LC_ALL=C
case "$*" in
*'/configs?'*) echo PUT >> "$TRIAL/puts"; printf '\n204:0\036'; exit;;
*'/providers/rules'*) b=$(/usr/bin/python3 - <<'PY'
import os,re,json
from pathlib import Path
p=Path(os.environ["RUNTIME_ACTIVE_CFG"])
q=Path(str(p)+".homenet-new")
s=(q if q.is_file() else p).read_text().split("\nrule-providers:\n")[1].split("\nrules:\n")[0]
print(json.dumps({"providers":{k.strip('"'):{"ruleCount":1} for k in re.findall('^  ([^ \\n].*):$',s,re.M)}}))
PY
);;
*'/providers/proxies'*) b='{"providers":{"sub_s1":{"proxies":[{"name":"synthetic"}]}}}';;
# A managed switch also verifies the fresh, URL-specific Proxies sample.
*'/proxies/Proxies/delay?'*'expected=204&url='*)
    date -u +%Y-%m-%dT%H:%M:%S.%NZ > "$TRIAL/daily-at"
    b='{"delay":20}';;
*'/proxies/Proxies')
    b=$(printf '{"extra":{"https://www.gstatic.com/generate_204":{"alive":true,"history":[{"time":"%s","delay":20}]}}}' "$(cat "$TRIAL/daily-at")");;
*'/delay?'*) b='{"delay":20}';;
*'generate_204'*) printf '\n204'; exit;;
*) b='{}';;
esac
printf '%s\n200:%s\036' "$b" "${#b}"
''')
    env.update(RUNTIME_ACTIVE_CFG=str(run),RUNTIME_CORE_SMART="0",
        PROBE_ATTEMPTS="1",MIN_FREE_MIB="0",APPLY_SETTLE_SECS="0",PROBE_SERVICE_CMD="true",
        PROBE_URL="http://127.0.0.1:1/generate_204",RESTORE_ROOT=str(tmp),SNAPSHOT_ROOT=str(tmp),
        PATH=str(binaries)+":/usr/bin:/bin",LIVE=str(live),OPENCLASH_INIT=init,CASE="ok")
    state=oc/"sec_providers/.staging/v4"
    head="empty"
    timed = Path("/usr/bin/time").is_file()
    def step(action, expect=True,case="ok",**kw):
        global head
        args=dict(action=action,**kw)
        if action!="read": args.setdefault("head",head)
        timing=tmp/("perf-"+case)
        start=time.monotonic()
        prefix=["/usr/bin/time","-f","%U %S %M","-o",str(timing)] if timed else []
        p=subprocess.run(prefix+[core,"sync","--public-plan"],env=dict(env,CASE=case),input=json.dumps(args).encode(),capture_output=True,timeout=40)
        ms=(time.monotonic()-start)*1000
        if (p.returncode==0)!=expect:raise AssertionError((action,p.returncode,p.stdout[:230],p.stderr.decode()[-540:]))
        if action in ("history","preview_history","review_saved","preview_predecessor"):assert len(p.stdout)<=48<<10
        # Consume the complete machine response on success and on failure.
        assert b"private-canary" not in p.stdout + p.stderr, action
        o=json.loads(p.stdout)
        if "head" in o:head=o["head"]
        if action in ("restore_history","activate","apply_saved","withdraw","review_withdraw","preview_history"):print(action,o.get("code",o.get("state")),o.get("exit_code"),round(ms,3),timing.read_text().strip() if timed else "",flush=True)
        return o
    def auth(opts,init=False):
        test=trial("",opts)
        assert test['state']=='reviewable',test['state']
        step("save",fingerprint=test["fingerprint"],proposal=opts)
        r=step("review")
        a=step("approve",confirm=True,challenge=r["challenge"],permission=r["comparison"].get("requires_permission",False) or bool(opts),order_permission="preserve" in opts)
        return dict(grant_sequence=a['grant']['sequence'],confirm=True,window_confirmed=True,initialize=init)
    current=etc/"public-current.rules"
    candidate=etc/"public-candidate.rules"
    next_bytes=candidate.read_bytes()
    candidate.write_bytes(current.read_bytes())
    receipt.write_text((roots[0]+"\n")*2)
    download=providers/"sk_download.txt"
    incoming=download.read_bytes()
    download.write_bytes(b"+.files.example")
    def cli(*args,success=True):
        proc=subprocess.run([core,*args],env=env,capture_output=True,timeout=45)
        assert (proc.returncode==0)==success,(args,proc.returncode,proc.stderr.decode()[-540:])
        return True
    # No initial registration. Reject before stop and before spending consent.
    no_base=auth({},True)
    assert step("activate",False,accept_unverified_http=True,**no_base)["code"]=="E_BASELINE_REQUIRED"
    assert not (tmp/"init.log").exists() and step("read")["grant"]
    step("revoke")
    cli("sync")
    ordinary=json.loads((state/"active.json").read_text())["generation_id"]
    cli("apply","--generation",ordinary,"--window")
    (oc/"proxy_provider/sub_s1.yaml").write_bytes(b"proxies: []\n")
    cli("sync")
    ordinary=json.loads((state/"active.json").read_text())["generation_id"]
    if sys.argv[2:3]==["http-rotate"]:
        from rotation_fixture import rotation
        rotation(globals(), sys.argv[3], ordinary=True)
        sys.exit(0)
    private_intent=(etc/"intent.json").read_bytes()
    if sys.argv[2:4]==["subgroup","enroll"]:
        from web_fixture import serve
        serve(globals(), packages=True)
        sys.exit(0)
    arg=auth({},True)
    step("activate",False,**dict(arg,window_confirmed=False))
    step("activate",False,**dict(arg,initialize=False))
    assert step("activate",False,**arg)["code"]=="E_UNVERIFIED_HTTP"
    arg["accept_unverified_http"]=True
    assert step("review_grant")["activation"]=="unverified_http"
    if sys.argv[2:]==["ordinary"]:
        env["MIN_FREE_MIB"]="1073741824"
        step("activate",False,**arg)
        assert not (etc/"public-proofs").exists()
        assert step("read")["grant"]["sequence"]==arg["grant_sequence"]
        assert not (tmp/"init.log").exists() or not (tmp/"init.log").read_bytes().endswith(b"stop\n")
        env["MIN_FREE_MIB"]="0"
        print("snapshot space failure before index storage")
    a=step("activate",**arg)
    assert a["applied"] and not a["public_switch"]
    assert roots[0] in live.read_text() and live.read_bytes()==run.read_bytes()
    print("initial generation registered")
    previous=live.read_bytes()
    step("activate",False,**arg)
    assert step("read")["activation"]=="registered"
    assert cli("sync",success=False)
    cli("apply","--generation",ordinary,"--window",success=False)
    assert live.read_bytes()==previous
    if sys.argv[2:]==["ordinary"]:
        resume=dict(confirm=True,accept_unverified_http=True)
        step("resume_http",False,**resume)
        cli("rollback")
        plain = step("read")
        assert plain["active_index"]=="" and plain["activation"]=="unverified_http"
        assert plain["baseline"]=="uncontrolled"
        cli("sync",success=False)
        step("resume_http",False,confirm=True,accept_unverified_http=False)
        assert step("resume_http",**resume)["state"]=="ordinary"
        step("activate",False,**arg)
        cli("sync")
        print("explicit return to ordinary after verified rollback")
        sys.exit(0)
    candidate.write_bytes(next_bytes)
    receipt.write_text("\n".join(roots)+"\n")
    download.write_bytes(incoming)
    if sys.argv[2:4]==["subgroup","packages"]:
        from web_fixture import serve
        serve(globals(), packages=True)
        sys.exit(0)
    direct_step = step
    if async_test:
        from public_task_fixture import install
        install(globals())
    if sys.argv[2:3] == ["subgroup"]:
        if sys.argv[3:4] == ["exact"]:
            from download_fixture import exercise, sealed
            (sealed if sealed_test else exercise)(globals())
            sys.exit(0)
        from subgroup_fixture import exercise
        exercise(globals(), sys.argv[3:])
        if async_test and sys.argv[3:] == ["personal"]:
            from public_task_fixture import positions
            positions(globals())
        sys.exit(0)
    adjust=dict(preserve=move,exceptions=[cut,dict(cut,domain="pay.audit.example",owner="paypal_domain")])
    if managed_cut or sys.argv[2:]==["withdraw-limit"]:
        adjust["exceptions"].extend(dict(cut,domain="extra%d.example"%i) for i in range(4))
    if sys.argv[2:3]==["restore"] or sys.argv[2:] in (["corrected"], ["continuation"], ["withdrawal"], ["withdraw-all"], ["retire"]):
        adjust["exceptions"].append(dict(move,domain="temporary.msg.example"))
    arg=auth(adjust)
    step("activate",False,case="fail",**arg)
    # Same content but changed identity after approval.
    original=candidate.read_bytes()
    candidate.write_bytes(original)
    assert step("activate",False,**arg)["code"]=="E_CONFLICT"
    step("revoke")
    arg=auth(adjust)
    # An unrelated proposal must not be consumed with the original grant.
    pending=step("save",proposal=adjust,fingerprint=trial("",adjust)["fingerprint"])["draft"]
    old_head=head
    # The whole reviewed change, including the private precheck, uses
    # the same writer lock. Competing writers must fail without queuing.
    from concurrent.futures import ThreadPoolExecutor
    with ThreadPoolExecutor(max_workers=1) as pool:
        future=pool.submit(step, "activate", case="hold", **arg)
        deadline=time.monotonic()+8
        while not (tmp/"entered").exists():
            assert not future.done() and time.monotonic()<deadline
            time.sleep(0.01)
        assert step("revoke",False)["code"]=="E_BUSY"
        assert step("activate",False,**arg)["code"]=="E_BUSY"
        x=future.result()
    print("concurrent revoke and duplicate activation blocked")
    assert x["applied"] and x["generation_id"]!=a["generation_id"]
    assert x["draft"]==pending and step("read")["draft"]==pending
    if measure:
        from saved_bench import run
        run(globals(),sys.argv[4:])
        sys.exit(0)
    if sys.argv[2:3]==["history"]:
        from history_fixture import exercise
        exercise(globals())
        sys.exit(0)
    if sys.argv[2:3]==["restore"]:
        from restore_fixture import exercise
        exercise(globals())
        sys.exit(0)
    if corrected_rotation:
        from corrected_rotation import exercise
        exercise(globals())
        sys.exit(0)
    if managed_cut:
        from cut_fixture import exercise
        exercise(globals())
        sys.exit(0)
    if sys.argv[2:] in (["withdrawal"],["withdraw-all"],["withdraw-limit"],["retire"]):
        from withdrawal_fixture import exercise
        exercise(globals(),sys.argv[2])
        sys.exit(0)
    if sys.argv[2:]==["continuation"]:
        from continuation_fixture import exercise
        exercise(globals())
        sys.exit(0)
    if sys.argv[2:]==["corrected"]:
        from corrected_fixture import exercise
        exercise(globals())
        sys.exit(0)
    step("cancel")
    assert step("review_saved",False)["code"]=="E_NO_CHANGES"
    assert (tmp/"puts").exists()
    print("updated",len((tmp/"puts").read_text().splitlines()))
    assert b"ads_domain-cut-" in live.read_bytes()
    step("activate",False,head=old_head,**arg)
    assert live.read_bytes().count(b"ads_domain-cut-")==1
    assert digest(next((providers/("hn5-"+roots[1])).glob("*-cut-*.txt")).read_bytes()).encode() in live.read_bytes()
    assert not (tmp/"backups/pending").exists()
    # B's cache is not evidence for A, even for direct CLI rollback.
    before=step("read")
    download.write_bytes(incoming+b"\ntrigger.msg.example")
    assert step("review_saved",False,domain=HOST)["code"]=="E_PRECHECK_FAILED"
    signals=(tmp/"init.log").read_bytes()
    data=live.read_bytes()
    cli("rollback",success=False)
    assert signals==(tmp/"init.log").read_bytes() and live.read_bytes()==data
    assert step("read")["head"]==before["head"] and not (tmp/"backups/pending").exists()
    download.write_bytes(b"+.files.example")
    # A refresh while restarting prevents reconciliation. Keep pending
    # and do not stop services again until the intended bytes are back.
    drift=subprocess.run([core,"rollback"],env=dict(env,CASE="refresh"),capture_output=True,timeout=45)
    assert drift.returncode==3 and download.read_bytes().endswith(b"trigger.msg.example\n")
    marker=tmp/"backups/pending"
    pin=marker.read_bytes()
    signals=(tmp/"init.log").read_bytes()
    cli("rollback",success=False)
    assert marker.read_bytes()==pin and signals==(tmp/"init.log").read_bytes()
    download.write_bytes(b"+.files.example")
    cli("rollback")
    assert not marker.exists()
    assert live.read_bytes()==previous
    assert step("read")["activation"]=="previous"
    print("rollback OK")
    assert stage_locked(tmp,key,oc,roots[1],**inputs)["files"]==21
    # Insert B with identical ownership but a different pinned revision.
    base_changes={"paypal_domain":"pay.audit.example",TG:"+.msg.example\n"+HOST,"sk_download":"+.files.example"}
    key_b=capture(model,"3"*40,fixture(model,base_changes),tmp).stem
    raw_b,_=project_locked(tmp,key_b,**inputs)
    bsum=receipt_digest(raw_b)
    stage_locked(tmp,key_b,oc,bsum,**inputs)
    candidate.write_bytes(raw_b)
    receipt.write_text(roots[0]+"\n"+bsum+"\n")
    b_req=auth({})
    step("revoke")
    step("activate",False,**b_req)
    b_req=auth({})
    first=step("activate",**b_req)
    assert first["applied"] and bsum in live.read_text()
    if sys.argv[2:3]==["rotate"]:
        from rotation_fixture import rotation
        rotation(globals(), sys.argv[3])
        sys.exit(0)
    if sys.argv[2:]==["evidence"]:
        from edit_fixture import source_flags
        source_flags(globals())
        sys.exit(0)
    if sys.argv[2:]==["personal"]:
        # The review inputs still contain A/B. Roll back, edit without
        # any file intervention and re-use A, not the last candidate.
        cli("rollback")
        prior=step("read")
        assert prior["active_index"]==roots[0] and prior["active_generation"]==a["generation_id"]
        def inventory():
            return {f.name:(f.stat().st_ino,f.stat().st_size,f.stat().st_mtime_ns) for f in (etc/"public-proofs").iterdir()}
        orig=inventory()
        assert len(orig)==3
        proof_files=(current,candidate,receipt)
        bindings=[digest(f.read_bytes()) for f in proof_files]
        draft=step("save",proposal={},fingerprint=trial("",{})["fingerprint"])["draft"]
        def edit_service(target):
            v=rpc("intent_get",{})
            doc=v["intent"]
            doc["service_routes"]={"telegram":target}
            req=dict(base_revision=v["revision"],intent=doc,business_review={"mode":"preview"})
            rev=rpc("intent_set",req)["business_review"]
            req["business_review"]=dict(mode="confirm",changes=True,
                permission=rev["requires_permission"],fingerprint=rev["fingerprint"])
            assert rpc("intent_set",req)["revision"]==v["revision"]+1
        def recheck():
            r=step("review_saved")
            assert r["current_index"]==r["candidate_index"]==roots[0] and r["precheck"]=="not_run"
            return dict(challenge=r["challenge"],fingerprint=r["fingerprint"],confirm=True,window_confirmed=True)
        edit_service("LOW_COST")
        old=recheck()
        edit_service("PROXY")
        step("apply_saved",False,**old)
        lines={}
        issued={a["generation_id"],first["generation_id"]}
        for target in ("LOW_COST","PROXY","LOW_COST"):
            edit_service(target)
            form=recheck()
            step("apply_saved",False,**dict(form,window_confirmed=False))
            p=step("apply_saved",**form)
            assert p["active_index"]==roots[0] and p["active_generation"] not in issued
            assert p["draft"]==draft and inventory()==orig
            issued.add(p["active_generation"])
            assert roots[0] in live.read_text() and bsum not in live.read_text()
            row=next(r for r in live.read_text().splitlines() if "RULE-SET,telegram_domain," in r)
            assert lines.setdefault(target,row)==row
            assert len(set(lines.values()))==len(lines)
            assert bindings==[digest(f.read_bytes()) for f in proof_files]
            step("apply_saved",False,**form)
            step("activate",False,**b_req)
        print("A/B rollback and 3 confirmed edits on A, unique generations, no index rewrites, stale consent rejected",len(orig),sum(x[1] for x in orig.values()))
        step("cancel")
        b_req=auth({})
        again=step("activate",**b_req)
        assert again["active_index"]==bsum and again["active_generation"] not in issued
        assert inventory()==orig
        print("A personal -> B public ok, bytes unchanged")
        raw,active=raw_b,bsum
        for slot in range(4,14):
            newkey=capture(model,format(slot,"040x"),fixture(model,base_changes),tmp).stem
            newindex,_=project_locked(tmp,newkey,**inputs)
            newroot=receipt_digest(newindex)
            stage_locked(tmp,newkey,oc,newroot,**inputs)
            current.write_bytes(raw)
            candidate.write_bytes(newindex)
            receipt.write_text(active+"\n"+newroot+"\n")
            request=auth({})
            if slot==7:
                env["HOMENET_HOT_RELOAD"]="0"
                last=(tmp/"backups/last").read_bytes()
                prior=live.read_bytes()
                failure=step("activate",False,case="start_error",**request)
                assert failure["exit_code"]==2 and failure["active_index"]==active
                assert live.read_bytes()==prior==run.read_bytes() and (tmp/"backups/last").read_bytes()==last
                assert len(inventory())==4 and digest(raw) in inventory()
                step("activate",False,**request)
                env.pop("HOMENET_HOT_RELOAD")
                print("full store cold failure restored, approval spent")
                request=auth({})
            granted=step("activate",**request)
            if slot==10:
                cli("rollback")
                assert step("read")["active_index"]==active and active in live.read_text()
                step("activate",False,**request)
                saved=inventory()
                replay=step("activate",**auth({}))
                assert saved==inventory() and replay["active_generation"]!=granted["active_generation"]
                print("full store rollback, new consent, no extra index")
            assert granted["active_index"]==newroot and newroot in live.read_text()
            files=inventory()
            assert len(files)==4 and sum(x[1] for x in files.values())<=16<<20
            assert digest(raw) in files and digest(newindex) in files
            assert not (tmp/"backups/pending").exists()
            print("round",slot-3,"proofs",len(files),"bytes",sum(x[1] for x in files.values()))
            raw,active=newindex,newroot
        dirs=list(providers.glob("hn5-*"))
        assert len(dirs)==13
        print("rules: directories",len(dirs),"bytes",sum(f.stat().st_size for d in dirs for f in d.iterdir()))
        sys.exit(0)
    bbytes=live.read_bytes()
    snap=tmp/"backups/last"
    prior=snap.read_bytes()
    current.write_bytes(raw_b)
    candidate.write_bytes(next_bytes)
    download.write_bytes(incoming)
    receipt.write_text(bsum+"\n"+roots[1]+"\n")
    env["HOMENET_HOT_RELOAD"]="0"
    for case in ("drift","start_error"):
        c_req=auth(adjust)
        failed=step("activate",False,case=case,**c_req)
        assert failed.get("exit_code")==2 and failed["activation"]=="previous",failed
        assert failed["runtime"]=="restored_config_only" and failed["dynamic_rules"]=="unverified"
        assert snap.read_bytes()==prior and bbytes==live.read_bytes()==run.read_bytes()
        assert not (tmp/"backups/pending").exists()
        step("activate",False,**c_req)
        assert stage_locked(tmp,key,oc,roots[1],**inputs)["files"]==21
    assert (tmp/"failed-start").exists()
    # Supply A's cache before testing its independent MRS proof.
    download.write_bytes(b"+.files.example")
    rawfile=next((providers/("hn5-"+roots[0])).glob("telegram_domain-*.mrs"))
    original=rawfile.read_bytes()
    rawfile.write_bytes(b"x"*len(original))
    cli("rollback",success=False)
    assert live.read_bytes()==bbytes and not (tmp/"backups/pending").exists()
    rawfile.write_bytes(original)
    cli("rollback")
    assert previous==live.read_bytes() and step("read")["activation"]=="rolled_back"
    print("A/B success -> B/C drift and start failure restored B -> damaged A input blocked -> restored A and verified repeated staging, grant replay blocked")

    assert (etc/"intent.json").read_bytes()==private_intent
    assert json.loads((state/"active.json").read_text())["generation_id"]==ordinary
    assert not list(work.iterdir())
    print("ordinary staging and personal intent unchanged; expired and revoked approvals rejected")
