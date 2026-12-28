// SPDX-License-Identifier: GPL-3.0-or-later
package compiler

import (
	"context"
	"slices"
	"strings"
	"testing"
)

func layeredDoc() map[string]any {
	d := fixtureDoc()
	asMap(d["general"])["layered_rules"] = true
	d["custom_rules"] = []any{
		map[string]any{"type": "DOMAIN-SUFFIX", "value": "example.org", "target": "AI"},
		map[string]any{"type": "DOMAIN", "value": "safe.example.org", "target": "DIRECT", "priority": "force"},
		map[string]any{"type": "DOMAIN", "value": "extra.invalid", "target": "pool:main", "priority": "extra"},
		map[string]any{"type": "DOMAIN", "value": "off.invalid", "target": "DIRECT", "disabled": true},
	}
	d["service_routes"] = map[string]any{"google": "HQ_IP", "youtube": "pool:main", "google-gemini": "AI", "telegram": "PROXY"}
	return d
}

func TestPresetCustomOrderAndDNS(t *testing.T) {
	for _, preset := range []string{"balanced", "dedicated", "blank"} {
		for _, flags := range []string{"no-general", "unset", "off", "on"} {
			t.Run(preset+"/"+flags, func(t *testing.T) {
				d := fixtureDoc()
				delete(d, "personal_ref")
				if preset != "balanced" {
					d["business"] = map[string]any{"preset": preset, "rules": []any{}}
				}
				switch flags {
				case "no-general":
					delete(d, "general")
				case "off", "on":
					g := asMap(d["general"])
					g["layered_rules"], g["business_rules"] = flags == "on", flags == "on"
				}
				// List the suffix first so a flat scan would also pick the wrong DNS.
				d["custom_rules"] = []any{
					map[string]any{"type": "DOMAIN-SUFFIX", "value": "audit.example", "target": "PROXY", "dns_target": "DIRECT"},
					map[string]any{"type": "DOMAIN", "value": "call.audit.example", "target": "DIRECT", "dns_target": "HQ_IP", "priority": "force"},
				}
				md := mustV4(t, d)
				if mapField(md.Intent.Doc, "business")["preset"] != preset {
					t.Fatal("preset changed on readback")
				}
				m := reparseText(t, string(mustCompile(t, md).text))
				exact := slices.Index(m.rules, "DOMAIN,call.audit.example,DIRECT")
				suffix := slices.Index(m.rules, "DOMAIN-SUFFIX,audit.example,"+gProxies)
				ads := slices.Index(m.rules, "RULE-SET,ads_domain,REJECT")
				if exact < 0 || suffix <= exact || (preset == "blank" && ads >= 0) || (preset != "blank" && (ads <= exact || ads >= suffix)) {
					t.Fatalf("wrong precedence: exact=%d ads=%d suffix=%d", exact, ads, suffix)
				}
				check := func(domain string, index int, target, dns string, resolvers []string) {
					t.Helper()
					q := ReviewRoute(t.Context(), md.Intent.Doc, domain, false, func(string) []byte { return nil })
					if q.Index != index || q.Target != target || q.DNS != dns || !sameList(firstBusinessDNS(m, domain), resolvers) {
						t.Fatalf("unexpected first match for %s: %+v, resolvers %v", domain, q, firstBusinessDNS(m, domain))
					}
				}
				check("call.audit.example", 2, "DIRECT", "HQ_IP", suffixed(dnsRemote, gHQ))
				check("other.audit.example", 1, "PROXY", "DIRECT", dnsDomestic)
			})
		}
	}
}

