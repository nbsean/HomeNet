// SPDX-License-Identifier: GPL-3.0-or-later

package compiler

import (
	"strings"
	"testing"

	"github.com/nbsean/HomeNet/internal/policy"
)

// Independent synthetic topology. Four guards are explicit here; their
// consumers cannot be inferred just from the number of guarded groups.
func mixedExample() string {
	const more = `  - {name: 🛡️ 自建直连, type: fallback, proxies: [US-5, REJECT]}
  - {name: 🛡️ 自建中转, type: fallback, proxies: [HK-1, HK-2, HK-3, HK-4, REJECT]}
  - {name: 直连优先, type: select, proxies: [DIRECT, Proxies]}
  - {name: Netflix, type: fallback, proxies: [REJECT, premium]}
  - {name: YouTube, type: fallback, proxies: [REJECT, pair, premium]}
  - {name: 海外流媒体, type: select, proxies: [Proxies, 成本优化]}
  - {name: 中国, type: select, proxies: [DIRECT, Proxies]}
  - {name: NO-MATCH, type: select, proxies: [Proxies, DIRECT]}
  - {name: ⬇️ 下载回退, type: fallback, proxies: [Proxies, DIRECT]}
  - {name: premium, type: fallback, proxies: [HK-1, US-5]}
  - {name: east, type: url-test, use: [a], tolerance: 100, uselightgbm: true, filter: "(?i)港|HK|Hong ?Kong"}
  - {name: west, type: url-test, use: [b], tolerance: 100, uselightgbm: true, filter: "(?i)港|HK|Hong ?Kong"}
rules:
  - AND,((NETWORK,UDP),(DST-PORT,443)),REJECT
  - IN-TYPE,INNER,⬇️ 下载回退
  - DOMAIN,video.invalid,YouTube
  - DOMAIN,film.invalid,Netflix`
	return strings.NewReplacer("/demo}, dialer-proxy: common", "/demo}", "💎 高质量IP专用, type: fallback, proxies: [REJECT, pair]", "💎 高质量IP专用, type: fallback, proxies: [REJECT, premium]", "rules:", more).Replace(inlineExample())
}

func TestAdoptRegionalExitAndMediaChecks(t *testing.T) {
	netURL, netStatus := mediaEndpoint("netflix")
	ytURL, ytStatus := mediaEndpoint("youtube")
	source := strings.NewReplacer(
		"name: east,", "name: east, empty-fallback: REJECT,",
		"name: west,", "name: west, empty-fallback: REJECT,",
		"name: Netflix, type: fallback, proxies: [REJECT, premium]", "name: Netflix, type: fallback, url: "+netURL+", expected-status: '"+netStatus+"', proxies: [REJECT, premium]",
		"name: YouTube, type: fallback, proxies: [REJECT, pair, premium]", "name: YouTube, type: fallback, url: "+ytURL+", expected-status: '"+ytStatus+"', proxies: [pair, Proxies]",
		"海外流媒体, type: select, proxies: [Proxies, 成本优化]", "海外流媒体, type: fallback, proxies: [premium, Proxies]",
		"rules:", "  - {name: separate, type: fallback, proxies: [REJECT, west, east]}\nrules:",
		"DOMAIN,video.invalid,YouTube", "DOMAIN,video.invalid,YouTube\n  - DOMAIN,exit.invalid,separate\n  - DOMAIN,landing.invalid,five",
	).Replace(mixedExample())
	ad := adoptGeneric(t, source, genericUCI(), nil)
	if ad.Report["blockers"] != float64(0) || len(listField(ad.Doc, "exit_groups")) != 1 || len(listField(ad.Doc, "front_groups")) != 0 {
		t.Fatal("independent exit not recognized", dropCodes(ad.Report))
	}
	text := compileAdopted(t, ad)
	exits := asMap(asMap(ad.Doc["general"])["media_exits"])
	if !strings.Contains(text, "DOMAIN,landing.invalid,"+poolGroupPrefix+"daily") || !strings.Contains(text, "DOMAIN,exit.invalid,Exit-hk") || asMap(exits["netflix"])["fail_closed"] != true || asMap(exits["youtube"])["fail_closed"] != false || asMap(exits["youtube"])["service_probe"] != true || asMap(exits["stream"])["service_probe"] == true {
		t.Fatal("exit or media policy changed")
	}
	for _, bad := range []string{strings.Replace(source, netStatus, "404", 1), strings.Replace(source, ytURL, "https://wrong.invalid/probe", 1), strings.Replace(source, "[pair, Proxies]", "[pair, DIRECT]", 1), strings.Replace(source, "REJECT, west, east", "REJECT, west, west", 1), strings.Replace(source, "empty-fallback: REJECT,", "", 1)} {
		if adoptGeneric(t, bad, genericUCI(), nil).Report["blockers"] == float64(0) {
			t.Fatal("unequal routing accepted")
		}
	}
}

