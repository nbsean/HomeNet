// SPDX-License-Identifier: GPL-3.0-or-later
package compiler

import (
	"strings"
	"testing"
)

func TestPublicOrderWitnesses(t *testing.T) {
	for _, fixed := range []bool{false, true} {
		d := publicDoc("balanced")
		if fixed {
			d["service_routes"] = map[string]any{"telegram": "LOW_COST"}
		}
		move := PublicException{"one.msg.example", "sk_download", "telegram_domain"}
		keep := PublicException{"other.msg.example", move.Source, move.Owner}
		old := map[string]string{move.Owner: "+.msg.example", move.Source: "+.other.example", "ads_domain": "+.ads.example"}
		a := memoryFile(testIndex(t, d, "a", old))
		old[move.Source] = "+.msg.example\t+.other.example"
		b := memoryFile(testIndex(t, d, "b", old))
		pair := [2]PublicFile{a, b}
		base := ReviewPublicFiles(d, pair, move.Domain, PublicException{}, 0, false)
		if base.State != "blocked" || base.Query.After.Traffic.Source != move.Source {
			t.Fatal("initial", base.State, base.Query)
		}
		for _, host := range []string{"msg.example", keep.Domain, "deep.other.msg.example", "a.other.example", "a.ads.example", "notmsg.example"} {
			r := ReviewPublicPlan(d, pair, host, keep, move, 0, false)
			if r.State != "reviewable" || r.Preserve == nil || r.Preserve.Restored != 2 || r.Preserve.Replaced != keep.Domain || !r.Permission || r.Correction != nil || r.Total != 2 {
				t.Fatalf("%v %s %+v %+v %+v", fixed, r.State, r.Preserve, r.Changes, r.Query)
			}
			if r.Query.Before != r.Query.After {
				t.Fatal(host, r.Query)
			}
			if termHit("+.msg.example", host) {
				if r.Query.Unordered == nil || r.Query.Unordered.Traffic.Source != move.Source || r.Query.Unordered.DNS.Source != move.Source || r.Query.After.Traffic.Source != move.Owner || r.Query.After.DNS.Source != move.Owner {
					t.Fatal(r.Query)
				}
			} else if r.Query.Unordered != nil {
				t.Fatal("collateral", host)
			}
			if r.PermitCorrection(true, true) || r.PermitPlan(true, false, true) || !r.PermitPlan(true, true, true) {
				t.Fatal("permissions")
			}
		}
	}
}

func TestPublicOrderRejectsCollateral(t *testing.T) {
	d := publicDoc("balanced")
	move := PublicException{"one.msg.example", "sk_download", "telegram_domain"}
	var none PublicException
	check := func(before, next map[string]string, host string, x, p PublicException) PublicReport {
		pair := [2]PublicFile{memoryFile(testIndex(t, d, "a", before)), memoryFile(testIndex(t, d, "b", next))}
		return ReviewPublicPlan(d, pair, host, x, p, 0, false)
	}
	a := map[string]string{move.Owner: "+.msg.example"}
	b := map[string]string{move.Owner: "+.msg.example", move.Source: "+.msg.example"}
	for _, bad := range []PublicException{{"a.example", move.Source, move.Owner}, {move.Domain, move.Source, "rule:voice"}, {move.Domain, "ads_domain", move.Owner}, {move.Domain, move.Source, "openai_domain"}} {
		if r := check(a, b, move.Domain, none, bad); r.State == "reviewable" || r.PermitPlan(true, true, true) {
			t.Fatal("bad order", bad)
		}
	}
	if r := check(b, b, move.Domain, none, move); r.State != "invalid_order" {
		t.Fatal("existing claim", r.State)
	}
	b[move.Source] = move.Domain
	if r := check(a, b, move.Domain, none, move); r.State != "invalid_order" {
		t.Fatal("not suffix", r.State)
	}
	b[move.Source] = "+.msg.example"
	for _, source := range []string{"ads_domain", "sk_download_extra", "paypal_domain", "private_domain"} {
		b[source] = "pay.msg.example"
		r := check(a, b, "pay.msg.example", none, move)
		if source == "private_domain" {
			if r.Query.After.Traffic.Source != source || r.Query.Unordered != nil {
				t.Fatal("system priority", r.Query)
			}
		} else if r.State != "blocked" || r.PermitPlan(true, true, true) {
			t.Fatal("second binding", source, r.State, r.Query)
		}
		delete(b, source)
	}
	// Changing an unrelated winning service by the same move is forbidden.
	a["paypal_domain"] = "outside.example"
	b["paypal_domain"] = "outside.example"
	a[move.Owner] = "+.msg.example\toutside.example"
	b[move.Owner] = a[move.Owner]
	r := check(a, b, "outside.example", none, move)
	if r.State != "blocked" || !strings.Contains(strings.Join(r.Query.Risks, ","), "ORDER_COLLATERAL") {
		t.Fatal("displaced service", r.State, r.Query)
	}
}

