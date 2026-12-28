// SPDX-License-Identifier: GPL-3.0-or-later
package intent

import (
	"testing"

	"github.com/nbsean/HomeNet/internal/business"
	"github.com/nbsean/HomeNet/internal/vault"
)

func TestBusinessEmbeddedResourceIDs(t *testing.T) {
	for _, tc := range []struct{ kind, ref, path string }{
		{"front_groups", "sub: s1:JP", "front_groups[0].members[0]"},
		{"front_groups", "sub:s1 :JP", "front_groups[0].members[0]"},
		{"exit_groups", "sub:\u00a0s2", "exit_groups[0].members[0]"},
		{"exit_groups", "pool: p1", "exit_groups[0].members[0]"},
		{"media_exits", "pool: p2", "general.media_exits.stream.members[0]"},
	} {
		t.Run(tc.ref, func(t *testing.T) {
			doc := businessDocument(t)
			group := map[string]any{"members": []any{tc.ref}}
			if tc.kind == "front_groups" {
				group["fallback"] = "reject"
			} else {
				group["fail_closed"] = true
			}
			if tc.kind == "media_exits" {
				g := sec(doc, "general")
				g["rule_profile"] = "standard"
				g["media_exits"] = map[string]any{"stream": group}
			} else {
				group["id"] = "badref"
				doc[tc.kind] = []any{group}
			}
			wantErr(t, Validate(doc, refs), tc.path, vault.CodePattern)
		})
	}
}

func TestBusinessCustomDNSRejectingExit(t *testing.T) {
	for _, withBusiness := range []bool{false, true} {
		doc := businessDocument(t)
		if withBusiness {
			sec(doc, "general")["layered_rules"] = true
		} else {
			delete(doc, "business")
		}
		ai := sec(sec(doc, "sensitive"), "ai")
		ai["pools"] = []any{}
		rule := map[string]any{"type": "DOMAIN", "value": "independent.example", "target": "PROXY", "dns_target": "AI"}
		doc["custom_rules"] = []any{rule}
		check := func(accepted bool) {
			t.Helper()
			got := Validate(doc, refs)
			if !accepted {
				wantErr(t, got, "custom_rules[0].dns_target", vault.CodeConflict)
				if _, err := Encode(doc, 1); err == nil {
					t.Fatal("rejecting DNS configuration was encodable")
				}
			} else if len(got.Errors) != 0 {
				t.Fatalf("valid custom rule %v refused: %v", rule, got.Errors)
			}
		}
		check(false)
		rule["disabled"] = true
		check(true)
		rule["disabled"] = false
		check(false)
		ai["pools"] = []any{"p2"}
		check(true)
		ai["pools"] = []any{}
		rule["dns_target"] = "HQ_IP" // empty with explicit proxy fallback
		check(true)
		delete(sec(sec(doc, "sensitive"), "hq_ip"), "fallback")
		check(false)
		rule["target"], rule["dns_target"] = "AI", "DIRECT"
		check(false)
		delete(rule, "dns_target")
		check(true) // legitimate refusal, no independent DNS
	}
}

func groupedBusinessDocument(t *testing.T) map[string]any {
	t.Helper()
	doc := businessDocument(t)
	doc["front_groups"] = decode(t, `[{"id":"premium","members":["node:n1","sub:s2:JP"],"fallback":"reject","fast_recovery":true}]`)
	item(doc, "self_pools", 1)["front_group"] = "premium"
	doc["exit_groups"] = decode(t, `[
		{"id":"fixed","members":["pool:p2"],"fail_closed":true,"fast_recovery":true},
		{"id":"spare","members":["pool:p2","sub:s2:JP"],"fail_closed":true}
	]`)
	cfg := sec(doc, "business")
	item(cfg, "rules", 0)["dedicated_exit"] = "exit:spare"
	pay := item(cfg, "rules", 1)
	pay["exit"], pay["dns"] = "exit:fixed", "exit:fixed"
	item(cfg, "standalone", 0)["exit"] = "exit:fixed"
	return doc
}

func TestBusinessGroupedReferences(t *testing.T) {
	for name, mutate := range map[string]func(map[string]any){
		"absent front": func(doc map[string]any) { delete(doc, "front_groups") },
		"node front masked by pool": func(doc map[string]any) {
			item(doc, "self_nodes", 1)["via"] = map[string]any{"front_group": "missing"}
		},
		"front and landing share identity": func(doc map[string]any) { item(doc, "self_nodes", 1)["node_ref"] = "node_a" },
		"auto pool without landing": func(doc map[string]any) {
			pool := item(doc, "self_pools", 1)
			pool["members"], pool["auto"] = []any{}, map[string]any{"region": "JP"}
		},
		"relay as front":            func(doc map[string]any) { item(doc, "front_groups", 0)["members"] = []any{"node:n2"} },
		"absent pool":               func(doc map[string]any) { item(doc, "exit_groups", 0)["members"] = []any{"pool:missing"} },
		"unselected dedicated exit": func(doc map[string]any) { doc["exit_groups"] = doc["exit_groups"].([]any)[:1] },
		"unselected blank preset": func(doc map[string]any) {
			sec(doc, "business")["preset"] = "blank"
			doc["exit_groups"] = doc["exit_groups"].([]any)[:1]
		},
		"independent DNS": func(doc map[string]any) { item(sec(doc, "business"), "rules", 1)["dns"] = "exit:missing" },
		"standalone DNS": func(doc map[string]any) {
			sec(sec(doc, "sensitive"), "ai")["pools"] = []any{}
			item(sec(doc, "business"), "standalone", 0)["exit"] = "AI"
		},
		"absent backup":           func(doc map[string]any) { item(sec(doc, "business"), "rules", 0)["fallback"] = "exit:missing" },
		"skip front":              func(doc map[string]any) { item(doc, "front_groups", 0)["fallback"] = "direct" },
		"wider pool":              func(doc map[string]any) { item(doc, "exit_groups", 0)["members"] = []any{"pool:p2", "pool:p1"} },
		"implicit proxy fallback": func(doc map[string]any) { item(doc, "exit_groups", 0)["fail_closed"] = false },
		"wider backup":            func(doc map[string]any) { item(sec(doc, "business"), "rules", 1)["fallback"] = "exit:spare" },
	} {
		t.Run(name, func(t *testing.T) {
			doc := groupedBusinessDocument(t)
			mutate(doc)
			if result := Validate(doc, refs); result.Doc != nil || len(result.Errors) == 0 {
				t.Fatal("unsafe resource edit accepted")
			}
			if _, err := Encode(doc, 1); err == nil {
				t.Fatal("unsafe resource edit was encodable")
			}
		})
	}
}

