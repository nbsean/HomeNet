// SPDX-License-Identifier: GPL-3.0-or-later
package business

import (
	"slices"
	"strings"
	"testing"
)

func dualHop() object {
	d := selfOnly()
	groups := list(d["front_groups"])
	pools := list(d["self_pools"])
	for _, f := range []string{"f1", "f2"} {
		groups = append(groups, object{"id": f, "members": []any{"node:" + f}, "fallback": "reject"})
		pools = append(pools, object{"id": f, "members": []any{"a"}, "front_group": f})
	}
	d["front_groups"], d["self_pools"] = groups, pools
	d["exit_groups"] = []any{object{"id": "pay", "members": []any{"pool:f1", "pool:f2"}, "fail_closed": true}}
	return d
}

func TestStrictTwoFrontsAndApprovedGameBypass(t *testing.T) {
	doc := dualHop()
	pay := rule("pay", "pay.example", "exit:pay")
	pay.Strict = true
	game := rule("game", "game.example", "exit:game")
	g := object{"id": "game", "members": []any{"pool:f1", "pool:f2"}, "fail_closed": true}
	doc["exit_groups"] = append(list(doc["exit_groups"]), g)
	cfg := config(pay, game)
	before := compile(t, cfg, ResourcesFrom(doc))
	g["members"] = []any{"pool:f1", "pool:f2", "pool:solo"}
	after := compile(t, cfg, ResourcesFrom(doc))
	approval := assertSecondApproval(t, before, after)
	for _, failed := range []string{"node:f1", "pool:f1", "node:f1>node:a"} {
		got, err := after.QueryWithFailures(pay.Domain, map[string]bool{failed: true})
		if err != nil || got.Path == nil || *got.Path != (Path{"node:f2", "node:a"}) ||
			!got.DNSAllowed || got.DNSPath == nil || *got.DNSPath != *got.Path {
			t.Fatal(failed, got, err)
		}
	}
	for _, down := range []map[string]bool{{"node:f1": true, "node:f2": true}, {"pool:f1": true, "pool:f2": true}} {
		p, err := after.QueryWithFailures(pay.Domain, down)
		if err != nil || p.Action != "reject" || p.DNSAllowed || p.DNSPath != nil {
			t.Fatal("failed fixed landing", p, err)
		}
		x, err := after.QueryWithFailures(game.Domain, down)
		if err != nil || x.Path == nil || *x.Path != (Path{Landing: "node:a"}) || !x.DNSAllowed {
			t.Fatal("authorized backup", x, err)
		}
	}
	g["members"] = []any{"pool:f2", "pool:f1", "pool:solo"}
	if Admit(before, compile(t, cfg, ResourcesFrom(doc)), Confirmation{Fingerprint: approval.Fingerprint, Changes: true, Permission: true}) != ErrChanged {
		t.Fatal("a reordered backup list inherited approval")
	}
	game.Strict = true
	if _, err := Compile(config(game), ResourcesFrom(doc)); err != ErrStrict {
		t.Fatal("no-front backup accepted by strict rule", err)
	}
	g["members"], g["fail_closed"] = []any{"pool:f1", "pool:f2"}, false
	obj(doc["general"])["default_landing_pool"] = "flex"
	if _, err := Compile(config(game), ResourcesFrom(doc)); err != ErrStrict {
		t.Fatal("default fallback widened the fixed landing", err)
	}
}