func TestPublicOrderIndependentAd(t *testing.T) {
	d := publicDoc("balanced")
	move := PublicException{"one.msg.example", "sk_download", "telegram_domain"}
	x := PublicException{"pay.example", "ads_domain", "paypal_domain"}
	a := map[string]string{move.Owner: "+.msg.example", x.Owner: x.Domain}
	b := map[string]string{move.Owner: a[move.Owner], x.Owner: x.Domain, move.Source: a[move.Owner], x.Source: "deny.example\tpay.example"}
	pair := [2]PublicFile{memoryFile(testIndex(t, d, "a", a)), memoryFile(testIndex(t, d, "b", b))}
	r := ReviewPublicPlan(d, pair, x.Domain, x, move, 0, false)
	if r.State != "reviewable" || r.Correction == nil || r.Correction.Form != "text" || r.Correction.Terms != 1 || r.Preserve.Restored != 2 || r.Preserve.Replaced != "" || r.Query.After.Traffic.Source != x.Owner {
		t.Fatal(r.State, r.Query, r.Preserve, r.Correction)
	}
	if r := ReviewPublicPlan(d, pair, x.Domain, PublicException{}, move, 0, false); r.State != "blocked" || r.Query.After.DNS.Target != "BLOCK" {
		t.Fatal("ad authorization leaked", r.State, r.Query)
	}
}

func TestPublicOrderPreservesRejectAndScope(t *testing.T) {
	for _, source := range []string{"sk_download", "sk_download_extra"} {
		d := publicDoc("dedicated")
		asMap(d["sensitive"])["hq_ip"] = map[string]any{"pools": []any{}, "fail_closed": true}
		x := PublicException{"one.msg.example", source, "telegram_domain"}
		var old, new []byte
		pair := func() [2]PublicFile {
			old = testIndex(t, d, "a", map[string]string{x.Owner: "+.msg.example"})
			new = testIndex(t, d, "b", map[string]string{x.Owner: "+.msg.example", source: "+.msg.example"})
			return [2]PublicFile{memoryFile(old), memoryFile(new)}
		}
		r := ReviewPublicPlan(d, pair(), "sibling.msg.example", PublicException{}, x, 0, false)
		if r.State != "reviewable" || r.Query.After.Traffic.Target != "REJECT" || r.Query.After.DNS.Target != "BLOCK" || r.Preserve.Restored != 2 {
			t.Fatal(source, r.State, r.Query)
		}
		// Never weaken a local download refusal to restore a proxy assignment.
		asMap(d["business"])["preset"] = "balanced"
		asMap(d["general"])["business_parts"] = map[string]any{"downloads": "REJECT"}
		r = ReviewPublicPlan(d, pair(), x.Domain, PublicException{}, x, 0, false)
		if r.State != "invalid_order" || r.PermitPlan(true, true, true) {
			t.Fatal("refusal", r.State, r.Query)
		}
	}
}

func TestPublicOrderLastPageCollision(t *testing.T) {
	d := publicDoc("balanced")
	const many = 1100
	hosts := make([]string, many)
	for i := range hosts {
		hosts[i] = strings.Repeat("0", 4-len(itoa(i))) + itoa(i) + ".msg.example"
	}
	x := PublicException{hosts[10], "sk_download", "telegram_domain"}
	terms := map[string]string{x.Owner: "+.msg.example\t" + strings.Join(hosts, "\t"), x.Source: "other.example"}
	a := memoryFile(testIndex(t, d, "a", terms))
	terms[x.Source] = "+.msg.example\tother.example"
	b := memoryFile(testIndex(t, d, "b", terms))
	r := ReviewPublicPlan(d, [2]PublicFile{a, b}, "sibling.msg.example", PublicException{}, x, many, false)
	if r.State != "reviewable" || r.Preserve.Restored != many+2 || len(r.Changes) != 2 || r.Query.Unordered == nil {
		t.Fatal(r.State, r.Total, r.Preserve)
	}
	// PayPal appears on a later page. The first page and its confirmation
	// must fail as well. Do not consume even a valid keep when this happens.
	terms["paypal_domain"] = hosts[many-1]
	b = memoryFile(testIndex(t, d, "b", terms))
	r = ReviewPublicPlan(d, [2]PublicFile{a, b}, hosts[many-1], x, x, 0, false)
	if r.State != "blocked" || r.Preserve == nil || r.Preserve.Replaced != "" || r.PermitPlan(true, true, true) || !strings.Contains(strings.Join(r.Query.Risks, ","), "ORDER_COLLATERAL") {
		t.Fatal(r.State, r.Query, r.Preserve)
	}
}
