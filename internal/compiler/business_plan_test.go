// SPDX-License-Identifier: GPL-3.0-or-later
package compiler

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/nbsean/HomeNet/internal/business"
)

func businessRule(id, kind, match, domain, exit, dns string) map[string]any {
	return map[string]any{"id": id, "owner": id, "kind": kind, "enabled": true,
		"domain": domain, "match": match, "exit": exit, "dns": dns}
}

// Keep the resource graph and vault from the normalized fixture. Exercise
// the compiler boundary directly, including intentionally invalid overlays.
func businessMode(t *testing.T, cfg map[string]any) Mode {
	t.Helper()
	doc := fixtureDoc()
	delete(doc, "personal_ref")
	md := mustV4(t, doc)
	md.Intent.Doc["business"] = cfg
	return md
}

// Walk the generated inline providers in policy order, including adjacent
// runs. Checking for a domain anywhere in the YAML misses shadowing.
func firstBusinessDNS(m *model, domain string) []string {
	for _, p := range m.dns.policy {
		for _, id := range strings.Split(strings.TrimPrefix(p.key, "rule-set:"), ",") {
			for _, value := range m.inlineDNS[id] {
				suffix, ok := strings.CutPrefix(value, "+.")
				if domain == value || ok && (domain == suffix || strings.HasSuffix(domain, "."+suffix)) {
					return p.vals
				}
			}
		}
	}
	return nil
}

func TestBusinessPlanFirstMatchDNSAndRuntime(t *testing.T) {
	pay := businessRule("payment", "personal", "exact", "pay.service.invalid", "pool:ai", "DIRECT")
	pay["strict"], pay["template"], pay["confirmed"] = true, "payment", true
	md := businessMode(t, map[string]any{
		"preset": "balanced",
		"rules": []any{
			businessRule("base", "builtin", "suffix", "service.invalid", "PROXY", "follow"),
			pay,
			businessRule("ads", "ad", "suffix", "ad.service.invalid", "REJECT", "follow"),
			businessRule("files", "download", "exact", "files.ad.service.invalid", "LOW_COST", "follow"),
		},
		"exceptions": []any{map[string]any{"kind": "ads", "owner": "base", "source": "ads", "domain": "files.ad.service.invalid"}},
		"standalone": []any{map[string]any{"domain": "voice.service.invalid", "exit": "pool:main"}},
	})
	if err := CheckBusiness(md.Intent.Doc); err != nil {
		t.Fatal(err)
	}
	text := string(mustCompile(t, md).text)
	m := reparseText(t, text)
	if fs := verifyPair(t, md, text, text, false); hasFail(fs) {
		t.Fatal(FailCodes(fs))
	}
	for _, tc := range []struct {
		domain, target, dns, via string
	}{
		{"pay.service.invalid", "pool:ai", "DIRECT", "DIRECT"},
		{"a.pay.service.invalid", "PROXY", "PROXY", gProxies},
		{"files.ad.service.invalid", "LOW_COST", "LOW_COST", gCost},
		{"sibling.ad.service.invalid", "REJECT", "", blockedResolver},
		{"ad.service.invalid", "REJECT", "", blockedResolver},
		{"voice.service.invalid", "PROXY", "pool:main", poolGroupPrefix + "main"},
		{"example.service.invalid", "PROXY", "PROXY", gProxies},
	} {
		q := ReviewRoute(context.Background(), md.Intent.Doc, tc.domain, false, func(string) []byte { return nil })
		if q.Partial != (tc.target == "PROXY" || tc.target == "pool:ai") || q.Target != tc.target || q.DNS != tc.dns || q.Business == nil || q.Business.Domain != "" {
			t.Fatalf("wrong preview %s: %+v", tc.domain, q)
		}
		if tc.target == "REJECT" && (q.Business.DNSAllowed || q.Business.Action != "reject" || q.Business.DNSPath != nil) {
			t.Fatal("rejection leaked resolver permission")
		}
		if tc.domain == "files.ad.service.invalid" && q.Business.First != "files" {
			t.Fatal("source exception took precedence over download")
		}
		if tc.domain == "voice.service.invalid" && (q.Business.DNSSource != "standalone" || q.Business.First != "base") {
			t.Fatal("standalone DNS changed policy ownership")
		}
		want := suffixed(dnsRemote, tc.via)
		if tc.via == "DIRECT" {
			want = dnsDomestic
		}
		if !sameList(firstBusinessDNS(m, tc.domain), want) {
			t.Fatalf("wrong ordered resolver for %s", tc.domain)
		}
	}
	i, ok := m.gidx[blockedResolver]
	if !ok || m.groups[i].typ != "select" || !sameList(m.groups[i].proxies, []string{"REJECT"}) {
		t.Fatal("blocked DNS acquired a usable route")
	}
	m.groups[i].proxies = []string{"DIRECT"}
	if !codesOf(checkModel(m, newPlan(md.Intent.Doc).expectOf(), ""))["business_dns_block"] {
		t.Fatal("accepted an altered DNS rejection group")
	}
	changed := strings.Replace(text, "#"+blockedResolver, "#"+gProxies, 1)
	if fs := verifyPair(t, md, text, changed, false); !hasFail(fs) {
		t.Fatal("runtime DNS bypass survived")
	}
}