func TestNestedOutagesKeepMemberSelectionAndDNSIndependent(t *testing.T) {
	doc := selfOnly()
	obj(list(doc["self_pools"])[1])["strategy"] = "load-balance"
	obj(list(doc["exit_groups"])[0])["members"] = []any{"pool:flex", "pool:fixed"}
	r := rule("base", "base.example", "exit:pay")
	r.DNS = "LOW_COST"
	p := compile(t, config(r), ResourcesFrom(doc))
	if x := query(t, p, r.Domain); x.Path != nil || x.PathSelection != "load-balance" {
		t.Fatal("invented dynamic selection", x)
	}
	x, err := p.QueryWithFailures(r.Domain, map[string]bool{"pool:flex": true, "pool:solo": true})
	if err != nil || x.Path == nil || x.PathSelection != "" || *x.Path != (Path{"node:f1", "node:a"}) ||
		x.DNSPath == nil || *x.DNSPath != *x.Path || !x.DNSAllowed {
		t.Fatal("failed selector claimed the surviving path", x, err)
	}
	x, err = p.QueryWithFailures(r.Domain, map[string]bool{"pool:solo": true, "PROXY": true})
	if err != nil || x.Action != "proxy" || x.DNSAllowed || x.Reason != "dns_unavailable" {
		t.Fatal("independent DNS ignored nested outage", x, err)
	}
	if got := query(t, p, r.Domain); got.DNSPath == nil || got.DNSPath.Front != "" || got.PathSelection != "load-balance" {
		t.Fatal("outage persisted", got)
	}
}

func TestBackupOrderChangesWithoutWidening(t *testing.T) {
	doc := dualHop()
	route := obj(list(doc["exit_groups"])[0])
	doc["self_nodes"] = append(list(doc["self_nodes"]), object{"id": "f3", "mode": "direct", "node_ref": "ref-f3"})
	doc["front_groups"] = append(list(doc["front_groups"]), object{"id": "f3", "members": []any{"node:f3"}, "fallback": "reject"})
	doc["self_pools"] = append(list(doc["self_pools"]), object{"id": "f3", "members": []any{"a"}, "front_group": "f3"})
	r := rule("payment", "pay.example", "exit:pay")
	r.Strict = true
	route["members"] = []any{"pool:f1", "pool:f2", "pool:f3"}
	before := compile(t, config(r), ResourcesFrom(doc))
	route["members"] = []any{"pool:f1", "pool:f3", "pool:f2"}
	after := compile(t, config(r), ResourcesFrom(doc))
	if !equalResult(query(t, before, r.Domain), query(t, after, r.Domain)) {
		t.Fatal("primary changed")
	}
	v := review(t, before, after)
	if v.RequiresPermission || v.Blocked || len(v.Changes) != 0 || len(v.Issues) != 1 || !slices.ContainsFunc(v.Issues, func(i Issue) bool {
		return i.Code == "DEFAULT_SELECTION_CHANGED" && i.Target == r.ID
	}) {
		t.Fatal("backup order must be visible without new permissions", v)
	}
	// An unchanged overlap is not itself a reason to request approval.
	// Only the losing rule references the reordered exit.
	r.Exit = "pool:fixed"
	shadow := rule("shadow", "files."+r.Domain, "exit:pay")
	shadow.Priority = 40
	check := func() ReviewResult {
		cfg := config(r, shadow)
		return review(t, compile(t, cfg, before.res), compile(t, cfg, after.res))
	}
	v = check()
	if v.RequiresPermission || v.Blocked || len(v.Changes) != 0 || len(v.Issues) != 1 || v.Issues[0].Code != "SUBGROUP_SHADOWED" {
		t.Fatal("unrelated backup order triggered a new review", v)
	}
	r.DNS = "exit:pay"
	v = check()
	if v.RequiresPermission || len(v.Changes) != 0 || !slices.ContainsFunc(v.Issues, func(i Issue) bool {
		return i.Code == "DEFAULT_SELECTION_CHANGED" && i.Target == r.ID && i.By == r.DNS
	}) {
		t.Fatal("independent DNS backup change was missed", v)
	}
}

