// SPDX-License-Identifier: GPL-3.0-or-later
package compiler

import "testing"

func TestPublicUpdateBothOrders(t *testing.T) {
	d := publicDoc("balanced")
	const tg = "telegram_domain"
	const dl = "sk_download"
	const ad = "ads_domain"
	const pay = "paypal_domain"
	x := PublicException{"first.example", ad, tg}
	order := PublicException{"x.msg.example", dl, tg}
	rows := map[string]string{tg: "+.msg.example\tfirst.example", dl: "another.example", pay: "pay.example"}
	file := func(id string) PublicFile { return memoryFile(testIndex(t, d, id, rows)) }
	a := file("a")
	rows[ad] = x.Domain
	rows[dl] = "+.msg.example\tanother.example"
	b := file("b")
	plan := ReviewPublicPlan(d, [2]PublicFile{a, b}, "", x, order, 0, false)
	if plan.State != "reviewable" || plan.Correction.Form != "omit_empty" {
		t.Fatal(plan.State)
	}
	p := plan.Recipe()
	check := func(q string, opts []PublicException, m PublicException) PublicReport {
		return ReviewPublicUpdate(d, [2]PublicFile{b, file("c")}, q, opts, m, 0, false, p)
	}
	all := []PublicException{x}
	rows[ad] = "deny.example\tfirst.example"
	r := check("other.msg.example", all, order)
	if r.State != "reviewable" || r.ScopeChanged || r.Correction.Form != "text" || r.Query.Before != r.Query.After || r.Query.After.DNS.Source != tg || r.Query.After.Traffic.Source != tg {
		t.Fatal(r.State, r.Query, r.Continuity)
	}
	raw := check("other.msg.example", nil, PublicException{})
	if raw.State != "correction_recheck_required" || raw.Query.Before != r.Query.Before || raw.Query.After.Traffic.Source != dl || raw.Query.After.DNS.Source != dl || raw.PermitPlan(true, true, true) {
		t.Fatal(raw)
	}
	// Even a new named boundary in the covered suffix is rechecked.
	rows[dl] = "+.msg.example\tanother.example\tnamed.msg.example"
	r = check("named.msg.example", all, order)
	if r.State != "reviewable" || !r.ScopeChanged || r.Query.Before != r.Query.After {
		t.Fatal("new boundary", r.State, r.ScopeChanged, r.Query)
	}
	rows[dl] = "another.example"
	if s := check(order.Domain, all, order); s.State != "correction_recheck_required" || s.Continuity[1].State != "order_witness_removed" {
		t.Fatal(s.State, s.Continuity)
	}
	rows[dl] = "+.msg.example\tanother.example"
	rows[tg] = "+.msg.example"
	rows[pay] = "first.example\tpay.example"
	if s := check(x.Domain, all, order); s.State != "correction_recheck_required" || s.Continuity[0].State != "owner_changed" {
		t.Fatal(s.State, s.Continuity)
	}
	rows[tg] = "+.msg.example\tfirst.example"
	if s := check(x.Domain, all, order); s.State == "reviewable" {
		t.Fatal("second owner")
	}
	rows[pay] = "pay.example"
	rows[ad] = "+.first.example\tfirst.example"
	if s := check(x.Domain, all, order); s.State != "correction_recheck_required" || s.Continuity[0].State != "suffix_coverage" {
		t.Fatal(s.State, s.Continuity)
	}
	rows[ad] = "deny.example"
	if s := check(x.Domain, all, order); s.State != "correction_recheck_required" || s.Continuity[0].State != "no_longer_needed" || s.Query.Before != s.Query.After {
		t.Fatal(s.State, s.Continuity)
	}
}
