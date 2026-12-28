// SPDX-License-Identifier: GPL-3.0-or-later
package business

import (
	"reflect"
	"strings"
	"testing"
)

func TestF04UnnamedSibling(t *testing.T) {
	game := rule("game", "game.example", "PROXY")
	root := rule("explicit", "game.example", "DIRECT")
	root.Layer, root.Match = 2, "exact"
	child := rule("known", "0.game.example", "DIRECT")
	child.Layer = 2
	old := compile(t, config(game, root, child), resources())
	pub := rule("upstream", "game.example", "pool:bulk")
	pub.Kind = "download"
	next, err := old.PublicCandidate([]Rule{pub}, nil)
	if err != nil {
		t.Fatal(err)
	}
	r := review(t, old, next)
	if !r.Blocked {
		t.Fatal("missed unnamed sibling", r)
	}
	found := false
	for _, i := range r.Issues {
		if i.Code == "UPSTREAM_TAKEOVER" && i.Target == "game" && strings.HasSuffix(i.Probe, ".game.example") && i.Probe != child.Domain {
			found = true
		}
	}
	if !found {
		t.Fatal(r)
	}
	if got := query(t, next, "game.example"); got.First != "explicit" {
		t.Fatal(got)
	}
	if got := query(t, next, "file.0.game.example"); got.First != "known" {
		t.Fatal(got)
	}
	if got := query(t, next, "different.game.example"); got.First != pub.ID {
		t.Fatal(got)
	}
	// Prioritize this subgroup, keep unrelated updates, then recheck.
	game.Layer = 6
	unrelated := pub
	unrelated.ID, unrelated.Domain = "independent", "independent.example"
	fixed := compile(t, config(game, root, child, pub, unrelated), resources())
	after := review(t, old, fixed)
	if after.Blocked || Admit(old, fixed, Confirmation{Fingerprint: after.Fingerprint, Changes: true}) != nil {
		t.Fatal(after)
	}
	if got := query(t, fixed, "file.different.game.example"); got.First != game.ID {
		t.Fatal(got)
	}
	if got := query(t, fixed, unrelated.Domain); got.First != unrelated.ID {
		t.Fatal(got)
	}
}

func TestF07ProtectedOwners(t *testing.T) {
	for _, role := range []string{"builtin", "fixed", "personal"} {
		owner := rule("owner", "voice.example", "PROXY")
		if role != "personal" {
			owner.Kind, owner.Fixed = "builtin", role == "fixed"
		}
		old := compile(t, config(owner), resources())
		for _, kind := range []string{"ad", "download", "accelerator"} {
			pub := rule("source", "voice.example", "pool:bulk")
			pub.Owner, pub.Kind, pub.Match = "main", kind, "exact"
			if kind == "ad" {
				pub.Exit = "REJECT"
			}
			next, err := old.PublicCandidate([]Rule{pub}, nil)
			if err != nil {
				t.Fatal(err)
			}
			r := review(t, old, next)
			if !r.Blocked || len(r.Changes) != 1 {
				t.Fatal(role, kind, r)
			}
			diff := r.Changes[0]
			if diff.Before.First != owner.ID || diff.After.First != pub.ID || diff.Before.Owner != owner.Owner || diff.After.Owner != pub.Owner {
				t.Fatal(diff)
			}
			if kind == "ad" && (diff.After.Action != "reject" || diff.After.DNSAllowed) {
				t.Fatal(diff)
			}
			if kind != "ad" && (diff.After.DNS != "pool:bulk" || diff.After.Path == nil || diff.After.Path.Landing != "node:b") {
				t.Fatal(diff)
			}
			if err := Admit(old, next, Confirmation{Fingerprint: r.Fingerprint, Permission: true, Changes: true}); err != ErrBlocked {
				t.Fatal(err)
			}
			grant := Exception{Owner: owner.ID, Source: pub.ID, Kind: "keep", Domain: pub.Domain}
			if kind == "ad" {
				grant.Kind = "ads"
			}
			safe, err := old.PublicCandidate([]Rule{pub}, []Exception{grant})
			if err != nil {
				t.Fatal(err)
			}
			if rr := review(t, old, safe); rr.Blocked || len(rr.Changes) != 0 {
				t.Fatal(rr)
			}
		}
	}
}