func TestSecondaryPoolStrategyWithDuplicatePhysicalPaths(t *testing.T) {
	doc := selfOnly()
	backup := object{"id": "backup", "members": []any{"a", "b"}, "front_group": "front"}
	doc["self_pools"] = append(list(doc["self_pools"]), backup)
	obj(list(doc["exit_groups"])[0])["members"] = []any{"pool:flex", "pool:backup"}
	r := rule("game", "game.example", "exit:pay")
	before := compile(t, config(r), ResourcesFrom(doc))
	backup["strategy"] = "url-test"
	after := compile(t, config(r), ResourcesFrom(doc))
	v := review(t, before, after)
	if v.Blocked || v.RequiresPermission || len(v.Changes) != 0 ||
		len(v.Issues) != 1 || v.Issues[0].Code != "DEFAULT_SELECTION_CHANGED" {
		t.Fatal("duplicate paths hid a backup-only strategy change", v)
	}
	got, err := after.QueryWithFailures(r.Domain, map[string]bool{"pool:flex": true})
	if err != nil || got.Path != nil || got.PathSelection != "url-test" || got.DNSPath != nil || got.DNSSelection != "url-test" {
		t.Fatal("surviving selector lost its strategy", got, err)
	}
}

func TestNewRuleNeedsItsOwnDNSBypassApproval(t *testing.T) {
	doc := selfOnly()
	doc["airports"] = []any{object{"id": "s1", "role": "standard", "subscription_ref": "ref-s1"}}
	obj(list(doc["front_groups"])[0])["members"] = []any{"node:f1", "sub:s1:HK"}
	doc["exit_groups"] = append(list(doc["exit_groups"]), object{
		"id": "game", "members": []any{"pool:fixed", "pool:solo"}, "fail_closed": true,
	})
	res := ResourcesFrom(doc)
	game := rule("game", "game.audit.example", "exit:game")
	active := compile(t, config(game), res)
	pay := rule("wallet", "wallet.audit.example", "exit:pay")
	pay.Strict, pay.Template, pay.Confirmed, pay.Match = true, "payment", true, "exact"
	for _, source := range []string{"follow", "direct", "independent", "standalone"} {
		r := pay
		if source == "direct" {
			r.DNS = "DIRECT"
		} else if source == "independent" {
			r.DNS = game.Exit
		}
		cfg := config(game, r)
		if source == "standalone" {
			cfg.Standalone = []DNS{{Domain: r.Domain, Exit: game.Exit}}
		}
		next := compile(t, cfg, res)
		if source == "follow" || source == "direct" {
			if v := review(t, active, next); v.Blocked || v.RequiresPermission {
				t.Fatal("single-mode resolver acquired a bypass", source, v)
			}
			continue
		}
		got := query(t, next, r.Domain)
		if got.Exit != pay.Exit || got.DNS != game.Exit || got.DNSSource != source {
			t.Fatal(source, got)
		}
		v := assertSecondApproval(t, active, next)
		if !slices.ContainsFunc(v.Issues, func(i Issue) bool {
			return i.Code == "PERMISSION_EXPANDED" && i.Target == pay.ID && i.By == game.Exit
		}) {
			t.Fatal("incorrect resolver named in approval", source, v)
		}
	}
}

func TestSharedDialerCannotFailOverOneFrontLandingPair(t *testing.T) {
	doc := selfOnly()
	a := rule("pay", "pay.audit.example", "pool:fixed")
	a.Strict = true
	b := rule("game", "game.audit.example", "pool:flex")
	shared := compile(t, config(a, b), ResourcesFrom(doc))
	pair := map[string]bool{"node:f1>node:a": true}
	if got, err := shared.QueryWithFailures(a.Domain, pair); err != nil || got.Action != "reject" || got.DNSAllowed || got.Path != nil {
		t.Fatal("pair outage selected a second front inside one dialer", got, err)
	}
	if got, err := shared.QueryWithFailures(b.Domain, pair); err != nil || got.Path == nil || *got.Path != (Path{"node:f1", "node:b"}) {
		t.Fatal("pair outage should leave the other landing on the shared front", got, err)
	}
	for _, name := range []string{a.Domain, b.Domain} {
		got, err := shared.QueryWithFailures(name, map[string]bool{"node:f1": true})
		if err != nil || got.Path == nil || *got.Path != (Path{"node:f2", "node:a"}) {
			t.Fatal("whole-front outage did not advance the shared dialer", got, err)
		}
	}
}

