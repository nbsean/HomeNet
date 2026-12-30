# SPDX-License-Identifier: GPL-3.0-or-later
"""Real keeper and installed core. Disposable network-none harness only."""
from __future__ import annotations

import hashlib
import io
import json
import statistics
import subprocess
import sys
import tempfile
import time

from scripts.public_rules.bundle import emit_batch
from scripts.public_rules.local_index import project_locked, receipt_digest
from scripts.public_rules.stage import stage_locked
from public_fixture import ADS, HOST, TG, fixture
from public_replay import capture


def exercise(ctx):
    tmp, env, parent, etc = (ctx[k] for k in ("tmp", "env", "providers", "etc"))
    current, candidate, receipt = (ctx[k] for k in ("current", "candidate", "receipt"))
    live, run, raw = ctx["live"], ctx["run"], ctx["next_bytes"]
    step, cli, trial, auth = (ctx[k] for k in ("step","cli","trial","auth"))
    active = ctx["roots"][1]
    changes = ctx["changes"].copy()
    opts = ctx["pending"]["proposal"]
    assert len(opts["exceptions"]) == 6 and opts["preserve"]
    stamps = etc/"public-rule-tickets"
    env["HOMENET_HOT_RELOAD"] = "0"
    private = (etc/"intent.json").read_bytes()
    step("cancel")
    visited = {active}
    speed = {}
    rss = []
    peak = [0]*6

    def usage():
        dirs = [*parent.glob("hn5-*"),*parent.glob(".hn5-*")]
        items = [f for d in dirs for f in d.iterdir()]
        tickets = list(stamps.iterdir())
        def blocks(paths):
            return sum(p.stat().st_blocks*512 for p in paths)
        row = (len(dirs),len(items),sum(f.stat().st_size for f in items),
               blocks(dirs+items),len(tickets),blocks([stamps,*tickets]))
        assert row[0]<=16 and row[2]<=64<<20 and row[4]<=48, row
        assert all(len(list(d.glob("*-cut-*.txt")))<=2 for d in dirs)
        assert len(list((etc/"public-proofs").iterdir()))<=4
        peak[:] = map(max,peak,row)
        return row

    def keeper(action, expected, *extra, payload=None, **kw):
        start = time.monotonic()
        p = subprocess.run(["/usr/bin/time","-f","%M","-o",str(tmp/"peak"),
                            sys.argv[3],"--"+action,*extra],
                           input=data if payload is None else payload,
                           capture_output=True,env=dict(env,**kw),timeout=30)
        dur = 1000*(time.monotonic()-start)
        answer = json.loads(p.stdout)
        assert answer["Code"] == expected and (not p.returncode)==(not expected.startswith("E_")), (i,expected,answer)
        if not p.returncode:
            speed.setdefault(expected,[]).append(dur)
            rss.append(int((tmp/"peak").read_text()))
        return answer

    def check(index):
        state = step("read")
        assert state["active_index"] == index and "grant" not in state
        yaml = live.read_text()
        assert index in yaml and live.read_bytes()==run.read_bytes()
        assert yaml.index("RULE-SET,telegram_domain,") < yaml.index("RULE-SET,sk_download,")
        cut, = (parent/("hn5-"+index)).glob("*-cut-*.txt")
        assert cut.name in yaml
        lines = set(cut.read_text().splitlines())
        assert all(p["domain"] not in lines for p in opts["exceptions"])
        assert (etc/"intent.json").read_bytes() == private
        return lines

    def proofs():
        files = list((etc/"public-proofs").iterdir())
        assert len(files) <= 4 and sum(f.stat().st_size for f in files) <= 16 << 20
        return {hashlib.sha256(f.read_bytes()).digest() for f in files}

    consecutive = sys.argv[4:] == ["failures"]
    check(active)
    for i in range(2,25):
        extra = "append%02d.example"%i
        changes[ADS] += "\n"+extra
        key = capture(ctx["model"],format(1100+i,"040x"),fixture(ctx["model"],changes),tmp).stem
        source,_ = project_locked(tmp,key,**ctx["inputs"])
        gen = receipt_digest(source)
        assert gen not in visited
        visited.add(gen)
        with tempfile.TemporaryDirectory(dir=tmp) as here:
            stage_locked(tmp,key,here,gen,**ctx["inputs"])
            out = io.BytesIO()
            emit_batch(here,gen,out)
            data = out.getvalue()
        current.write_bytes(raw)
        candidate.write_bytes(source)
        receipt.write_text(active+"\n"+gen+"\n")
        prev = usage()
        if prev[0]==16:
            keeper("stage","E_NEED_ROOM")
            if i==17:
                assert prev[4]==32
                assert all(len(list(d.glob("*-cut-*.txt")))==1 for d in parent.glob("hn5-*"))
                keeper("make-room","E_CONTENT",payload=data[:-1])
                keeper("make-room","E_SPACE",MIN_FREE_MIB=str(1<<30))
                assert usage()==prev
            assert keeper("make-room","READY")["Retired"]==1
        keeper("stage","STAGED")
        keeper("stage","REUSED")
        before = check(active)
        assert extra not in before
        query = trial(HOST,opts)
        assert query["state"]=="reviewable"
        q = query["comparison"]["query"]
        assert q["before"] == q["after"]
        assert q["after"]["traffic"]["source"]==q["after"]["dns"]["source"]==TG
        req = auth(opts)
        if consecutive and i == 6:
            fallback = active, raw
            needed = {hashlib.sha256(x).digest() for x in (raw, source, branch_raw)}
        if consecutive and i in (7,8):
            marker = tmp/"backups/last"
            last = marker.read_bytes()
            if i == 7:
                failed = gen
            else:
                # Another consumer still names the unsuccessful candidate.
                # Do not retire it on the strength of the old grant alone.
                files, permit = proofs(), step("read")["grant"]
                original = run.read_bytes()
                assert active.encode() in original
                run.write_bytes(original.replace(active.encode(), failed.encode()))
                assert step("activate",False,**req)["code"] == "E_INDEX_PINNED"
                assert proofs() == files and step("read")["grant"] == permit
                run.write_bytes(original)
                print("running reference held proof, grant preserved",flush=True)
            (tmp/"failed-start").unlink(missing_ok=True)
            result = step("activate",False,case="start_error",**req)
            assert result["code"] == "E_ACTIVATION_RESTORED", (i, result["code"])
            assert marker.read_bytes() == last and check(active) == before
            assert step("history")["history"] == [branch]
            assert proofs() == needed | {hashlib.sha256(source).digest()}
            step("activate",False,**req)
            if i == 8:
                prior = active
                cli("rollback")
                active,raw = fallback
                check(active)
                branch,=step("history")["history"]
                assert branch["index"] == prior
                (tmp/"failed-start").unlink()
                print("failed 7 and 8, branch retained, rollback 6 to 5 OK",flush=True)
            continue
        if i in (18,21):
            pending = i==21
            result = step("activate",False,case="double_error" if pending else "start_error",**req)
            if pending:
                assert result["code"]=="E_RECOVERY_REQUIRED"
                assert (tmp/"backups/pending").exists()
                keeper("make-room","E_RECOVERY")
                cli("rollback")
            else:
                assert result["code"]=="E_ACTIVATION_RESTORED"
            assert check(active)==before
            step("activate",False,**req)
            req=auth(opts)
        assert step("activate",**req)["active_index"]==gen
        assert extra in check(gen)
        if i==3:
            cli("rollback")
            assert check(active)==before
            branch,=step("history")["history"]
            branch_raw = source
            assert branch["index"]==gen
            assert step("activate",**auth(opts))["active_index"]==gen
        if 3<=i<=24:
            assert step("history")["history"]==[branch]
            assert (parent/("hn5-"+branch["index"])).is_dir()
        sample=usage()
        print("corrected",i,sample,flush=True)
        assert sample[0]==min(i+1,16)
        assert sample[4]==min(i,16)+sample[0]
        if i==24:
            cli("rollback")
            assert check(active)==before
            step("activate",False,**req)
            print("last rollback and consumed consent OK")
        else:
            raw,active=source,gen
    # Same installed HNR1 receipt, one cut in use. Check capacity without
    # consuming any permission or changing the registered generation.
    target=parent/("hn5-"+gen)
    title=stamps/gen
    saved=step("read")
    assert title.exists() and target.is_dir()
    original=usage()
    flag="--cut-bytes"
    assert keeper("make-room","READY",flag,"1")["Retired"]==0
    keeper("make-room","E_ACTION",flag,"0")
    keeper("make-room","E_ACTION",flag,str((8<<20)+1))
    keeper("make-room","E_CONTENT",flag,"1",payload=data[:-1])
    keeper("make-room","E_SPACE",flag,"1",MIN_FREE_MIB=str(1<<30))
    assert original==usage()
    hidden=tmp/"saved-ticket"
    title.rename(hidden)
    keeper("make-room","E_OWNERSHIP",flag,"1")
    assert not title.exists()
    hidden.rename(title)
    keeper("stage","REUSED")
    # A sparse, unrelated file counts in full against the logical limit
    # and makes its directory ineligible. Pin the actual live and prior
    # generations independently of the two review slots.
    protected=next(x for x in parent.glob("hn5-*") if x!=target and x.name!="hn5-"+active)
    manual=protected/"do-not-remove"
    request=3<<20
    exact=(64<<20)-original[2]-request
    with manual.open("wb") as f:
        f.truncate(exact)
        assert keeper("make-room","READY",flag,str(request))["Retired"]==0
        f.truncate(exact+1)
        keeper("make-room","E_PINNED",flag,str(8<<20))
        assert usage()[0]==16
        answer=keeper("make-room","READY",flag,str(request))
        assert answer["Retired"]==1 and answer["Incoming"]==request
        assert usage()[0]==15 and usage()[2]+request<=64<<20
        assert keeper("make-room","READY",flag,str(request))["Retired"]==0
    keeper("stage","REUSED")
    assert manual.stat().st_size==exact+1 and target.is_dir()
    assert step("read")==saved and check(receipt.read_text().splitlines()[0])==before
    print("installed target: 1 B, exact fit, 1 B over, insufficient, reuse and no adoption OK")
    assert len(visited)==24
    print("24 corrected receipts with consecutive failures peak" if consecutive else "24 corrected generations peak",peak,"keeper RSS KiB",max(rss))
    for action,items in speed.items():
        print(action,len(items),"median and max ms",round(statistics.median(items),2),round(max(items),2))
