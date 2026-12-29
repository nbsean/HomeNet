# SPDX-License-Identifier: GPL-3.0-or-later
"""Synthetic fixtures only. No DNS, host state, real MRS or network required."""
from __future__ import annotations

from contextlib import redirect_stdout
from copy import deepcopy
import os
from email.message import Message
import hashlib
import io
import json
from pathlib import Path
import socket
import ssl
import sys
import tempfile
import unittest
import urllib.error
from unittest.mock import Mock, call, patch

from scripts.public_rules.groups import delta, manifest, render, validate
from scripts.public_rules.history import observe, save_history
from scripts.public_rules.match import Index, Pause, Row, compare, digest, parse
from scripts.public_rules.pack import (MRS, ROOT, capture, catalog, convert, evaluate, immutable,
                                       load, open_lock, projection, read, save_json)
from scripts.public_rules.summary import summary
from scripts.public_rules.watch import API, RAW, NoRedirect, Upstream, fetch as fetch_public, main, scan

OLD, NEW = "1"*40, "2"*40
HOST = "voice.audit.example"
TG = "telegram_domain"
ADS = "ads_domain"
BULK = "sk_download"
TOY = MRS + b"synthetic-only\n"


def fixture(model, changes=None):
    changes = changes or {}
    by_path = {v["path"]: k for k, v in model["sources"].items()}

    def get(spec, rev):
        k = by_path[spec["path"]]
        text = changes.get(k, "src-" + k.replace("_", "-") + ".example")
        if spec["format"] == "classical":
            text = "DOMAIN," + text
        return (TOY if spec["origin"] == "meta" else b"") + text.encode()
    return get


def decode(raw):
    assert raw.startswith(TOY)
    return raw[len(TOY):]


def by_name(diff, name=HOST):
    return next(x for x in diff["conflicts"] + diff["changes"] if x["witness"] == name)


def winner(plan, name=HOST):
    return (Index(plan.traffic).hits(name)[0][0], Index(plan.dns, True).hits(name)[0][0])


class InventoryWorkflow(unittest.TestCase):
    def test_sized_reads_reject_replacement_and_resize(self):
        with tempfile.TemporaryDirectory() as folder:
            path = Path(folder) / "inventory"
            path.write_bytes(b"abc")
            self.assertEqual(read(path, 3), b"abc")
            with self.assertRaisesRegex(Pause, "INVALID_SIZE"):
                read(path, 2)
            real_open = os.open

            def changed(file, flags):
                path.write_bytes(b"abcd")
                return real_open(file, flags)

            with patch("scripts.public_rules.pack.os.open", changed), self.assertRaisesRegex(
                    Pause, "CONTENT_CHANGED"):
                read(path)
            if os.name == "posix":
                replacement = path.with_name("other")
                replacement.write_bytes(b"same")

                def replaced(file, flags):
                    fd = real_open(file, flags)
                    os.replace(replacement, path)
                    return fd

                with patch("scripts.public_rules.pack.os.open", replaced), self.assertRaisesRegex(
                        Pause, "CONTENT_CHANGED"):
                    read(path)
                replacement.symlink_to(path)
                with self.assertRaisesRegex(Pause, "MISSING_OR_LINK"):
                    read(replacement)
            path.write_bytes(b"")
            with self.assertRaisesRegex(Pause, "INVALID_SIZE"):
                read(path)

    def test_preparation_stays_local(self):
        workflow = (ROOT / ".github/workflows/public-rules.yml").read_text(encoding="utf-8")
        paths, job = workflow.split("  workflow_dispatch:", 1)
        offline = job.split("      - name: Restore public digest history", 1)[0]
        for module in ("public_rules", "public_pages", "public_partition", "public_integration", "local_index", "public_stage", "public_prepare"):
            test = f"test_{module}.py"
            self.assertIn(f"'tests/{test}'", paths)
            self.assertIn(f"python3 -B -m unittest discover -s tests -p {test} -v", offline)
        for token in ("scripts.public_rules.prepare", "--current-services", "--candidate-services",
                      "candidate.hnr1", "upload-artifact", "git push"):
            self.assertNotIn(token, workflow)