func TestMediaScopeUsesOnlyTheReferencedSelector(t *testing.T) {
	for _, id := range []string{"STREAM", "YOUTUBE", "NETFLIX"} {
		doc := selfOnly()
		doc["airports"] = []any{object{"id": "s1", "role": "standard", "subscription_ref": "ref-s1"}}
		manual := ResourcesFrom(doc)
		cfg := object{"members": []any{"pool:fixed"}, "fail_closed": true}
		obj(doc["general"])["media_exits"] = object{strings.ToLower(id): cfg}
		fixed := ResourcesFrom(doc)
		if !Expands(fixed, manual, id, id) || Expands(manual, fixed, id, id) || !Expands(fixed, manual, id, "") {
			t.Fatal("missing selector or protection on release", id)
		}
		if _, err := Compile(config(rule("media", "media.audit.example", id)), fixed); err != ErrExit {
			t.Fatal("comparison-only selector became a personal exit", id, err)
		}
		cfg["members"] = []any{"pool:flex"}
		wide := ResourcesFrom(doc)
		if !Expands(fixed, wide, id, id) || Expands(wide, fixed, id, id) || !SelectionChanged(fixed, wide, id, id) {
			t.Fatal("same media name hid a wider landing", id)
		}
		if Expands(fixed, wide, "MEDIA_HK", "MEDIA_HK") != (id == "STREAM") ||
			SelectionChanged(fixed, wide, "PROXY", "PROXY") || Expands(fixed, wide, "PROXY", "PROXY") {
			t.Fatal("wrong selector dependency", id)
		}
		r := config(rule("pay", "pay.audit.example", "pool:fixed"))
		if v := review(t, compile(t, r, fixed), compile(t, r, wide)); v.Blocked || v.RequiresPermission || len(v.Issues)+len(v.Changes) != 0 {
			t.Fatal("unreferenced media policy affected a separate business", v)
		}
		cfg["members"], cfg["fail_closed"] = []any{"pool:fixed"}, false
		tail := ResourcesFrom(doc)
		if !Expands(fixed, tail, id, id) || !Expands(tail, manual, id, id) {
			t.Fatal("PROXY tail or manual LOW_COST choice was missed", id)
		}
		cfg["members"], cfg["fail_closed"] = []any{"pool:fixed", "sub:s1:JP"}, true
		first := ResourcesFrom(doc)
		cfg["members"] = []any{"sub:s1:JP", "pool:fixed"}
		second := ResourcesFrom(doc)
		if Expands(first, second, id, id) || !SelectionChanged(first, second, id, id) {
			t.Fatal("media reorder misclassified", id)
		}
		obj(list(doc["airports"])[0])["subscription_ref"] = "ref-s2"
		if !Expands(second, ResourcesFrom(doc), id, id) {
			t.Fatal("regional media subscription identity was ignored", id)
		}
	}
}

func TestSimulateBoundFailures(t *testing.T) {
	r := rule("pay", "pay.example", "exit:pay")
	r.DNS = "pool:solo"
	p := compile(t, config(r), ResourcesFrom(dualHop()))
	first, menu, err := p.Simulate(r.Exit, r.Domain, nil)
	if err != nil || first.Path == nil || first.Path.Front != "node:f1" ||
		!slices.Contains(menu, "pool:f2") || !slices.Contains(menu, ">node:a") {
		t.Fatal(first, menu, err)
	}
	for _, id := range []string{"node:f1", "pool:f1", "node:f1>node:a"} {
		out, options, err := p.Simulate(r.Exit, r.Domain, map[string]bool{id: true})
		if err != nil || !slices.Equal(menu, options) || out.Path == nil || out.Path.Front != "node:f2" ||
			out.DNSPath == nil || out.DNSPath.Front != "" || !out.DNSAllowed {
			t.Fatal(id, out, options, err)
		}
	}
	for _, id := range []string{"exit:pay", "node:a"} {
		out, _, err := p.Simulate(r.Exit, r.Domain, map[string]bool{id: true})
		if err != nil || out.Action != "reject" || out.DNSAllowed || out.DNSPath != nil {
			t.Fatal(id, out, err)
		}
	}
	out, _, err := p.Simulate(r.Exit, r.Domain, map[string]bool{">node:a": true})
	if err != nil || out.Action != "proxy" || out.DNSAllowed || out.Reason != "dns_unavailable" {
		t.Fatal(out, err)
	}
	for _, id := range []string{"node:f2>node:b", "pool:solo", "node:b", "exit:unknown", ""} {
		if _, _, err := p.Simulate(r.Exit, "", map[string]bool{id: true}); err != ErrTarget {
			t.Fatal("unrelated fault accepted", id, err)
		}
	}
	if !equalResult(query(t, p, r.Domain), *first) {
		t.Fatal("outage changed the original plan")
	}
}

