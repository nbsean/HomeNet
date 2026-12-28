// SPDX-License-Identifier: GPL-3.0-or-later
package compiler

import (
	"strings"
	"testing"

	"github.com/nbsean/HomeNet/internal/intent"
)

func TestMediaCatalogProjection(t *testing.T) {
	for _, tc := range []struct {
		preset, profile, override string
		off                       bool
	}{
		{"balanced", "standard", "", false},
		{"dedicated", "no_adblock", "", false},
		{"balanced", "standard", "pool:main", false},
		{"balanced", "standard", "pool:main", true},
		{"balanced", "minimal", "", false},
		{"balanced", "minimal", "DIRECT", false},
		{"blank", "standard", "", false},
	} {
		d := publicDoc(tc.preset)
		g := asMap(d["general"])
		g["rule_profile"] = tc.profile
		routes := map[string]any{}
		if tc.override != "" {
			routes["youtube"] = tc.override
		}
		if tc.off {
			g["disabled_rules"] = map[string]any{"youtube": true}
		}
		d["service_routes"] = routes
		text := dnsText(t, d)
		m := reread(t, text)
		for id, target := range map[string]string{"youtube": "YOUTUBE", "netflix": "NETFLIX", "spotify": "STREAM"} {
			if id == "youtube" && tc.override != "" {
				target = tc.override
			}
			absent := tc.profile == "minimal" || tc.preset == "blank" || id == "youtube" && tc.off
			key := id + "_domain"
			resolvers := providerResolvers(m, key)
			t.Log(tc, id, resolvers)
			if absent {
				if strings.Contains(text, "RULE-SET,"+key+",") || len(resolvers) > 0 {
					t.Errorf("%+v unexpected %s", tc, key)
				}
				continue
			}
			name := resolveRuleTarget(target)
			if !strings.Contains(text, "RULE-SET,"+key+","+name) || len(resolvers) == 0 {
				t.Fatalf("%+v missing %s -> %s", tc, key, name)
			}
			for _, resolver := range resolvers {
				if !strings.HasSuffix(resolver, "#"+name) {
					t.Errorf("wrong DNS %s", resolver)
				}
			}
		}
	}
}

func TestMediaTakeoverPlan(t *testing.T) {
	for _, tc := range []struct {
		profile                   string
		explicit, disabled, offer bool
	}{
		{"standard", false, false, true}, {"standard", true, false, true}, {"standard", true, true, false},
		{"minimal", false, false, false}, {"minimal", true, false, false},
	} {
		r := map[string]any{"google": "pool:main"}
		p := map[string]any{"parent": "google", "target": "pool:main", "pools": []any{"main"}, "profile": tc.profile, "routes": r}
		if tc.explicit {
			r["youtube"] = "DIRECT"
		}
		if tc.disabled {
			p["disabled"] = map[string]any{"youtube": true}
		}
		v, ok := intent.PlanServices(p)
		if !ok {
			t.Fatal(tc)
		}
		take := v["take"].(map[string]string)
		if (take["youtube"] == "pool:main") != tc.offer || len(take) > 1 {
			t.Errorf("%+v got %v", tc, v)
		}
	}
}

func TestMediaTakeoverCompilation(t *testing.T) {
	d := publicDoc("balanced")
	routes := map[string]any{"google": "pool:main"}
	d["service_routes"] = routes
	plan, ok := intent.PlanServices(map[string]any{"parent": "google", "target": "pool:main", "pools": []any{"main"}, "routes": routes, "business": true, "profile": "standard"})
	if !ok || len(routes) != 1 {
		t.Fatal("preview must preserve implicit YouTube")
	}
	check := func(youtube string) {
		t.Helper()
		text := dnsText(t, d)
		model := reread(t, text)
		for id, target := range map[string]string{"google": "pool:main", "youtube": youtube} {
			name := resolveRuleTarget(target)
			key := id + "_domain"
			dns := providerResolvers(model, key)
			if !strings.Contains(text, "RULE-SET,"+key+","+name) || len(dns) == 0 {
				t.Fatalf("missing %s -> %s", key, name)
			}
			for _, url := range dns {
				if !strings.HasSuffix(url, "#"+name) {
					t.Fatal(key, url)
				}
			}
		}
	}
	check("YOUTUBE")
	for id, target := range plan["take"].(map[string]string) {
		routes[id] = target
	}
	check("pool:main")
	delete(routes, "youtube")
	check("YOUTUBE")
}