func TestAdoptMixed(t *testing.T) {
	src := mixedExample()
	for _, cfg := range []string{src, strings.NewReplacer("common", "shared", "pair", "safe", "five", "day", "front-a", "north", "front-b", "south", gGlobal, "either").Replace(src)} {
		ad := adoptGeneric(t, cfg, genericUCI(), nil)
		if ad.Report["blockers"] != float64(0) || len(listField(ad.Report, "groups")) != 24 || len(ad.Creds) != 7 {
			t.Fatalf("mixed topology refused: %v, %d groups", ad.Report["drops"], len(listField(ad.Report, "groups")))
		}
		rendered := compileAdopted(t, ad)
		read := func(text string) []*policy.BoundedNode {
			root, err := policy.ParseBoundedYAML([]byte(text), policy.MaxRuntimePolicyBytes, 0)
			if err != nil {
				t.Fatal(err)
			}
			nodes, _ := seqOrEmpty(get(root, "proxies"))
			if len(nodes) != 5 {
				t.Fatal("endpoint count", len(nodes))
			}
			return nodes
		}
		before, after := read(cfg), read(rendered)
		for i, n := range before {
			get(n, "name").Value = scalar(get(after[i], "name"))
			if i < 4 {
				get(n, "dialer-proxy").Value = gStd
			} else if get(after[i], "dialer-proxy") != nil || asMap(listField(ad.Doc, "self_nodes")[i])["via"] != nil {
				t.Fatal("direct node acquired a dialer")
			}
			if !sameEndpoint(n, after[i]) {
				t.Fatal("endpoint changed", i)
			}
		}
		m := newPlan(ad.Doc).build()
		for group, want := range map[string][]string{gAI: {"REJECT", poolGroupPrefix + "ai"}, gHQ: {"REJECT", poolGroupPrefix + "hq"}, gYouTube: {"REJECT", poolGroupPrefix + "ai", poolGroupPrefix + "hq"}, gNetflix: {"REJECT", poolGroupPrefix + "hq"}} {
			if !sameList(m.selectEdges(group), want) {
				t.Fatal("guard or order changed", group)
			}
		}
		if AdoptFallback(ad.Doc, map[string]int{"sub_a": 0, "sub_b": 1}) != nil {
			t.Fatal("mixed landing was treated as a proven cold relay")
		}
	}
}

func TestAdoptMixedUnsafe(t *testing.T) {
	for _, pair := range [][2]string{
		{"[REJECT, pair, premium]", "[pair, premium, REJECT]"},
		{"[REJECT, premium]", "[REJECT, missing]"},
		{"[REJECT, pair, premium]", "[REJECT, pair, pair]"},
		{"[HK-1, US-5]", "[HK-1, premium]"},
		{"dialer-proxy: common", "dialer-proxy: HK-2"},
		{"[front-a, 🌐 全局FALLBACK]", "[front-a, common]"},
		{"(?i)港|HK|Hong ?Kong", "(?i)港"},
		{"name: west, type: url-test, use: [b]", "name: west, type: url-test, use: [a]"},
		{"/demo}", "/demo, mode: invalid}"},
		{"type: vless", "type: vless, skip-cert-verify: true"},
		{"  - MATCH,Proxies", ""},
		{"  - MATCH,Proxies", strings.Repeat("  - DOMAIN,more.invalid,DIRECT\n", 81) + "  - DOMAIN,tail.invalid,missing\n  - MATCH,Proxies"},
	} {
		cfg := strings.Replace(mixedExample(), pair[0], pair[1], 1)
		ad := adoptGeneric(t, cfg, genericUCI(), nil)
		if ad.Report["blockers"] == float64(0) || len(listField(ad.Doc, "self_nodes")) != 0 || len(ad.Creds) != 2 {
			t.Fatal("unsafe partial import", pair[0])
		}
	}
}

func TestAdoptSmart(t *testing.T) {
	cfg := strings.ReplaceAll(mixedExample(), "type: url-test", "type: smart")
	ad := adoptGeneric(t, cfg, genericUCI(), nil)
	if ad.Report["blockers"] != float64(0) || mapField(ad.Doc, "general")["smart_core"] != "on" || mapField(ad.Doc, "general")["smart_lightgbm"] != true || mapField(ad.Report, "general")["smart_core"] != "on" {
		t.Fatal("uniform Smart policy lost", ad.Report["drops"])
	}
	compileAdopted(t, ad)
	for _, part := range []string{"type: smart, prefer-asn: true", "type: smart, include-all-providers: true", "type: url-test"} {
		ad := adoptGeneric(t, strings.Replace(cfg, "type: smart", part, 1), genericUCI(), nil)
		if dropCodes(ad.Report)["proxies"] != "blocker:inline_smart_unsupported" || len(ad.Creds) != 2 {
			t.Fatal("unrepresentable Smart policy", part, ad.Report["drops"])
		}
	}
}

