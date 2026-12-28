// SPDX-License-Identifier: GPL-3.0-or-later
//go:build linux

package surface

import (
	"github.com/nbsean/HomeNet/internal/txn"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/nbsean/HomeNet/internal/compiler"
)

func TestPublicLedgerHeads(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "public-plan")
	l, key := txn.ReadLedger(dir)
	if key != "empty" {
		t.Fatal(key)
	}
	l.Last = "saved"
	l.Draft = &txn.PublicProposal{Sequence: 1, Options: policyMap{"exceptions": []any{policyMap{"domain": "a.example"}}}}
	saved := l.Commit(dir, key)
	if saved == "" {
		t.Fatal("first write")
	}
	// Reload, then try the original editor token.
	old, token := txn.ReadLedger(dir)
	if token != saved || old.Sequence != 1 || old.Draft == nil || old.Grant != nil {
		t.Fatal("draft")
	}
	l.Last = "authorized"
	l.Grant, l.Draft = l.Draft, nil
	l.Grant.Sequence = 2
	grant := l.Commit(dir, saved)
	if grant == "" || old.Commit(dir, saved) != "" {
		t.Fatal("stale edit")
	}
	data, err := os.ReadFile(filepath.Join(dir, grant))
	if err != nil {
		t.Fatal(err)
	}
	l.Revoked, l.Grant, l.Last = 2, nil, "revoked"
	tomb := l.Commit(dir, grant)
	if tomb == "" {
		t.Fatal("revoke")
	}
	p := filepath.Join(dir, tomb)
	// Simulate interruption, link substitution, permission drift and restoring old bytes.
	bad := func() {
		t.Helper()
		if _, key := txn.ReadLedger(dir); key != "" || old.Commit(dir, tomb) != "" {
			t.Fatal("accepted damaged or ambiguous head")
		}
	}
	if os.WriteFile(filepath.Join(dir, grant), data, 0600) != nil {
		t.Fatal("old")
	}
	bad()
	if os.Remove(filepath.Join(dir, grant)) != nil {
		t.Fatal("remove fixture")
	}
	alias := dir + ".shadow"
	if os.Link(p, alias) != nil {
		t.Fatal("link")
	}
	bad()
	if os.Remove(alias) != nil || os.Chmod(p, 0644) != nil {
		t.Fatal("mode")
	}
	bad()
	if os.Chmod(p, 0600) != nil {
		t.Fatal("restore mode")
	}
	if v, now := txn.ReadLedger(dir); now != tomb || v.Grant != nil || v.Revoked != 2 {
		t.Fatal("lost tombstone")
	}
	if os.WriteFile(p, data, 0600) != nil {
		t.Fatal("old bytes")
	}
	bad()
	if os.Remove(p) != nil {
		t.Fatal("missing")
	}
	bad()
}

