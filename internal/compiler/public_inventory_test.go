// SPDX-License-Identifier: GPL-3.0-or-later
package compiler

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"testing"
)

// Generate only from closed test fixtures. Never serialize an intent, a
// provider URL supplied by a user, or the contents of a runtime cache.
type inventoryRow struct {
	ID        string `json:"id"`
	Tier      uint8  `json:"tier"`
	Target    string `json:"target"`
	NoResolve bool   `json:"no_resolve,omitempty"`
	Kind      string `json:"kind"`
	Pinned    bool   `json:"pinned,omitempty"`
}

type inventorySource struct {
	Origin string `json:"origin"`
	Format string `json:"format"`
	Path   string `json:"path"`
}

func publicDoc(preset string) map[string]any {
	d := fixtureDoc()
	for _, key := range []string{"tunnels", "personal_ref", "custom_rules"} {
		delete(d, key)
	}
	d["business"] = map[string]any{"preset": preset, "rules": []any{}}
	return d
}

type dnsRun struct {
	Sources []string `json:"sources"`
	Target  string   `json:"target"`
}

// Keep policy runs in emitted order. A route-only match need not stop DNS.
func publicDNS(t *testing.T, m *model) []dnsRun {
	var runs []dnsRun
	for i, policy := range m.dns.policy {
		if i < len(dnsSystemKeys) {
			if policy.key != dnsSystemKeys[i] || len(policy.vals) != 1 || policy.vals[0] != "system" {
				t.Fatal("system DNS drift")
			}
			runs = append(runs, dnsRun{[]string{"system:" + policy.key}, "SYSTEM"})
			continue
		}
		keys, ok := strings.CutPrefix(policy.key, "rule-set:")
		if !ok || len(policy.vals) == 0 {
			t.Fatal("unknown policy", policy.key)
		}
		var run dnsRun
		for _, v := range policy.vals {
			target := "DIRECT"
			if _, g, ok := strings.Cut(v, "#"); ok {
				target = inspectTarget(g)
				if g == blockedResolver {
					target = "BLOCK"
				}
			}
			if target == "" || run.Target != "" && target != run.Target {
				t.Fatal("mixed resolver", policy.key)
			}
			run.Target = target
		}
		for _, key := range strings.Split(keys, ",") {
			if list, ok := m.inlineDNS[key]; ok {
				for _, v := range list {
					run.Sources = append(run.Sources, "inline:"+v)
				}
			} else {
				run.Sources = append(run.Sources, key)
			}
		}
		runs = append(runs, run)
	}
	return append(runs, dnsRun{[]string{"MATCH"}, inspectTarget(dnsDefaultGroup)})
}

