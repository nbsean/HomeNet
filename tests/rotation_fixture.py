# SPDX-License-Identifier: GPL-3.0-or-later
"""Only run from the isolated public_switch_linux.py CLI harness."""
from __future__ import annotations

import fcntl
import io
import json
import os
import subprocess
import tempfile
import time
from pathlib import Path

from scripts.public_rules.bundle import emit_batch
from scripts.public_rules.local_index import project_locked, receipt_digest
from scripts.public_rules.pack import capture
from scripts.public_rules.stage import stage_locked
from test_public_rules import fixture


def rotation(ctx, tool, ordinary=False):
    tmp, env, parent, etc = (ctx[k] for k in ("tmp", "env", "providers", "etc"))
    model, inputs = ctx["model"], ctx["inputs"]
    changes = ctx["changes"] if ordinary else ctx["base_changes"]
    current, candidate, receipt = (ctx[k] for k in ("current", "candidate", "receipt"))
    cli, step, auth = (ctx[k] for k in ("cli", "step", "auth"))
    live, run = ctx["live"], ctx["run"]
    raw, active = (current.read_bytes(), ctx["roots"][0]) if ordinary else (ctx["raw_b"], ctx["bsum"])
    issued = set()
    times = {}
    rss = []
    peak = [0, 0, 0, 0]
    tickets = etc/"public-rule-tickets"
    max_tickets = 0

    def usage():
        paths = list(parent.glob("hn5-*")) + list(parent.glob(".hn5-*"))
        files = [f for d in paths for f in d.iterdir()]
        result = (len(paths), len(files), sum(f.lstat().st_size for f in files),
                  sum(p.lstat().st_blocks*512 for p in paths+files))
        assert result[0] <= 16 and result[2] <= 64 << 20
        peak[:] = map(max, peak, result)
        return result

    def call(action, expected, payload=None, **opts):
        started = time.monotonic()
        prefix = ["/usr/bin/time", "-f", "%M", "-o", str(tmp/"rss")] if ctx["timed"] else []
        p = subprocess.run(prefix + [tool, "--"+action], env=dict(env, **opts), capture_output=True,
                           input=data if payload is None else payload, timeout=30)
        ms = round(1000*(time.monotonic()-started), 3)
        got = json.loads(p.stdout)
        assert got["Code"] == expected and (not p.returncode) == (not expected.startswith("E_")), (action, expected, got)
        if prefix:
            rss.append(int((tmp/"rss").read_text().splitlines()[-1]))
        if not p.returncode:
            times.setdefault(expected, []).append(ms)
        return got

    def tree(index):
        return parent/("hn5-"+index)

    current.write_bytes(raw)
    preserved = {}
    for i in range(1, 22):
        key = capture(model, format(200+i, "040x"), fixture(model, changes), tmp).stem
        source, _ = project_locked(tmp, key, **inputs)
        gen = receipt_digest(source)
        issued.add(gen)
        with tempfile.TemporaryDirectory(dir=tmp) as stage:
            stage_locked(tmp, key, stage, gen, **inputs)
            buf = io.BytesIO()
            emit_batch(stage, gen, buf)
            data = buf.getvalue()
        current.write_bytes(raw)
        candidate.write_bytes(source)
        receipt.write_text(active+"\n"+gen+"\n")
        before = usage()
        if i == 1:
            call("stage", "E_CONTENT", data[:-1])
            assert before == usage() and not tree(gen).exists()
        if ordinary:
            if before[0] == 16:
                call("stage", "E_NEED_ROOM")
                # A first unmanaged backup has no applied companion. Do
                # not discard it. Advance via normal successful transactions
                # until the regular two-snapshot window is fully identified.
                call("make-room", "E_REFERENCES")
                assert usage() == before
                env["HOMENET_HOT_RELOAD"] = "0"
                for target in ("LOW_COST", "PROXY"):
                    rpc = ctx["rpc"]
                    v = rpc("intent_get", {})
                    doc = v["intent"]
                    doc["service_routes"] = {"telegram": target}
                    req = dict(base_revision=v["revision"], intent=doc, business_review={"mode": "preview"})
                    rev = rpc("intent_set", req)["business_review"]
                    req["business_review"] = dict(mode="confirm", changes=True,
                        permission=rev["requires_permission"], fingerprint=rev["fingerprint"])
                    assert rpc("intent_set", req)["revision"] == v["revision"]+1
                    cli("sync")
                    desired = json.loads((ctx["state"]/"active.json").read_text())
                    cli("apply", "--generation", desired["generation_id"], "--window")
                env.pop("HOMENET_HOT_RELOAD")
                assert call("make-room", "READY")["Retired"] == 1
                call("stage", "STAGED")
                assert usage()[0] == 16 and b"hn5-" not in live.read_bytes()
                print("registered HTTP baseline, 16 to 17 successful")
                return
            call("stage", "STAGED")
            continue
        if before[0] == 16:
            call("stage", "E_NEED_ROOM")
            if i == 14:
                for lock in (parent, etc/".cfg.lock", tmp/"backups/.homenet.lock"):
                    fd = os.open(lock, os.O_RDONLY)
                    try:
                        fcntl.flock(fd, fcntl.LOCK_EX)
                        call("make-room", "E_BUSY")
                    finally:
                        os.close(fd)
                call("make-room", "E_CONTENT", data[:-1])
                call("make-room", "E_SPACE", MIN_FREE_MIB=str(1 << 30))
                runtime = run.read_bytes()
                run.write_bytes(runtime.replace(active.encode(), gen.encode()))
                call("make-room", "E_REFERENCES")
                run.write_bytes(runtime)
                assert usage() == before
            r = call("make-room", "READY")
            assert r["Retired"] == 1 and usage()[0] == 15
        if i == 14:
            # Keep stdin open after the last byte to inspect the actual staging
            # tree before rename, without inserting a production test flag.
            with subprocess.Popen([tool, "--stage"], env=env, stdin=subprocess.PIPE,
                                  stdout=subprocess.PIPE) as proc:
                proc.stdin.write(data)
                proc.stdin.flush()
                end = time.monotonic() + 8
                while True:
                    scratch = list(parent.glob(".hn5-*"))
                    if scratch and len(list(scratch[0].iterdir())) == len(list(tree(ctx["bsum"]).glob("*.mrs"))):
                        break
                    assert time.monotonic() < end and proc.poll() is None
                    time.sleep(.01)
                print("during publish", usage(), "transport bytes", len(data))
                proc.stdin.close()
                assert proc.wait(timeout=8)==0
                assert json.load(proc.stdout)["Code"]=="STAGED"
        else:
            call("stage", "STAGED")
        assert tree(gen).is_dir()
        max_tickets = max(max_tickets, sum(p.stat().st_blocks*512 for p in [tickets,*tickets.iterdir()]))
        if i in (1, 14, 21):
            call("stage", "REUSED")
        if i == 1:
            # Externally replaced file, even with identical content.
            f = next(tree(gen).iterdir())
            tmpcopy = tmp/"changed"
            tmpcopy.write_bytes(f.read_bytes())
            tmpcopy.chmod(0o600)
            tmpcopy.replace(f)
            preserved["same"] = f
        if i == 2:
            f = tree(gen)/"manual"
            f.write_bytes(b"keep")
            preserved["manual"] = f
        if i == 3:
            f = next(tree(gen).iterdir())
            os.link(f, tmp/"hard")
            preserved["link"] = f
        if i in (4, 15, 20, 21):
            if i == 20:
                env["HOMENET_HOT_RELOAD"] = "0"
                req = auth({})
                step("activate", False, case="double_error", **req)
                assert (tmp/"backups/pending").exists()
                call("make-room", "E_RECOVERY")
                cli("rollback")
                assert step("read")["active_index"] == active
                step("activate", False, **req)
                env.pop("HOMENET_HOT_RELOAD")
                print("failed start and failed restore protected, explicit retry OK")
            confirmed = step("activate", **auth({}))
            assert confirmed["active_index"] == gen and gen in live.read_text()
            if i == 15:
                cli("rollback")
                assert step("read")["active_index"] == active and active in live.read_text()
                assert step("activate", **auth({}))["active_index"] == gen
            raw, active = source, gen
        assert all(path.exists() for path in preserved.values()) and tree(active).is_dir()
        assert all(tree(index).exists() for index in [*ctx["roots"], ctx["bsum"]])
        print("stage", i, usage(), flush=True)
    assert len(issued) == 21
    print("21 receipts, before/after boundary, high water", peak, "ticket blocks bytes", max_tickets, "peak RSS KiB", max(rss, default="not measured"))
    for k, samples in times.items():
        print(k, len(samples), "median ms", sorted(samples)[len(samples)//2], "max ms", max(samples))