func TestMediaTakeoverRoundTrip(t *testing.T) {
	d := publicDoc("balanced")
	routes := map[string]any{"google": "pool:main", "youtube": "PROXY", "spotify": "PROXY"}
	d["service_routes"] = routes
	for _, profile := range []string{"standard", "minimal", "standard"} {
		asMap(d["general"])["rule_profile"] = profile
		plan, ok := intent.PlanServices(map[string]any{"parent": "google", "target": "pool:main", "pools": []any{"main"}, "routes": routes, "business": true, "profile": profile})
		if !ok {
			t.Fatal(profile)
		}
		take := plan["take"].(map[string]string)
		active := profile == "standard"
		if (take["youtube"] == "pool:main") != active || !active && len(take) != 0 {
			t.Fatalf("%s unexpected takeover %v", profile, take)
		}
		md := mustV4(t, d)
		text := string(mustCompile(t, md).text)
		m := reread(t, text)
		for _, id := range []string{"youtube", "spotify"} {
			key := id + "_domain"
			if routes[id] != "PROXY" || strings.Contains(text, "RULE-SET,"+key+",") != active {
				t.Fatalf("%s lost stored value or emitted wrong row for %s", profile, id)
			}
			dns := providerResolvers(m, key)
			if (len(dns) > 0) != active || active && !strings.Contains(text, "RULE-SET,"+key+","+gProxies) {
				t.Fatal(profile, key, dns)
			}
			for _, url := range dns {
				if !strings.HasSuffix(url, "#"+gProxies) {
					t.Fatal(profile, id, url)
				}
			}
		}
	}
}

// Check final provider rows independently of the preview projection. Only
// the preset and explicit owners are supplied to the compiler as overrides.
func TestMediaReviewProjection(t *testing.T) {
	for _, profile := range []string{"standard", "minimal", "no_adblock", "blank", "disabled", "direct"} {
		t.Run(profile, func(t *testing.T) {
			d := publicDoc("balanced")
			g := asMap(d["general"])
			switch profile {
			case "blank":
				asMap(d["business"])["preset"] = "blank"
			case "disabled":
				g["disabled_rules"] = map[string]any{"netflix": true, "spotify": true, "youtube": true}
			case "direct":
				d["service_routes"] = map[string]any{"youtube": "DIRECT", "spotify": "DIRECT", "netflix": "DIRECT"}
			case "minimal":
				d["service_routes"] = map[string]any{"youtube": "DIRECT"}
				g["rule_profile"] = profile
			default:
				g["rule_profile"] = profile
			}
			md := mustV4(t, d)
			doc := md.Intent.Doc
			actual := BusinessDefaults(doc)
			text := string(mustCompile(t, md).text)
			m := reread(t, text)
			for id, target := range map[string]string{"youtube": "YOUTUBE", "netflix": "NETFLIX", "spotify": "STREAM", "microsoft": "DIRECT_FIRST", "bilibili": "DIRECT", "apple-cn": "DIRECT_FIRST", "apple-update": "LOW_COST", "win-update": "LOW_COST"} {
				media := id == "youtube" || id == "netflix" || id == "spotify"
				key := id + "_domain"
				dns := providerResolvers(m, key)
				if profile == "blank" || media && (profile == "minimal" || profile == "disabled") {
					if actual[id] != "" || m.ruleSets[key] != "" || len(dns) != 0 {
						t.Fatalf("%s still in review or compiled rules: %s %v", id, actual[id], dns)
					}
					continue
				}
				if media && profile == "direct" {
					target = "DIRECT"
				}
				name := resolveRuleTarget(target)
				if actual[id] != target || !strings.Contains(text, "RULE-SET,"+key+","+name) || len(dns) == 0 {
					t.Fatalf("projection mismatch %s: %q %v", id, actual[id], dns)
				}
				want := dnsDomestic
				if target != "DIRECT" && target != "DIRECT_FIRST" {
					want = suffixed(dnsRemote, name)
				}
				if !sameList(dns, want) {
					t.Fatal(id, dns, want)
				}
			}
			if profile == "standard" && (len(BusinessAssignments(doc)) != 9 || len(asMap(doc["service_routes"])) != 0) {
				t.Fatal("implicit services were pinned")
			}
		})
	}
}