func TestLayeredCompileAndDNS(t *testing.T) {
	d := layeredDoc()
	m := reparseText(t, dnsText(t, d))
	text := strings.Join(m.rules, "\n")
	last := -1
	for _, key := range []string{quicReject, innerDownload, "10.8.0.0/24", "private_domain", "safe.example.org", "ads_domain", "openai_domain", "sk_download", "youtube_domain", "google_domain", "DOMAIN-SUFFIX,example.org", "extra.invalid", "RULE-SET,cn_domain,", "MATCH,"} {
		pos := strings.Index(text, key)
		if pos <= last {
			t.Fatalf("misplaced %s", key)
		}
		last = pos
	}
	if strings.Contains(text, "off.invalid") || strings.Index(text, "google-gemini_domain") >= strings.Index(text, "google_domain") {
		t.Fatal("disabled or child precedence")
	}
	for _, r := range []string{"telegram_ip," + gProxies + ",no-resolve", "telegram_domain," + gProxies} {
		if !strings.Contains(text, r) {
			t.Fatal(r)
		}
	}
	for _, v := range []struct{ domain, target string }{{"safe.example.org", "DIRECT"}, {"+.example.org", gAI}, {"extra.invalid", poolGroupPrefix + "main"}} {
		found := false
		for key, list := range m.inlineDNS {
			for _, s := range list {
				if s == v.domain {
					vals := providerResolvers(m, key)
					found = len(vals) > 0 && (v.target == "DIRECT" && sameList(vals, dnsDomestic) || strings.HasSuffix(vals[0], "#"+v.target))
				}
			}
		}
		if !found {
			t.Fatal(v.domain)
		}
	}
	if !RuleDNSChanged(fixtureDoc(), d) {
		t.Fatal("missing DNS change")
	}
	for _, profile := range []string{"minimal", "no_adblock"} {
		asMap(d["general"])["rule_profile"] = profile
		delete(asMap(d["service_routes"]), "youtube")
		if strings.Contains(dnsText(t, d), "ads_domain") {
			t.Fatal("profile changed")
		}
	}
}
func TestLayeredPreview(t *testing.T) {
	d := layeredDoc()
	delete(d, "personal_ref")
	read := func(string) []byte { return nil }
	q := ReviewRoute(context.Background(), d, "safe.example.org", false, read)
	if q.Index != 2 || q.Target != "DIRECT" || q.DNS != "DIRECT" {
		t.Fatal(q)
	}
	q = ReviewRoute(context.Background(), d, "other.example.org", false, read)
	if q.Index != 1 || q.Target != "AI" || q.DNS != "AI" {
		t.Fatal(q)
	}
	findings := []RuleFinding{{Index: 1, Matches: []RuleOverlap{{Service: "google"}, {Service: "ads"}, {Peer: 2}, {Service: "missing"}}}}
	changes := OrderDelta(AlternateRuleOrder(d), d, findings)
	for i, m := range findings[0].Matches {
		if m.Reordered != (i < 3) {
			t.Fatalf("wrong overlap order %d", i)
		}
	}
	if changes["dns_changed"] != true || len(changes["moves"].(map[string][2]int)) == 0 {
		t.Fatal(changes)
	}
	a := fixtureDoc()
	old := dnsText(t, a)
	asMap(a["general"])["layered_rules"] = false
	if dnsText(t, a) != old {
		t.Fatal("legacy output changed")
	}
}

func TestLayeredDNSIntegrityAndChoice(t *testing.T) {
	d := layeredDoc()
	md := mustV4(t, d)
	first := mustCompile(t, md)
	m := reparseText(t, string(first.text))
	for k := range m.inlineDNS {
		m.inlineDNS[k] = []string{"unrelated.invalid"}
		break
	}
	mustFind(t, checkModel(m, newPlan(md.Intent.Doc).expectOf(), ""), "dns_binding")
	for _, choice := range []bool{true, false} {
		ai := asMap(asMap(d["sensitive"])["ai"])
		ai["fail_closed"] = choice
		if !choice {
			ai["fallback"] = "PROXY"
		}
		asMap(d["general"])["layered_rules"] = true
		layered := reparseText(t, dnsText(t, d))
		asMap(d["general"])["layered_rules"] = false
		legacy := reparseText(t, dnsText(t, d))
		if groupSig(layered, nil) != groupSig(legacy, nil) {
			t.Fatal("changed group or fallback")
		}
	}
}
