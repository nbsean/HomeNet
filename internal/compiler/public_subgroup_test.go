// SPDX-License-Identifier: GPL-3.0-or-later
package compiler

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
)

func subgroupCase() (map[string]any, PublicException) {
	d := publicDoc("balanced")
	r := businessRule("G.download", "personal", "suffix", "dl.game.example", "PROXY", "DIRECT")
	r["owner"], r["layer"], r["priority"] = "G", 9, 20
	asMap(d["business"])["rules"] = []any{r}
	return d, PublicException{"dl.game.example", "sk_download", "rule:G.download"}
}

func TestSubgroupExclusions(t *testing.T) {
	d, x := subgroupCase()
	cfg := asMap(d["business"])
	parent := asMap(asList(cfg["rules"])[0])
	child := businessRule("pay", "personal", "suffix", "pay.dl.game.example", "REJECT", "follow")
	child["priority"], child["layer"] = 20, 9
	parent["exclude"] = []any{child["domain"]}
	cfg["rules"] = []any{parent, child}
	a := memoryFile(testIndex(t, d, "a", nil))
	b := memoryFile(testIndex(t, d, "b", map[string]string{x.Source: "+." + x.Domain}))
	pair := [2]PublicFile{a, b}
	for _, name := range []string{"pay.dl.game.example", "child.pay.dl.game.example"} {
		raw := ReviewPublicFiles(d, [2]PublicFile{a, a}, name, PublicException{}, 0, false)
		if raw.State != "reviewable" || raw.Query.After.Traffic.Target != "REJECT" || raw.Query.After.DNS.Target != "BLOCK" || raw.Query.After.DNS.Source != "rule:pay" {
			t.Fatal(raw.State, raw.Query)
		}
		bad := ReviewPublicPlan(d, pair, name, PublicException{}, x, 0, false)
		if bad.State != "unsupported_order" || bad.PermitPlan(true, true, true) {
			t.Fatal(bad.State, bad.Query)
		}
	}
	parent["layer"], parent["priority"] = 6, 10
	if CheckBusiness(d) == nil {
		t.Fatal("allowed child after parent")
	}
	child["layer"] = 2
	if err := CheckBusiness(d); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"pay.dl.game.example", "a.pay.dl.game.example"} {
		r := ReviewPublicFiles(d, [2]PublicFile{a, a}, name, PublicException{}, 0, false)
		if r.State != "reviewable" || r.Query.After.Traffic.Source != "rule:pay" || r.Query.After.Traffic.Target != "REJECT" || r.Query.After.DNS.Target != "BLOCK" {
			t.Fatal(r.State, r.Query)
		}
	}
	parent["layer"], parent["priority"] = 9, 20
	clash := ReviewPublicPlan(d, pair, "child.pay.dl.game.example", PublicException{}, x, 0, false)
	if clash.State != "blocked" || clash.Query.After.DNS.Target != "BLOCK" || clash.Query.After.Traffic.Target != "REJECT" {
		t.Fatal(clash.State, clash.Query)
	}
}