func TestBusinessReviewBoundToWinningRow(t *testing.T) {
	r := businessRule("pay", "personal", "suffix", "example.com", "pool:ai", "pool:main")
	r["owner"], r["strict"], r["layer"] = "game", true, 2
	cfg := map[string]any{"preset": "balanced", "rules": []any{r}}
	doc := fixtureDoc()
	doc["business"] = cfg
	doc["service_routes"] = map[string]any{"google": "DIRECT"}
	asMap(doc["general"])["layered_rules"] = true
	asMap(doc["general"])["business_rules"] = true
	asMap(asList(doc["custom_rules"])[0])["priority"] = "force"
	reader := func(string) []byte { t.Fatal("downstream provider was consulted"); return nil }
	observed := []ObservedRule{{Type: "Domain", Payload: "ctl.example.com", Proxy: "DIRECT"}}
	review, active := CompareRoutes(context.Background(), doc, "CTL.Example.Com.", true, reader, nil, observed, ReviewIndex{})
	if review.Kind != "DOMAIN-SUFFIX" || review.Index != 0 || review.Target != "pool:ai" || review.DNS != "pool:main" || review.Partial {
		t.Fatalf("unexpected projected winner: %+v", review)
	}
	result := review.Business
	if result == nil || result.First != "pay" || result.Owner != "game" || result.DNSSource != "independent" ||
		result.Path == nil || result.Path.Front != "sub:a" || result.Path.Landing != "node:us1" ||
		result.DNSPath == nil || result.DNSPath.Landing != "node:hk1" || !result.DNSAllowed {
		t.Fatal("business path and independently routed DNS must follow the same plan")
	}
	if active == nil || active.Target != "DIRECT" || active.Business != nil {
		t.Fatal("an observation inherited an unrelated candidate path")
	}
	data, err := json.Marshal(review)
	if err != nil || strings.Contains(strings.ToLower(string(data)), "example.com") {
		t.Fatal("review echoed a private query")
	}
	empty := func(string) []byte { return nil }
	for _, name := range []string{"other.invalid", "10.1.2.3"} {
		if got := ReviewRoute(context.Background(), doc, name, false, empty); got.Business != nil {
			t.Fatal("business ownership inferred for an unrelated destination")
		}
	}
}

