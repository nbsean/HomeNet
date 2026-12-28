// SPDX-License-Identifier: GPL-3.0-or-later
package business

import (
	"encoding/json"
	"fmt"
	"reflect"
	"strings"
	"testing"
)

func resources() Resources {
	return Resources{
		"DIRECT": {Direct: true}, "REJECT": {Reject: true}, "other-deny": {Reject: true},
		"PROXY":      {Paths: []Path{{Landing: "sub:day"}}},
		"pool:fixed": {Paths: []Path{{Front: "node:f1", Landing: "node:a"}, {Front: "node:f2", Landing: "node:a"}}},
		"pool:solo":  {Paths: []Path{{Landing: "node:a"}}},
		"pool:bulk":  {Paths: []Path{{Landing: "node:b"}}},
		"exit:game":  {Paths: []Path{{Front: "node:f1", Landing: "node:a"}, {Front: "node:f2", Landing: "node:a"}, {Front: "node:f2", Landing: "node:b"}}},
	}
}

func rule(id, name, target string) Rule {
	return Rule{ID: id, Owner: "business", Kind: "personal", Domain: name, Match: "suffix", Exit: target, DNS: "follow", Enabled: true}
}
func config(rules ...Rule) Config { return Config{Preset: "balanced", Rules: rules} }
func compile(t *testing.T, cfg Config, res Resources) *Plan {
	t.Helper()
	p, err := Compile(cfg, res)
	if err != nil {
		t.Fatal(err)
	}
	return p
}
func query(t *testing.T, p *Plan, name string) Result {
	t.Helper()
	r, err := p.Query(name)
	if err != nil {
		t.Fatal(err)
	}
	return r
}
func invalid(t *testing.T, cfg Config, want error) {
	t.Helper()
	if _, err := Compile(cfg, resources()); err != want {
		t.Fatalf("got %v, want %v", err, want)
	}
}
func review(t *testing.T, a, b *Plan) ReviewResult {
	t.Helper()
	r, err := Review(a, b)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func TestStrictWire(t *testing.T) {
	r := rule("chat", "chat.example", "PROXY")
	b, _ := json.Marshal(config(r))
	var obj map[string]any
	if err := json.Unmarshal(b, &obj); err != nil {
		t.Fatal(err)
	}
	got, err := Decode(obj)
	if err != nil || !reflect.DeepEqual(got, config(r)) {
		t.Fatalf("%+v %v", got, err)
	}
	row := obj["rules"].([]any)[0].(map[string]any)
	for key, value := range map[string]any{"mode": "legacy", "Priority": 3, "enabled": nil, "priority": 1.25, "strict": "true", "domain": nil} {
		prev, present := row[key]
		row[key] = value
		if _, err := Decode(obj); err != ErrConfig {
			t.Errorf("accepted %s=%v", key, value)
		}
		if present {
			row[key] = prev
		} else {
			delete(row, key)
		}
	}
	delete(row, "enabled")
	if _, err := Decode(obj); err != ErrConfig {
		t.Fatal("implicit disable")
	}
	for _, raw := range []any{nil, map[string]any{"preset": "blank", "rules": nil}, map[string]any{"preset": "balanced", "rules": []any{}, "approved": true}} {
		if _, err := Decode(raw); err != ErrConfig {
			t.Fatal("invalid config", raw)
		}
	}
	invalid(t, Config{Preset: "other"}, ErrConfig)
	invalid(t, config(r, r), ErrConfig)
	for _, name := range []string{"", ".example", "a..example", "a.example..", "127.0.0.1", "x.a-", "https://x.example", "*.x.example", "a,example.org", strings.Repeat("a", 64) + ".example"} {
		invalid(t, config(rule("r", name, "PROXY")), ErrTarget)
	}
}

func TestPresetTemplatesAndBindings(t *testing.T) {
	builtin := rule("service", "service.example", "PROXY")
	builtin.Kind, builtin.DedicatedExit = "builtin", "pool:bulk"
	fixed := builtin
	fixed.ID, fixed.Domain, fixed.Fixed = "fixed", "fixed.example", true
	call := rule("call", "", "DIRECT")
	call.Template, call.Enabled = "call", false
	cfg := config(builtin, fixed, call)
	for _, preset := range []string{"balanced", "dedicated", "blank"} {
		cfg.Preset = preset
		p := compile(t, cfg, resources())
		if got := query(t, p, "service.example").Exit; got != map[string]string{"balanced": "PROXY", "dedicated": "pool:bulk", "blank": ""}[preset] {
			t.Fatal(preset, got)
		}
		if got := query(t, p, "fixed.example"); got.Exit != "PROXY" || got.First != "fixed" {
			t.Fatal("lost manual choice", got)
		}
	}
	call.Enabled = true
	invalid(t, config(call), ErrTemplate)
	call.Domain = "call.example"
	invalid(t, config(call), ErrTemplate)
	call.Confirmed = true
	if got := query(t, compile(t, config(call), resources()), call.Domain); got.Action != "direct" || got.Path != nil {
		t.Fatal(got)
	}
	builtin.DedicatedExit = "pool:removed"
	invalid(t, config(builtin), ErrExit)
	builtin.Kind, builtin.DedicatedExit, builtin.Exit, builtin.Enabled = "download", "", "pool:removed", false
	if got := compile(t, config(builtin), resources()).Rules(); len(got) != 0 {
		t.Fatal(got)
	}
	builtin.Enabled = true
	invalid(t, config(builtin), ErrExit)
}

func TestScopesTiesAndSnapshotIsolation(t *testing.T) {
	for _, layer := range []int{2, 6, 9} {
		main := rule("main", "Play.Example.", "PROXY")
		child := rule("child", "pay.play.example", "pool:fixed")
		main.Layer, child.Layer = layer, layer
		invalid(t, config(main, child), ErrTie)
		child.Exit, child.DNS = "PROXY", "DIRECT"
		invalid(t, config(main, child), ErrTie)
		child.DNS = "PROXY"
		compile(t, config(main, child), resources())
		main.Exclude = []string{"PAY.play.example"}
		child.Exit, child.DNS = "pool:fixed", "follow"
		res := resources()
		p := compile(t, config(main, child), res)
		main.Exclude[0] = "else.example"
		res["pool:fixed"].Paths[0].Landing = "node:changed"
		for _, row := range p.Rules() {
			if len(row.Exclude) > 0 {
				row.Exclude[0] = "else.example"
			}
		}
		got := query(t, p, " API.PAY.PLAY.EXAMPLE. ")
		if got.First != "child" || got.Path == nil || got.Path.Landing != "node:a" {
			t.Fatal(got)
		}
		if got := query(t, p, "replay.example"); got.Action != "unmatched" || got.DNSAllowed {
			t.Fatal(got)
		}
		if _, err := p.Query("*.play.example"); err != ErrTarget {
			t.Fatal(err)
		}
		for _, match := range []string{"exact", "suffix"} {
			child.Match = match
			for _, ex := range []string{"pAy.PLAY.exAmple", "PLAY.example"} {
				child.Exclude = []string{ex}
				invalid(t, config(child), ErrTarget)
				child.Enabled = false
				compile(t, config(child), resources())
				child.Enabled = true
			}
		}
	}
}

func TestDNSFailureAndRejection(t *testing.T) {
	r := rule("game", "game.example", "exit:game")
	for _, id := range []string{"REJECT", "other-deny", "unknown"} {
		r.DNS = id
		invalid(t, config(r), ErrDNS)
		r.DNS = "follow"
		cfg := config(r)
		cfg.Standalone = []DNS{{Domain: r.Domain, Exit: id}}
		invalid(t, cfg, ErrDNS)
	}
	r.DNS = "pool:fixed"
	cfg := config(r)
	cfg.Standalone = []DNS{{Domain: "host.game.example", Exit: "DIRECT"}}
	p := compile(t, cfg, resources())
	if got := query(t, p, "host.game.example"); got.DNSSource != "standalone" || got.DNS != "DIRECT" || got.DNSPath != nil || !got.DNSAllowed {
		t.Fatal(got)
	}
	if got := query(t, p, "sub.host.game.example"); got.DNSSource != "independent" || got.DNS != "pool:fixed" || got.DNSPath == nil || !got.DNSAllowed {
		t.Fatal(got)
	}
	if got, err := p.QueryWithFailures(r.Domain, map[string]bool{"pool:fixed": true}); err != nil || got.DNSAllowed || got.Reason != "dns_unavailable" {
		t.Fatal(got, err)
	}
	cfg.Rules[0].Exit = "REJECT"
	if got := query(t, compile(t, cfg, resources()), "host.game.example"); got.Action != "reject" || got.DNSAllowed || got.DNSPath != nil {
		t.Fatal(got)
	}
	empty := compile(t, config(rule("sensitive", "s.example", "AI")), ResourcesFrom(nil))
	if got := query(t, empty, "s.example"); got.Action != "reject" || got.DNSAllowed || got.Reason != "empty_sensitive" {
		t.Fatal(got)
	}
}

func TestF01AndS06(t *testing.T) {
	game := rule("game", "game.example", "pool:fixed")
	game.Strict = true
	pay := rule("payment", "pay.example", "pool:fixed")
	pay.Strict, pay.Template, pay.Confirmed, pay.Layer = true, "payment", true, 2
	old := compile(t, config(game, pay), resources())
	game.Exit = "exit:game"
	invalid(t, config(game, pay), ErrStrict)
	game.Strict = false
	next := compile(t, config(game, pay), resources())
	if got, err := next.QueryWithFailures(game.Domain, map[string]bool{"node:a": true}); err != nil || got.Path == nil || got.Path.Landing != "node:b" {
		t.Fatal(got, err)
	}
	r := review(t, old, next)
	if r.Blocked || !r.RequiresPermission {
		t.Fatal(r)
	}
	if err := Admit(old, next, Confirmation{Fingerprint: r.Fingerprint, Changes: true}); err != ErrPermission {
		t.Fatal(err)
	}
	game.Fallback = "pool:solo"
	solo := compile(t, config(game, pay), resources())
	if err := Admit(old, solo, Confirmation{Fingerprint: r.Fingerprint, Changes: true, Permission: true}); err != ErrChanged {
		t.Fatal("stale approval", err)
	}
	approval := Confirmation{Fingerprint: review(t, next, solo).Fingerprint, Permission: true}
	if err := Admit(next, solo, approval); err != ErrConfirmation {
		t.Fatal(err)
	}
	approval.Changes = true
	if err := Admit(next, solo, approval); err != nil {
		t.Fatal(err)
	}
	down := map[string]bool{"node:f1": true, "node:f2": true}
	if got, err := next.QueryWithFailures(game.Domain, down); err != nil || got.Action != "reject" || got.DNSAllowed {
		t.Fatal(got, err)
	}
	got, err := solo.QueryWithFailures(game.Domain, down)
	if err != nil || got.Action != "proxy" || got.Path == nil || got.Path.Front != "" || got.Path.Landing != "node:a" || got.DNS != "pool:solo" || !got.DNSAllowed {
		t.Fatal(got, err)
	}
	got, err = solo.QueryWithFailures(pay.Domain, down)
	if err != nil || got.Action != "reject" || got.DNSAllowed {
		t.Fatal(got, err)
	}
	invalid(t, config(rule("pay", "pay.example", "missing")), ErrExit)
}

func TestCoverageBound(t *testing.T) {
	cfg := config()
	for i := 0; i < maxRules; i++ {
		cfg.Rules = append(cfg.Rules, rule(fmt.Sprintf("r%d", i), fmt.Sprintf("r%d.root.example", i), "DIRECT"))
	}
	p := compile(t, cfg, resources())
	if r, err := Review(p, p); err != ErrCoverage || !r.Blocked {
		t.Fatal(r, err)
	}
	if err := Admit(p, p, Confirmation{Changes: true, Permission: true}); err != ErrCoverage {
		t.Fatal(err)
	}
}

func TestDeterministicBusinessOrder(t *testing.T) {
	a := rule("a", "m.example", "PROXY")
	b := rule("b", "d.m.example", "PROXY")
	c := rule("c", "a.example", "PROXY")
	d := rule("d", "z.example", "PROXY")
	c.Priority = 1
	d.Layer, d.Priority = 2, 2
	for _, cfg := range []Config{config(b, c, d, a), config(d, a, c, b)} {
		p := compile(t, cfg, resources())
		for i, id := range []string{"d", "a", "b", "c"} {
			if p.rules[i].ID != id {
				t.Fatalf("unexpected precedence at %d: %s", i, p.rules[i].ID)
			}
		}
		parts, err := partitions(p)
		if err != nil || len(parts) != 4 {
			t.Fatal(parts, err)
		}
		for i, root := range []string{"a.example", "m.example", "z.example", "d.m.example"} {
			if parts[i].root != root {
				t.Fatal(parts)
			}
		}
	}
}

func TestPersonalGroupBindings(t *testing.T) {
	voice := rule("G.voice", "voice.game.example", "PROXY")
	voice.Owner, voice.Inherit, voice.DNS = "G", true, "pool:fixed"
	patch := rule("G.patch", "patch.game.example", "PROXY")
	patch.Owner = "G"
	other := rule("H.voice", "voice.other.example", "PROXY")
	other.Owner, other.Inherit = "H", true
	cfg := config(other, patch, voice)
	cfg.Groups = []Group{
		{ID: "G", Name: "游戏 (A)", Icon: "voice", Exit: "PROXY"},
		{ID: "H", Name: "游戏 (A)", Icon: "game", Exit: "PROXY"},
	}
	cfg.Standalone = []DNS{{Domain: "call.voice.game.example", Exit: "pool:solo"}}
	before := compile(t, cfg, resources())
	cfg.Groups[0].Exit = "DIRECT"
	invalid(t, cfg, ErrConfig)
	cfg.Rules[2].Exit = "DIRECT"
	after := compile(t, cfg, resources())
	if got := before.Config().Groups[0]; got.Exit != "PROXY" || got.Name != "游戏 (A)" {
		t.Fatal("input leaked into the frozen group", got)
	}
	for _, name := range []string{patch.Domain, other.Domain} {
		if d, err := Compare(before, after, name); err != nil || d.Changed || d.After.Exit != "PROXY" {
			t.Fatal("fixed or unrelated subgroup moved", d, err)
		}
	}
	for _, name := range []string{voice.Domain, cfg.Standalone[0].Domain} {
		d, err := Compare(before, after, name)
		if err != nil || !d.Changed || d.Before.Exit != "PROXY" || d.After.Exit != "DIRECT" ||
			d.After.DNS != d.Before.DNS || d.After.DNSSource != d.Before.DNSSource || !d.After.DNSAllowed {
			t.Fatal("inheritance affected independent DNS", d, err)
		}
	}
	rev := review(t, before, after)
	if rev.Blocked || !rev.RequiresPermission || Admit(before, after, Confirmation{Fingerprint: rev.Fingerprint, Changes: true}) != ErrPermission {
		t.Fatal("wider path did not need confirmation", rev)
	}
	// Same effective destination, different future behavior. Reusing
	// the review of the inherited setting for a fixed one must fail.
	next := after.Config()
	next.Rules[2].Inherit = false
	fixed := compile(t, next, resources())
	if err := Admit(before, fixed, Confirmation{Fingerprint: rev.Fingerprint, Changes: true, Permission: true}); err != ErrChanged {
		t.Fatal("stale consent for an explicit binding", err)
	}
	next.Groups[0].Name, next.Groups[0].Icon = "Custom", "globe"
	if after.Config().Groups[0].Icon != "voice" || len(review(t, fixed, compile(t, next, resources())).Changes) != 0 {
		t.Fatal("group metadata changed the compiled plan")
	}
}

func TestPauseGroupKeepsDeclarationsAndRevokesOnlyOwnedGrants(t *testing.T) {
	g := Group{ID: "G", Name: "同名 (A)", Icon: "voice", Exit: "PROXY"}
	h := g
	h.ID = "H"
	voice := rule("voice", "game.example", g.Exit)
	voice.Owner, voice.Inherit, voice.DNS = g.ID, true, "pool:solo"
	pay := rule("pay", "pay.game.example", "pool:fixed")
	pay.Owner, pay.Priority, pay.Strict = g.ID, 1, true
	voice.Priority = 10
	off := rule("off", "off.example", "DIRECT")
	off.Owner, off.Enabled = g.ID, false
	other := rule("other", "other.game.example", h.Exit)
	other.Owner, other.Priority = h.ID, 2
	ad := rule("ads", "blocked.example", "REJECT")
	ad.Kind, ad.Domain, ad.Owner = "ad", voice.Domain, g.ID
	c := config(voice, pay, off, other, ad)
	c.Groups = []Group{g, h}
	c.Standalone = []DNS{{"call.game.example", "pool:fixed"}, {other.Domain, "DIRECT"}}
	c.Exceptions = []Exception{{"ads", pay.ID, ad.ID, pay.Domain}, {"ads", other.ID, ad.ID, other.Domain}}
	before := compile(t, c, resources())
	c.Groups[0].Disabled = true
	invalid(t, c, ErrException)
	c.Exceptions = c.Exceptions[1:]
	sleep := compile(t, c, resources())
	if _, err := sleep.Emit(); err != nil || !reflect.DeepEqual(before.Config().Rules, sleep.Config().Rules) ||
		!reflect.DeepEqual(sleep.Config().Standalone, c.Standalone) || len(sleep.Rules()) != 2 {
		t.Fatal("pause discarded declarations", err, sleep.Config())
	}
	if got := query(t, sleep, "call.game.example"); got.First != ad.ID || got.DNSAllowed || got.DNSSource != "follow" {
		t.Fatal("paused resolver or owner leaked", got)
	}
	if got := query(t, sleep, other.Domain); got.First != other.ID || got.DNS != "DIRECT" || !got.DNSAllowed {
		t.Fatal("unrelated grant or shared override removed", got)
	}
	reviewed := review(t, before, sleep)
	if reviewed.Blocked || !reviewed.RequiresPermission || Admit(before, sleep, Confirmation{Fingerprint: reviewed.Fingerprint, Changes: true}) != ErrPermission {
		t.Fatal("lost protected-scope review", reviewed)
	}
	b, _ := json.Marshal(sleep.Config())
	var doc map[string]any
	if err := json.Unmarshal(b, &doc); err != nil {
		t.Fatal(err)
	}
	wire := doc["groups"].([]any)[0].(map[string]any)
	for _, bad := range []any{nil, 1, "false"} {
		wire["disabled"] = bad
		if _, err := Decode(doc); err != ErrConfig {
			t.Fatal("accepted malformed switch", bad)
		}
	}
	delete(wire, "disabled")
	rewake, err := Decode(doc)
	if err != nil {
		t.Fatal(err)
	}
	wake := compile(t, rewake, resources())
	if got := query(t, wake, pay.Domain); got.First != ad.ID || got.DNSAllowed || len(wake.Config().Exceptions) != 1 {
		t.Fatal("re-enabled a revoked grant", got)
	}
	if query(t, wake, off.Domain).First != "" || !review(t, sleep, wake).Blocked {
		t.Fatal("original group switch or fresh conflict review bypassed")
	}
	c.Standalone = append(c.Standalone, c.Standalone[0])
	invalid(t, c, ErrDNS)
	c.Standalone[2] = DNS{"orphan.example", "DIRECT"}
	if _, err := compile(t, c, resources()).Emit(); err != ErrDelegate {
		t.Fatal("unrelated DNS orphan", err)
	}
}

func TestPersonalGroupConstraints(t *testing.T) {
	r := rule("main", "game.example", "PROXY")
	r.Inherit = true
	cfg := config(r)
	invalid(t, cfg, ErrConfig)
	g := Group{ID: r.Owner, Name: strings.Repeat("x", 256), Exit: r.Exit, Icon: "person"}
	for _, icon := range []string{"person", "game", "voice", "wallet", "download", "shield", "ai", "video", "music", "globe"} {
		g.Icon = icon
		cfg.Groups = []Group{g}
		compile(t, cfg, resources())
	}
	for _, bad := range []string{"", "unknown", "Game", "game voice"} {
		cfg.Groups[0].Icon = bad
		invalid(t, cfg, ErrConfig)
	}
	cfg.Groups[0] = g
	for _, bad := range []string{"", " ", "game\r", g.Name + "x"} {
		cfg.Groups[0].Name = bad
		invalid(t, cfg, ErrConfig)
	}
	cfg.Groups[0] = g
	cfg.Rules[0].Enabled = false
	compile(t, cfg, resources())
	cfg.Rules[0].Exit = "DIRECT"
	invalid(t, cfg, ErrConfig)
	cfg.Rules[0].Inherit = false
	compile(t, cfg, resources())
	cfg.Groups[0].Exit = "pool:gone"
	invalid(t, cfg, ErrExit)
	cfg.Groups[0] = g
	cfg.Rules[0].Owner = "missing"
	invalid(t, cfg, ErrConfig)
	cfg.Rules[0] = r
	cfg.Rules[0].Kind = "builtin"
	invalid(t, cfg, ErrConfig)
	cfg.Rules[0].Inherit = false
	invalid(t, cfg, ErrConfig)
	cfg.Rules = append(cfg.Rules, rule("other", "other.example", "DIRECT"))
	cfg.Groups = append(cfg.Groups, g)
	invalid(t, cfg, ErrConfig)
}

func TestCanonicalDomainAndInputNormalization(t *testing.T) {
	longest := strings.Repeat(strings.Repeat("a", 63)+".", 3) + strings.Repeat("b", 61)
	for _, name := range []string{"a.b", "x.1-a", "x.12c", "0.1.2.example", "xn--abc.net", longest} {
		if !CanonicalDomain(name) {
			t.Fatal("canonical spelling refused", name)
		}
		raw := strings.ToUpper(name) + "."
		if got, err := domain(raw); err != nil || got != name || CanonicalDomain(raw) || CanonicalDomain(name+".") || CanonicalDomain(strings.ToUpper(name)) {
			t.Fatal("normalization and canonical validation confused", name)
		}
	}
	for _, name := range []string{"", "local", "a..b", ".bad", "no-.domain", "-x.y", "x.1-2", "x.123", "1.2.3.4", "a.b..", "a.K", "x.é", "x._a", strings.Repeat("a", 64) + ".net", longest + "x"} {
		if _, err := domain(name); err == nil || CanonicalDomain(name) {
			t.Fatal("invalid label accepted", name)
		}
	}
}