func TestSubgroupOrder(t *testing.T) {
	d, x := subgroupCase()
	src := map[string]string{x.Source: "+.old.example"}
	idx := func(rev string) PublicFile { return memoryFile(testIndex(t, d, rev, src)) }
	a := idx("a")
	src[x.Source] = "+.dl.game.example\t+.old.example\t+.patch.steam.example"
	b := idx("b")
	pair := [2]PublicFile{a, b}
	before, _ := json.Marshal(d)
	trial := func(name string, move PublicException) PublicReport {
		return ReviewPublicPlan(d, pair, name, PublicException{}, move, 0, false)
	}
	raw := trial(x.Domain, PublicException{})
	if raw.State != "blocked" || raw.Query.Before.Traffic.Source != x.Owner || raw.Query.After.DNS.Source != x.Source {
		t.Fatal("raw", raw.State, raw.Query)
	}
	var f *PublicRecipe
	for _, name := range []string{x.Domain, "sub.dl.game.example", "deep.sibling.dl.game.example", "cdn.game.example", "patch.steam.example"} {
		r := trial(name, x)
		if r.State != "reviewable" || r.Preserve == nil || r.Preserve.Restored != 2 || r.Preserve.Subgroup.From != (Position{9, 20}) || *r.Preserve.Effective != (Position{6, 10}) || r.PermitPlan(true, true, false) || !r.PermitPlan(true, true, true) {
			t.Fatal(name, r.State, r.Preserve, r.Query, r.Changes)
		}
		if termHit("+."+x.Domain, name) {
			c := r.Query
			if c.Before != c.After || c.After.Traffic.Source != x.Owner || c.After.DNS.Target != "DIRECT" || c.After.DNS.DNSMode != "independent" || c.Unordered == nil || c.Unordered.DNS.Source != x.Source || c.Raw == nil || c.Raw.Traffic.Source != x.Source {
				t.Fatal(name, c)
			}
			for _, hit := range []PublicHit{c.Raw.Traffic, c.Unordered.DNS} {
				if _, ok := r.Paths[hit.Target]; !ok {
					t.Fatal("missing pre-correction path", name, hit, r.Paths)
				}
			}
		} else if r.Query.Unordered != nil || name == "patch.steam.example" && r.Query.After.Traffic.Source != x.Source {
			t.Fatal("collateral", r.Query)
		}
		f = r.Recipe()
	}
	after, _ := json.Marshal(d)
	if string(before) != string(after) {
		t.Fatal("personal intent mutated")
	}
	same := [2]PublicFile{b, b}
	_, _, delta := CompareSaved([2]map[string]any{d, d}, b, f, x.Domain, 0)
	if delta.Query == nil || delta.Query.Unordered == nil || delta.Query.Raw == nil {
		t.Fatal(delta.State, delta.Query)
	}
	for _, hit := range []PublicHit{delta.Query.Raw.DNS, delta.Query.Unordered.Traffic} {
		if _, ok := delta.Paths[hit.Target]; !ok {
			t.Fatal("saved replay path", hit, delta.Paths)
		}
	}
	r := ReplayPublic(d, same, x.Domain, f, 0)
	if r.State != "reviewable" || r.ScopeChanged || r.Recipe().Key() != f.Key() {
		t.Fatal(r.State, r.Query)
	}
	w := ReviewWithdrawal(d, same, x.Domain, f, 0, &Withdrawal{Order: x})
	if w.State != "reviewable" || w.Query.After.Traffic.Source != x.Source || w.Query.After.DNS.Source != x.Source || !w.PermitWithdrawal(true, w.Permission, false, false, true) {
		t.Fatal("withdraw", w.State, w.Query)
	}
	src[x.Source] = "+.dl.game.example\t+.old.example\t+.other.example\t+.patch.steam.example"
	u := ReviewPublicUpdate(d, [2]PublicFile{b, idx("c")}, x.Domain, nil, x, 0, false, f)
	if u.State != "reviewable" || u.Query.Before != u.Query.After || u.Query.Unordered == nil {
		t.Fatal("update", u.State, u.Query)
	}
	for _, m := range []PublicException{{x.Domain, x.Source, "rule:forged"}, {x.Domain, "sk_apple", x.Owner}, {"other.example", x.Source, x.Owner}} {
		if r := trial(x.Domain, m); r.State == "reviewable" {
			t.Fatal("bad grant", m)
		}
	}
	for _, id := range []string{"ads_domain", "sk_download_extra", "sk_apple"} {
		src[id] = "sibling.dl.game.example"
		v := ReviewPublicPlan(d, [2]PublicFile{a, idx("d")}, "sibling.dl.game.example", PublicException{}, x, 0, false)
		if v.State != "blocked" || id == "ads_domain" && (v.Query.After.Traffic.Target != "REJECT" || v.Query.After.DNS.Target != "BLOCK") {
			t.Fatal(id, v.State, v.Query)
		}
		delete(src, id)
	}
	edit := asMap(asList(asMap(d["business"])["rules"])[0])
	for _, n := range []int{10, 11, 25} {
		edit["layer"], edit["priority"] = 6, n
		if n == 25 {
			edit["layer"] = 9
		}
		out := ReplayPublic(d, same, x.Domain, f, 0)
		if n == 25 {
			if out.State != "UPSTREAM_TAKEOVER" {
				t.Fatal(n, out.State)
			}
		} else if out.State != "reviewable" || out.Preserve.Effective.Priority != n {
			t.Fatal(n, out.State, out.Query)
		}
	}
	edit["priority"], edit["layer"] = json.Number("11"), json.Number("6")
	if w := ReviewWithdrawal(d, same, x.Domain, f, 0, &Withdrawal{Order: x}); w.State != "personal_order_in_use" || w.PermitWithdrawal(true, true, true, true, true) {
		t.Fatal(w.State)
	}
	edit["layer"] = 9
	edit["priority"], edit["owner"] = 20, "fake"
	if r := ReplayPublic(d, same, x.Domain, f, 0); !strings.Contains(r.State, "unsupported") {
		t.Fatal(r.State)
	}
}

