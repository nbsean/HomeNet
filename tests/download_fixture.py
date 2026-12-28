# SPDX-License-Identifier: GPL-3.0-or-later
"""F07. Synthetic local cache only. Never exercise a live download."""
from __future__ import annotations

from subgroup_fixture import OPTIONS, ROOT

CLAIMS = {
    "one.msg.example": ("telegram_domain", "PROXY", "PROXY"),
    "a.voice.game.example": ("rule:G.call", "PROXY", "DIRECT"),
    "a.pay.game.example": ("rule:G.pay", "pool:fixed", "pool:fixed"),
    "dns.game.example": ("rule:G.main", "PROXY", "pool:fixed"),
    "a.dl.game.example": ("rule:G.download", "pool:fixed", "DIRECT"),
}


def exercise(c):
    step, direct = c["step"], c["direct_step"]
    down, live, etc = c["download"], c["live"], c["etc"]
    def snapshot():
        return [p.read_bytes() for p in (down, live, c["run"], etc/"intent.json", *sorted((etc/"public-plan").glob("*")))]
    other = down.with_name("sk_download_extra.txt")
    extra_bytes = other.read_bytes()
    original = snapshot()
    proposal = dict(OPTIONS, exceptions=[
        dict(domain=name, source="sk_download", owner=v[0]) for name, v in CLAIMS.items()
    ])
    # The same source contains an exact term under its own suffix.
    # Without a separately proven move, even the point must stay contested.
    item = proposal["exceptions"][-1]
    rejected = step("preview", proposal={"exceptions": [item]}, domain=item["domain"])
    comp = rejected["comparison"]
    assert rejected["state"] == "blocked" and comp["download_status"] == "suffix_coverage"
    assert "challenge" not in rejected and "download_trials" not in comp
    assert comp["query"]["after"] == comp["query"]["uncorrected"]
    for lane in ("traffic","dns"):
        assert comp["query"]["after"][lane]["source"] == "sk_download"
        assert any(ch["domain"] == ROOT and ch["after"][lane]["source"] == "sk_download"
                   for ch in comp["changes"])
    # The download subgroup already has a suffix takeover covered by the real subgroup move. The
    # four unrelated exact keeps still need an enforceable runtime guard.
    def preview(name, **extra):
        params = dict(proposal=proposal, domain=name, **extra)
        result = step("preview", **params)
        if step != direct:
            cli = direct("preview", **params)
            for field in ("comparison", "fingerprint", "download_check", "download_local_issue"):
                assert cli.get(field) == result.get(field), field
        assert result["state"] == "blocked" and not result["verified"]
        assert not result["public_switch"] and "challenge" not in result
        report = result["comparison"]
        assert report.get("download_status") == "runtime_guard_required", (report.get("download_status"),report.get("changes"))
        assert len(report["download_trials"]) == 4 and "correction" not in report
        assert report["preserve"]["replaced_keep"] == "a." + ROOT
        projected = {s["id"]: s for s in report["evidence"][1]["sources"]
                     if "preview_text_sha256" in s}
        assert set(projected) == {"sk_download", "sk_download_extra"}
        for p in projected.values():
            assert p["status"] == "FLOATING_REFERENCE" and p["preview_text_bytes"] > 0
            assert all(len(p[key]) == 64 for key in ("sha256","projection","preview_text_sha256"))
        return result
    for name, (owner, traffic, dns) in CLAIMS.items():
        r = preview(name)
        assert r.get("download_check") == "candidate_cache_verified", r.get("download_check")
        q = r["comparison"]["query"]
        assert q["before"] == q["after"]
        for lane, target in (("traffic",traffic), ("dns",dns)):
            assert q["uncorrected"][lane]["source"] == "sk_download"
            assert (q["after"][lane]["source"],q["after"][lane]["target"]) == (owner,target), q
        print("proof", name, owner, traffic, dns)
    for name, source in (("bro.msg.example", "telegram_domain"),("pay.game.example","rule:G.pay"),
                         ("cdn.game.example","rule:G.main"), ("sub."+ROOT, "rule:G.download"),
                         ("patch.steam.example","sk_download"), ("blocked.audit.example","ads_domain")):
        q = preview(name)["comparison"]["query"]
        assert all(q["after"][lane]["source"] == source for lane in ("traffic","dns"))
        if source == "ads_domain":
            assert q["after"]["dns"]["target"] == "BLOCK"
    old = r["fingerprint"]
    step("save", False, proposal=proposal, fingerprint=old)
    assert snapshot() == original
    down.write_bytes(original[0].replace(b"one.msg", b"two.msg"))
    name = "one.msg.example"
    assert preview(name)["download_check"] == "cache_or_files_unproven"
    step("preview", False, proposal=proposal, domain=name, fingerprint=old)
    down.write_bytes(original[0])
    fresh = preview(name)["fingerprint"]
    assert fresh != old
    other.write_bytes(extra_bytes[:-1]+bytes([extra_bytes[-1]^1]))
    assert preview(name)["download_check"] == "cache_or_files_unproven"
    step("preview", False, proposal=proposal, domain=name, fingerprint=fresh)
    other.write_bytes(extra_bytes)
    assert preview(name)["fingerprint"] != fresh
    assert not list(other.parent.rglob("*-local-*.txt"))
    assert snapshot() == original
    print("read-only trial, cache drift, ABA, stable ledger and original HTTP provider verified")
    # Test-only fixture. No trial file is ever created by the program.
    from download_projection import oracle
    from hashlib import sha256
    tree = down.parent / ("hn5-"+r["candidate_index"])
    fresh = preview(name)
    plain = oracle(extra_bytes,"classical")
    path = tree / ("sk_download_extra-local-"+sha256(plain).hexdigest()+".txt")
    assert not path.exists()
    with path.open("xb") as out:
        out.write(plain)
    path.chmod(0o600)
    match = preview(name)
    assert match["download_check"] == "candidate_cache_verified"
    assert match["fingerprint"] != fresh["fingerprint"]
    path.write_bytes(plain[:-1]+b"!")
    bad = preview(name)
    assert bad["download_check"] == "cache_or_files_unproven"
    assert bad["download_local_issue"] == "files_unavailable"
    assert snapshot() == original and path.read_bytes() == plain[:-1]+b"!"
    assert not any(str(tree) in str(o) for o in [match,bad])
    path.write_bytes(plain)
    step("preview",False, proposal=proposal,domain=name,fingerprint=match["fingerprint"])
    assert path.read_bytes()==plain
    path.unlink()
    hold = tree/"extra.synthetic"
    with hold.open("xb") as out:
        out.truncate(64<<20)
    bad = preview(name)
    assert bad["download_local_issue"] == "rule_capacity_unproven"
    assert bad["download_check"] == "cache_or_files_unproven"
    assert snapshot()==original and hold.stat().st_size==64<<20
    hold.unlink()
    assert not list(tree.glob("*-local-*.txt"))
    assert preview(name)["download_check"] == "candidate_cache_verified"
    assert snapshot()==original and other.read_bytes()==extra_bytes
    # Same proof filename without a matching ticket cannot be credited,
    # repaired or overwritten. Check both corruption and matching bytes.
    payload = c["candidate"].read_bytes()
    proof = etc / "public-proofs" / sha256(payload).hexdigest()
    for data in (payload[:-1] + bytes([payload[-1] ^ 1]), payload):
        with proof.open("xb") as out:
            out.write(data)
        proof.chmod(0o600)
        bad = preview(name)
        assert bad["download_local_issue"] == "index_unavailable"
        assert bad["download_check"] == "cache_or_files_unproven"
        assert proof.read_bytes() == data and snapshot() == original
        proof.unlink()
    assert preview(name)["download_check"] == "candidate_cache_verified"
    print("proof name collision, with and without corruption, stays read-only")
    print("same receipt, existing second file, capacity, retry and no installation verified")


