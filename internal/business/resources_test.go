// SPDX-License-Identifier: GPL-3.0-or-later
package business

import (
	"slices"
	"testing"
)

func selfOnly() object {
	direct := func(id string) object { return object{"id": id, "mode": "direct", "node_ref": "ref-" + id} }
	return object{
		"self_nodes": []any{
			direct("f1"), direct("f2"),
			object{"id": "a", "mode": "relay", "node_ref": "ref-a", "via": object{"front_group": "front"}},
			direct("b"),
		},
		"front_groups": []any{object{"id": "front", "members": []any{"node:f1", "node:f2"}, "fallback": "reject"}},
		"self_pools": []any{
			object{"id": "fixed", "members": []any{"a"}},
			object{"id": "flex", "members": []any{"a", "b"}, "front_group": "front"},
			object{"id": "solo", "members": []any{"a"}, "front": "direct"},
		},
		"exit_groups": []any{object{"id": "pay", "members": []any{"pool:fixed"}, "fail_closed": true}},
		"general":     object{"default_landing_pool": "fixed", "low_cost_pool": "solo"},
		"sensitive":   object{"hq_ip": object{"pools": []any{"fixed"}, "fail_closed": true}},
	}
}

func TestPureSelfHostedAndStrictFailures(t *testing.T) {
	doc := selfOnly()
	res := ResourcesFrom(doc)
	want := []Path{{"node:f1", "node:a"}, {"node:f2", "node:a"}}
	for _, id := range []string{"PROXY", "pool:fixed", "exit:pay", "HQ_IP"} {
		if !slices.Equal(res[id].Paths, want) {
			t.Fatal(id, res[id].Paths)
		}
	}
	if !slices.Equal(res["pool:flex"].Paths, append(want, Path{"node:f1", "node:b"}, Path{"node:f2", "node:b"})) {
		t.Fatal("wrong landing order")
	}
	if !slices.Equal(res["LOW_COST"].Paths, append([]Path{{Landing: "node:a"}}, want...)) {
		t.Fatal("wrong low-cost order")
	}
	pay := rule("payment", "pay.example", "exit:pay")
	pay.DNS, pay.Strict = "DIRECT", true
	game := rule("game", "game.example", "pool:flex")
	plan := compile(t, config(game, pay), res)
	failure := map[string]bool{"node:a": true, "node:f1": true}
	if got, err := plan.QueryWithFailures(pay.Domain, failure); err != nil || got.Action != "reject" || got.DNSAllowed || got.DNSPath != nil {
		t.Fatal(got, err)
	}
	if got, err := plan.QueryWithFailures(game.Domain, failure); err != nil || got.Path == nil || *got.Path != (Path{"node:f2", "node:b"}) {
		t.Fatal(got, err)
	}
	pay.Exit = "pool:flex"
	if _, err := Compile(config(pay), res); err != ErrStrict {
		t.Fatal(err)
	}
	pay.Exit = "exit:pay"
	obj(list(doc["front_groups"])[0])["fallback"] = "direct"
	relaxed := ResourcesFrom(doc)
	if _, err := Compile(config(pay), relaxed); err != ErrStrict {
		t.Fatal("strict acquired bypass", err)
	}
	if !Expands(res, relaxed, "exit:pay", "exit:pay") {
		t.Fatal("hidden front bypass")
	}
	gameOnly := compile(t, config(game), res)
	fallback := compile(t, config(game), relaxed)
	assertSecondApproval(t, gameOnly, fallback)
	got, err := fallback.QueryWithFailures(game.Domain, map[string]bool{"node:f1": true, "node:f2": true})
	if err != nil || got.Action != "proxy" || got.Path == nil || got.Path.Front != "" || got.Path.Landing != "node:a" {
		t.Fatal(got, err)
	}
}

func TestPermissionComparisonIncludesReferences(t *testing.T) {
	doc := selfOnly()
	res := ResourcesFrom(doc)
	if !Expands(res, res, "REJECT", "PROXY") || !Expands(res, res, "AI", "HQ_IP") || Expands(res, res, "PROXY", "REJECT") ||
		!Expands(res, res, "pool:fixed", "pool:flex") || Expands(res, res, "pool:flex", "pool:fixed") ||
		!Expands(res, res, "pool:fixed", "pool:solo") || Expands(res, res, "DIRECT_FIRST", "PROXY") ||
		!Expands(res, res, "PROXY", "DIRECT_FIRST") || !Expands(res, res, "REJECT", "") {
		t.Fatal("wrong default permission comparison")
	}
	obj(list(doc["self_nodes"])[0])["node_ref"] = "new-reference"
	if !Expands(res, ResourcesFrom(doc), "HQ_IP", "HQ_IP") {
		t.Fatal("changed front reference")
	}
	before := ResourcesFrom(doc)
	obj(list(doc["self_nodes"])[2])["node_ref"] = "new-landing"
	if !Expands(before, ResourcesFrom(doc), "PROXY", "PROXY") {
		t.Fatal("changed landing reference")
	}
}