func TestSubgroupSameResolverOrder(t *testing.T) {
	d, x := subgroupCase()
	cfg := asMap(d["business"])
	rule := asMap(asList(cfg["rules"])[0])
	for _, layer := range []int{2, 6, 9} {
		rule["layer"] = layer
		md := businessMode(t, cfg)
		doc := md.Intent.Doc
		general := asMap(doc["general"])
		general["business_parts"] = map[string]any{"downloads": "DIRECT"}
		general["disabled_rules"] = map[string]any{"apple-update": true, "win-update": true}
		doc["general"] = general
		m := reparseText(t, string(mustCompile(t, md).text))
		var ids []string
		for _, p := range m.dns.policy {
			for _, id := range strings.Split(strings.TrimPrefix(p.key, "rule-set:"), ",") {
				if id == x.Source {
					ids = append(ids, id)
				}
				for _, v := range m.inlineDNS[id] {
					if v == "+."+x.Domain {
						ids = append(ids, x.Owner)
					}
				}
			}
		}
		if len(ids) != 2 || (ids[0] == x.Source) != (layer == 9) {
			t.Fatal(layer, ids)
		}
		q := ReviewRoute(context.Background(), doc, x.Domain, false, func(string) []byte { return nil })
		if q.Partial != (layer != 2) || q.Business == nil {
			t.Fatal(layer, q)
		}
		src := map[string]string{x.Source: "+." + x.Domain}
		b := memoryFile(testIndex(t, doc, "b", src))
		r := ReviewPublicFiles(doc, [2]PublicFile{b, b}, x.Domain, PublicException{}, 0, false)
		if r.Query == nil || r.Query.After.Traffic.Source != ids[0] || r.Query.After.DNS.Source != ids[0] || r.Query.After.DNS.Target != "DIRECT" {
			t.Fatal(layer, ids, r.State, r.Query)
		}
	}
}

func TestSubgroupNoCollateral(t *testing.T) {
	d, x := subgroupCase()
	cfg := asMap(d["business"])
	first := asList(cfg["rules"])[0]
	peer := businessRule("other", "personal", "suffix", "cdn."+x.Domain, "DIRECT", "follow")
	peer["priority"] = 2
	cfg["rules"] = []any{first, peer}
	a := memoryFile(testIndex(t, d, "a", nil))
	sub := "media." + x.Domain
	for _, term := range []string{"+." + sub, sub} {
		b := memoryFile(testIndex(t, d, "b", map[string]string{x.Source: term}))
		move := x
		move.Domain = sub
		r := ReviewPublicPlan(d, [2]PublicFile{a, b}, sub, PublicException{}, move, 0, false)
		if r.State == "reviewable" || r.PermitPlan(true, true, true) {
			t.Fatal("collateral edit or exact witness", term, r)
		}
	}
}

func TestSubgroupEarlierParent(t *testing.T) {
	d, x := subgroupCase()
	cfg := asMap(d["business"])
	parent := asMap(asList(cfg["rules"])[0])
	parent["layer"] = 6
	for _, match := range []string{"exact", "suffix"} {
		child := businessRule("declared", "download", match, "child."+x.Domain, "LOW_COST", "follow")
		cfg["rules"] = []any{parent, child}
		if CheckBusiness(d) == nil {
			t.Fatal("reversed a broad earlier personal match", match)
		}
		child["domain"] = "child.adjacent.example"
		if err := CheckBusiness(d); err != nil {
			t.Fatal(match, err)
		}
	}
}
