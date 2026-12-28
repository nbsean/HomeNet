//go:build linux

// SPDX-License-Identifier: GPL-3.0-or-later
package surface

import (
	"strings"
	"testing"

	"github.com/nbsean/HomeNet/internal/business"
	"github.com/nbsean/HomeNet/internal/intent"
)

const customPathDomain = "local.guard.example"

func customPathSetup(t *testing.T) (*cfgBox, policyMap, policyMap) {
	t.Helper()
	b, d, _ := policySetup(t)
	d["general"] = policyMap{"layered_rules": true}
	d["business"] = policyMap{"preset": "blank", "rules": []any{}}
	r := policyMap{"type": "DOMAIN", "value": customPathDomain, "target": "pool:fixed"}
	d["custom_rules"] = []any{r}
	return b, d, r
}

func customPathReview(t *testing.T, b *cfgBox, d policyMap, by string, permission bool) policyMap {
	t.Helper()
	before := dirDigest(t, b.etc)
	p := policyDraft(d, 1)
	requirePolicyCode(t, b.fail("intent_set", js(t, p), codeValidation), business.ErrConfirmation.Error())
	review := previewBusiness(t, b, p)
	code := "DEFAULT_SELECTION_CHANGED"
	if permission {
		code = "PERMISSION_EXPANDED"
		requirePolicyCode(t, b.fail("intent_set", js(t, p), codeValidation), business.ErrPermission.Error())
		p["business_review"].(policyMap)["permission"] = true
	}
	if review["requires_permission"] != permission || review["blocked"] != false ||
		!hasBusinessFinding(review, code, "custom:#1", by) || strings.Contains(js(t, review), "guard.example") {
		t.Fatal("wrong custom path finding or private query in report", review["issues"])
	}
	if dirDigest(t, b.etc) != before {
		t.Fatal("failed confirmation modified files")
	}
	return p
}

func TestBusinessProductCustomPathFill(t *testing.T) {
	b, d, r := customPathSetup(t)
	r["target"] = "AI"
	savePolicy(t, b, policyDraft(d, 0))
	query := func() policyMap {
		return b.ok("network_review", policyMap{"query": customPathDomain})["preview"].(policyMap)
	}
	if q := query(); q["target"] != "REJECT" || q["dns"] != nil {
		t.Fatal("empty sensitive path did not refuse", q)
	}
	ai := policyMap{"pools": []any{"fixed"}, "fail_closed": true}
	d["sensitive"] = policyMap{"ai": ai}
	p := customPathReview(t, b, d, "AI", true)
	ai["pools"] = []any{"wide"}
	b.fail("intent_set", js(t, p), codeConflict)
	if q := query(); q["target"] != "REJECT" || q["dns"] != nil {
		t.Fatal("stale confirmation opened the path", q)
	}
	b.ok("intent_set", customPathReview(t, b, d, "AI", true))
	if q := query(); q["target"] != "AI" || q["dns"] != "AI" {
		t.Fatal("authorized route and DNS not applied to saved preview", q)
	}
}