func TestPublicBatchRPC(t *testing.T) {
	b, d, rules := policySetup(t)
	call := rules[2].(policyMap)
	call["enabled"], call["confirmed"], call["domain"] = true, true, "voice.game.example"
	d["service_routes"] = policyMap{"telegram": "pool:fixed"}
	savePolicy(t, b, policyDraft(d, 0))
	a := policyMap{"source": "ads_domain", "domain": "tg.example", "owner": "telegram_domain"}
	p := policyMap{"source": "ads_domain", "domain": "pay.example", "owner": "paypal_domain"}
	move := policyMap{"source": "sk_download", "owner": "telegram_domain", "domain": "m.msg.example"}
	keep := policyMap{"source": "sk_download", "owner": "telegram_domain", "domain": "b.msg.example"}
	before := map[string]string{"telegram_domain": "+.msg.example\ttg.example", "paypal_domain": "pay.example"}
	after := map[string]string{"telegram_domain": before["telegram_domain"], "paypal_domain": "pay.example", "ads_domain": "deny.example\tpay.example\ttg.example", "sk_download": "+.msg.example"}
	stagePublic(t, b, before, after)
	plan := policyMap{"exceptions": []any{a, keep, p}, "preserve": move}
	result := inspectPublic(t, b, "", plan, "reviewable")
	cmp := result["comparison"].(policyMap)
	if cmp["correction"].(policyMap)["terms"] == nil || cmp["preserve"].(policyMap)["replaced_keep"] != keep["domain"] {
		t.Fatal(cmp["correction"])
	}
	for _, row := range [][3]string{{"tg.example", "telegram_domain", "pool:fixed"}, {"sibling.msg.example", "telegram_domain", "pool:fixed"}, {"deny.example", "ads_domain", "BLOCK"}, {"pay.game.example", "rule:payment", "DIRECT"}, {"voice.game.example", "rule:voice", "pool:fixed"}} {
		r := inspectPublic(t, b, row[0], plan, "reviewable")
		hit := r["comparison"].(policyMap)["query"].(policyMap)["after"].(policyMap)
		if r["fingerprint"] != result["fingerprint"] || hit["traffic"].(policyMap)["source"] != row[1] || hit["dns"].(policyMap)["target"] != row[2] {
			t.Fatal(row, hit)
		}
	}
	one := policyMap{"exceptions": []any{p}, "preserve": move}
	inspectPublic(t, b, "", one, "blocked")
	one["confirm"], one["order_permission"], one["permission"], one["fingerprint"] = true, true, true, result["fingerprint"]
	b.fail("network_review", js(t, policyMap{"query": "packages:", "draft": one}), codeConflict)
	for _, bad := range []policyMap{{"exceptions": []any{}}, {"exceptions": []any{a, nil}}, {"exceptions": []any{a}, "exception": a}, {"exceptions": make([]any, compiler.PublicMaxExceptions+1)}, {"exceptions": []any{policyMap{"domain": "tg.example", "source": "ads_domain", "owner": strings.Repeat("a", 129)}}}} {
		b.fail("network_review", js(t, policyMap{"query": "packages:", "draft": bad}), codeInvalidParam)
	}
	inspectPublic(t, b, "", policyMap{"exceptions": []any{a, a}}, "invalid_exception")
	p["owner"] = "telegram_domain"
	inspectPublic(t, b, "", plan, "invalid_exception")
	p["owner"] = "paypal_domain"
	after["ads_domain"] = "+.pay.example\t" + after["ads_domain"]
	stagePublic(t, b, before, after)
	r := inspectPublic(t, b, "", plan, "blocked")
	if r["comparison"].(policyMap)["correction"].(policyMap)["form"] != "suffix_coverage" {
		t.Fatal("last cut not checked")
	}
}

func TestPublicNoOrderFlag(t *testing.T) {
	b, d, _ := policySetup(t)
	savePolicy(t, b, policyDraft(d, 0))
	stagePublic(t, b, map[string]string{"telegram_domain": "one.example"}, map[string]string{"ads_domain": "one.example", "telegram_domain": "one.example"})
	opts := policyMap{"exception": policyMap{"owner": "telegram_domain", "source": "ads_domain", "domain": "one.example"}, "order_permission": false}
	result := inspectPublic(t, b, "", opts, "reviewable")
	opts["fingerprint"], opts["permission"], opts["confirm"] = result["fingerprint"], true, true
	if inspectPublic(t, b, "", opts, "reviewable")["verified"] != true {
		t.Fatal("false must equal omitted")
	}
	opts["order_permission"] = true
	b.fail("network_review", js(t, policyMap{"query": "packages:", "draft": opts}), codeInvalidParam)
}

func TestPlanFlagRequiresExplicitTrue(t *testing.T) {
	payload := map[string]any{}
	if planFlag(payload, "permission") {
		t.Fatal("missing permission")
	}
	for _, value := range []any{nil, false, 1, "true", map[string]any{}, []any{}, true} {
		payload["permission"] = value
		if got := planFlag(payload, "permission"); got != (value == true) {
			t.Fatalf("unexpected permission from %T", value)
		}
	}
}