func TestDynamicMemberChoiceAndKnownProviders(t *testing.T) {
	for _, strategy := range []string{"url-test", "load-balance"} {
		doc := selfOnly()
		obj(list(doc["self_pools"])[1])["strategy"] = strategy
		obj(doc["general"])["default_landing_pool"] = "flex"
		game := rule("game", "game.example", "PROXY")
		p := compile(t, config(game), ResourcesFrom(doc))
		got := query(t, p, game.Domain)
		if got.Action != "proxy" || got.Path != nil || got.DNSPath != nil || !got.DNSAllowed || got.PathSelection != strategy || got.DNSSelection != strategy {
			t.Fatal(got)
		}
		got, err := p.ProviderResult("service", "PROXY")
		if err != nil || got.Domain != "" || got.First != "service" || got.Owner != "service" || got.Kind != "builtin" || got.Path != nil || got.PathSelection != strategy {
			t.Fatal(got, err)
		}
		got, err = p.ProviderResult("service", "AI")
		if err != nil || got.Action != "reject" || got.DNSAllowed || got.Path != nil || got.Reason != "empty_sensitive" {
			t.Fatal(got, err)
		}
		got, err = p.ProviderResult("service", "pool:fixed")
		if err != nil || got.Path == nil || got.Path.Landing != "node:a" || got.PathSelection != "" || got.DNSSource != "follow" {
			t.Fatal(got, err)
		}
		if _, err := p.ProviderResult("service", "DIRECT_FIRST"); err != ErrExit {
			t.Fatal(err)
		}
		if _, err := p.ProviderResult("service", "pool:gone"); err != ErrExit {
			t.Fatal(err)
		}
	}
}

func TestRegionalAndRoleFrontOrdering(t *testing.T) {
	doc := selfOnly()
	doc["airports"] = []any{
		object{"id": "cost", "role": "low_cost", "priority": 2},
		object{"id": "spare", "role": "fallback", "priority": 1},
		object{"id": "day", "role": "standard", "priority": 3},
	}
	doc["general"] = object{}
	pool := obj(list(doc["self_pools"])[0])
	node := obj(list(doc["self_nodes"])[2])
	for _, tc := range []struct {
		via      object
		override string
		want     []string
	}{
		{object{"role": "standard"}, "", []string{"sub:day", "sub:cost", "sub:spare"}},
		{object{"role": "low_cost"}, "", []string{"sub:cost", "sub:day", "sub:spare"}},
		{object{"role": "standard", "region": "HK"}, "", []string{"sub:day:HK"}},
		{object{"region": "SG"}, "", []string{"sub:spare:SG", "sub:cost:SG", "sub:day:SG"}},
		{object{"airport": "cost", "region": "US"}, "", []string{"sub:cost:US"}},
		{object{"front_group": "front"}, "low_cost_only", []string{"sub:cost"}},
	} {
		node["via"], pool["front"] = tc.via, tc.override
		res := ResourcesFrom(doc)
		var got []string
		for _, p := range res["pool:fixed"].Paths {
			got = append(got, p.Front)
		}
		if !slices.Equal(got, tc.want) {
			t.Fatal(tc, got)
		}
		if res["PROXY"].Paths[0].Landing != "sub:day" {
			t.Fatal("global ordering")
		}
	}
}

func TestInvalidFrontAndRejectDNS(t *testing.T) {
	for _, members := range [][]any{{"node:a"}, {"node:missing"}, {"sub:missing"}, {}} {
		doc := selfOnly()
		g := obj(list(doc["front_groups"])[0])
		g["members"], g["fallback"] = members, "direct"
		if _, err := Compile(config(rule("game", "game.example", "PROXY")), ResourcesFrom(doc)); err != ErrExit {
			t.Fatal(members, err)
		}
	}
	res := ResourcesFrom(selfOnly())
	r := rule("pay", "pay.example", "pool:fixed")
	for _, id := range []string{"AI", "REJECT", "exit:missing"} {
		r.DNS = id
		if _, err := Compile(config(r), res); err != ErrDNS {
			t.Fatal(err)
		}
		r.DNS = "follow"
		cfg := config(r)
		cfg.Standalone = []DNS{{Domain: r.Domain, Exit: id}}
		if _, err := Compile(cfg, res); err != ErrDNS {
			t.Fatal(err)
		}
	}
	r.Exit, r.DNS = "REJECT", "DIRECT"
	denied := compile(t, config(r), res)
	r.DNS = "PROXY"
	alsoDenied := compile(t, config(r), res)
	if got := query(t, alsoDenied, r.Domain); got.DNSAllowed || got.DNSPath != nil {
		t.Fatal(got)
	}
	if rr := review(t, denied, alsoDenied); rr.RequiresPermission {
		t.Fatal("blocked DNS was counted as newly allowed", rr)
	}
}