func TestSourceBoundGrantsAndEmission(t *testing.T) {
	owner := rule("owner", "voice.example", "PROXY")
	owner.DNS = "pool:fixed"
	ad := rule("ad", "voice.example", "REJECT")
	ad.Kind = "ad"
	files := rule("files", "voice.example", "pool:bulk")
	files.Kind = "download"
	grant := Exception{Owner: owner.ID, Source: ad.ID, Domain: "audio.voice.example", Kind: "ads"}
	cfg := config(owner, ad, files)
	cfg.Exceptions = []Exception{grant}
	p := compile(t, cfg, resources())
	if got := query(t, p, grant.Domain); got.First != files.ID || got.DNS != "pool:bulk" {
		t.Fatal("bypassed a different source", got)
	}
	for _, name := range []string{"sub.audio.voice.example", "other.voice.example", "voice.example"} {
		if got := query(t, p, name); got.Action != "reject" || got.DNSAllowed {
			t.Fatal(got)
		}
	}
	keep := grant
	keep.Source, keep.Kind = files.ID, "keep"
	cfg.Exceptions = append(cfg.Exceptions, keep)
	p = compile(t, cfg, resources())
	if got := query(t, p, grant.Domain); got.First != owner.ID || got.DNS != "pool:fixed" || got.DNSSource != "independent" {
		t.Fatal(got)
	}
	cfg.Standalone = []DNS{{Domain: grant.Domain, Exit: "DIRECT"}}
	p = compile(t, cfg, resources())
	checkEmission(t, p, grant.Domain, "sub.audio.voice.example", "other.voice.example", "voice.example", "outside.example")
	cfg.Rules[0].Exclude = []string{"audio.voice.example"}
	invalid(t, cfg, ErrException)
	cfg.Exceptions = nil
	blocked := compile(t, cfg, resources())
	if got := query(t, blocked, grant.Domain); got.Action != "reject" || got.DNSAllowed {
		t.Fatal("stale allowance", got)
	}
	cfg.Rules[0].Enabled = false
	cfg.Exceptions = []Exception{grant}
	invalid(t, cfg, ErrException)
	if _, err := p.PublicCandidate([]Rule{owner}, nil); err != ErrConfig {
		t.Fatal("personal changes accepted", err)
	}
	if _, err := p.PublicCandidate([]Rule{ad}, []Exception{keep}); err != ErrException {
		t.Fatal("unrelated grant", err)
	}
	if _, err := p.PublicCandidate([]Rule{ad, ad}, nil); err != ErrConfig {
		t.Fatal(err)
	}
	if got := query(t, p, grant.Domain); got.First != owner.ID {
		t.Fatal("active snapshot mutated", got)
	}
}

func checkEmission(t *testing.T, p *Plan, names ...string) {
	t.Helper()
	emitted, err := p.Emit()
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range names {
		want := query(t, p, name)
		var first Rule
		for _, r := range emitted {
			if len(r.Exclude) > 0 {
				t.Fatalf("unresolved exclusion: %+v", r)
			}
			if r.matches(name) {
				first = r
				break
			}
		}
		if first.ID != want.First || first.Exit != want.Exit || first.dnsTarget() != want.DNS {
			t.Fatalf("%s: wire %+v vs query %+v", name, first, want)
		}
	}
}

func TestEmissionDelegation(t *testing.T) {
	parent := rule("parent", "app.example", "PROXY")
	parent.Exclude = []string{"child.app.example"}
	unresolved := compile(t, config(parent), resources())
	if _, err := unresolved.Emit(); err != ErrDelegate {
		t.Fatal(err)
	}
	if r := review(t, unresolved, unresolved); !r.Blocked {
		t.Fatal("delegated hole was authorized")
	}
	other := rule("owner", "app.example", "DIRECT")
	other.Priority = 1
	deeper := rule("nested", "download.child.app.example", "pool:bulk")
	deeper.Layer = 6
	override := rule("exact", "download.child.app.example", "PROXY")
	override.Layer, override.Match = 2, "exact"
	cfg := config(parent, other, deeper, override)
	p := compile(t, cfg, resources())
	initial := p.Rules()
	checkEmission(t, p, "app.example", "sibling.app.example", "child.app.example", "a.child.app.example", "download.child.app.example", "a.download.child.app.example", "outside.example")
	if !reflect.DeepEqual(p.Rules(), initial) {
		t.Fatal("emission modified source")
	}
}