func TestBusinessProductCustomPaths(t *testing.T) {
	for _, tc := range []struct {
		name, by   string
		permission bool
		edit       func(policyMap, policyMap) func()
	}{
		{"independent DNS only", "exit:game", true, func(d, r policyMap) func() {
			return func() { r["dns_target"] = "exit:game" }
		}},
		{"same DNS name wider pool", "pool:fixed", true, func(d, r policyMap) func() {
			r["target"], r["dns_target"] = "DIRECT", "pool:fixed"
			return func() { d["self_pools"].([]any)[0].(policyMap)["members"] = []any{"n2", "n1"} }
		}},
		{"same exit wider group", "exit:game", true, func(d, r policyMap) func() {
			r["target"] = "exit:game"
			group := d["exit_groups"].([]any)[0].(policyMap)
			group["members"] = []any{"pool:fixed"}
			return func() { group["members"] = []any{"pool:wide"} }
		}},
		{"disable fixed path", "", true, func(d, r policyMap) func() {
			return func() { r["disabled"] = true }
		}},
		{"backup order", "exit:game", false, func(d, r policyMap) func() {
			r["target"] = "exit:game"
			return func() { d["self_pools"].([]any)[1].(policyMap)["members"] = []any{"n1", "n2"} }
		}},
		{"narrower path", "pool:fixed", false, func(d, r policyMap) func() {
			r["target"] = "exit:game"
			return func() { r["target"] = "pool:fixed" }
		}},
		{"suffix promoted by list order", "DIRECT", true, func(d, r policyMap) func() {
			other := policyMap{"type": "DOMAIN-SUFFIX", "value": "guard.example", "target": "DIRECT"}
			d["custom_rules"] = []any{r, other}
			return func() { d["custom_rules"] = []any{other, r} }
		}},
		{"insert child in force tier", "DIRECT", true, func(d, r policyMap) func() {
			r["type"] = "DOMAIN-SUFFIX"
			other := policyMap{"type": "DOMAIN", "value": "child." + customPathDomain, "priority": "force", "target": "DIRECT"}
			return func() { d["custom_rules"] = []any{r, other} }
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b, d, r := customPathSetup(t)
			edit := tc.edit(d, r)
			savePolicy(t, b, policyDraft(d, 0))
			edit()
			saved := b.ok("intent_set", customPathReview(t, b, d, tc.by, tc.permission))
			// A custom predicate has a legitimate "value" key which the
			// generic RPC canary forbids. Verify the persisted file directly.
			cur, err := intent.Load(b.etc, nil)
			if err != nil || !cur.Valid || cur.Revision != 2 || saved["revision"] != float64(2) {
				t.Fatal("confirmation did not persist", err)
			}
		})
	}
}

func TestBusinessProductCustomPathDisjoint(t *testing.T) {
	b, d, r := customPathSetup(t)
	savePolicy(t, b, policyDraft(d, 0))
	other := policyMap{"type": "DOMAIN", "value": "unrelated.example", "target": "DIRECT"}
	d["custom_rules"] = []any{other, r}
	b.ok("intent_set", policyDraft(d, 1))
	d["custom_rules"] = []any{r, other}
	b.ok("intent_set", policyDraft(d, 2))
}

func TestBusinessProductCustomPathMedia(t *testing.T) {
	for _, name := range []string{"STREAM", "YOUTUBE", "NETFLIX"} {
		t.Run(name, func(t *testing.T) {
			b, d, r := customPathSetup(t)
			if name == "STREAM" {
				r["target"] = name
			} else {
				r["dns_target"] = name
			}
			group := policyMap{"members": []any{"pool:fixed"}, "fail_closed": true}
			d["general"].(policyMap)["media_exits"] = policyMap{strings.ToLower(name): group}
			savePolicy(t, b, policyDraft(d, 0))
			group["members"] = []any{"pool:wide"}
			b.ok("intent_set", customPathReview(t, b, d, name, true))
		})
	}
}

func TestBusinessProductCustomPathRanges(t *testing.T) {
	for _, tc := range []struct{ kind, whole, first string }{
		{"IP-CIDR", "198.51.100.0/24", "198.51.100.0/25"},
		{"IP-CIDR6", "2001:db8::/48", "2001:db8::/49"},
		{"DST-PORT", "8000-8999", "8000-8499"},
	} {
		t.Run(tc.kind, func(t *testing.T) {
			b, d, r := customPathSetup(t)
			r["type"], r["value"] = tc.kind, tc.whole
			first := policyMap{"type": tc.kind, "value": tc.first, "target": "DIRECT", "priority": "force"}
			d["custom_rules"] = []any{r, first}
			savePolicy(t, b, policyDraft(d, 0))
			// The first half is already direct. Only the remaining addresses
			// or ports gain permission when the catch-all moves up.
			r["target"] = "DIRECT"
			b.ok("intent_set", customPathReview(t, b, d, "DIRECT", true))
		})
	}
}
