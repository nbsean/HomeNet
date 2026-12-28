// SPDX-License-Identifier: GPL-3.0-or-later
package compiler

import (
	"maps"
	"strings"
	"testing"
)

// Historical hashes pin the low-level resource graph, base segment builder
// and emitter. Never add a compatibility option to the production compiler.
// The tests separately compile the complete normalized 5.x document.
func foundationOutput(t *testing.T, md Mode) string {
	t.Helper()
	doc := maps.Clone(md.Intent.Doc)
	delete(doc, "business")
	delete(doc, "schema_version")
	p := newPlan(doc)
	m := p.build()
	m.customSets = customSetSpecs(doc)
	m.setRules(p.rules(doc, personalList(doc, md.Vault)), len(activeRoutes(doc)) > 0)
	m.pruneRegionGroups()
	text, err := renderBlock(p, m, md.Vault, doc, string(skeleton(t)), "")
	if err != nil || hasFail(recheckDNS(text, p.expectOf(), m.rules, nil, &m.dns, nil)) {
		t.Fatal("base emitter and parser disagree")
	}
	return string(text)
}

// These fixtures use only settings supported by v4.2.0 (e5f4c50).
// Recompute on that tag, never approve a change by accepting current output.
func TestV420RoutingSignatures(t *testing.T) {
	for tc, want := range map[string]string{
		"standard":   "cf6c55d9fb54090c188084a460bba184a6ceaec50ecbc116ed1e961b0d7e6eef",
		"minimal":    "8052b211da50309936c0bbdbb1096ceb7b5312c9b8d792eecd2d620c4e8e2c20",
		"no_adblock": "d798959374dfa0a00cf388a2fc5964488f64b35654a1e1ba21ea0b79fbbf373a",
		"weak":       "cf6c55d9fb54090c188084a460bba184a6ceaec50ecbc116ed1e961b0d7e6eef",
		"late":       "d5038eefb4c90ef736499a402387d32327a16d9c14bce4b954ed4bd462e7eaf5",
		"services":   "900262bf1d949f121e07c2d8afe6939df14061edfe3c2bf2d4a0ea23a9ca9808",
		"proxy":      "16bf8e85a762618bffda2e124fb292b25baab704bcd40bce5d228b9e8f41987d",
		"off":        "100e2820669059eebc50750cc7da5ddaa3ab40a47d8a33b913a6123fe106a8a7",
		"sets":       "7e84a25b2ea053ad510467dc01ff9cf7ce2d7051eec76c302ba068d7788783f3",
		"tunnels":    "1ed05786b877bd11afc793625b4403e1c288737164d9ec720a5235ee50fd3190",
	} {
		t.Run(tc, func(t *testing.T) {
			doc := fixtureDoc()
			g := asMap(doc["general"])
			rules := asList(doc["custom_rules"])
			switch tc {
			case "minimal", "no_adblock":
				g["rule_profile"] = tc
			case "weak":
				g["network_preset"] = "weak"
			case "late":
				asMap(rules[0])["late"] = true
			case "services":
				doc["service_routes"] = map[string]any{"openai": "pool:main", "telegram": "HQ_IP", "youtube": "DIRECT", "google": "AI"}
			case "proxy":
				doc["sensitive"].(map[string]any)["ai"] = map[string]any{"pools": []any{"ai", "main"}, "fallback": "PROXY", "fail_closed": false}
			case "off":
				asMap(rules[0])["disabled"] = true
			case "sets":
				doc["rule_sets"] = []any{map[string]any{"id": "mylist", "behavior": "domain", "format": "text", "url": "https://example.org/list.txt"}}
				doc["custom_rules"] = append(rules, map[string]any{"type": "RULE-SET", "value": "mylist", "target": "AI"})
			case "tunnels":
				delete(doc, "personal_ref")
				doc["tunnels"] = []any{}
			}
			md := mustV4(t, doc)
			actual := reparseText(t, string(mustCompile(t, md).text))
			if actual.ruleSets["sk_download"] != "domain" || len(actual.inlineDNS) == 0 {
				t.Fatal("normalized policy lacks the default business layer")
			}
			m := reparseText(t, foundationOutput(t, md))
			// Reconstruct only the redundant trailing guard emitted in 4.2.
			// Keep every pool, ordering, rule and DNS field in the signature.
			for _, name := range []string{gAI, gHQ} {
				g := groupOf(m, name)
				if len(g.proxies) > 1 && g.proxies[0] == "REJECT" {
					g.proxies = append(g.proxies, "REJECT")
				}
			}
			sum := sha256Hex([]byte(strings.Join(m.rules, "\n") + "\n" + dnsSig(m.dns) + "\n" + groupSig(m, nil)))
			if sum != want {
				t.Fatalf("routing, DNS or group drift from v4.2.0 in %s", tc)
			}
		})
	}
}