func validatedBusinessPlan(t *testing.T, doc map[string]any) *business.Plan {
	t.Helper()
	r := Validate(doc, refs)
	if len(r.Errors) != 0 {
		t.Fatal(r.Errors)
	}
	cfg, err := business.Decode(r.Doc["business"])
	if err != nil {
		t.Fatal(err)
	}
	plan, err := business.Compile(cfg, business.ResourcesFrom(r.Doc))
	if err != nil {
		t.Fatal(err)
	}
	return plan
}

func TestBusinessGroupedBackup(t *testing.T) {
	doc := groupedBusinessDocument(t)
	pool := item(doc, "self_pools", 1)
	pool["members"], pool["auto"] = []any{}, map[string]any{"mode": "relay"}
	home := item(sec(doc, "business"), "rules", 0)
	delete(home, "dedicated_exit")
	home["exit"], home["fallback"] = "exit:fixed", "exit:spare"
	plan := validatedBusinessPlan(t, doc)
	got, err := plan.QueryWithFailures("chat.example", map[string]bool{"node:n2": true})
	if err != nil || got.Reason != "fallback" || got.Exit != "exit:spare" || got.Path == nil ||
		got.Path.Landing != "sub:s2:JP" || !got.DNSAllowed || got.DNS != got.Exit {
		t.Fatalf("declared backup failed: %+v %v", got, err)
	}
	got, err = plan.QueryWithFailures("chat.example", map[string]bool{"node:n2": true, "sub:s2": true})
	if err != nil || got.Action != "reject" || got.DNSAllowed {
		t.Fatalf("backup exhausted: %+v %v", got, err)
	}
}

func TestBusinessGroupedFixedLanding(t *testing.T) {
	doc := groupedBusinessDocument(t)
	active := validatedBusinessPlan(t, doc)
	for _, tc := range []struct{ down, front string }{{"", "node:n1"}, {"node:n1", "sub:s2:JP"}} {
		got, err := active.QueryWithFailures("pay.example", map[string]bool{tc.down: true})
		want := business.Path{Front: tc.front, Landing: "node:n2"}
		if err != nil || got.Action != "proxy" || got.Path == nil || *got.Path != want || !got.DNSAllowed ||
			got.DNSSource != "standalone" || got.DNSPath == nil || *got.DNSPath != want {
			t.Fatalf("front selection %q: %+v %v", tc.front, got, err)
		}
	}
	for _, down := range []map[string]bool{{"node:n2": true}, {"node:n1": true, "sub:s2": true}} {
		got, err := active.QueryWithFailures("pay.example", down)
		if err != nil || got.Action != "reject" || got.DNSAllowed || got.DNSPath != nil {
			t.Fatalf("failed landing must reject without DNS: %+v %v", got, err)
		}
	}
	// F01/S06: replacing a fixed exit with a wider one requires a separate
	// permission grant, even after the user explicitly unlocks the landing.
	pay := item(sec(doc, "business"), "rules", 1)
	pay["strict"], pay["exit"] = false, "exit:spare"
	next := validatedBusinessPlan(t, doc)
	review, err := business.Review(active, next)
	if err != nil || !review.RequiresPermission || review.Blocked {
		t.Fatalf("fixed landing protection: %+v %v", review, err)
	}
	approval := business.Confirmation{Fingerprint: review.Fingerprint, Changes: true}
	if err := business.Admit(active, next, approval); err != business.ErrPermission {
		t.Fatalf("single confirmation: %v", err)
	}
	approval.Permission = true
	if err := business.Admit(active, next, approval); err != nil {
		t.Fatal(err)
	}
	item(doc, "front_groups", 0)["fast_recovery"] = false
	if err := business.Admit(active, validatedBusinessPlan(t, doc), approval); err != business.ErrChanged {
		t.Fatalf("stale resource approval: %v", err)
	}
}

func TestMinimalExplicitMediaService(t *testing.T) {
	routes := map[string]any{"spotify": "PROXY"}
	p := map[string]any{"target": "PROXY", "parent": "spotify", "profile": "minimal", "routes": routes, "pools": []any{}}
	if _, ok := PlanServices(p); !ok {
		t.Fatal("explicit proxy was ignored")
	}
	routes["spotify"] = "STREAM"
	if _, ok := PlanServices(p); ok {
		t.Fatal("absent media selector was accepted")
	}
}