func TestBusinessPlanDNSPrecedesProvidersAndSpecificOverrides(t *testing.T) {
	doc := fixtureDoc()
	delete(doc, "personal_ref")
	doc["service_routes"] = map[string]any{"google": "DIRECT"}
	doc["business"] = map[string]any{"preset": "balanced", "rules": []any{
		businessRule("deny", "ad", "suffix", "example.com", "REJECT", "follow"),
		businessRule("child", "builtin", "exact", "ctl.example.com", "PROXY", "follow"),
	}}
	p := newPlan(doc)
	m := p.build()
	m.setRules(p.rules(doc, ""), true)
	if m.rules[2] != "DOMAIN-SUFFIX,example.com,REJECT" || !slices.Contains(m.rules[3:], "DOMAIN,ctl.example.com,"+gProxies) {
		t.Fatal("a more specific later predicate displaced the first business rule")
	}
	first := m.dns.policy[len(dnsSystemKeys)]
	if !m.dns.followDirect || !sameList(first.vals, suffixed(dnsRemote, blockedResolver)) || !sameList(firstBusinessDNS(m, "ctl.example.com"), first.vals) {
		t.Fatal("resolver order does not start with the rejection")
	}
	read := func(string) []byte { return []byte("ctl.example.com\n") }
	q := ReviewRoute(context.Background(), doc, "ctl.example.com", false, read)
	if q.Business == nil || q.Business.First != "deny" || q.Target != "REJECT" || q.Business.DNSAllowed {
		t.Fatal("later provider or custom rule won in review")
	}
	for _, key := range []string{subGroupPrefix + "a", subGroupPrefix + "b"} {
		i, ok := m.gidx[key]
		if !ok || m.groups[i].emptyFallback != "REJECT" {
			t.Fatal("empty provider could fall through to direct")
		}
	}
	m.groups[m.gidx[subGroupPrefix+"a"]].emptyFallback = ""
	if !codesOf(checkModel(m, p.expectOf(), ""))["business_empty_provider"] {
		t.Fatal("an empty-provider bypass survived validation")
	}
}

func TestBusinessPlanPresetsAndEmptySensitive(t *testing.T) {
	base := businessRule("base", "builtin", "suffix", "service.invalid", "DIRECT", "pool:main")
	base["dedicated_exit"] = "pool:ai"
	fixed := businessRule("fixed", "builtin", "exact", "pay.invalid", "AI", "follow")
	fixed["fixed"] = true
	cfg := map[string]any{"preset": "balanced", "rules": []any{base, fixed}}
	md := businessMode(t, cfg)
	asMap(md.Intent.Doc["sensitive"])["ai"] = map[string]any{"pools": []any{}, "fail_closed": true}
	for _, preset := range []string{"balanced", "dedicated", "blank"} {
		cfg["preset"] = preset
		m := reparseText(t, string(mustCompile(t, md).text))
		lines := strings.Join(m.rules, "\n")
		if !strings.Contains(lines, "DOMAIN,pay.invalid,REJECT") || !sameList(firstBusinessDNS(m, "pay.invalid"), suffixed(dnsRemote, blockedResolver)) {
			t.Fatal("empty sensitive binding escaped", preset)
		}
		switch preset {
		case "balanced":
			if !strings.Contains(lines, "DOMAIN-SUFFIX,service.invalid,DIRECT") || !m.dns.followDirect {
				t.Fatal("direct connection must honor independent DNS")
			}
		case "dedicated":
			if !strings.Contains(lines, "DOMAIN-SUFFIX,service.invalid,"+poolGroupPrefix+"ai") {
				t.Fatal("dedicated landing lost")
			}
		case "blank":
			if strings.Contains(lines, "service.invalid") || strings.Contains(lines, "google_domain") ||
				!strings.Contains(lines, "private_domain") || !strings.Contains(lines, "cn_domain") || !strings.HasSuffix(lines, "MATCH,"+gNoMatch) {
				t.Fatal("blank preset provider inventory")
			}
		}
	}
}

func TestBusinessPlanRefusesUnsafeProjection(t *testing.T) {
	for _, tc := range []struct {
		field string
		value any
		want  error
	}{
		{"strict", true, business.ErrStrict},
		{"dns", "REJECT", business.ErrDNS},
		{"domain", "router.lan", business.ErrDNS},
		{"fallback", "PROXY", ErrBusinessFallback},
		{"exclude", []any{"hole.service.invalid"}, business.ErrDelegate},
	} {
		r := businessRule("base", "personal", "suffix", "service.invalid", "pool:main", "follow")
		r[tc.field] = tc.value
		md := businessMode(t, map[string]any{"preset": "balanced", "rules": []any{r}})
		if err := CheckBusiness(md.Intent.Doc); !errors.Is(err, tc.want) {
			t.Fatalf("preflight %s: want %v got %v", tc.field, tc.want, err)
		}
		v, err := Compile(md, skeleton(t))
		wantCode(t, err, "business_policy")
		if v.ok || len(v.text) != 0 {
			t.Fatal("refused plan produced staging content")
		}
	}
}