func TestExactRevocationIsNotAReusableApproval(t *testing.T) {
	owner := rule("voice", "voice.example", "PROXY")
	files := rule("files", owner.Domain, "pool:bulk")
	files.Kind, files.Match = "download", "exact"
	cfg := config(owner, files)
	cfg.Exceptions = []Exception{{Kind: "keep", Owner: owner.ID, Domain: owner.Domain, Source: files.ID}}
	active := compile(t, cfg, resources())
	cfg.Rules[0].Owner = "another"
	if r := review(t, active, compile(t, cfg, resources())); !r.Blocked {
		t.Fatal("grant inherited by new owner", r)
	}
	cfg.Rules[0].Owner = owner.Owner
	cfg.Exceptions = nil
	reverted := compile(t, cfg, resources())
	r := review(t, active, reverted)
	if r.Blocked || len(r.Changes) != 1 {
		t.Fatal(r)
	}
	found := false
	for _, issue := range r.Issues {
		if issue.Code == "EXCEPTION_RELEASED" {
			found = true
		}
	}
	if !found {
		t.Fatal(r)
	}
	cfg.Rules[1].Match = "suffix"
	if widened := review(t, active, compile(t, cfg, resources())); !widened.Blocked {
		t.Fatal("release widened", widened)
	}
}

func TestResourcesAndApprovalBinding(t *testing.T) {
	node := func(id, mode string, via any) object {
		return object{"id": id, "mode": mode, "region": "HK", "via": via, "node_ref": "opaque-" + id}
	}
	a := node("a", "relay", object{"front_group": "pair"})
	doc := object{
		"airports":     []any{object{"id": "low", "role": "low_cost", "priority": 1}, object{"id": "day", "role": "standard", "priority": 2}},
		"self_nodes":   []any{a, node("f1", "direct", nil), node("f2", "direct", nil)},
		"front_groups": []any{object{"id": "pair", "members": []any{"node:f1", "node:f2"}, "fallback": "reject"}},
		"self_pools": []any{
			object{"id": "fixed", "members": []any{"a"}},
			object{"id": "autodirect", "auto": object{"region": "HK", "mode": "direct", "exclude": []any{"f2"}}},
			object{"id": "bypass", "members": []any{"a"}, "front": "direct"},
		},
		"exit_groups": []any{object{"id": "locked", "members": []any{"pool:fixed"}, "fail_closed": true}},
		"sensitive":   object{"ai": object{"pools": []any{"fixed"}, "fail_closed": true}},
	}
	res := ResourcesFrom(doc)
	if res["PROXY"].Paths[0].Landing != "sub:day" || res["pool:bypass"].Paths[0].Front != "" {
		t.Fatal("front selection")
	}
	if got := res["pool:autodirect"].Paths; !reflect.DeepEqual(got, []Path{{Landing: "node:f1"}}) {
		t.Fatal(got)
	}
	for _, id := range []string{"pool:fixed", "exit:locked", "AI"} {
		want := []Path{{Front: "node:f1", Landing: "node:a"}, {Front: "node:f2", Landing: "node:a"}}
		if !reflect.DeepEqual(res[id].Paths, want) {
			t.Fatal(id, res[id].Paths)
		}
	}
	r := rule("private", "sensitive.example", "exit:locked")
	r.Strict = true
	p := compile(t, config(r), res)
	if got, err := p.QueryWithFailures(r.Domain, map[string]bool{"node:f1": true}); err != nil || got.Path == nil || got.Path.Front != "node:f2" {
		t.Fatal(got, err)
	}
	old := review(t, p, p)
	a["node_ref"] = "different-binding"
	q := compile(t, config(r), ResourcesFrom(doc))
	next := review(t, p, q)
	if old.Fingerprint == next.Fingerprint || !next.RequiresPermission || old.RequiresPermission {
		t.Fatal(old, next)
	}
}