class Matching(unittest.TestCase):
    def setUp(self):
        self.m = catalog()

    def plan(self, data, profile="balanced"):
        return projection(self.m, profile, data)

    def test_inventory(self):
        m = self.m
        self.assertEqual(len(m["sources"]), sum(len(p["members"]) for p in m["packages"].values()))
        self.assertEqual(m["optional_catalog_count"], 1439)
        for name, rows in m["profiles"].items():
            self.assertEqual([r["tier"] for r in rows], sorted(r["tier"] for r in rows))
            ids = [r["id"] for r in rows]
            self.assertEqual(len(ids), len(set(ids)))
            policies = [v for s in m["dns"][name] for v in s["sources"]]
            self.assertEqual(policies[:4], ["system:+.lan", "system:+.local",
                                            "system:+.home.arpa", "system:+.arpa"])
            self.assertEqual(policies[-1], "MATCH")
            for r in rows:
                if r["id"] == "MATCH":
                    continue
                fmt = m["sources"][r["id"]]["format"]
                self.assertEqual(r["id"] in policies, fmt in {"domain", "classical"})
            self.assertEqual(ADS in ids, name not in {"no_adblock", "minimal", "blank"})
            if name == "mix":
                self.assertLess(ids.index("sk_reject"), ids.index(ADS))
            with self.assertRaisesRegex(Pause, "PROFILE_UNKNOWN"):
                self.plan({}, "unsupported")

    def test_empty_strict_ip_and_domain(self):
        p = "empty_dedicated"
        ip = next(r for r in self.m["profiles"][p] if r["id"] == "telegram_ip")
        self.assertEqual((ip["target"], ip["no_resolve"]), ("REJECT", True))
        self.assertNotIn("telegram_ip", sum((r["sources"] for r in self.m["dns"][p]), []))
        route, dns = winner(self.plan({TG: [HOST]}, p))
        self.assertEqual((route.target, dns.target), ("REJECT", "BLOCK"))

    def test_detail_limit_preserves_late_conflicts_without_approvals(self):
        last = "z.audit.example"
        old = self.plan({TG: [last]})
        initial = [f"d{i}.audit.example" for i in range(4096)]
        limit = compare(old, self.plan({TG: initial + [last]}))
        self.assertEqual(len(limit["changes"]) + len(limit["conflicts"]), 4096)
        new = self.plan({TG: initial + ["y.audit.example", last], ADS: [last]})
        over = compare(old, new)
        self.assertEqual(over["totals"], {"affected": 4098, "conflicts": 1})
        audit = over["diagnostics"]
        self.assertEqual(audit["reasons"], {"BUSINESS_TAKEN": 1, "DNS_BUSINESS_TAKEN": 1})
        self.assertEqual(sum(r["count"] for r in audit["routes"]), 4098)
        self.assertEqual((audit["omitted_regions"], audit["omitted_conflicts"]), (0, 0))
        example, = audit["samples"]
        self.assertEqual((example["witness"], example["after"]["exit"], example["after"]["dns"]),
                         (last, "REJECT", "BLOCK"))
        self.assertEqual(example["after_exact_skip"], example["before"])
        self.assertEqual((over["reason"], over["state"]), ("REPORT_LIMIT", "paused"))
        self.assertFalse(over["switch"] or over["proposed"])
        for field in ("batch", "changes", "conflicts", "corrections"):
            self.assertNotIn(field, over)
        # Hitting a later work limit must not return the partial counters.
        with patch("scripts.public_rules.match.MAX_WORK", 4000):
            with self.assertRaises(Pause):
                compare(old, new)

    def test_overflow_examples_do_not_replace_totals(self):
        names = [f"x{i}.example" for i in range(65)]
        old = self.plan({TG: names})
        new = self.plan({TG: names, ADS: names})
        with patch("scripts.public_rules.match.MAX_CHANGES", 1):
            diff = compare(old, new)
        audit = diff["diagnostics"]
        self.assertEqual(diff["totals"], {"affected": 65, "conflicts": 65})
        self.assertEqual(audit["reasons"]["BUSINESS_TAKEN"], 65)
        self.assertEqual((len(audit["samples"]), audit["omitted_conflicts"]), (64, 1))
        self.assertFalse(diff["proposed"])
        self.assertNotIn("batch", diff)
        with patch("scripts.public_rules.match.MAX_CHANGES", 1), \
                patch("scripts.public_rules.match.MAX_EXAMPLES", 1):
            new = self.plan({TG: names, ADS: names[:2], BULK: names[2:]})
            audit = compare(old, new)["diagnostics"]
        self.assertEqual(audit["routes"][0]["count"], 2)
        self.assertEqual((audit["omitted_regions"], audit["omitted_conflicts"]), (63, 64))
        self.assertEqual(audit["reasons"]["DNS_BUSINESS_TAKEN"], 65)

    def test_limited_report_keeps_chained_first_hits_and_independent_dns(self):
        hosts = ["pay.audit.example", "voice.audit.example", "login.game.example"]
        original = self.plan({})
        for lane, target in ((original.traffic, "PROXY"), (original.dns, "DIRECT")):
            lane.insert(-1, Row("wallet", "personal", target, (hosts[0],)))
            lane.insert(-1, Row("voice", "personal", target, (hosts[1],)))
            lane.insert(-1, Row("game", "personal", target, ("+.game.example",)))
        candidate = deepcopy(original)
        for lane, reject in ((candidate.traffic, "REJECT"), (candidate.dns, "BLOCK")):
            lane.insert(-4, Row(ADS, "ad", reject, tuple(hosts)))
            lane.insert(-4, Row(BULK, "download", "LOW_COST", (hosts[0], "+.game.example")))
        full = compare(original, candidate)
        replay = compare(original, candidate, full["proposed"])
        self.assertEqual(replay["state"], "blocked")
        self.assertEqual(by_name(replay, hosts[1])["after"]["dns"], "DIRECT")
        self.assertEqual(by_name(replay, hosts[2])["after"]["dns_source"], BULK)
        with patch("scripts.public_rules.match.MAX_CHANGES", 1):
            diff = compare(original, candidate)
        self.assertEqual(diff["totals"]["conflicts"], len(full["conflicts"]))
        self.assertFalse(diff["proposed"] or diff["switch"])
        rows = {r["witness"]: r for r in diff["diagnostics"]["samples"]}
        for host in hosts:
            self.assertEqual(rows[host]["after_exact_skip"], by_name(replay, host)["after"])
            self.assertEqual(rows[host]["after"]["dns"], "BLOCK")
        self.assertEqual(rows[hosts[0]]["after_exact_skip"]["source"], BULK)
        self.assertNotIn("after_exact_skip", rows["game.example"])
        # An exact hit backed by a suffix on either channel is not removable.
        candidate.dns[-6] = Row(ADS, "ad", "BLOCK", (*hosts, "+.audit.example"))
        with patch("scripts.public_rules.match.MAX_CHANGES", 1):
            trial = compare(original, candidate)
        row = next(r for r in trial["diagnostics"]["samples"] if r["witness"] == hosts[0])
        self.assertNotIn("after_exact_skip", row)

    def test_oversize_trial_is_never_a_partial_confirmation(self):
        names = ["a.audit.example", "z.audit.example"]
        old, new = self.plan({TG: names}), self.plan({TG: names, ADS: names})
        fixes = compare(old, new)["proposed"]
        self.assertEqual(len(fixes), 2)
        with patch("scripts.public_rules.match.MAX_CHANGES", 1):
            with self.assertRaisesRegex(Pause, "REPORT_LIMIT"):
                compare(old, new, fixes)

    def test_f07_exact_provider_only_and_fixed(self):
        for profile, target in (("balanced", "PROXY"), ("fixed", "LOW_COST"),
                                ("dedicated", "HQ_IP"), ("mix", "PROXY")):
            for key, traffic, dns in [(ADS, "REJECT", "BLOCK"), (BULK, "LOW_COST", "LOW_COST"),
                                      ("sk_apple", "DIRECT_FIRST", "DIRECT")]:
                with self.subTest(profile=profile, source=key):
                    a = self.plan({TG: [HOST]}, profile)
                    b = self.plan({TG: [HOST], key: [HOST]}, profile)
                    row = by_name(compare(a, b))
                    self.assertEqual((row["before"]["source"], row["before"]["exit"]), (TG, target))
                    self.assertEqual((row["after"]["source"], row["after"]["exit"],
                                      row["after"]["dns"]), (key, traffic, dns))
                    self.assertIn("BUSINESS_TAKEN", row["codes"])

    def test_f04_sibling_under_suffix_and_similar_neighbor(self):
        data = {TG: ["+.audit.example", "notaudit.example"], "private_domain":
                ["audit.example", "+.0.audit.example", "x.1.audit.example"]}
        a, b = self.plan(data), self.plan(dict(data, ads_domain=["+.audit.example"]))
        diff = compare(a, b)
        self.assertIn("BUSINESS_TAKEN", by_name(diff, "2.audit.example")["codes"])
        self.assertFalse(diff["proposed"])
        self.assertEqual(winner(b, "notaudit.example")[0].source, TG)
        self.assertEqual(winner(b, "audit.example")[0].source, "private_domain")
        self.assertEqual(winner(b, "x.1.audit.example")[0].source, "private_domain")

    def test_correct_only_one_source_exact_and_retry(self):
        original = self.plan({TG: ["+.audit.example"]})
        other = "b.audit.example"
        ad = self.plan({TG: ["+.audit.example"], ADS: [HOST, other]})
        result = compare(original, ad)
        skip = next(f for f in result["proposed"] if f["exact"] == HOST)
        after = compare(original, ad, [skip])
        self.assertEqual(by_name(after)["after"]["source"], TG)
        self.assertEqual(by_name(after)["uncorrected"]["dns"], "BLOCK")
        self.assertEqual(by_name(after, other)["after"]["dns"], "BLOCK")
        self.assertEqual(after["state"], "blocked")
        resolved = compare(original, ad, result["proposed"])
        self.assertEqual(resolved["state"], "review")
        self.assertFalse(resolved["switch"])
        self.assertEqual(compare(original, ad), result)
        for k, v in (("exact", "audit.example"), ("source", "sk_reject"), ("owner", "pay")):
            with self.assertRaisesRegex(Pause, "INVALID_CORRECTION"):
                compare(original, ad, [{**skip, k: v}])
        mixed = self.plan({TG: [HOST], ADS: [HOST], BULK: [HOST]})
        with self.assertRaisesRegex(Pause, "STALE"):
            compare(original, mixed, [skip])
        second = compare(original, mixed, compare(original, mixed)["proposed"])
        self.assertEqual(by_name(second)["after"]["source"], BULK)
        self.assertEqual(second["state"], "blocked")

    def test_exact_skip_requires_no_suffix_on_either_channel(self):
        original = self.plan({TG: [HOST]})
        for src in (ADS, "apple-update_domain", "apple-cn_domain"):
            exact = self.plan({TG: [HOST], src: [HOST]})
            fix, = compare(original, exact)["proposed"]
            resolved = by_name(compare(original, exact, [fix]))["after"]
            self.assertEqual((resolved["source"], resolved["dns_source"]), (TG, TG))
            for cover in ("+." + HOST, "+.audit.example"):
                mixed = self.plan({TG: [HOST], src: [HOST, cover]})
                for candidate in (mixed, type(mixed)(exact.traffic, mixed.dns),
                                  type(mixed)(mixed.traffic, exact.dns)):
                    with self.subTest(source=src, suffix=cover):
                        diff = compare(original, candidate)
                        self.assertFalse(diff["proposed"])
                        self.assertEqual(by_name(diff)["after"]["match"], HOST)
                        with self.assertRaisesRegex(Pause, "INVALID_CORRECTION"):
                            compare(original, candidate, [dict(fix, batch=diff["batch"])])

    def test_other_source_suffix_survives_exact_skip(self):
        old = self.plan({TG: [HOST]})
        new = self.plan({ADS: [HOST], TG: [HOST], BULK: ["+.audit.example"]})
        # A different source may still win on just one channel.
        new.traffic = self.plan({ADS: [HOST], TG: [HOST]}).traffic
        fix, = compare(old, new)["proposed"]
        diff = compare(old, new, [fix])
        after = by_name(diff)["after"]
        self.assertEqual((after["source"], after["dns_source"]), (TG, BULK))
        self.assertEqual(diff["state"], "blocked")

    def test_local_personal_in_both_directions_and_exclusion(self):
        orig = self.plan({ADS: [HOST]})
        for reverse in (True, False):
            plan = deepcopy(orig)
            for rows in (plan.traffic, plan.dns):
                rows.insert(0 if reverse else -1, Row("local-only", "personal", "PROXY", ("+.audit.example",)))
            codes = by_name(compare(orig, plan))["codes"]
            self.assertIn("PERSONAL_BEFORE_AD" if reverse else "HIDDEN_BUSINESS", codes)
            self.assertFalse(compare(orig, plan)["proposed"])
            for rows in (plan.traffic, plan.dns):
                i = 0 if reverse else -2
                rows[i] = Row("local-only", "personal", "PROXY", ("+.audit.example",), (HOST,))
            self.assertFalse(compare(orig, plan)["conflicts"])

    def test_dns_order_alone_and_traffic_only_source(self):
        plan = self.plan({ADS: [HOST], TG: [HOST]})
        changed = deepcopy(plan)
        changed.dns[-3:-1] = reversed(changed.dns[-3:-1])
        row = by_name(compare(plan, changed))
        self.assertEqual(row["after"]["source"], ADS)
        self.assertEqual(row["after"]["dns_source"], TG)
        self.assertIn("REJECT_DNS_EXTERNAL", row["codes"])
        data = {"GEOSITE:paypal@cn": [HOST], "paypal_domain": [HOST]}
        flow, dns = winner(self.plan(data))
        self.assertEqual((flow.target, dns.source, dns.target), ("DIRECT", "paypal_domain", "HQ_IP"))

    def test_removal_alias_and_limits(self):
        a, b = self.plan({TG: [HOST]}), self.plan({})
        self.assertIn("BUSINESS_LOST", by_name(compare(a, b))["codes"])
        self.assertEqual(by_name(compare(b, a))["after"]["source"], TG)
        with patch("scripts.public_rules.match.MAX_WORK", 1), self.assertRaises(Pause):
            compare(a, b)
        a.traffic.insert(0, a.traffic[0])
        with self.assertRaisesRegex(Pause, "DUPLICATE_SOURCE"):
            compare(a, b)

    def test_business_removed_during_takeover(self):
        old = self.plan({TG: [HOST]})
        for remain in ({}, {"paypal_domain": [HOST]}):
            new = self.plan({ADS: [HOST], **remain})
            diff = compare(old, new)
            row = by_name(diff)
            self.assertEqual(diff["state"], "blocked")
            self.assertFalse(diff["proposed"])
            for prefix in ("", "DNS_"):
                self.assertIn(prefix+"BUSINESS_LOST", row["codes"])
                self.assertNotIn(prefix+"BUSINESS_TAKEN", row["codes"])
                self.assertEqual(prefix+"HIDDEN_BUSINESS" in row["codes"], bool(remain))
            self.assertEqual(row["shadowed"], list(remain))
            self.assertEqual(row["dns_shadowed"], list(remain))
        # Only the DNS side still contains the original business.
        new.dns = self.plan({ADS: [HOST], TG: [HOST]}).dns
        diff = compare(old, new)
        self.assertFalse(diff["switch"] or diff["proposed"])
        self.assertIn("BUSINESS_LOST", by_name(diff)["codes"])
        self.assertIn("DNS_BUSINESS_TAKEN", by_name(diff)["codes"])

    def test_exact_trial_replays_every_tail_even_after_a_limit(self):
        old = self.plan({})
        for lane, target in ((old.traffic, "PROXY"), (old.dns, "DIRECT")):
            lane.insert(-1, Row("wallet", "personal", target, (HOST,)))
        for blocker in ("none", "ad", "download", "dns", "both"):
            new = deepcopy(old)
            for lane, reject in ((new.traffic, "REJECT"), (new.dns, "BLOCK")):
                lane.insert(0, Row(ADS, "ad", reject, (HOST,)))
                if blocker in ("ad", "both"):
                    lane.insert(1, Row("sk_reject", "ad", reject, ("+.audit.example",)))
                if blocker in ("download", "both") or blocker == "dns" and lane is new.dns:
                    lane.insert(-2, Row(BULK, "download", "LOW_COST", (HOST,)))
            diff = compare(old, new, review=True)
            replay = by_name(compare(old, new, diff["proposed"]))
            for limit in (0, 4096):
                with patch("scripts.public_rules.match.MAX_CHANGES", limit):
                    evidence = compare(old, new, review=True)
                item, = evidence["items"]
                trial = item["trial"]
                self.assertEqual(item["action"], "CHECK_EXACT" if blocker == "none" else "RECHECK_TAIL")
                self.assertEqual(trial["after"], replay["after"])
                self.assertEqual(trial["remaining"], replay.get("codes", []))
                self.assertEqual(trial["exact_skip_effect"], replay["exact_skip_effect"])
                self.assertFalse(evidence["switch"])
                if not limit:
                    self.assertNotIn("simulation", evidence)
                    self.assertNotIn("batch", evidence)
                    self.assertFalse(evidence["proposed"])
            if blocker == "dns":
                self.assertEqual((trial["after"]["source"], trial["after"]["dns_source"]), ("wallet", BULK))

    def test_equal_resolver_target_cannot_certify_a_changed_owner(self):
        old = self.plan({TG: [HOST]})
        old.dns = self.plan({}).dns
        new = self.plan({TG: [HOST], ADS: [HOST]})
        diff = compare(old, new, review=True)
        trial = diff["items"][0]["trial"]
        self.assertEqual(trial["after"]["dns"], by_name(diff)["before"]["dns"])
        self.assertEqual(trial["remaining"], ["EXCEPTION_DESTINATION"])
        self.assertEqual(compare(old, new, diff["proposed"])["state"], "blocked")

    def test_matching_projection_alone_does_not_offer_a_device_exception(self):
        old = self.plan({TG: [HOST]}, "mix")
        for source, action in ((ADS, "CHECK_EXACT"), (BULK, "VERIFY_DOWNLOAD"),
                               ("sk_download_extra", "VERIFY_DOWNLOAD"),
                               ("apple-cn_domain", "KEEP_PROTECTION"), ("sk_reject", "KEEP_PROTECTION")):
            new = self.plan({TG: [HOST], source: [HOST]}, "mix")
            diff = compare(old, new, review=True)
            item, = diff["items"]
            self.assertEqual(item["action"], action)
            self.assertEqual(item["trial"]["after"], by_name(diff)["before"])
            self.assertFalse(diff["switch"])

    def test_no_exact_when_a_suffix_remains_and_no_skip_for_withdrawal(self):
        old = self.plan({TG: [HOST]})
        for sources, action in (({}, "VERIFY_WITHDRAWAL"),
                                ({"paypal_domain": [HOST]}, "VERIFY_OWNERSHIP"),
                                ({TG: [HOST], "paypal_domain": [HOST]}, "VERIFY_OWNERSHIP"),
                                ({ADS: [HOST], "paypal_domain": [HOST]}, "VERIFY_OWNERSHIP"),
                                ({ADS: [HOST, "+.audit.example"], TG: [HOST]}, "KEEP_PROTECTION")):
            diff = compare(old, self.plan(sources), review=True)
            item, = [i for i in diff["items"] if i["action"] == action]
            self.assertNotIn("trial", item)
            self.assertFalse(diff["proposed"])
            if action == "KEEP_PROTECTION":
                self.assertTrue(item["suffix_coverage"])

    def test_existing_overlap_does_not_mask_new_conflict(self):
        suffixes = [f"+.g{i}.example" for i in range(2050)]
        data = {TG: suffixes+[HOST], ADS: suffixes}
        a = self.plan(data)
        same = compare(a, a)
        self.assertFalse(same["conflicts"] or same["changes"])
        self.assertTrue(same["existing_review_required"])
        self.assertFalse(same["switch"])
        self.assertEqual(same["existing"]["counts"], {"HIDDEN_BUSINESS": 4100,
                                                      "DNS_HIDDEN_BUSINESS": 4100})
        self.assertEqual(len(same["existing"]["groups"]), 2)
        b = self.plan({**data, BULK: ["unrelated.example"]})
        self.assertFalse(compare(a, b)["conflicts"])
        c = self.plan({**data, ADS: suffixes+[HOST]})
        diff = compare(a, c)
        self.assertEqual(len(diff["conflicts"]), 1)
        self.assertIn("BUSINESS_TAKEN", by_name(diff)["codes"])

    def test_hidden_binding_and_new_owner(self):
        data = {ADS: [HOST], TG: [HOST]}
        a = self.plan(data)
        for b in (self.plan(data, "dedicated"), self.plan(dict(data, paypal_domain=[HOST]))):
            diff = compare(a, b)
            self.assertIn("HIDDEN_BUSINESS", by_name(diff)["codes"])
            self.assertIn("DNS_HIDDEN_BUSINESS", by_name(diff)["codes"])
        self.assertEqual(by_name(diff)["shadowed"], ["paypal_domain"])

    def test_predicate_recheck_is_distinct_from_new_coverage_on_each_channel(self):
        base = {ADS: ["+.audit.example"], TG: [HOST]}
        old = self.plan(base)
        new = self.plan({ADS: ["+.audit.example", HOST], TG: [HOST]})
        owner = self.plan(base, "dedicated")
        example = by_name(compare(old, new))
        self.assertEqual(example["overlap"]["traffic"][TG], "PREDICATE_CHANGED")
        self.assertEqual(by_name(compare(old, owner))["overlap"]["dns"][TG], "BINDING_CHANGED")
        # The exact row was added to traffic only. The DNS overlap is old.
        new.dns = old.dns
        row = by_name(compare(old, new))
        self.assertFalse(row["overlap"]["dns"])
        self.assertEqual(row["codes"], ["HIDDEN_BUSINESS"])
        with patch("scripts.public_rules.match.MAX_CHANGES", 0):
            limited = compare(old, new)
            fresh = compare(self.plan({}), old)
        self.assertEqual(limited["diagnostics"]["overlaps"], {"traffic":{"PREDICATE_CHANGED":1}, "dns":{}})
        for lane in ("traffic", "dns"):
            self.assertEqual(fresh["diagnostics"]["overlaps"][lane], {"BOTH_NEW":1})
        self.assertFalse(limited["proposed"] or fresh["proposed"])

    def test_same_hidden_service_still_covers_the_exact_row_on_both_lanes(self):
        # Only the redundant exact term changes. Keep the collision for
        # review even when it is not a new shadow.
        for suffix in ("+.audit.example", "+."+HOST):
            old = self.plan({BULK: [HOST], TG: [suffix, HOST]})
            new = self.plan({BULK: [HOST], TG: [suffix]})
            for a, b, direction in ((old, new, "removed"), (new, old, "added")):
                diff = compare(a, b, review=True)
                self.assertTrue(diff["existing_review_required"])
                self.assertFalse(diff["conflicts"] or diff["changes"] or diff["switch"] or diff["proposed"])
                existing = diff["existing"]
                self.assertEqual(existing["counts"], {"HIDDEN_BUSINESS": 1, "DNS_HIDDEN_BUSINESS": 1})
                self.assertEqual(existing["covered_exact"], dict(counts={direction: 1}, omitted=0, samples=[
                    dict(witness=HOST, hidden=TG, winner=BULK, exact=direction, suffix=suffix)]))

    def test_exact_overlap_proof_rejects_unshared_suffix_tail_and_lane_changes(self):
        cover = "+.audit.example"
        old = self.plan({ADS: [HOST], TG: [HOST, cover]})
        new = self.plan({ADS: [HOST], TG: [cover]})
        asymmetric = deepcopy(new)
        asymmetric.dns = old.dns
        excluded = deepcopy(new)
        for lane in (excluded.traffic, excluded.dns):
            r = lane[-2]
            lane[-2] = Row(r.source, r.kind, r.target, r.terms, ("x.audit.example",))
        for candidate in (self.plan({ADS: [HOST], TG: ["+."+HOST]}),
                          self.plan({ADS: [HOST], TG: [cover, "+."+HOST]}),
                          self.plan({ADS: [HOST], TG: [cover], BULK: [HOST]}),
                          self.plan({ADS: [HOST], TG: [cover]}, "dedicated"),
                          asymmetric, excluded):
            diff = compare(old, candidate)
            self.assertNotIn("covered_exact", diff["existing"])
            self.assertIn("HIDDEN_BUSINESS", by_name(diff)["codes"])
            self.assertEqual(diff["state"], "blocked")
        # A different sibling can be newly taken even when HOST is covered.
        other = "b.audit.example"
        expanded = self.plan({ADS: [HOST, other], TG: [cover]})
        diff = compare(old, expanded)
        self.assertEqual(diff["existing"]["covered_exact"]["counts"], {"removed": 1})
        self.assertIn("DNS_BUSINESS_TAKEN", by_name(diff, other)["codes"])

    def test_covered_samples_do_not_displace_late_withdrawal(self):
        names = [f"a{i}.audit.example" for i in range(65)]
        last = "z.example"
        old = self.plan({BULK: names, TG: names + ["+.audit.example", last]})
        new = self.plan({BULK: names, TG: ["+.audit.example"]})
        with patch("scripts.public_rules.match.MAX_CHANGES", 0):
            diff = compare(old, new, review=True)
        proofs = diff["existing"]["covered_exact"]
        self.assertEqual(proofs["counts"], {"removed": 65})
        self.assertEqual((proofs["omitted"], len(proofs["samples"])), (2, 63))
        row, = diff["diagnostics"]["samples"]
        self.assertEqual(row["witness"], last)
        self.assertEqual(diff["items"][0]["action"], "VERIFY_WITHDRAWAL")

    def test_continuing_ad_does_not_hide_a_new_tail_or_business_exit(self):
        old = self.plan({ADS: ["+.audit.example"], TG: [HOST]})
        for target in (self.plan({ADS: ["+.audit.example"]}), self.plan({ADS: [HOST]}),
                       self.plan({BULK: [HOST]}), self.plan({})):
            detail = compare(old, target, review=True)
            row = by_name(detail)
            self.assertIn("HIDDEN_BUSINESS_LOST", row["codes"])
            self.assertIn("DNS_HIDDEN_BUSINESS_LOST", row["codes"])
            self.assertFalse(detail["proposed"])
            item = next(i for i in detail["items"] if i.get("tail"))
            self.assertEqual(item["tail"]["dns"]["lost"], [TG])
        restored = compare(old, self.plan({TG: [HOST]}))
        self.assertNotIn("HIDDEN_BUSINESS_LOST", by_name(restored)["codes"])
        new = self.plan({ADS: ["+.audit.example"], TG: [HOST], BULK: [HOST]})
        for side in ("traffic", "dns"):
            changed = deepcopy(old)
            setattr(changed, side, getattr(new, side))
            diff = compare(old, changed, review=True)
            self.assertEqual(by_name(diff)["codes"], [("DNS_" if side == "dns" else "")+"TAIL_CHANGED"])
            item, = diff["items"]
            self.assertEqual(item["action"], "RECHECK_TAIL")
            self.assertEqual(item["tail"][side]["after"][0], BULK)
            self.assertFalse(diff["proposed"] or diff["switch"])

    def test_personal_before_download_retains_both_reviews(self):
        old = self.plan({})
        for lane in (old.traffic, old.dns):
            lane.insert(-1, Row("voice", "personal", "DIRECT", ("+.audit.example",)))
        new = deepcopy(old)
        for lane in (new.traffic, new.dns):
            lane.insert(-1, Row(BULK, "download", "LOW_COST", ("+.audit.example",)))
        diff = compare(old, new)
        self.assertEqual(len(diff["conflicts"]), 2)
        for row in diff["conflicts"]:
            self.assertEqual(row["before"], row["after"])
            self.assertEqual(row["codes"], ["SOURCE_HIDDEN", "DNS_SOURCE_HIDDEN"])
        self.assertFalse(diff["proposed"] or diff["switch"])
        self.assertTrue(compare(new, new)["existing_review_required"])

    def test_tail_sample_limit_keeps_later_primary_changes(self):
        names = [f"a{i}.example" for i in range(66)]
        last = "z.example"
        old = self.plan({ADS: names, TG: names + [last]})
        # A later China fallback cannot displace the hidden owner.
        fallback = self.plan({ADS: names, TG: names + [last], "cn_domain": names})
        self.assertFalse(compare(old, fallback)["conflicts"])
        new = self.plan({ADS: names, BULK: names, TG: names})
        for limit in (4096, 1):
            with patch("scripts.public_rules.match.MAX_CHANGES", limit):
                diff = compare(old, new, review=True)
            rows = diff["conflicts"] if "conflicts" in diff else diff["diagnostics"]["samples"]
            self.assertEqual(rows[0]["witness"], last)
            self.assertEqual(diff["items"][0]["action"], "VERIFY_WITHDRAWAL")
            self.assertEqual(len(diff["items"]), 64)
            self.assertTrue(all(i["action"] == "RECHECK_TAIL" for i in diff["items"][1:]))
            self.assertFalse(diff["switch"] or diff["proposed"])
        self.assertEqual(diff["diagnostics"]["omitted_conflicts"], 3)
        self.assertEqual(diff["diagnostics"]["reasons"]["DNS_TAIL_CHANGED"], 66)

    def test_lifting_either_guard_needs_separate_permission(self):
        a = self.plan({ADS: [HOST]})
        b = self.plan({})
        for candidate in (b, self.plan({ADS: [HOST], "private_domain": [HOST]})):
            result = compare(a, candidate)
            self.assertEqual(result["state"], "blocked")
            self.assertFalse(result["switch"])
            self.assertEqual(result["requires_separate_permission"],
                             {"REJECT_LIFTED": 1, "DNS_BLOCK_LIFTED": 1})
            self.assertEqual(by_name(result)["requires_separate_permission"],
                             ["REJECT_LIFTED", "DNS_BLOCK_LIFTED"])
        traffic = deepcopy(a)
        traffic.traffic = b.traffic
        self.assertEqual(compare(a, traffic)["requires_separate_permission"], {"REJECT_LIFTED": 1})
        dns = deepcopy(a)
        dns.dns = b.dns
        self.assertEqual(compare(a, dns)["requires_separate_permission"], {"DNS_BLOCK_LIFTED": 1})
        base = self.plan({TG: [HOST]})
        takeover = self.plan({TG: [HOST], ADS: [HOST]})
        applied = compare(base, takeover, compare(base, takeover)["proposed"])
        self.assertEqual(by_name(applied)["exact_skip_effect"], ["REJECT_LIFTED", "DNS_BLOCK_LIFTED"])
        self.assertFalse(applied["requires_separate_permission"])
        self.assertFalse(applied["switch"])

    def test_hidden_new_payment_and_unrelated_update(self):
        old = self.plan({ADS: ["+.pay.example"]})
        new = self.plan({ADS: ["+.pay.example"], "paypal_domain": ["wallet.pay.example"],
                         "sk_download_extra": ["cdn.example"]})
        diff = compare(old, new)
        row = by_name(diff, "wallet.pay.example")
        self.assertEqual(row["shadowed"], ["paypal_domain"])
        self.assertIn("HIDDEN_BUSINESS", row["codes"])
        self.assertEqual(by_name(diff, "cdn.example")["after"]["exit"], "LOW_COST")
        self.assertFalse(diff["proposed"])

    def test_normalization_and_opaque_inputs(self):
        self.assertEqual(parse(b"DOMAIN,EXAMPLE.COM.\nDOMAIN-SUFFIX,ExAmPle.Com\n", "classical"),
                         ["+.example.com", "example.com"])
        for raw in [b"# empty", b"*.example", b".foo", b"bad\x00", b"+.x..y", b"xn--", b"\xff",
                    b"DOMAIN-KEYWORD,abc", b"10.1.2.3", b"a" * (8 << 20) + b"x"]:
            with self.assertRaises(Pause):
                parse(raw, "domain")
        with self.assertRaisesRegex(Pause, "UNSUPPORTED_PREDICATE"):
            parse(b"DOMAIN,ok.example\nIP-CIDR,10.0.0.0/8", "classical")