func TestBusinessDefaultProviderEvidence(t *testing.T) {
	doc := fixtureDoc()
	delete(doc, "personal_ref")
	md := mustV4(t, doc)
	d := md.Intent.Doc
	m := reparseText(t, string(mustCompile(t, md).text))
	if len(serviceBindings(d)) != 9 || len(BusinessDefaults(d)) != 9+8+len(businessParts) || m.ruleSets["sk_download"] != "domain" || !sameList(providerResolvers(m, "ads_domain"), suffixed(dnsRemote, blockedResolver)) {
		t.Fatal("default policy did not activate the business sources and DNS blocker")
	}
	site := synthGeoSite(t)
	lookup := func(hit, missing string) RouteReview {
		read := func(file string) []byte {
			switch file {
			case missing:
				return nil
			case "GeoSite.dat":
				return site
			case hit:
				return []byte("+.service.invalid\n")
			}
			return []byte("unrelated.invalid\n")
		}
		return ReviewRoute(t.Context(), d, "a.service.invalid", false, read)
	}
	q := lookup("openai_domain.mrs", "")
	if q.Partial || q.Business == nil || q.Business.First != "openai" || q.Business.Owner != "openai" ||
		q.Business.Path == nil || q.Business.Path.Landing != "node:us1" || q.Target != "AI" || q.DNS != "AI" {
		t.Fatalf("complete local source evidence was lost: %+v", q)
	}
	if q = lookup("openai_domain.mrs", "private_domain.mrs"); !q.Partial || q.Business != nil {
		t.Fatal("an earlier unreadable provider cannot establish first match")
	}
	if q = lookup("ads_domain.mrs", ""); q.Target != "REJECT" || q.DNS != "" || q.Business != nil {
		t.Fatal("advertising refusal claimed an upstream or a fabricated business")
	}
	m.inlineDNS, m.dns.policy = nil, nil
	if !codesOf(checkModel(m, newPlan(d).expectOf(), ""))["dns_binding"] {
		t.Fatal("a missing DNS policy bypassed validation of default business sources")
	}
}

func TestBusinessDefaultPresetTargets(t *testing.T) {
	for _, d := range []map[string]any{fixtureDoc(), selfHostedDoc()} {
		d["business"] = map[string]any{"preset": "dedicated", "rules": []any{}}
		md := mustV4(t, d)
		m := reparseText(t, string(mustCompile(t, md).text))
		def := BusinessDefaults(md.Intent.Doc)
		for id, target := range map[string]string{"telegram": "HQ_IP", "google": "HQ_IP", "apple": "LOW_COST", "docker": "LOW_COST", "discord": "PROXY"} {
			group := resolveRuleTarget(target)
			if def[id] != target || !strings.Contains(strings.Join(m.rules, "\n"), "RULE-SET,"+id+"_domain,"+group) ||
				!sameList(providerResolvers(m, id+"_domain"), suffixed(dnsRemote, group)) {
				t.Fatalf("dedicated provider or DNS mismatched for %s", id)
			}
		}
		if !strings.Contains(strings.Join(m.rules, "\n"), "RULE-SET,telegram_ip,"+gHQ+",no-resolve") {
			t.Fatal("Telegram IP did not follow the preset")
		}
		asMap(d["general"])["disabled_rules"] = map[string]any{"google": true}
		d["service_routes"] = map[string]any{"telegram": "pool:main"}
		asMap(d["sensitive"])["hq_ip"] = map[string]any{"pools": []any{}, "fail_closed": true}
		md = mustV4(t, d)
		m = reparseText(t, string(mustCompile(t, md).text))
		def = BusinessDefaults(md.Intent.Doc)
		if def["google"] != "" || m.ruleSets["google_domain"] != "" || def["telegram"] != "pool:main" ||
			def["paypal"] != "REJECT" || !sameList(providerResolvers(m, "paypal_domain"), suffixed(dnsRemote, blockedResolver)) {
			t.Fatal("disabled service, explicit choice or empty sensitive pool ignored")
		}
		asMap(md.Intent.Doc["business"])["preset"] = "blank"
		if err := CheckBusiness(md.Intent.Doc); !errors.Is(err, business.ErrConfig) {
			t.Fatal("blank preset silently discarded an explicit provider")
		}
		_, err := Compile(md, skeleton(t))
		wantCode(t, err, "business_policy")
	}
}