def sealed(c):
    """Same fixture as exercise, staged with a real keeper ownership ticket."""
    step = c["step"]
    proposal = dict(OPTIONS, exceptions=[
        dict(domain=d, source="sk_download", owner=v[0]) for d, v in CLAIMS.items()
    ])
    host = "a.voice.game.example"
    raw = c["rpc"]("network_review", dict(query="packages:"+host, draft=proposal))
    assert raw["state"] == "blocked" and not raw["verified"] and "challenge" not in raw
    result = step("preview", proposal=proposal, domain=host)
    assert result["projection_review"] == "runtime_check_required"
    assert result["state"] == "reviewable" and result["comparison"] == raw["comparison"]
    assert result["fingerprint"] != raw["fingerprint"]
    step("save", False, proposal=proposal, fingerprint=raw["fingerprint"])
    saved = step("save", proposal=proposal, fingerprint=result["fingerprint"])
    assert len(saved["draft"]["proposal"]["exceptions"]) == len(CLAIMS)-1
    challenge = step("review")["challenge"]
    grant = dict(challenge=challenge, confirm=True, permission=True, order_permission=True)
    step("approve", False, **dict(grant, order_permission=False))
    g = step("approve", **grant)
    assert g["precheck"] == "passed" and not g["applied"]
    assert step("review_grant")["activation"] == "runtime_check_required"
    req = dict(confirm=True, window_confirmed=True, initialize=False, grant_sequence=g["grant"]["sequence"])
    step("activate", False, **dict(req, window_confirmed=False))
    active = step("activate", **req)
    assert active["verified"] and active["applied"] and active["runtime"] == "verified_at_apply"
    step("activate", False, **req)
    for name in ("sk_download", "sk_download_extra"):
        (c["providers"]/(name+".txt")).unlink()
    assert step("read")["sealed"]
    for name, (owner, traffic, dns) in CLAIMS.items():
        q = step("review_saved", domain=name)["comparison"]["query"]["after"]
        for lane, target in (("traffic", traffic), ("dns", dns)):
            assert (q[lane]["source"], q[lane]["target"]) == (owner, target)
    assert c["live"].read_bytes() == c["run"].read_bytes()
    print("F07 sealed, read-only denial, private approval, replay & both routes OK")