func TestAdoptMixedDeclarationOrder(t *testing.T) {
	cfg := strings.NewReplacer("  b: {", "  provider2: {", "  a: {", "  provider1: {", "use: [a]", "use: [provider1]", "use: [b]", "use: [provider2]").Replace(mixedExample())
	lines := strings.Split(cfg, "\n")
	rev := append([]string{}, lines...)
	rev[1], rev[2] = rev[2], rev[1]
	for i, s := range rev {
		if strings.Contains(s, "name: east,") {
			rev[i], rev[i+1] = rev[i+1], rev[i]
			break
		}
	}
	for _, src := range []string{cfg, strings.Join(rev, "\n")} {
		ad := adoptGeneric(t, src, genericUCI(), nil)
		if ad.Report["blockers"] != float64(0) || mapField(ad.Report, "general")["smart_core"] != "keep" || ad.Seeds["main"] != "provider1" || ad.Seeds["backup"] != "provider2" {
			t.Fatal("declaration order changed main upstream", ad.Report["drops"], ad.Seeds)
		}
		if !sameList(newPlan(ad.Doc).build().selectEdges(gGlobal), []string{subGroupPrefix + "main", subGroupPrefix + "backup"}) {
			t.Fatal("wrong fallback order")
		}
	}
}

func TestAdoptMixedSemanticAliases(t *testing.T) {
	// No original label is needed to identify the root, cost group, or
	// either sensitive destination. Only the exact public provider qualifies.
	src := strings.NewReplacer("DOMAIN,brain.example", "GEOSITE,openai", "DOMAIN,pay.example", "RULE-SET,safe", "DOMAIN,video.invalid", "GEOSITE,youtube", "DOMAIN,film.invalid", "GEOSITE,netflix",
		"rules:", "rule-providers:\n  safe: {type: http, behavior: domain, format: mrs, url: \""+ruleProviderBase+"geosite/paypal.mrs\"}\nrules:").Replace(mixedExample())
	renamed := strings.NewReplacer(gProxies, "alpha", gAI, "beta", gHQ, "gamma", gCost, "delta", gYouTube, "epsilon", gNetflix, "zeta", gGlobal, "eta", "common", "front", "pair", "store").Replace(src)
	standard := adoptGeneric(t, src, genericUCI(), nil)
	imported := adoptGeneric(t, renamed, genericUCI(), nil)
	if standard.Report["blockers"] != float64(0) || imported.Report["blockers"] != float64(0) || len(listField(imported.Report, "groups")) != 24 {
		t.Fatal("semantic inference refused", standard.Report["drops"], imported.Report["drops"])
	}
	if compileAdopted(t, standard) != compileAdopted(t, imported) {
		t.Fatal("renaming changed emitted routing")
	}
	for _, bad := range []string{
		strings.Replace(renamed, "paypal.mrs", "other.mrs", 1),
		strings.Replace(renamed, "RULE-SET,safe,gamma", "RULE-SET,safe,beta", 1),
		strings.Replace(renamed, "[REJECT, premium]", "[REJECT, missing]", 1),
		strings.Replace(renamed, "[single, alpha]", "[single, Proxies]", 1),
		strings.Replace(renamed, "MATCH,alpha", "GEOSITE,anthropic,gamma\n  - MATCH,alpha", 1),
	} {
		if ad := adoptGeneric(t, bad, genericUCI(), nil); ad.Report["blockers"] == float64(0) || len(listField(ad.Doc, "self_nodes")) != 0 {
			t.Fatal("ambiguous or dangling role accepted")
		}
	}
}

func TestAdoptMixedGuardedFront(t *testing.T) {
	src := strings.NewReplacer("dialer-proxy: common", "dialer-proxy: guard", "name: common", "name: "+gStd, "front-b, common", "front-b, "+gStd, "name: east,", "name: east, empty-fallback: REJECT,", "name: west,", "name: west, empty-fallback: REJECT,", "rules:", "  - {name: guard, type: fallback, proxies: [REJECT, west, east]}\nrules:").Replace(mixedExample())
	ad := adoptGeneric(t, src, genericUCI(), nil)
	if ad.Report["blockers"] != float64(0) || len(listField(ad.Doc, "front_groups")) != 1 {
		t.Fatal("missing front", ad.Report["drops"])
	}
	f := asMap(listField(ad.Doc, "front_groups")[0])
	if f["id"] != "hk" || f["label"] != "🇭🇰 香港前置" || f["fallback"] != "reject" || mustJSON(t, f["members"]) != `["sub:b:HK","sub:a:HK"]` {
		t.Fatal("front order", f)
	}
	compileAdopted(t, ad)
	for _, bad := range []string{strings.Replace(src, "REJECT, west, east", "REJECT, guard, east", 1), strings.Replace(src, "REJECT, west, east", "REJECT, HK-1, east", 1), strings.Replace(src, "empty-fallback: REJECT,", "", 1)} {
		if adoptGeneric(t, bad, genericUCI(), nil).Report["blockers"] == float64(0) {
			t.Fatal("unsafe front accepted")
		}
	}
}
