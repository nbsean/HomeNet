// SPDX-License-Identifier: GPL-3.0-or-later
package compiler

import "testing"

func TestPublicWithdrawalBoundaries(t *testing.T) {
	const ad = "ads_domain"
	const tg = "telegram_domain"
	const dl = "sk_download"
	d := publicDoc("balanced")
	x := PublicException{"first.example", ad, tg}
	y := PublicException{"pay.example", ad, "paypal_domain"}
	move := PublicException{"x.msg.example", dl, tg}
	rows := map[string]string{tg: "+.msg.example\tfirst.example", dl: "ordinary.example", y.Owner: y.Domain}
	file := func(id string) PublicFile { return memoryFile(testIndex(t, d, id, rows)) }
	a := file("a")
	rows[ad] = x.Domain + "\t" + y.Domain
	rows[dl] = "+.msg.example\tordinary.example"
	b := file("b")
	plan := ReviewPublicBatch(d, [2]PublicFile{a, b}, "", []PublicException{x, y}, move, 0, false)
	prior := plan.Recipe()
	if plan.State != "reviewable" || !prior.Adjusted() {
		t.Fatal(plan.State)
	}
	single := [2]PublicFile{b, b}
	for _, bad := range []Withdrawal{{}, {Cuts: []PublicException{x, x}}, {Order: x}, {Cuts: []PublicException{{x.Domain, ad, y.Owner}}}} {
		if r := ReviewWithdrawal(d, single, x.Domain, prior, 0, &bad); r.State == "reviewable" {
			t.Fatal("invalid selection")
		}
	}
	// The order can be removed FIRST, leaving both exact cuts intact.
	w := Withdrawal{Order: move}
	r := ReviewWithdrawal(d, single, "another.msg.example", prior, 0, &w)
	if r.State != "reviewable" || r.Query.Before.Traffic.Source != tg || r.Query.After.DNS.Source != dl || r.Query.Before.DNS.Source != tg || r.Query.After.Traffic.Source != dl || len(r.Recipe().Cuts) != 2 || r.PermitPlan(true, true, false) || r.PermitWithdrawal(true, true, false, false, false) || !r.PermitWithdrawal(true, true, false, false, true) {
		t.Fatal(r.State, r.Query)
	}
	p := r.Recipe()
	if s := ReplayPublic(d, single, x.Domain, p, 0); s.State != "reviewable" || s.Query.After.Traffic.Source != tg || s.Acknowledged < 2 {
		t.Fatal(s.State, s.Acknowledged)
	}
	// A new sibling overlap may not borrow the earlier acknowledgement.
	rows[dl] = "+.msg.example\tnew.msg.example\tordinary.example"
	if s := ReviewPublicUpdate(d, [2]PublicFile{b, file("c")}, "new.msg.example", p.Cuts, PublicException{}, 0, false, p); s.State == "reviewable" {
		t.Fatal("new overlap")
	}
	rows[dl] = "ordinary.example"
	// A removed witness cannot conceal a remaining download takeover.
	rows[dl] = "+.sibling.msg.example\tordinary.example"
	obsolete := func() PublicReport {
		return ReviewUpdatePlan(d, [2]PublicFile{b, file("d")}, move.Domain, prior.Cuts, PublicException{}, 0, false, prior, true)
	}
	if s := obsolete(); s.State == "reviewable" {
		t.Fatal("unverified group")
	}
	rows[dl] = "ordinary.example"
	if s := obsolete(); s.State != "reviewable" || !s.Retired || s.PermitPlan(true, true, false) || !s.PermitUpdate(true, true, false, true) {
		t.Fatal(s.State, s.Continuity)
	}
	rows[ad] = "unrelated.example"
	noFix := ReviewUpdatePlan(d, [2]PublicFile{b, file("e")}, y.Domain, nil, PublicException{}, 0, false, prior, true)
	if noFix.State != "reviewable" || !noFix.Retired || noFix.Recipe() != nil || noFix.Query.After != noFix.Query.Before || !noFix.PermitUpdate(true, false, false, true) {
		t.Fatal(noFix.State, noFix.Continuity)
	}
}

func TestPublicWithdrawalProtectsPersonalDNS(t *testing.T) {
	d := publicDoc("balanced")
	var rules []any
	for _, id := range []string{"game", "voice", "pay"} {
		rules = append(rules, map[string]any{"id": id, "owner": id, "kind": "personal", "domain": id + ".example", "match": "suffix", "enabled": true, "exit": "PROXY", "dns": "DIRECT"})
	}
	asMap(d["business"])["rules"] = rules
	x := PublicException{"first.example", "ads_domain", "telegram_domain"}
	rows := map[string]string{x.Owner: x.Domain}
	a := memoryFile(testIndex(t, d, "a", rows))
	rows[x.Source] = x.Domain + "\tother.example"
	b := memoryFile(testIndex(t, d, "b", rows))
	p := ReviewPublicFiles(d, [2]PublicFile{a, b}, "", x, 0, false)
	for _, id := range []string{"game", "voice", "pay"} {
		s := ReviewWithdrawal(d, [2]PublicFile{b, b}, "a."+id+".example", p.Recipe(), 0, &Withdrawal{Cuts: []PublicException{x}})
		if s.State != "reviewable" || s.Query.Before != s.Query.After || s.Query.After.DNS.Target != "DIRECT" || s.Query.After.Traffic.Source != "rule:"+id || s.Query.After.DNS.DNSMode != "independent" {
			t.Fatal(s.State, s.Query)
		}
	}
}