class Packages(unittest.TestCase):
    def setUp(self):
        self.model = catalog()
        temp = tempfile.TemporaryDirectory()
        self.addCleanup(temp.cleanup)
        self.root = Path(temp.name)

    def test_generated_runs_and_ownership(self):
        source = (ROOT/"internal/compiler/tables.go").read_text(encoding="utf-8")
        config = dict(schema=1, packages=self.model["packages"])
        self.assertEqual(render(config, source), source)
        config["packages"]["domestic-apps"]["members"].insert(1, "inline:+.audit.example")
        result = render(config, source)
        self.assertEqual(result.count("DOMAIN-SUFFIX,audit.example,DIRECT"), 1)
        self.assertEqual(render(config, result), result)
        config["packages"]["domestic-apps"]["members"].pop(1)
        self.assertEqual(render(config, result), source)
        self.assertEqual(validate(self.model)[TG], "communications")
        self.assertEqual(validate(self.model)["steam_cn"], "game-cn")

    def test_invalid_owner_coverage_order_and_protection(self):
        cases = [
            ("DUPLICATE_OWNER", lambda p: p["media"]["members"].append(TG)),
            ("MEMBER_COVERAGE", lambda p: p["ads"]["members"].pop()),
            ("PACKAGE_POLICY", lambda p: p["domestic-protection"].update(protected=False)),
            ("MEMBER_ORDER", lambda p: p["downloads"]["members"].reverse()),
            ("PACKAGE_CYCLE", lambda p: p["lan"]["after"].append("ads")),
            ("PACKAGE_ORDER", lambda p: p["payment"]["after"].append("applications")),
            ("INLINE_POLICY", lambda p: p["domestic-apps"]["members"].append("inline:*.audit.example")),
        ]
        for code, mutate in cases:
            m = deepcopy(self.model)
            mutate(m["packages"])
            with self.subTest(code=code), self.assertRaises(Pause) as caught:
                validate(m)
            self.assertIn(str(caught.exception), {code, "INVALID_DOMAIN"} if code == "INLINE_POLICY" else {code})
        m = deepcopy(self.model)
        m["profiles"]["blank"].pop(0)
        with self.assertRaisesRegex(Pause, "PROTECTION_MISSING"):
            validate(m)

    def test_catalog_delta_rechecks_combined_first_hit(self):
        # A domain moved out of the old project list into a public ad source
        # must be rechecked in the same comparison with its downstream owner.
        prior = self.model
        current = deepcopy(prior)
        old_key = current["packages"]["domestic-apps"]["members"][0]
        new_key = "inline:+.other.example"
        host = old_key.removeprefix("inline:+.")
        current["packages"]["domestic-apps"]["members"][0] = new_key
        spec = current["sources"].pop(old_key)
        current["sources"][new_key] = dict(spec, path="+.other.example")
        for profile in current["profiles"]:
            for row in current["profiles"][profile]:
                if row["id"] == old_key:
                    row["id"] = new_key
            for run in current["dns"][profile]:
                run["sources"] = [new_key if key == old_key else key for key in run["sources"]]
        a = capture(prior, OLD, fixture(prior, {TG: host}), self.root)
        b = capture(current, NEW, fixture(current, {TG: host, ADS: host, BULK: host}), self.root)
        report = evaluate(current, self.root, a.stem, b.stem, decode)
        self.assertNotEqual(report["previous_digest"], report["main"]["digest"])
        self.assertEqual(set(report["package_changes"]), {"ads", "downloads", "domestic-apps"})
        self.assertEqual(report["package_changes"]["domestic-apps"]["removed"], [old_key])
        self.assertEqual(report["package_changes"]["domestic-apps"]["added"], [new_key])
        row = by_name(report["suites"]["standard"]["balanced"]["domain_projection"], host)
        self.assertEqual(row["before"]["source"], old_key)
        self.assertEqual((row["after"]["source"], row["after"]["dns"]), (ADS, "BLOCK"))
        self.assertIn(TG, row["shadowed"])
        self.assertFalse(report["switch"])
        (self.root/"catalogs"/json.loads(a.read_bytes())["catalog"]).write_bytes(b"{}")
        with self.assertRaisesRegex(Pause, "CATALOG_CHANGED"):
            evaluate(current, self.root, a.stem, b.stem, decode)

    def test_guard_reassignment_and_policy_precedence(self):
        m = deepcopy(self.model)
        m["packages"]["china"]["members"].remove("cn_domain")
        m["packages"]["applications"]["members"].append("cn_domain")
        m["profiles"]["blank"] = [r for r in m["profiles"]["blank"] if r["id"] != "cn_domain"]
        with self.assertRaisesRegex(Pause, "PROTECTION_OWNER"):
            validate(m)
        for change in ("swap", "block", "duplicate", "bypass", "ip", "geosite", "china"):
            m = deepcopy(self.model)
            runs = m["dns"]["balanced"]
            if change == "swap":
                runs[4], runs[5] = runs[5], runs[4]
            elif change == "block":
                runs[4]["target"] = "BLOCK"
            elif change == "duplicate":
                runs[5]["sources"].append("private_domain")
            elif change == "bypass":
                runs[4]["sources"].insert(1, "ads_domain")
            elif change == "ip":
                runs[5]["sources"].append("cn_ip")
            elif change == "geosite":
                runs[5]["sources"].append("GEOSITE:paypal@cn")
            else:
                runs[-2]["target"] = "BLOCK"
            with self.subTest(change=change), self.assertRaises(Pause):
                validate(m)

    def test_new_and_retired_missing_source(self):
        base, newer = self.model, deepcopy(self.model)
        key = "new_domain"
        spec = dict(newer["sources"][TG], path="geo/geosite/new.mrs")
        newer["sources"][key] = spec
        newer["packages"]["communications"]["members"].append(key)
        rows = newer["profiles"]["balanced"]
        i = next(i for i, r in enumerate(rows) if r["id"] == "telegram_ip")
        rows.insert(i+1, dict(rows[i-1], id=key))
        for run in newer["dns"]["balanced"]:
            if TG in run["sources"]:
                run["sources"].insert(run["sources"].index(TG)+1, key)
        a = capture(base, OLD, fixture(base), self.root)
        def missing(s, rev):
            if s == spec:
                raise OSError
            return fixture(newer)(s, rev)
        b = capture(newer, NEW, missing, self.root, partial=True)
        for m, left, right, field, status in (
                (newer, a, b, "missing_added", ["ABSENT", "UNAVAILABLE"]),
                (base, b, a, "missing_removed", ["UNAVAILABLE", "ABSENT"])):
            report = evaluate(m, self.root, left.stem, right.stem, decode)
            change = report["package_changes"]["communications"]
            self.assertEqual(change["unknown"], [key])
            self.assertEqual(change[field], [key])
            profile = report["suites"]["standard"]["balanced"]
            self.assertEqual(profile["unproven"][key], status)
            self.assertIn(" → ".join(status), summary(m, report, right.stem, True))
            self.assertEqual(report["state"], "paused")
            self.assertFalse(report["switch"])

    def test_failed_floating_observation_is_not_retried_as_new_generation(self):
        requests = []
        def fails_once(url):
            requests.append(url)
            if len(requests) == 1:
                raise OSError
            return b"changed.example"
        remote = Upstream(self.model, fails_once)
        def fetch(spec, rev):
            if spec == self.model["sources"][BULK]:
                return remote(spec, rev)
            return fixture(self.model)(spec, rev)
        a, b = scan(self.model, self.root, fetch, NEW)
        self.assertEqual(len(requests), 1)
        report = evaluate(self.model, self.root, a, b, decode, historic=False)
        self.assertEqual(report["suites"]["standard"]["balanced"]["unproven"][BULK],
                         ["UNAVAILABLE", "UNAVAILABLE"])
        self.assertNotIn(BULK, report["changes"])
        self.assertNotIn("downloads", report["package_changes"])
        self.assertFalse(report["switch"])

    def test_cross_package_reorder_and_dns_only(self):
        a = capture(self.model, OLD, fixture(self.model), self.root)
        left = manifest(self.model, json.loads(a.read_bytes()))
        right = deepcopy(left)
        ids = right["order"]["balanced/dns"]
        i = ids.index(TG)
        ids[i], ids[i-1] = ids[i-1], ids[i]
        self.assertEqual(set(delta(left, right)), {"communications", "media"})
        self.assertEqual(delta(left, right)["media"]["reordered"], ["balanced/dns"])

    def test_hash_only_cross_package_precedence_never_claims_old_hit(self):
        a = capture(self.model, OLD, fixture(self.model), self.root)
        report = evaluate(self.model, self.root, a.stem, a.stem, decode, historic=False)
        dest = self.root/"history"
        save_history(dest, observe(report, dest))
        for channel in ("traffic", "dns"):
            changed = deepcopy(report)
            ids = changed["main"]["order"]["balanced/"+channel]
            i = ids.index(TG)
            self.assertEqual(ids[i-1], "youtube_domain")
            ids[i], ids[i-1] = ids[i-1], ids[i]
            observe(changed, dest)
            self.assertFalse(changed["definition_changes"])
            self.assertEqual(changed["order_alerts"], [["communications", "media"]])
            self.assertFalse(changed["changes"] or changed["switch"])
            text = summary(self.model, changed, a.stem, False)
            self.assertIn("Recheck communications / media", text)
            self.assertIn("No previous first hit", text)

    def test_digest_history_first_change_no_history_loss_or_private_text(self):
        a = capture(self.model, OLD, fixture(self.model), self.root)
        report = evaluate(self.model, self.root, a.stem, a.stem, decode, historic=False)
        dest = self.root/"history"
        retained = observe(report, dest)
        self.assertEqual(report["observations"][BULK]["observation"], "first")
        self.assertIsNone(report["observations"][BULK]["previous"])
        save_history(dest, retained)
        self.assertTrue(all(len(x) == 64 and x.isalnum() for x in [*retained, *retained.values()]))
        b = capture(self.model, NEW, fixture(self.model, {BULK: HOST}), self.root)
        another = evaluate(self.model, self.root, b.stem, b.stem, decode, historic=False)
        incomplete = deepcopy(another)
        incomplete["observations"][BULK]["current"].pop("sha256")
        self.assertEqual(observe(incomplete, dest), retained)
        self.assertEqual(incomplete["observations"][BULK]["observation"], "missing")
        update = observe(another, dest)
        self.assertEqual(another["observations"][BULK]["observation"], "changed")
        self.assertEqual(another["observed_package_changes"], {"downloads": [BULK]})
        self.assertIn("downloads · public digest changed", summary(self.model, another, b.stem, False))
        self.assertFalse(another["changes"])
        save_history(dest, update)
        third = evaluate(self.model, self.root, b.stem, b.stem, decode, historic=False)
        third["main"]["packages"]["communications"]["definition"] = "0"*64
        observe(third, dest)
        self.assertEqual(third["observations"][BULK]["observation"], "unchanged")
        self.assertEqual(third["definition_changes"], ["communications"])
        (dest/"floating.json").write_bytes(b'{"host":"private.example"}')
        with self.assertRaisesRegex(Pause, "INVALID_HISTORY"):
            observe(third, dest)


