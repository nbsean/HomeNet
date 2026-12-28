// SPDX-License-Identifier: GPL-3.0-or-later
package business

import (
	"slices"
	"testing"
)

func assertSecondApproval(t *testing.T, a, b *Plan) ReviewResult {
	t.Helper()
	r := review(t, a, b)
	if r.Blocked || !r.RequiresPermission {
		t.Fatalf("expected independent approval: %+v", r)
	}
	c := Confirmation{Fingerprint: r.Fingerprint, Changes: true}
	if err := Admit(a, b, c); err != ErrPermission {
		t.Fatalf("missing second approval: %v", err)
	}
	c.Permission = true
	if err := Admit(a, b, c); err != nil {
		t.Fatal(err)
	}
	return r
}

func TestFirstInstallationAndF02(t *testing.T) {
	call := rule("call", "", "DIRECT")
	call.Template, call.Match, call.DNS, call.Enabled, call.Confirmed = "call", "exact", "DIRECT", false, true
	p := compile(t, config(call), resources())
	before := Unconfigured()
	r := review(t, before, p)
	if r.Blocked || r.RequiresPermission || r.Fingerprint == "" || len(p.Rules()) != 0 || p.Config().Rules[0].Confirmed {
		t.Fatal(r)
	}
	if err := Admit(before, p, Confirmation{Fingerprint: r.Fingerprint, Changes: true}); err != nil {
		t.Fatal(err)
	}
	if _, err := Review(nil, p); err != ErrConfig {
		t.Fatal("nil cannot prove absence", err)
	}
	if _, err := Review(p, before); err != ErrConfig {
		t.Fatal("invalid write target", err)
	}
	if err := Admit(p, p, Confirmation{Fingerprint: r.Fingerprint, Changes: true}); err != ErrChanged {
		t.Fatal("stale first install", err)
	}
	call.Enabled = true
	invalid(t, config(call), ErrTemplate)
	for _, name := range []string{"tpl-voice.example", "X.TPL-VOICE.EXAMPLE.", "tpl-remote.example", "tpl-sys.example", "tpl-pay.example", "tpl-check.example", "tpl-iot.example", "tpl-new.example"} {
		call.Domain = name
		invalid(t, config(call), ErrTemplate)
		invalid(t, config(rule("bare", name, "PROXY")), ErrTemplate)
	}
	for _, name := range []string{"voice.example", "tpl-voice.service.example", "tpl-voice.example.net"} {
		call.Domain = name
		active := compile(t, config(call), resources())
		got := query(t, active, name)
		if got.Action != "direct" || got.DNSSource != "independent" || !got.DNSAllowed || got.Path != nil {
			t.Fatal(got)
		}
	}
}

func TestSubgroupsShareOwnerButNotExitOrDNS(t *testing.T) {
	game := rule("main", "game.example", "exit:game")
	game.Template, game.Confirmed, game.Priority = "game", true, 30
	pay := rule("pay", "pay.game.example", "pool:fixed")
	pay.Template, pay.Confirmed, pay.Strict, pay.Match, pay.Priority = "payment", true, true, "exact", 10
	files := rule("files", "files.game.example", "pool:bulk")
	files.Template, files.Confirmed, files.DNS, files.Priority = "download", true, "DIRECT", 20
	p := compile(t, config(game, files, pay), resources())
	for _, tc := range []struct{ name, id, exit, dns string }{
		{"game.example", "main", "exit:game", "exit:game"},
		{"api.pay.game.example", "main", "exit:game", "exit:game"},
		{"pay.game.example", "pay", "pool:fixed", "pool:fixed"},
		{"asset.files.game.example", "files", "pool:bulk", "DIRECT"},
	} {
		got := query(t, p, tc.name)
		if got.First != tc.id || got.Owner != game.Owner || got.Exit != tc.exit || got.DNS != tc.dns {
			t.Fatal(tc.name, got)
		}
	}
	pay.Priority = game.Priority
	invalid(t, config(game, files, pay), ErrTie)
	pay.Priority = 40
	shadow := compile(t, config(game, files, pay), resources())
	r := review(t, p, shadow)
	if r.Blocked || !r.RequiresPermission || !slices.Contains(r.Issues, Issue{Code: "SUBGROUP_SHADOWED", Severity: "review", Target: pay.ID, By: game.ID, Probe: pay.Domain}) {
		t.Fatal(r)
	}
	game.Exclude = []string{pay.Domain}
	rest := rule("rest", game.Domain, "exit:game")
	rest.Kind = "builtin"
	fixed := compile(t, config(game, files, pay, rest), resources())
	if got := query(t, fixed, pay.Domain); got.First != pay.ID {
		t.Fatal(got)
	}
	clean := review(t, p, fixed)
	if clean.Blocked {
		t.Fatal(clean)
	}
	for _, i := range clean.Issues {
		if i.Code == "SUBGROUP_SHADOWED" {
			t.Fatal("excluded target", i)
		}
	}
}

