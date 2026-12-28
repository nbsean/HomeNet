# SPDX-License-Identifier: GPL-3.0-or-later
"""Network-none __rpcd probes against the real interrupted history transaction."""
from __future__ import annotations

import json
import subprocess


def check(ctx, revision, saved):
    rpc, step, tmp, etc = (ctx[k] for k in ("rpc","step","tmp","etc"))
    secret = etc/"secrets.yaml"
    before = secret.read_bytes()
    pending = tmp/"backups"/"pending"
    marker = pending.read_bytes()
    original = step("read")
    current = rpc("intent_get", {})
    assert current["revision"] == revision
    rpc("secret_list", {})
    current["intent"]["service_routes"]["telegram"] = "DIRECT"
    edit = dict(base_revision=revision, intent=current["intent"])
    preview = rpc("intent_set", dict(edit, business_review=dict(mode="preview")))["business_review"]
    assert not preview["blocked"]
    confirm = dict(mode="confirm", changes=True, permission=preview["requires_permission"],
                   fingerprint=preview["fingerprint"])
    def call(method, obj):
        result = subprocess.run([ctx["core"], "__rpcd", "call", method], input=json.dumps(obj).encode(),
                                capture_output=True, env=ctx["env"], check=True, timeout=5)
        return json.loads(result.stdout)
    response = call("intent_set", dict(edit, business_review=confirm))
    print("pending edit", response.get("code"), response.get("revision"), flush=True)
    assert response["code"] == "E_RECOVERY_REQUIRED"
    item = dict(ref="other", type="url", value="https://other.example.invalid/feed")
    for method, params in (("intent_set",edit), ("secret_set",item), ("secret_delete",dict(ref="node_b")),
                           ("secret_batch",dict(items=[item]))):
        out = call(method,params)
        assert not out["ok"] and out["code"]=="E_RECOVERY_REQUIRED",(method,out.get("code"))
    for action in ("revoke","cancel"):
        assert step(action,False)["code"]=="E_RECOVERY_REQUIRED"
    assert current["revision"]==rpc("intent_get",{})["revision"]
    assert pending.read_bytes()==marker and before==secret.read_bytes()
    assert (etc/"intent.json").read_bytes()==saved and step("read")==original
    print("pending reads allowed, confirmed and plain writes plus vault & batch refused")

def collision(ctx, rev, p):
    # Simulate a document left by a pre-fix writer after double failure.
    # Keep the exact bytes separate from the verified snapshot and history.
    tmp, etc, rpc, step = (ctx[k] for k in ("tmp","etc","rpc","step"))
    old = rpc("intent_get", {})["intent"]
    old["service_routes"]["telegram"]="DIRECT"
    old["revision"]=rev+1
    path=etc/"intent.json"
    dirty=(json.dumps(old,sort_keys=True,indent=2)+"\n").encode()
    path.write_bytes(dirty)
    assert rpc("intent_get",{})["revision"]==rev+1
    ctx["cli"]("rollback")
    assert not (tmp/"backups"/"pending").exists()
    status=step("read")
    assert status["active_generation"]==p["active_generation"]
    assert status["draft"]==p["draft"] and status["grant"]==p["grant"]
    assert path.read_bytes()==dirty
    assert rpc("intent_get",{})["intent"]["service_routes"]["telegram"]=="DIRECT"
    branch,=step("history")["history"]
    preview=step("preview_history",generation_id=branch["generation_id"],domain="sibling.msg.example")
    assert preview["reason"]=="unapplied_intent" and preview["saved_differs"]
    assert preview["comparison"]["query"]["before"]["traffic"]["target"]=="pool:fixed"
    assert step("review_saved")["challenge"]
    assert path.read_bytes()==dirty
    print("same revision independent edit preserved, active P fixed, DIRECT requires fresh review")