func publicInventory(t *testing.T) []byte {
	sources := map[string]inventorySource{}
	profiles := map[string][]inventoryRow{}
	dns := map[string][]dnsRun{}
	for _, name := range []string{"balanced", "dedicated", "fixed", "mix", "blank", "minimal", "no_adblock", "empty_dedicated"} {
		preset := name
		if name == "fixed" || name == "mix" || name == "minimal" || name == "no_adblock" {
			preset = "balanced"
		}
		if name == "empty_dedicated" {
			preset = "dedicated"
		}
		d := publicDoc(preset)
		if name == "empty_dedicated" {
			for _, id := range []string{"hq_ip", "ai"} {
				asMap(d["sensitive"])[id] = map[string]any{"pools": []any{}, "fail_closed": true}
			}
		}
		if name == "minimal" || name == "no_adblock" {
			asMap(d["general"])["rule_profile"] = name
		}
		if name == "fixed" {
			d["service_routes"] = map[string]any{"telegram": "LOW_COST"}
		}
		if name == "mix" {
			asMap(d["general"])["sukka_reject"] = true
		}
		p := newPlan(d)
		if p.business.err != nil {
			t.Fatal(p.business.err)
		}
		rows := p.rules(d, "")
		m := p.build()
		m.setRules(rows, len(activeRoutes(d)) > 0)
		dns[name] = publicDNS(t, m)
		if len(rows) < 3 || rows[0].text != quicReject || rows[1].text != innerDownload {
			t.Fatal("fixed preamble changed")
		}
		var rendered emitter
		if err := rendered.rules(m, nil, p.pinned); err != nil {
			t.Fatal(err)
		}
		for _, r := range rows[2:] {
			k, key, target, _ := ruleFields(r.text)
			item := inventoryRow{NoResolve: strings.HasSuffix(r.text, ",no-resolve"), Tier: layerRank[r.seg], Target: inspectTarget(target), ID: key, Kind: "service"}
			switch k {
			case "DOMAIN", "DOMAIN-SUFFIX":
				if k == "DOMAIN-SUFFIX" {
					key = "+." + key
				}
				item.ID = "inline:" + key
				sources[item.ID] = inventorySource{"project", "domain", key}
			case "RULE-SET":
				spec, ok := providerSource(key)
				if !ok {
					t.Fatal(key)
				}
				src := inventorySource{"meta", spec[0], "geo/" + spec[1] + ".mrs"}
				if _, ok := sukka.lookup(key); ok {
					src = inventorySource{"sukka", spec[0], spec[1] + ".txt"}
				}
				url := sukkaBase + src.Path
				if src.Origin == "meta" {
					base := ruleProviderBase
					if p.pinned[key] {
						base = strings.Replace(base, "@meta/", "@"+strings.TrimSpace(serviceRevision)+"/", 1)
					}
					url = strings.TrimSuffix(base, "geo/") + src.Path
				}
				_, section, ok := strings.Cut(rendered.b.String(), "  "+key+":\n")
				if !ok || !strings.Contains(strings.SplitN(section, "    path:", 2)[0], "    url: "+q(url)+"\n") {
					t.Fatal("provider URL drift", key, url)
				}
				sources[key] = src
				item.Pinned = p.pinned[key]
			case "GEOSITE", "IP-CIDR", "IP-CIDR6":
				item.ID = k + ":" + key
				sources[item.ID] = inventorySource{"runtime", k, key}
			case "MATCH":
				if ruleTarget(r.text) != gNoMatch {
					t.Fatal(r.text)
				}
				item.ID, item.Kind, item.Target = "MATCH", "default", "NO_MATCH"
			default:
				t.Fatal("unclassified public rule", k)
			}
			switch r.seg {
			case segAdblock:
				item.Kind = "ad"
			case segCDN:
				item.Kind = "accelerator"
			case segFiles:
				item.Kind = "download"
			case segProtect, segLAN, segDomesticSensitive:
				item.Kind = "system"
			case segChina:
				item.Kind = "domestic"
			}
			if name == "fixed" && serviceID(r.text) == "telegram" {
				item.Kind = "fixed"
			}
			if item.Target == "" {
				t.Fatal(item)
			}
			profiles[name] = append(profiles[name], item)
		}
	}
	data, err := json.MarshalIndent(map[string]any{"schema": 1, "dns": dns, "preamble": []string{quicReject, innerDownload}, "sources": sources, "profiles": profiles, "revision": strings.TrimSpace(serviceRevision), "meta": ruleProviderBase, "sukka": sukkaBase}, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	return append(data, '\n')
}

func TestPublicInventory(t *testing.T) {
	data := publicInventory(t)
	if os.Getenv("HN_INVENTORY_STDOUT") == "1" {
		fmt.Printf("PUBLIC-INVENTORY\n%sEND-INVENTORY\n", data)
		return
	}
	expected, err := os.ReadFile("../../rules/public/inventory.json")
	if err != nil || !bytes.Equal(data, expected) {
		t.Fatal("public inventory drift: regenerate and review order, targets and DNS")
	}
}

func TestPublicProviderFirstMatch(t *testing.T) {
	d := publicDoc("balanced")
	const host = "voice.audit.example"
	caches := map[string]string{"telegram_domain.mrs": host}
	lookup := func(kind, service, want, dns string, partial bool) {
		t.Helper()
		q := ReviewRoute(context.Background(), d, host, false, func(path string) []byte { return []byte(caches[path]) })
		if q.Kind != kind || q.Service != service || q.Target != want || q.DNS != dns || q.Partial != partial {
			t.Fatal(q)
		}
	}
	lookup("RULE-SET", "telegram", "PROXY", "PROXY", true)
	caches["ads_domain.mrs"] = host
	lookup("RULE-SET", "", "REJECT", "", true)
	asMap(d["business"])["rules"] = []any{map[string]any{"id": "call", "owner": "voice", "kind": "personal", "domain": "audit.example", "match": "suffix", "enabled": true, "exit": "PROXY", "dns": "follow"}}
	// Tier 9 follows ads. An explicitly earlier rule is still visible to
	// the admission test as a shadow, not a granted exception.
	lookup("RULE-SET", "", "REJECT", "", true)
	asMap(asList(asMap(d["business"])["rules"])[0])["layer"] = 2
	lookup("DOMAIN-SUFFIX", "", "PROXY", "PROXY", false)
}

func TestPublicProtectionSurvivesBusinessSwitches(t *testing.T) {
	for _, preset := range []string{"balanced", "dedicated", "blank"} {
		d := publicDoc(preset)
		asMap(d["general"])["disabled_rules"] = map[string]any{
			"@domestic": true, "telegram": true, "@ads": true, "@steam_cn": true,
		}
		p := newPlan(d)
		rows := p.rules(d, "")
		m := p.build()
		m.setRules(rows, true)
		emitted := "\n" + strings.Join(m.rules, "\n") + "\n"
		for _, r := range staticRules {
			if r.seg == segDomesticSensitive || r.seg == segLAN {
				if !strings.Contains(emitted, "\n"+r.text+"\n") {
					t.Fatalf("%s lost protection %s", preset, r.text)
				}
			}
			if r.seg == segDomesticApps && strings.HasPrefix(r.text, "DOMAIN") && strings.Contains(emitted, "\n"+r.text+"\n") {
				t.Fatalf("%s ignored domestic switch", preset)
			}
		}
		for _, run := range publicDNS(t, m) {
			for _, key := range run.Sources {
				if strings.HasPrefix(key, "inline:") && run.Target != "DIRECT" {
					t.Fatal("protection DNS drift", preset, key)
				}
			}
		}
	}
}
