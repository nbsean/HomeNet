# SPDX-License-Identifier: GPL-3.0-or-later
"""Use the actual detached Go runner, in the isolated switch fixture only."""
from __future__ import annotations

import json
import subprocess
import time
from pathlib import Path


def install(c):
    env, tmp = c["env"], c["tmp"]
    root = tmp/"public-tasks"
    env["HOMENET_RUN_DIR"] = str(root)
    c["program"]("pgrep", "exit 0")
    last = None
    cli = c["step"]
    trial = c["trial"]

    def call(method, params, case="ok"):
        p = subprocess.run([c["core"], "__rpcd", "call", method],
                           env=dict(env, CASE=case), input=json.dumps(params).encode(),
                           timeout=5, capture_output=True, check=True)
        assert len(p.stdout) <= 48 << 10 and not p.stderr, method
        return json.loads(p.stdout)

    def step(action, expect=True, case="ok", **kw):
        nonlocal last
        req = dict(action=action, **kw)
        if action not in ("read", "history"):
            req.setdefault("head", c["head"])
        start = time.monotonic()
        no_receipt = expect and action=="activate" and case=="ok" and c["sys"].argv[3:]==["withdraw"]
        job = call("task_start_public", {"request":req}, "receipt_failure" if no_receipt else case)
        if not job["ok"]:
            assert not expect, (action, job["code"])
            return job
        task = dict(task_id=job["task_id"])
        prior, last = last, task
        peak = 0
        while True:
            assert time.monotonic()-start < 40
            poll = call("task_status", task)
            assert poll["ok"] and poll["action"] == "public"
            rec = (root/"tasks"/(task["task_id"]+".json")).read_bytes()
            for token in (b".example", b"challenge", b"fingerprint", b"proposal", b"pool:", b"permission"):
                assert token not in rec and token not in json.dumps(poll).encode()
            assert not poll["log_tail"] and not poll.get("reason") and "result" not in poll
            if poll["exit_code"] is not None:
                break
            pid = json.loads(rec).get("runner_pid")
            if pid:
                proc = Path("/proc")/str(pid)
                try:
                    for f in ("cmdline","environ"):
                        raw = (proc/f).read_bytes()
                        assert b"challenge" not in raw and b"dl.game.example" not in raw
                    for line in (proc/"status").read_text().splitlines():
                        if line.startswith("VmHWM:"):
                            peak = max(peak, int(line.split()[1]))
                except ProcessLookupError:
                    pass
                except FileNotFoundError:
                    pass
            time.sleep(.006)
        if prior:
            assert not call("public_result", prior)["ok"]
        detail = call("public_result", task)
        if no_receipt:
            assert not detail["ok"] and poll["state"]=="succeeded"
            assert poll["result_code"]=="E_RECEIPT_UNAVAILABLE"
            (root/"tasks"/"public.detail").rmdir()
            print("activation completed without receipt; re-read registration, no resubmit")
            return step("read")
        assert detail["ok"], (action,poll["result_code"],detail.get("code"))
        out = detail["outcome"]
        assert call("public_result",task)["outcome"] == out
        assert (root/"tasks"/"public.detail").stat().st_mode & 0o777 == 0o600
        assert out["ok"] == expect == (poll["state"]=="succeeded"), (action,poll["state"],out.get("code"),out.get("exit_code"))
        if action=="activate" and case=="start_error":
            assert poll["state"]=="recovered" and out["exit_code"]==2
        if out.get("code")=="E_RECOVERY_REQUIRED":
            assert poll["state"]=="recovery_failed" and poll["exit_code"]==3
        elapsed = round(1000*(time.monotonic()-start),2)
        if "head" in out:
            c["head"] = out["head"]
        if action in ("review_saved","review","review_withdraw","preview_history","preview_predecessor","read") and expect:
            direct = cli(action, **kw)
            for key in ("comparison","personal","fingerprint","challenge","active_generation","effective_position","saved_differs","predecessor","before","after"):
                assert direct.get(key)==out.get(key), (action,key)
        print("async",action,poll["state"],elapsed,"ms",peak,"KiB",flush=True)
        return out

    for req in (dict(action="resume_http",head="empty",confirm=True,accept_unverified_http=True),
                dict(action="read",path="/tmp"),dict(action="read",intent={}),
                dict(action="preview",head="empty",proposal={"url":"invalid"}),
                dict(action="review_saved",head="x"*8300)):
        assert not call("task_start_public",{"request":req})["ok"]
    pair = c["etc"]/".cfg-txn"
    pair.mkdir()
    assert step("read",False)["code"]=="E_RECOVERY_REQUIRED"
    assert pair.is_dir()
    pair.rmdir()
    status = step("read")
    assert status["baseline"]=="registered" and not status["saved_differs"]
    assert step("review_saved",False,head="invalid")["code"]=="E_CONFLICT"

    def query(name, opts, ok=True):
        result = trial(name, opts, ok)
        if ok and result.get("fingerprint"):
            other = step("preview",proposal=opts,domain=name)
            assert result["fingerprint"]==other["fingerprint"]
            assert result["comparison"]==other["comparison"]
        return result

    c.update(step=step,trial=query)


def positions(c):
    from subgroup_fixture import ROOT
    step = c["step"]
    end = step("read")
    assert not end["saved_differs"] and end["effective_position"]==dict(layer=6,priority=11)
    c["cli"]("rollback")
    now = step("read")
    assert now["saved_differs"] and now["effective_position"]==dict(layer=6,priority=10)
    q = step("preview_history",generation_id=end["active_generation"],domain=ROOT)
    assert q["before"]["index"]==q["after"]["index"]
    assert q["before"]["effective_position"]==now["effective_position"]
    assert q["after"]["effective_position"]==end["effective_position"]
    print("same index, distinct personal ranks and unapplied intent verified")
