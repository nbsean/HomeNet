// SPDX-License-Identifier: GPL-3.0-or-later
package compiler

import (
	"maps"
	"slices"
	"testing"

	"github.com/nbsean/HomeNet/internal/business"
)

func TestBusinessEmptySensitiveCustomDNS(t *testing.T) {
	cfg := pathMap{"preset": "blank", "rules": []any{}}
	md := businessMode(t, cfg)
	doc := md.Intent.Doc
	doc["sensitive"] = pathMap{}
	doc["rule_sets"] = []any{pathMap{"id": "list", "behavior": "domain", "format": "text", "url": "https://example.org/list.txt"}}
	exact := pathMap{"type": "DOMAIN", "value": "deny.invalid", "priority": "force", "target": "AI"}
	doc["custom_rules"] = []any{
		exact,
		pathMap{"type": "DOMAIN-SUFFIX", "value": "blocked.invalid", "priority": "force", "target": "HQ_IP"},
		pathMap{"type": "RULE-SET", "value": "list", "priority": "force", "target": "AI"},
	}
	if err := CheckBusiness(doc); err != nil {
		t.Fatal(err)
	}
	m := reparseText(t, string(mustCompile(t, md).text))
	want := suffixed(dnsRemote, blockedResolver)
	for i, domain := range []string{"deny.invalid", "x.blocked.invalid"} {
		got := firstBusinessDNS(m, domain)
		q := ReviewRoute(t.Context(), doc, domain, false, func(string) []byte { return nil })
		if !sameList(got, want) || q.Index != i+1 || q.Target != "REJECT" || q.DNS != "" || q.Business != nil {
			t.Fatal("empty sensitive pool leaked DNS or lost rule identity", domain, got, q)
		}
	}
	if !sameList(providerResolvers(m, customSetPrefix+"list"), want) || exact["target"] != "AI" {
		t.Fatal("wrong provider DNS or stored binding changed")
	}
	exact["dns_target"] = "DIRECT"
	if err := CheckBusiness(doc); err != business.ErrDNS {
		t.Fatal("refused traffic accepted external DNS", err)
	}
	exact["target"], exact["dns_target"] = "DIRECT", "HQ_IP"
	if err := CheckBusiness(doc); err != business.ErrDNS {
		t.Fatal("accepted empty DNS destination", err)
	}
	delete(exact, "dns_target")
	exact["target"] = "AI"
	cfg["rules"] = []any{businessRule("base", "personal", "exact", "deny.invalid", "PROXY", "follow")}
	if err := CheckBusiness(doc); err != business.ErrForcedDeny {
		t.Fatal("business bypassed a forced refusal", err)
	}
}

func TestHiddenBusinessFallbackNotAccepted(t *testing.T) {
	first := businessRule("game", "personal", "suffix", "game.invalid", "pool:ai", "follow")
	first["layer"] = 2
	hidden := businessRule("pay", "personal", "exact", "pay.game.invalid", "pool:main", "follow")
	hidden["fallback"] = "PROXY"
	md := businessMode(t, pathMap{
		"preset": "balanced", "rules": []any{first, hidden},
		"standalone": []any{pathMap{"domain": "voice.game.invalid", "exit": "DIRECT"}},
	})
	if err := CheckBusiness(md.Intent.Doc); err != ErrBusinessFallback {
		t.Fatal("shadowed fallback escaped preflight", err)
	}
	v, err := Compile(md, skeleton(t))
	wantCode(t, err, "business_policy")
	if v.ok || len(v.text) != 0 {
		t.Fatal("refused fallback produced staging content")
	}
	hidden["enabled"] = false
	if err := CheckBusiness(md.Intent.Doc); err != nil {
		t.Fatal("disabled fallback unexpectedly blocked unrelated changes", err)
	}
}

func TestBusinessStrictVariantsKeepBothFronts(t *testing.T) {
	doc := fixtureDoc()
	delete(doc, "personal_ref")
	doc["front_groups"] = []any{
		pathMap{"id": "east", "members": []any{"node:hk1"}, "fallback": "reject"},
		pathMap{"id": "west", "members": []any{"sub:b:JP"}, "fallback": "reject"},
	}
	doc["self_pools"] = append(asList(doc["self_pools"]),
		pathMap{"id": "first", "members": []any{"us1"}, "front_group": "east"},
		pathMap{"id": "second", "members": []any{"us1"}, "front_group": "west"})
	doc["exit_groups"] = []any{pathMap{"id": "pay", "members": []any{"pool:first", "pool:second"}, "fail_closed": true}}
	pay := businessRule("pay", "personal", "exact", "pay.invalid", "exit:pay", "follow")
	pay["strict"] = true
	doc["business"] = pathMap{"preset": "balanced", "rules": []any{pay}}
	md := mustV4(t, doc)
	text := string(mustCompile(t, md).text)
	m := reparseText(t, text)
	if got, err := InspectBusiness(md.Intent.Doc); err != nil || got.Groups != len(m.groups) || got.Groups > GroupLimit {
		t.Fatal("compiled group count differs from path preview", got.Groups, len(m.groups), GroupLimit, err)
	}
	if fs := verifyPair(t, md, text, text, false); hasFail(fs) {
		t.Fatal(FailCodes(fs))
	}
	if !slices.Equal(groupOf(m, exitPrefix+"pay").proxies, []string{"REJECT", poolGroupPrefix + "first", poolGroupPrefix + "second"}) ||
		!sameList(firstBusinessDNS(m, "pay.invalid"), suffixed(dnsRemote, exitPrefix+"pay")) {
		t.Fatal("wrong fixed exit guard, order or DNS")
	}
	for pool, front := range map[string]string{"first": "east", "second": "west"} {
		g := groupOf(m, poolGroupPrefix+pool)
		f := groupOf(m, frontPrefix+front)
		if len(g.proxies) != 1 || len(f.proxies) != 2 || f.proxies[0] != "REJECT" ||
			m.proxies[m.pidx[g.proxies[0]]].dialer != frontPrefix+front {
			t.Fatal("missing guard or incorrect front", g, f)
		}
	}
	q := ReviewRoute(t.Context(), md.Intent.Doc, "pay.invalid", false, func(string) []byte { return nil })
	if q.Business == nil || q.Business.Path == nil || q.Business.Path.Front != "node:hk1" || q.Business.Path.Landing != "node:us1" ||
		q.Business.DNSPath == nil || *q.Business.DNSPath != *q.Business.Path || q.DNS != "exit:pay" {
		t.Fatal("preview lost the configured primary", q)
	}
	asMap(asList(md.Intent.Doc["exit_groups"])[0])["fail_closed"] = false
	if err := CheckBusiness(md.Intent.Doc); err != business.ErrStrict {
		t.Fatal("strict rule could fall back to another landing", err)
	}
}