class Pipeline(unittest.TestCase):
    def setUp(self):
        temp = tempfile.TemporaryDirectory()
        self.addCleanup(temp.cleanup)
        self.root = Path(temp.name)
        self.model = catalog()
        self.current = self.write(OLD, {TG: HOST})

    def write(self, revision, changes):
        return capture(self.model, revision, fixture(self.model, changes), self.root).stem

    def test_reproducible_bundles_and_provider_delta(self):
        new = self.write(NEW, {TG: HOST, ADS: HOST, BULK: "dl.example"})
        self.assertEqual(self.current, self.write(OLD, {TG: HOST}))
        def run():
            return evaluate(self.model, self.root, self.current, new, decode)
        report = run()
        self.assertEqual(report["state"], "paused")
        self.assertFalse(report["switch"])
        self.assertEqual(report["changes"][ADS]["added"], 1)
        self.assertEqual(report["changes"][ADS]["removed"], 1)
        self.assertIn("sk_reject", report["main"]["packages"]["ads"]["members"])
        self.assertEqual(report["main"]["sources"][BULK]["distribution"], "reference-only")
        self.assertEqual(set(report["package_changes"]), {"ads", "downloads"})
        for scope in ("standard", "extra_ads"):
            for name, result in report["suites"][scope].items():
                diff = result["domain_projection"]
                self.assertEqual(diff["state"], "paused")
                self.assertFalse(diff["proposed"])
                if name not in ("blank", "no_adblock", "minimal"):
                    self.assertEqual(by_name(diff)["after"]["dns"], "BLOCK")
                    self.assertEqual(result["unproven"][BULK], ["FLOATING_REFERENCE"] * 2)
        self.assertEqual(save_json(self.root, report), save_json(self.root, run()))

    def test_partial_report_and_sanitized_job_summary(self):
        raw = fixture(self.model, {ADS: HOST, TG: HOST, BULK: HOST})
        def selective(spec, revision):
            if spec["path"].endswith(("apple.mrs", "reject.txt")):
                raise OSError("private diagnostic")
            return raw(spec, revision)
        b = capture(self.model, NEW, selective, self.root, partial=True)
        report = evaluate(self.model, self.root, self.current, b.stem, decode, historic=False)
        self.assertIsNone(report["observations"][BULK]["previous"])
        self.assertNotIn("apple_domain", report["changes"])
        self.assertIn("sk_reject", report["suites"]["extra_ads"]["mix"]["unproven"])
        main_diff = report["suites"]["standard"]["balanced"]["domain_projection"]
        trial = main_diff["simulation"][0]
        self.assertEqual(trial["after"]["source"], BULK)
        self.assertIn("BUSINESS_TAKEN", trial["remaining"])
        self.assertFalse(main_diff["proposed"])
        self.assertEqual(main_diff["state"], "paused")
        text = summary(self.model, report, b.stem, False)
        for value in (TG, ADS, "PROXY", "REJECT", "BLOCK", "UNAVAILABLE", "current observation only"):
            self.assertIn(value, text)
        for secret in ("private diagnostic", HOST, "example", "boc.cn", ".mrs", str(self.root)):
            self.assertNotIn(secret, text)
        self.assertLess(len(text.encode()), 48*1024)

    def test_summary_distinguishes_overflow_incomplete_and_known_counts(self):
        new = self.write(NEW, {TG: HOST, ADS: HOST})
        with patch("scripts.public_rules.match.MAX_CHANGES", 0):
            partial = evaluate(self.model, self.root, self.current, new, decode)
        profile = partial["suites"]["standard"]["balanced"]
        self.assertIsNone(profile["conflict_count"])
        self.assertGreaterEqual(profile["comparable_conflicts"], 1)
        self.assertNotIn("batch", profile["domain_projection"])
        msg = summary(self.model, partial, new, False)
        self.assertIn("overall conflicts unknown", msg)
        self.assertIn("Detail limit exceeded", msg)
        self.assertIn("BUSINESS_TAKEN", msg)
        self.assertIn("hidden traffic / DNS", msg)
        self.assertNotIn(HOST, msg)
        profile["comparable_conflicts"] = HOST
        with self.assertRaisesRegex(Pause, "INVALID_COUNT"):
            summary(self.model, partial, new, False)
        with patch("scripts.public_rules.match.MAX_WORK", 1):
            incomplete = evaluate(self.model, self.root, self.current, new, decode)
            with redirect_stdout(io.StringIO()) as log:
                self.assertEqual(main(["review", str(self.root), self.current, new]), 2)
        state = incomplete["suites"]["standard"]["balanced"]
        self.assertIsNone(state["conflict_count"])
        self.assertIsNone(state["comparable_conflicts"])
        self.assertIn("Comparable conflicts unknown", summary(self.model, incomplete, new, False))
        self.assertIn("conflicts unknown comparable unknown", log.getvalue())
        self.assertNotIn("conflicts 0", log.getvalue())

    def test_format_failures_are_counted_without_accepting_a_subset(self):
        findings = {}
        raw = (b"DOMAIN,a.example\n" + b"DOMAIN-WILDCARD,*.example\n"*9 +
               b"DOMAIN-SUFFIX,one\nDOMAIN,b.example\nDOMAIN,host_.example\n")
        with self.assertRaisesRegex(Pause, "UNSUPPORTED_PREDICATE"):
            parse(raw, "classical", findings=findings)
        self.assertEqual(findings["UNSUPPORTED_PREDICATE"], {"count": 9, "lines": list(range(2, 10)),
                                                             "kinds": {"WILDCARD": 9}})
        self.assertEqual(findings["INVALID_DOMAIN"]["kinds"], {"UNDERSCORE": 1})
        self.assertEqual(findings["SINGLE_LABEL"]["lines"], [11])
        self.assertEqual(findings["INVALID_DOMAIN"]["lines"], [13])
        extra = "sk_download_extra"
        new = self.write(NEW, {TG: HOST, ADS: HOST, "apple_domain": "+.single\nhost.1-2\nexact",
                               extra: "host_.example\nDOMAIN-WILDCARD,*.example"})
        report = evaluate(self.model, self.root, self.current, new, decode)
        formats = report["formats"]["candidate"]
        self.assertEqual(set(formats[extra]), {"INVALID_DOMAIN", "UNSUPPORTED_PREDICATE"})
        self.assertEqual(set(formats["apple_domain"]), {"INDEX_DOMAIN", "SINGLE_LABEL"})
        self.assertEqual(formats["apple_domain"]["SINGLE_LABEL"], {"count": 1, "lines": [3]})
        self.assertEqual(formats["apple_domain"]["INDEX_DOMAIN"]["lines"], [2])
        view = report["suites"]["standard"]["balanced"]
        self.assertEqual(view["format_blocks"], ["apple_domain", extra])
        self.assertEqual(view["unproven"][extra][1], "INVALID_DOMAIN")
        self.assertIsNone(view["conflict_count"])
        self.assertFalse(view["domain_projection"]["proposed"])
        text = summary(self.model, report, new, False)
        for code in ("INVALID_DOMAIN", "SINGLE_LABEL", "INDEX_DOMAIN", "UNSUPPORTED_PREDICATE"):
            self.assertIn(code, text)
        for raw in ("host.1-2", "host_", "+.single", HOST):
            self.assertNotIn(raw, text)

    def test_incomplete_source_retains_positive_lines_without_clearing_conflicts(self):
        extra = "sk_download_extra"
        body = HOST+"\r\nDOMAIN-SUFFIX,audit.example\nDOMAIN-WILDCARD,*.example"
        broken = {TG: HOST, extra: body}
        before = self.write(OLD, broken)
        for download in (False, True):
            data = {**broken, ADS: HOST}
            if download:
                data[BULK] = HOST
            new = self.write(NEW, data)
            for limit in (0, 4096):
                with patch("scripts.public_rules.match.MAX_CHANGES", limit):
                    report = evaluate(self.model, self.root, before, new, decode)
                view = report["suites"]["standard"]["balanced"]
                self.assertIsNone(view["conflict_count"])
                self.assertEqual(view["state"], "paused")
                self.assertFalse(view["domain_projection"]["proposed"])
                partial = report["partial_sources"]
                current = partial["current"][extra]
                candidate = partial["candidate"][extra]
                self.assertEqual((current["lock"], candidate["lock"]), (before, new))
                self.assertEqual(current["reason"], "UNSUPPORTED_PREDICATE")
                self.assertEqual(current["sha256"], digest(("DOMAIN,"+body).encode()))
                a, = current["profiles"]["balanced"]["positives"]
                b, = candidate["profiles"]["balanced"]["positives"]
                self.assertEqual((a["traffic"], a["dns"]), ("earlier", "earlier"))
                self.assertEqual((b["traffic"], b["dns"]), ("later", "later"))
                self.assertEqual(b["lines"], a["lines"])
                self.assertEqual(b["lines"]["exact"], {"line": 1, "sha256": digest(("DOMAIN,"+HOST+"\r").encode())})
                self.assertEqual(b["lines"]["suffix"]["line"], 2)
                relation = "later" if download else "earlier"
                self.assertEqual(b["after_exact_skip"], dict(traffic=relation, dns=relation))
                msg = summary(self.model, report, new, False)
                self.assertIn("Partial candidate / "+extra, msg)
                self.assertNotIn(HOST, msg)
                self.assertNotIn(b["lines"]["exact"]["sha256"], msg)

    def test_unproven_is_not_a_negative_and_replaced_evidence_is_rejected(self):
        extra = "sk_download_extra"
        data = {TG: HOST, ADS: HOST,
                extra: "unrelated.example\nDOMAIN-SUFFIX,example\nDOMAIN-WILDCARD,*.example",
                "sk_reject": "+.audit.example\n+.bad_name.example"}
        new = self.write(NEW, data)
        report = evaluate(self.model, self.root, self.current, new, decode)
        result = report["partial_sources"]["candidate"]
        # Ad coverage of HOST is new, coverage of the fixture ad is gone.
        self.assertEqual(result[extra]["profiles"]["mix"], dict(checked=2, unknown=2, positives=[]))
        self.assertEqual(set(result["sk_reject"]["profiles"]), {"mix"})
        hit, = result["sk_reject"]["profiles"]["mix"]["positives"]
        self.assertEqual((hit["traffic"], hit["dns"]), ("earlier", "earlier"))
        self.assertEqual(set(hit["lines"]), {"suffix"})
        self.assertFalse(report["partial_sources"]["current"])
        missing = save_json(self.root/"locks", self.missing_source(new, extra))
        trial = evaluate(self.model, self.root, self.current, missing.stem, decode)
        self.assertNotIn(extra, trial["partial_sources"]["candidate"])
        self.assertEqual(trial["suites"]["extra_ads"]["mix"]["unproven"][extra][1], "UNAVAILABLE")
        # First read verifies the source. Replacing it before the witness
        # check must not produce line evidence under the old digest.
        target = result["sk_reject"]["sha256"]
        original = (self.root/"blobs"/target).read_bytes()
        reads = iter([original, original.replace(b"audit", b"other")])
        from scripts.public_rules.pack import read
        with patch("scripts.public_rules.pack.read", side_effect=lambda path, *args:
                   next(reads) if path.name == target else read(path, *args)):
            with self.assertRaisesRegex(Pause, "CONTENT_CHANGED"):
                evaluate(self.model, self.root, self.current, new, decode)

    def test_partial_order_is_channel_specific_and_sampled(self):
        extra = "sk_download_extra"
        m = deepcopy(self.model)
        # In this synthetic profile DNS sees the download before the ad.
        runs = m["dns"]["balanced"]
        next(run for run in runs if extra in run["sources"])["sources"].remove(extra)
        position = next(i for i, run in enumerate(runs) if ADS in run["sources"])
        runs.insert(position, dict(sources=[extra], target="LOW_COST"))
        names = [f"voice{i}.audit.example" for i in range(70)]
        malformed = "other.example\nDOMAIN-SUFFIX,audit.example\nDOMAIN-WILDCARD,*.example"
        old = self.write(OLD, {TG: "\n".join(names), ADS: "retained.example"})
        data = {TG: "\n".join(names), ADS: "\n".join(["retained.example", *names]), extra: malformed}
        new = capture(m, NEW, fixture(m, data), self.root)
        report = evaluate(m, self.root, old, new.stem, decode)
        view = report["partial_sources"]["candidate"][extra]["profiles"]["balanced"]
        self.assertEqual(view["checked"], 64)
        self.assertEqual(len(view["positives"]), 64)
        self.assertEqual({(h["traffic"], h["dns"]) for h in view["positives"]}, {("later", "earlier")})
        self.assertFalse(report["switch"])
        self.assertIsNone(report["suites"]["standard"]["balanced"]["conflict_count"])
        plan = report["suites"]["standard"]["balanced"]["review_plan"]
        self.assertEqual(plan["omitted"], 6)
        self.assertEqual(plan["actions"], {"RECHECK_PARTIAL":64})

    def test_excluded_source_on_either_side_can_disprove_projected_pair(self):
        extra = "sk_download_extra"
        broken = "base.example\nDOMAIN-WILDCARD,*.audit.example"
        for a, b, side in ((HOST, broken, "current"), (broken, HOST, "candidate"),
                           (broken, broken, None)):
            old = self.write(OLD, {TG: HOST, ADS: "keep.example", extra: a})
            new = self.write(NEW, {TG: HOST, ADS: "keep.example\n"+HOST, extra: b})
            report = evaluate(self.model, self.root, old, new, decode)
            view = report["suites"]["standard"]["balanced"]
            plan = view["review_plan"]
            item, = plan["items"]
            self.assertEqual(item["sample"], 0)
            self.assertEqual(item["trial"]["after"], by_name(view["domain_projection"])["before"])
            self.assertEqual(item["projected_action"], "CHECK_EXACT")
            self.assertFalse(view["domain_projection"]["proposed"] or plan["switch"])
            self.assertIsNone(view["conflict_count"])
            if side:
                self.assertEqual(item["action"], "RECHECK_PARTIAL")
                source = report["partial_sources"][side][extra]
                self.assertEqual(source["reason"], "OTHER_SIDE_UNREADABLE")
                self.assertEqual(item["partial"][side][extra], "positive")
                hit, = source["profiles"]["balanced"]["positives"]
                if side == "candidate":
                    self.assertEqual(hit["traffic"], "later")
                    hit = hit["after_exact_skip"]
                self.assertEqual((hit["traffic"], hit["dns"]), ("earlier", "earlier"))
            else:
                    # Both observed wildcard rows match this spelling. This
                    # is a positive recheck, not a complete suffix projection.
                    self.assertEqual(item["action"], "RECHECK_PARTIAL")
                    for key in ("current", "candidate"):
                        self.assertEqual(item["partial"][key][extra], "positive")
                        hit, = report["partial_sources"][key][extra]["profiles"]["balanced"]["positives"]
                        self.assertEqual(hit["lines"], {"wildcard": [
                            dict(line=2, sha256=digest(b"DOMAIN-WILDCARD,*.audit.example"))]})

    def test_scope_only_grouping_keeps_all_regions_and_partial_counterevidence(self):
        extra = "sk_download_extra"
        prefix = "base.example\nDOMAIN-WILDCARD,*.audit.example"
        base = {TG: "+.audit.example", BULK: "+.audit.example", extra: prefix}
        old = self.write(OLD, base)
        for one in (False, True):
            data = {**base, TG: "+.sub.audit.example\n+.audit.example"}
            if one:
                data[extra] += "\nDOMAIN,sub.audit.example"
            new = self.write(NEW, data)
            report = evaluate(self.model, self.root, old, new, decode)
            view = report["suites"]["standard"]["balanced"]
            plan = view["review_plan"]
            self.assertEqual(plan["actions"], {"REVIEW_SCOPE":2})
            self.assertEqual((len(plan["items"]), plan["cases"]), (2, 2 if one else 1))
            self.assertEqual(view["comparable_conflicts"], 2)
            for i, item in enumerate(plan["items"]):
                self.assertEqual(item["sample"], i)
                self.assertNotIn("trial", item)
                for lane in ("traffic", "dns"):
                    changed, = item["predicates"][lane]["changes"]
                    self.assertEqual(changed, dict(source=TG, before="+.audit.example", after="+.sub.audit.example"))
            text = summary(self.model, report, new, False)
            self.assertIn("REVIEW_SCOPE", text)
            self.assertNotIn("audit.example", text)
            self.assertNotIn(plan["items"][0]["chain"], text)

    def test_covered_exact_never_suppresses_partial_evidence(self):
        # A same-source redundant exact edit must not mask an earlier ad
        # in an incomplete source. Check the adverse line on either side.
        bad = "bad_name.example"
        for side in ("current", "candidate"):
            for term in (HOST, "+.audit.example"):
                def data(which):
                    service = "+.audit.example" + ("\n"+HOST if which == "current" else "")
                    raw = bad + ("\n"+term if which == side else "")
                    return {TG: service, BULK: HOST, "sk_reject": raw}
                old = self.write(OLD, data("current"))
                new = self.write(NEW, data("candidate"))
                report = evaluate(self.model, self.root, old, new, decode)
                mix = report["suites"]["extra_ads"]["mix"]
                self.assertEqual(mix["review_plan"]["actions"], {"RECHECK_PARTIAL": 1})
                self.assertNotIn("covered_exact", mix["domain_projection"]["existing"])
                pos, = report["partial_sources"][side]["sk_reject"]["profiles"]["mix"]["positives"]
                self.assertEqual((pos["traffic"], pos["dns"]), ("earlier", "earlier"))
                self.assertIsNone(mix["conflict_count"])
                self.assertFalse(report["switch"] or mix["domain_projection"]["proposed"])
                base = report["suites"]["standard"]["balanced"]
                self.assertEqual(base["domain_projection"]["existing"]["covered_exact"]["counts"], {"removed": 1})
                public = summary(self.model, report, new, False)
                self.assertIn("Already covered exact", public)
                self.assertNotIn("audit.example", public)

    def test_partial_probe_budget_is_conservative_for_bound_profiles(self):
        common = {BULK: HOST, "sk_reject": "bad_name.example"}
        old = self.write(OLD, {**common, TG: HOST+"\n+.audit.example"})
        new = self.write(NEW, {**common, TG: "+.audit.example"})
        with patch("scripts.public_rules.pack.MAX_CHANGES", 0):
            report = evaluate(self.model, self.root, old, new, decode)
        mix = report["suites"]["extra_ads"]["mix"]
        self.assertEqual(mix["review_plan"]["actions"], {"REVIEW_SCOPE": 1})
        self.assertNotIn("covered_exact", mix["domain_projection"]["existing"])
        self.assertFalse(mix["review_plan"]["switch"])
        base = report["suites"]["standard"]["balanced"]
        self.assertEqual(base["domain_projection"]["existing"]["covered_exact"]["counts"], {"removed": 1})

    def missing_source(self, key, name):
        lock = open_lock(self.root, key, self.model)
        row = lock["sources"][name]
        lock["sources"][name] = dict(origin=row["origin"], path=row["path"], missing="UNAVAILABLE")
        return lock

    def test_eight_full_profiles_share_the_report_limit(self):
        baseline = {"cn_domain": "retained.example"}
        old = self.write(OLD, baseline)
        raw = baseline["cn_domain"] + "".join(f"\nx{i}.example" for i in range(4096))
        new = self.write(NEW, {"cn_domain":raw})
        report = evaluate(self.model, self.root, old, new, decode)
        saved = save_json(self.root/"reports", report)
        self.assertLessEqual(saved.stat().st_size, 16 << 20)
        self.assertEqual(json.loads(saved.read_bytes())["state"], "paused")
        profiles = [view for suite in report["suites"].values() for view in suite.values()]
        self.assertEqual(len(profiles), 8)
        for profile in profiles:
            diff = profile["domain_projection"]
            self.assertEqual((diff["reason"], diff["limit"]), ("REPORT_LIMIT", "bytes"))
            self.assertFalse(diff["proposed"] or diff["switch"])
            self.assertNotIn("batch", diff)
            self.assertEqual(diff["totals"], {"affected":4096, "conflicts":0})
            self.assertEqual(diff["diagnostics"]["omitted_regions"], 0)
            self.assertIsNone(profile["conflict_count"])
        text = summary(self.model, report, saved.stem, False)
        self.assertEqual(text.count("Detail limit exceeded (bytes)"), 8)
        self.assertNotIn("retained.example", text)
        self.assertLessEqual(len(text.encode()), 48 << 10)

    def test_unavailable_converter_and_command_line(self):
        with self.assertRaisesRegex(Pause, "CONVERTER_UNAVAILABLE"):
            convert(None, None, TOY)
        new = self.write(NEW, {TG: HOST, ADS: HOST})
        with patch("urllib.request.build_opener", side_effect=AssertionError), redirect_stdout(io.StringIO()) as log:
            self.assertEqual(main(["review", str(self.root), self.current, new]), 2)
        self.assertNotIn(HOST, log.getvalue())
        report = json.loads(next((self.root/"reports").glob("*.json")).read_bytes())
        result = report["suites"]["standard"]["balanced"]
        self.assertEqual(result["unproven"][TG], ["CONVERTER_UNAVAILABLE"] * 2)
        self.assertFalse(result["domain_projection"]["conflicts"])

    def test_failures_preserve_lock_and_immutable_facts(self):
        src = self.root/"locks"/(self.current+".json")
        original = src.read_bytes()
        for invalid in [b"", b"not-mrs", b"x" * (1 + (8 << 20))]:
            with self.assertRaises(Pause):
                capture(self.model, NEW, lambda *_: invalid, self.root)
        with self.assertRaisesRegex(Pause, "IMMUTABLE_COLLISION"):
            immutable(src.parent, src.name, b"changed")
        with self.assertRaisesRegex(Pause, "REVISION_MUTATED"):
            evaluate(self.model, self.root, self.current, self.write(OLD, {}), decode)
        self.assertEqual(original, src.read_bytes())
        with self.assertRaisesRegex(Pause, "INVALID_LOCK"):
            open_lock(self.root, "../bad", self.model)
        incomplete = json.loads(original)
        del incomplete["sources"][TG]
        k = save_json(src.parent, incomplete).stem
        with self.assertRaisesRegex(Pause, "INCOMPLETE_BATCH"):
            open_lock(self.root, k, self.model)
        src.write_bytes(original+b"\n")
        with self.assertRaisesRegex(Pause, "LOCK_CHANGED"):
            open_lock(self.root, self.current, self.model)

    @unittest.skipUnless(sys.platform == "linux", "requires bounded Linux converter")
    def test_review_with_pinned_converter_contract(self):
        # Test the actual process boundary with our own tiny adapter, never
        # downloaded code. Only the synthetic encoding is understood here.
        tool = self.root/"test-converter"
        tool.write_bytes(b'#!/bin/sh\nset -eu\n[ "$1 $2 $3" = "convert-ruleset domain mrs" ]\n'
                         b'tail -n +2 "$4" > "$5"\n')
        tool.chmod(0o700)
        with self.assertRaisesRegex(Pause, "CONVERTER_MISMATCH"):
            convert(tool, "0"*64, TOY)
        h = digest(tool.read_bytes())
        self.assertEqual(convert(tool, h, TOY+b"test.example"), b"test.example")
        new = self.write(NEW, {TG: HOST, ADS: HOST})
        with redirect_stdout(io.StringIO()):
            rc = main(["review", str(self.root), self.current, new, "--tool", str(tool),
                       "--tool-sha256", h])
        self.assertEqual(rc, 2)
        report = json.loads(next((self.root/"reports").glob("*.json")).read_bytes())
        result = report["suites"]["standard"]["balanced"]
        self.assertEqual(by_name(result["domain_projection"])["after"]["dns"], "BLOCK")
        self.assertEqual(report["converter"], h)

    def test_missing_changed_unknown_content(self):
        a = open_lock(self.root, self.current, self.model)
        src = self.root/"blobs"/a["sources"][ADS]["sha256"]
        src.write_bytes(TOY+b"another.example")
        with self.assertRaisesRegex(Pause, "CONTENT_CHANGED"):
            load(self.model, self.root, a, decode)
        src.unlink()
        with self.assertRaisesRegex(Pause, "MISSING_OR_LINK"):
            load(self.model, self.root, a, decode)
        bad = self.write(NEW, {TG: "*.example"})
        unknown = open_lock(self.root, bad, self.model)
        data, gaps = load(self.model, self.root, unknown, decode)
        self.assertNotIn(TG, data)
        self.assertEqual(gaps[TG], "INVALID_DOMAIN")

    def test_managed_projection_keeps_suffix_conflict_on_both_channels(self):
        for term in ("+."+HOST, "+.audit.example"):
            new = self.write(NEW, {TG: HOST, ADS: HOST+"\n"+term})
            report = evaluate(self.model, self.root, self.current, new, decode)
            diff = report["suites"]["standard"]["balanced"]["domain_projection"]
            row = by_name(diff)
            self.assertEqual((row["before"]["source"], row["before"]["dns_source"]), (TG, TG))
            self.assertEqual((row["after"]["source"], row["after"]["dns_source"]), (ADS, ADS))
            self.assertEqual((row["after"]["exit"], row["after"]["dns"]), ("REJECT", "BLOCK"))
            self.assertFalse(diff["proposed"] or diff.get("simulation") or report["switch"])

    def watch_inputs(self):
        # A miniature content-addressed public tree. The real network path is
        # replaced at the HTTP boundary, not at the revision or digest checks.
        docs = {API+"/commits/meta": json.dumps({"sha": NEW}).encode()}
        sites = {}
        for revision in (NEW, self.model["revision"]):
            trees = {}
            get = fixture(self.model, {TG: HOST if revision == NEW else "other.example"})
            for spec in self.model["sources"].values():
                path = spec["path"]
                if spec["origin"] == "sukka":
                    docs[self.model["sukka"]+path] = get(spec, revision)
                if spec["origin"] != "meta":
                    continue
                data = get(spec, revision)
                docs[RAW+revision+"/"+path] = data
                parent = revision
                for name in path.split("/"):
                    entry = dict(path=name, sha=digest((parent+name).encode())[:40], type="tree", mode="040000")
                    if name.endswith(".mrs"):
                        entry.update(size=len(data), type="blob", mode="100644",
                                     sha=hashlib.sha1(f"blob {len(data)}\0".encode()+data).hexdigest())
                    trees.setdefault(parent, {})[name] = entry
                    parent = entry["sha"]
                    if name == "geosite":
                        sites[revision] = API+"/git/trees/"+parent
            for name, rows in trees.items():
                docs[API+"/git/trees/"+name] = json.dumps(dict(truncated=False, tree=list(rows.values()))).encode()
        return docs, sites

    def test_raw_retry_is_bound_to_the_exact_tree_blob(self):
        docs, _ = self.watch_inputs()
        source = self.model["sources"][TG]
        raw = RAW + NEW + "/" + source["path"]
        body = docs[raw]
        oid = hashlib.sha1(f"blob {len(body)}\0".encode() + body).hexdigest()
        api = API + "/git/blobs/" + oid
        for answer in (body, body[:-1], body[:-1] + b"!"):
            requests = []

            def origin(url):
                requests.append(url)
                if url == raw:
                    raise urllib.error.HTTPError(raw, 503, "temporary", {"Retry-After": "0"}, None)
                return answer if url == api else docs[url]

            with self.subTest(size=len(answer)), patch("time.sleep") as sleep:
                upstream = Upstream(self.model, origin)
                if answer == body:
                    self.assertEqual(upstream(source, NEW), body)
                else:
                    with self.assertRaisesRegex(Pause, "BLOB_MISMATCH"):
                        upstream(source, NEW)
                self.assertEqual(requests[-3:], [raw, raw, api])
                self.assertEqual(sleep.call_args_list, [call(2), call(4)])

    def test_floating_transport_exhaustion_is_final_for_both_sides(self):
        source = self.model["sources"][BULK]
        url = self.model["sukka"] + source["path"]
        errors = [urllib.error.URLError(socket.gaierror(socket.EAI_AGAIN, "temporary")),
                  ssl.SSLEOFError("interrupted"), urllib.error.HTTPError(url, 503, "busy", {}, None)]
        get = Mock(side_effect=errors)
        upstream = Upstream(self.model, get)
        with patch("time.sleep") as sleep:
            for rev in (OLD, NEW):
                with self.assertRaisesRegex(Pause, "HTTP_UNAVAILABLE"):
                    upstream(source, rev)
        self.assertEqual(get.call_args_list, [call(url)] * 3)
        self.assertEqual(sleep.call_args_list, [call(2), call(4)])

    def test_numeric_backoff_has_a_floor_and_obeys_bounded_waits(self):
        url = API + "/commits/meta"
        get = Mock(side_effect=[urllib.error.HTTPError(url, 503, "busy", {"Retry-After": n}, None)
                                for n in ("0", "9")] + [b"verified by caller"])
        with patch("time.sleep") as sleep:
            self.assertEqual(Upstream(self.model, get).get(url), b"verified by caller")
            self.assertEqual(sleep.call_args_list, [call(2), call(9)])
        self.assertEqual(get.call_args_list, [call(url)] * 3)

    def test_terminal_failures_keep_the_original_origin(self):
        url = self.model["sukka"] + self.model["sources"][BULK]["path"]
        duplicate = Message()
        duplicate["Retry-After"] = "0"
        duplicate["retry-after"] = "60"
        for err in (urllib.error.URLError(ssl.SSLCertVerificationError("invalid")),
                    urllib.error.HTTPError(url, 503, "busy", duplicate, None),
                    urllib.error.HTTPError(url, 503, "busy", {"Retry-After": "60"}, None),
                    urllib.error.HTTPError(url, 503, "busy", {"Retry-After": "later"}, None),
                    urllib.error.HTTPError(url, 429, "busy", {}, None),
                    urllib.error.HTTPError(url, 404, "missing", {}, None),
                    Pause("SHORT_RESPONSE"), Pause("ORIGIN_REDIRECT")):
            get = Mock(side_effect=err)
            with self.subTest(error=type(err)), patch("time.sleep") as sleep:
                with self.assertRaises(Pause):
                    Upstream(self.model, get)(self.model["sources"][BULK], OLD)
                get.assert_called_once_with(url)
                sleep.assert_not_called()

    def test_raw_api_request_rejects_redirect_and_short_body(self):
        api = API + "/git/blobs/" + OLD
        with patch("urllib.request.build_opener") as build:
            response = build.return_value.open.return_value.__enter__.return_value
            response.status, response.url = 200, api
            response.read.return_value = TOY
            response.headers = {"Content-Length": str(len(TOY) + 1)}
            with self.assertRaisesRegex(Pause, "SHORT_RESPONSE"):
                fetch_public(api)
            request = build.return_value.open.call_args.args[0]
            self.assertEqual(request.get_header("Accept"), "application/vnd.github.raw+json")
            self.assertIsNone(request.data)
            self.assertIs(build.call_args.args[1], NoRedirect)
            with self.assertRaisesRegex(Pause, "ORIGIN_REDIRECT"):
                build.call_args.args[1]().redirect_request()

    def test_watch_offline_tree_and_origin(self):
        docs, _ = self.watch_inputs()
        requests = []
        def fake(url):
            requests.append(url)
            return docs[url]
        upstream = Upstream(self.model, fake)
        old, new = scan(self.model, self.root, upstream)
        self.assertNotEqual(old, new)
        with patch("scripts.public_rules.watch.Upstream", return_value=Upstream(self.model, docs.__getitem__)), \
                redirect_stdout(io.StringIO()):
            result = main(["watch", str(self.root), "--summary", str(self.root/"job.md")])
        self.assertEqual(result, 2)
        summary_text = (self.root/"job.md").read_text(encoding="utf-8")
        self.assertIn("current observation only", summary_text)
        self.assertIn("MRS digest only", summary_text)
        self.assertNotIn(HOST, summary_text)
        self.assertEqual(sum(url.startswith(self.model["sukka"]) for url in requests), 5)
        self.assertFalse(any("/geo/geo/" in url for url in requests))
        self.assertEqual(scan(self.model, self.root, Upstream(self.model, fake), NEW, old), (old, new))
        key = RAW+NEW+"/"+self.model["sources"][TG]["path"]
        docs[key] = docs[key][:-1] + b"!"
        with self.assertRaisesRegex(Pause, "BLOB_MISMATCH"):
            Upstream(self.model, fake)(self.model["sources"][TG], NEW)
        docs[API+"/git/trees/"+NEW] = b'{"truncated":true}'
        with self.assertRaisesRegex(Pause, "TRUNCATED_TREE"):
            Upstream(self.model, fake)(self.model["sources"][TG], NEW)

    def test_optional_watch_fixed_scope_and_request_budget(self):
        docs, sites = self.watch_inputs()
        expected = dict(gitlab="unchanged", line="missing", notion="unknown",
                        signal="changed", slack="unknown", whatsapp="missing")
        for rev, url in sites.items():
            tree = json.loads(docs[url])
            for name in (*expected, "private-name"):
                if (name == "line" and rev == NEW) or (name == "whatsapp" and rev != NEW):
                    continue
                row = dict(path=name+".mrs", type="blob", mode="100644", size=40, sha="a"*40)
                if rev == NEW:
                    if name == "signal":
                        row["sha"] = "b"*40  # Different object of the same size.
                    if name == "slack":
                        row["size"] += 1  # Impossible for one Git object.
                    if name == "notion":
                        row["mode"] = "120000"
                tree["tree"].append(row)
            docs[url] = json.dumps(tree).encode()
        requests = []
        def fake(url):
            requests.append(url)
            return docs[url]
        job = self.root/"job.md"
        history = self.root/"history"
        with patch("scripts.public_rules.watch.Upstream", return_value=Upstream(self.model, fake)), \
                redirect_stdout(io.StringIO()):
            rc = main(["watch", str(self.root), "--summary", str(job), "--history", str(history)])
        self.assertEqual(rc, 2)
        self.assertCountEqual(requests, docs.keys())  # Only fixed inputs, once per URL.
        report = json.loads(next((self.root/"reports").glob("*.json")).read_bytes())
        text = job.read_text(encoding="utf-8")
        optional = report["optional_sources"]
        self.assertEqual({key: row["state"] for key, row in optional.items()},
                         {name+"_domain": state for name, state in expected.items()})
        for name, state in expected.items():
            self.assertIn(name+"_domain · "+state, text)
        self.assertIn("present → missing", text)
        self.assertIn("missing → present", text)
        self.assertIn("remain unverified", text)
        self.assertNotIn("private-name", json.dumps(report)+text)
        self.assertNotIn(".mrs", text)
        self.assertLessEqual(len(text.encode()), 48*1024)
        self.assertFalse(report["switch"])
        self.assertEqual(report["state"], "paused")
        self.assertEqual(set(report["changes"]), {TG})
        for key in ("current", "candidate"):
            lock = open_lock(self.root, report[key], self.model)
            self.assertFalse(optional.keys() & lock["sources"].keys())
        ordinary = evaluate(self.model, self.root, report["current"], report["candidate"],
                            lambda raw: convert(None, None, raw), historic=False)
        self.assertEqual(observe(ordinary, None), json.loads((history/"floating.json").read_bytes()))
        self.assertEqual(ordinary, {k: v for k, v in report.items() if k != "optional_sources"})

    def test_optional_watch_uncached_baseline_and_truncated_tree(self):
        docs, sites = self.watch_inputs()
        for truncated in (False, True):
            if truncated:
                docs[sites[NEW]] = b'{"truncated":true,"tree":[]}'
            requests = []
            def fake(url):
                requests.append(url)
                return docs[url]
            upstream = Upstream(self.model, fake)
            scan(self.model, self.root, upstream, NEW, self.current)
            self.assertNotIn(API+"/git/trees/"+OLD, requests)
            before = requests.copy()
            result = upstream.optional_sources((OLD, NEW))
            self.assertEqual(requests, before)
            self.assertEqual(len(result), 6)
            for row in result.values():
                self.assertEqual(row["state"], "unknown")
                self.assertEqual(row["current"]["state"], "unknown")
                self.assertEqual(row["candidate"]["state"], "unknown" if truncated else "missing")


if __name__ == "__main__":
    unittest.main()
