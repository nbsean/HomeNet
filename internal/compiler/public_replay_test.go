// SPDX-License-Identifier: GPL-3.0-or-later
package compiler

import "testing"

func TestPublicReplayOnlyEffectiveFixes(t *testing.T) {
	for _, preset := range []string{"balanced", "dedicated"} {
		d := publicDoc(preset)
		if preset == "dedicated" {
			asMap(d["sensitive"])["hq_ip"] = map[string]any{"pools": []any{}, "fail_closed": true}
		}
		ads, tg, dl := "ads_domain", "telegram_domain", "sk_download"
		order := PublicException{"one.msg.example", dl, tg}
		x := PublicException{"first.example", ads, tg}
		y := PublicException{"pay.example", ads, "paypal_domain"}
		keep := PublicException{"child.msg.example", dl, tg}
		rows := map[string]string{tg: "+.msg.example\tfirst.example", y.Owner: y.Domain, ads: "deny.example", dl: "+.other.example"}
		a := memoryFile(testIndex(t, d, "a", rows))
		rows[ads] += "\tfirst.example\tpay.example"
		rows[dl] = "+.msg.example\t" + rows[dl]
		b := memoryFile(testIndex(t, d, "b", rows))
		r := ReviewPublicBatch(d, [2]PublicFile{a, b}, "", []PublicException{x, keep, y}, order, 0, false)
		recipe := r.Recipe()
		if r.State != "reviewable" || recipe == nil || r.Preserve.Replaced != keep.Domain || len(recipe.Cuts) != 2 {
			t.Fatal(preset, r.State, r.Changes)
		}
		same := [2]PublicFile{b, b}
		if bad := ReplayPublic(d, [2]PublicFile{a, a}, "", recipe, 0); bad.State != "invalid_replay" {
			t.Fatal("substituted source")
		}
		if bad := ReplayPublic(d, [2]PublicFile{a, b}, "", recipe, 0); bad.State != "invalid_replay" {
			t.Fatal("cross-receipt")
		}
		for name, owner := range map[string]string{x.Domain: tg, y.Domain: y.Owner, "deny.example": ads, "sibling.msg.example": tg, "one.other.example": dl} {
			current := ReplayPublic(d, same, name, recipe, 0)
			if current.State != "reviewable" || current.ScopeChanged || current.Recipe().Key() != recipe.Key() || current.Query.Before != current.Query.After || current.Query.After.Traffic.Source != owner || current.Query.After.DNS.Source != owner {
				t.Fatal(name, current.State, current.Query, current.ScopeChanged)
			}
			if preset == "dedicated" && owner == tg && (current.Query.After.Traffic.Target != "REJECT" || current.Query.After.DNS.Target != "BLOCK") {
				t.Fatal("reject leaked", name)
			}
			if current.PermitPlan(true, false, true) || current.PermitPlan(true, true, false) || !current.PermitPlan(true, true, true) {
				t.Fatal("permission")
			}
		}
		d["service_routes"] = map[string]any{"telegram": "LOW_COST"}
		changed := ReplayPublic(d, same, x.Domain, recipe, 0)
		if !changed.ScopeChanged || changed.State != "reviewable" || changed.Query.After.DNS.Target != "LOW_COST" {
			t.Fatal("new target", changed.State, changed.Query)
		}
		recipe.Cuts[0].Owner = "paypal_domain"
		if ReplayPublic(d, same, x.Domain, recipe, 0).State == "reviewable" {
			t.Fatal("substituted recipient")
		}
	}
}

func TestPublicReplaySingleEmptyAndSuffix(t *testing.T) {
	d := publicDoc("balanced")
	x := PublicException{"one.example", "ads_domain", "telegram_domain"}
	rows := map[string]string{x.Owner: x.Domain}
	a := memoryFile(testIndex(t, d, "a", rows))
	rows[x.Source] = x.Domain
	b := memoryFile(testIndex(t, d, "b", rows))
	r := ReviewPublicFiles(d, [2]PublicFile{a, b}, "", x, 0, false)
	if r.State != "reviewable" || r.Correction.Form != "omit_empty" {
		t.Fatal(r.State)
	}
	c := ReplayPublic(d, [2]PublicFile{b, b}, x.Domain, r.Recipe(), 0)
	if c.State != "reviewable" || !c.Replay || c.Correction.Form != "omit_empty" || c.Preserve != nil || c.Query.Before.Traffic.Source != x.Owner {
		t.Fatal("empty", c.State)
	}
	rows[x.Source] = "+.one.example\tone.example"
	bad := memoryFile(testIndex(t, d, "c", rows))
	if v := ReplayPublic(d, [2]PublicFile{bad, bad}, x.Domain, r.Recipe(), 0); v.State == "reviewable" {
		t.Fatal("suffix bypass")
	}
}