func TestSimulateSelectorAndScopedSubscription(t *testing.T) {
	d := selfOnly()
	d["airports"] = []any{object{"id": "west", "role": "standard"}}
	g := obj(list(d["exit_groups"])[0])
	g["members"] = []any{"sub:west:HK", "pool:flex"}
	obj(list(d["self_pools"])[1])["strategy"] = "url-test"
	p := compile(t, config(), ResourcesFrom(d))
	for _, id := range []string{"sub:west", "sub:west:HK", ">sub:west:HK"} {
		out, menu, err := p.Simulate("exit:pay", "", map[string]bool{id: true})
		if err != nil || !slices.Contains(menu, id) || out.PathSelection != "url-test" || out.Path != nil ||
			out.Action != "proxy" || out.Domain != "" || out.First != "" || out.DNS != "" || out.DNSAllowed {
			t.Fatal(id, out, menu, err)
		}
	}
	for id, want := range map[string]string{"AI": "empty_sensitive", "DIRECT": "configured", "REJECT": "denied"} {
		out, menu, err := p.Simulate(id, "", nil)
		if err != nil || menu == nil || len(menu) != 0 || out.Reason != want || out.Path != nil {
			t.Fatal(id, out, menu, err)
		}
	}
}

func TestSimulateWholeNodeAliases(t *testing.T) {
	d := dualHop()
	obj(list(d["self_nodes"])[1])["node_ref"] = "ref-f1"
	obj(list(d["self_pools"])[4])["members"] = []any{"b"}
	r := rule("pay", "pay.example", "exit:pay")
	p := compile(t, config(r), ResourcesFrom(d))
	x, _, err := p.Simulate(r.Exit, r.Domain, map[string]bool{"node:f1": true})
	if err != nil || x.Action != "reject" || x.DNSAllowed {
		t.Fatal(x, err)
	}
	x, _, err = p.Simulate(r.Exit, r.Domain, map[string]bool{"node:f1>node:a": true})
	if err != nil || x.Path == nil || x.Path.Front != "node:f2" || x.Path.Landing != "node:b" {
		t.Fatal(x, err)
	}
}

// The review reuses its ownership matches. Cross-check every emitted
// difference against two independent point queries, including DNS-only
// edits and a witness outside the former suffix.
func TestReviewWitnessMatchesIndependentQueries(t *testing.T) {
	res := ResourcesFrom(dualHop())
	parent := rule("play", "game.example", "exit:pay")
	parent.Match = "suffix"
	other := rule("side", "side.example", "DIRECT")
	a := compile(t, config(parent), res)
	parent.Exclude = []string{"shop.game.example"}
	cfg := config(parent, other)
	cfg.Standalone = []DNS{{Domain: "voice.game.example", Exit: "DIRECT"}}
	b := compile(t, cfg, res)
	for _, pair := range [][2]*Plan{{a, b}, {b, a}} {
		seen := map[string]bool{}
		for _, row := range review(t, pair[0], pair[1]).Changes {
			name := row.After.Domain
			want, err := Compare(pair[0], pair[1], name)
			if err != nil || !want.Changed || !equalResult(want.Before, row.Before) || !equalResult(want.After, row.After) {
				t.Fatal(name, row, want, err)
			}
			seen[name] = true
		}
		for _, name := range []string{other.Domain, "voice.game.example", "shop.game.example"} {
			if !seen[name] {
				t.Fatal(name, seen)
			}
		}
	}
}