func TestEnabledBusinessPartBindings(t *testing.T) {
	d := businessDoc()
	g := asMap(d["general"])
	g["business_parts"] = map[string]any{"downloads": "DIRECT", "downloads_extra": "REJECT"}
	md := mustV4(t, d)
	m := reparseText(t, string(mustCompile(t, md).text))
	bindings := BusinessDefaults(md.Intent.Doc)
	if bindings["part:downloads"] != "DIRECT" || bindings["part:downloads_extra"] != "REJECT" || !sameList(providerResolvers(m, "sk_download_extra"), suffixed(dnsRemote, blockedResolver)) {
		t.Fatal("independent part must not inherit")
	}
	g["disabled_rules"] = map[string]any{"@downloads": true}
	g["business_parts"] = map[string]any{"downloads": "DIRECT"}
	md = mustV4(t, d)
	bindings = BusinessDefaults(md.Intent.Doc)
	m = reparseText(t, string(mustCompile(t, md).text))
	if bindings["part:downloads"] != "" || bindings["part:downloads_extra"] != "DIRECT" || m.ruleSets["sk_download"] != "" || !sameList(providerResolvers(m, "sk_download_extra"), dnsDomestic) {
		t.Fatal("part switches and inherited assignment disagree")
	}
}

func TestPersonalGroupRenderedTargets(t *testing.T) {
	voice := businessRule("G.voice", "personal", "suffix", "voice.game.invalid", "PROXY", "DIRECT")
	voice["owner"], voice["inherit"] = "G", true
	patch := businessRule("G.patch", "personal", "exact", "patch.game.invalid", "PROXY", "follow")
	patch["owner"] = "G"
	group := map[string]any{"id": "G", "name": "Game (A)", "icon": "game", "exit": "PROXY"}
	cfg := map[string]any{
		"preset":     "balanced",
		"groups":     []any{group},
		"rules":      []any{patch, voice},
		"standalone": []any{map[string]any{"domain": "call.voice.game.invalid", "exit": "pool:main"}},
	}
	md := businessMode(t, cfg)
	for _, target := range []string{"PROXY", "DIRECT", "REJECT"} {
		group["exit"], voice["exit"] = target, target
		if err := CheckBusiness(md.Intent.Doc); err != nil {
			t.Fatal(err)
		}
		wire := string(mustCompile(t, md).text)
		m := reparseText(t, wire)
		if failures := verifyPair(t, md, wire, wire, false); hasFail(failures) {
			t.Fatal(FailCodes(failures))
		}
		for _, tc := range []struct{ domain, id, exit, dns, source string }{
			{"patch.game.invalid", "G.patch", "PROXY", "PROXY", "follow"},
			{"call.voice.game.invalid", "G.voice", target, "pool:main", "standalone"},
			{"other.call.voice.game.invalid", "G.voice", target, "DIRECT", "independent"},
		} {
			want := suffixed(dnsRemote, resolveRuleTarget(tc.dns))
			if tc.exit == "REJECT" {
				tc.dns, want = "", suffixed(dnsRemote, blockedResolver)
			} else if tc.dns == "DIRECT" {
				want = dnsDomestic
			}
			q := ReviewRoute(context.Background(), md.Intent.Doc, tc.domain, false, func(string) []byte { return nil })
			if q.Business == nil || q.Business.First != tc.id || q.Business.Owner != "G" || q.Target != tc.exit ||
				q.DNS != tc.dns || q.Business.DNSSource != tc.source || q.Business.DNSAllowed != (tc.exit != "REJECT") ||
				!sameList(firstBusinessDNS(m, tc.domain), want) {
				t.Fatalf("%s: review and generated DNS disagree: %+v", tc.domain, q)
			}
		}
	}
	group["exit"] = "PROXY"
	if !errors.Is(CheckBusiness(md.Intent.Doc), business.ErrConfig) {
		t.Fatal("compiler accepted stale inherited subgroup")
	}
}