// Contrast the two independent landing variants above with a front_group
// shared by two landings. The generated core has exactly one dialer for
// those front choices, with no per-landing selector inside it.
func TestBusinessSharedFrontDialer(t *testing.T) {
	doc := fixtureDoc()
	delete(doc, "personal_ref")
	doc["front_groups"] = []any{pathMap{
		"id": "shared", "members": []any{"sub:a:HK", "sub:b:JP"}, "fallback": "reject",
	}}
	pools := asList(doc["self_pools"])
	asMap(pools[0])["members"] = []any{"us1", "hk1"}
	for _, pool := range pools {
		asMap(pool)["front_group"] = "shared"
	}
	pay := businessRule("pay", "personal", "exact", "pay.invalid", "pool:ai", "follow")
	pay["strict"] = true
	game := businessRule("game", "personal", "exact", "game.invalid", "pool:main", "follow")
	doc["business"] = pathMap{"preset": "balanced", "rules": []any{pay, game}}
	md := mustV4(t, doc)
	text := string(mustCompile(t, md).text)
	m := reparseText(t, text)
	if fs := verifyPair(t, md, text, text, false); hasFail(fs) {
		t.Fatal(FailCodes(fs))
	}
	front := groupOf(m, frontPrefix+"shared")
	if front.typ != "fallback" || !slices.Equal(front.proxies, []string{"REJECT", regionGroup("HK", "a"), regionGroup("JP", "b")}) {
		t.Fatal("wrong shared dialer", front)
	}
	fixed := groupOf(m, poolGroupPrefix+"ai").proxies
	both := groupOf(m, poolGroupPrefix+"main").proxies
	if len(fixed) != 1 || len(both) != 2 || fixed[0] != both[0] || both[0] == both[1] {
		t.Fatal("unexpected landing variants", fixed, both)
	}
	for _, id := range both {
		if m.proxies[m.pidx[id]].dialer != front.name {
			t.Fatal("landing does not use the single shared front", id)
		}
	}
	cfg, err := business.Decode(md.Intent.Doc["business"])
	if err != nil {
		t.Fatal(err)
	}
	p, err := business.Compile(cfg, business.ResourcesFrom(md.Intent.Doc))
	if err != nil {
		t.Fatal(err)
	}
	pair := map[string]bool{"sub:a:HK>node:us1": true}
	if q, err := p.QueryWithFailures("pay.invalid", pair); err != nil || q.Path != nil || q.Action != "reject" || q.DNSAllowed {
		t.Fatal("single dialer promised an independent backup", q, err)
	}
	if q, err := p.QueryWithFailures("game.invalid", pair); err != nil || q.Path == nil ||
		q.Path.Front != "sub:a:HK" || q.Path.Landing != "node:hk1" {
		t.Fatal("shared dialer switched front on a pair-only outage", q, err)
	}
}

func TestBusinessMediaBindingsKeepNamesButComparePaths(t *testing.T) {
	doc := fixtureDoc()
	delete(doc, "personal_ref")
	doc["service_routes"] = pathMap{"viu": "MEDIA_HK", "spotify": "STREAM"}
	group := pathMap{"members": []any{"pool:ai"}, "fail_closed": true}
	asMap(doc["general"])["media_exits"] = pathMap{"stream": group}
	before := mustV4(t, doc)
	group["members"] = []any{"pool:main"}
	after := mustV4(t, doc)
	a, b := BusinessDefaults(before.Intent.Doc), BusinessDefaults(after.Intent.Doc)
	if !maps.Equal(a, b) || a["viu"] != "MEDIA_HK" || a["spotify"] != "STREAM" {
		t.Fatal("updating a selector should retain provider assignments")
	}
	prev, next := business.ResourcesFrom(before.Intent.Doc), business.ResourcesFrom(after.Intent.Doc)
	for id, target := range a {
		if business.Expands(prev, next, target, b[id]) != (id == "viu" || id == "spotify") {
			t.Fatal("wrong permission change", id)
		}
	}
	for i, md := range []Mode{before, after} {
		m := reparseText(t, string(mustCompile(t, md).text))
		media := groupOf(m, targetGroup("MEDIA_HK"))
		if len(media.proxies) != 2 || media.proxies[1] != gStream {
			t.Fatal("regional media must fall back to STREAM", media)
		}
		pool := []string{"ai", "main"}[i]
		if !slices.Equal(groupOf(m, gStream).proxies, []string{"REJECT", poolGroupPrefix + pool}) {
			t.Fatal("authorization did not match the generated selector", pool)
		}
	}
}