func TestPermissionLossAndHiddenRules(t *testing.T) {
	block := rule("blocked", "deny.example", "REJECT")
	pay := rule("payment", "pay.example", "pool:fixed")
	pay.Strict = true
	for _, guard := range []Rule{block, pay} {
		active := compile(t, config(guard), resources())
		empty := compile(t, config(), resources())
		assertSecondApproval(t, active, empty)
		disabled := guard
		disabled.Enabled = false
		assertSecondApproval(t, active, compile(t, config(disabled), resources()))
		narrowed := guard
		narrowed.Match = "exact"
		assertSecondApproval(t, active, compile(t, config(narrowed), resources()))
		cover := rule("cover", guard.Domain, "PROXY")
		cover.Layer = 2
		hidden := compile(t, config(cover, guard), resources())
		r := assertSecondApproval(t, hidden, compile(t, config(cover), resources()))
		if len(r.Changes) != 0 {
			t.Fatal("incorrect first-match diff", r)
		}
	}
}

func TestInactivePresetPermissions(t *testing.T) {
	base := rule("base", "service.example", "PROXY")
	base.Kind, base.DedicatedExit = "builtin", "pool:fixed"
	cfg := config(base)
	for _, preset := range []string{"balanced", "blank"} {
		cfg.Preset = preset
		active := compile(t, cfg, resources())
		next := active.Config()
		next.Rules[0].DedicatedExit = "exit:game"
		r := assertSecondApproval(t, active, compile(t, next, resources()))
		if len(r.Changes) != 0 {
			t.Fatal("inactive binding changed active result", r)
		}
		res := resources()
		res["pool:fixed"] = res["exit:game"]
		r = assertSecondApproval(t, active, compile(t, cfg, res))
		if len(r.Changes) != 0 || active.Config().Rules[0].DedicatedExit != "pool:fixed" {
			t.Fatal("latent resource drift", r)
		}
	}
}

func TestCanonicalDeclarationsAreIndependent(t *testing.T) {
	service := rule("service", "VOICE.EXAMPLE.", "PROXY")
	service.Kind, service.DedicatedExit, service.Exclude = "builtin", "pool:bulk", []string{"EXCLUDED.VOICE.EXAMPLE."}
	call := rule("call", "", "DIRECT")
	call.Template, call.Enabled = "call", false
	ad := rule("ad", "a.voice.example", "REJECT")
	ad.Kind = "ad"
	// A real delegate is required for the excluded suffix. No implicit
	// fallback is available outside the closed plan.
	delegate := rule("excluded", "excluded.voice.example", "DIRECT")
	cfg := config(service, call, ad, delegate)
	cfg.Standalone = []DNS{{Domain: "A.VOICE.EXAMPLE.", Exit: "pool:fixed"}}
	cfg.Exceptions = []Exception{{Kind: "ads", Owner: "service", Source: "ad", Domain: "A.VOICE.EXAMPLE."}}
	active := compile(t, cfg, resources())
	saved := active.Config()
	if len(saved.Rules) != 4 || saved.Rules[0].Domain != "voice.example" || saved.Rules[0].Exclude[0] != "excluded.voice.example" ||
		saved.Rules[1].Enabled || saved.Exceptions[0].Domain != "a.voice.example" || saved.Standalone[0].Domain != "a.voice.example" {
		t.Fatal(saved)
	}
	saved.Rules[0].Exclude[0] = "a.voice.example"
	saved.Exceptions[0].Source = "removed"
	saved.Standalone[0].Exit = "REJECT"
	if got := query(t, active, "a.voice.example"); got.First != "service" || got.DNS != "pool:fixed" {
		t.Fatal(got)
	}
	copyPlan := compile(t, active.Config(), resources())
	if r := review(t, active, copyPlan); r.RequiresPermission || r.Blocked || len(r.Changes) > 0 {
		t.Fatal(r)
	}
}

func TestNestedPublicOverlapAndScopedExceptions(t *testing.T) {
	service := rule("builtin", "service.example", "PROXY")
	service.Kind, service.Fixed = "builtin", true
	known := rule("child", "known.video.service.example", "pool:fixed")
	known.Layer = 2
	root := rule("root", "video.service.example", "DIRECT")
	root.Layer, root.Match = 2, "exact"
	active := compile(t, config(service, known, root), resources())
	pub := rule("cdn", "video.service.example", "PROXY")
	pub.Kind, pub.DNS = "accelerator", "pool:bulk"
	pub.Exclude = []string{"other.video.service.example"}
	next, err := active.PublicCandidate([]Rule{pub}, nil)
	if err != nil {
		t.Fatal(err)
	}
	r := review(t, active, next)
	if !r.Blocked || !slices.ContainsFunc(r.Issues, func(i Issue) bool { return i.Code == "UPSTREAM_TAKEOVER" && i.By == pub.ID && i.Target == service.ID }) {
		t.Fatal(r)
	}
	grant := Exception{Owner: service.ID, Source: pub.ID, Domain: "first.video.service.example", Kind: "keep"}
	partial, err := active.PublicCandidate([]Rule{pub}, []Exception{grant})
	if err != nil {
		t.Fatal(err)
	}
	if !review(t, active, partial).Blocked {
		t.Fatal("single grant masked sibling takeover")
	}
	for name, want := range map[string]string{
		grant.Domain: service.ID, "other.video.service.example": service.ID, "known.video.service.example": known.ID,
		"deeper.first.video.service.example": pub.ID, "another.video.service.example": pub.ID,
	} {
		if got := query(t, partial, name); got.First != want {
			t.Fatal(name, got)
		}
	}
}
