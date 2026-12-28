// SPDX-License-Identifier: GPL-3.0-or-later
package compiler

import (
	"bytes"
	"fmt"
	"strings"
	"testing"

	"github.com/nbsean/HomeNet/internal/business"
)

func TestPublicSingleLabelMask(t *testing.T) {
	d := publicDoc("balanced")
	index := func(rows map[string]string) PublicFile {
		return memoryFile(testIndex(t, d, "a", rows))
	}
	for _, rows := range []map[string]string{
		{"ads_domain": "a"},
		{"ads_domain": "+.a\ta"},
		{"ads_domain": "+.a\t+.z\tz"},
		{"ads_domain": "+.a", "sk_download": "+.a"},
		{"sk_download_extra": "+.a"},
		{"GEOSITE:paypal@cn": "+.a"},
	} {
		if RuleInputs(index(rows)) != nil {
			t.Fatal("invalid single-label predicate", rows)
		}
	}
	for _, name := range []string{"9", "1-2", "x.1-2", "bad_name", "Bad", "-bad", "bad-", strings.Repeat("x", 64)} {
		if RuleInputs(index(map[string]string{"ads_domain": "+." + name})) != nil {
			t.Fatal("invalid label", name)
		}
	}
	for _, id := range []string{"sk_download", "sk_download_extra", "sk_reject", "GEOSITE:paypal@cn"} {
		if _, ok := sourceInfo([]string{"S", id, indexPath(id), strings.Repeat("a", 64), "META", "1", strings.Repeat("b", 64)}); ok {
			t.Fatal("forged Meta role", id)
		}
	}
	f := index(map[string]string{"ads_domain": "+.a\t+." + strings.Repeat("x", 63), "telegram_domain": "+.a"})
	g, why := readIndex(f)
	if why != "" || RuleInputs(f) == nil || !g.point("deep.x.a") || g.suffixHits != g.bits["ads_domain"]|g.bits["telegram_domain"] {
		t.Fatal("missing public suffix mask", why)
	}
	for _, name := range []string{"a", "sample", "sample-2", strings.Repeat("x", 63)} {
		if business.CanonicalDomain(name) {
			t.Fatal("private domain relaxed")
		}
		files := [2]PublicFile{f, f}
		if r := ReviewPublicFiles(d, files, name, PublicException{}, 0, true); r.State != "invalid_query" {
			t.Fatal(r.State)
		}
		if r := ReviewPublicFiles(d, files, "", PublicException{name, "ads_domain", "telegram_domain"}, 0, false); r.State != "invalid_exception" {
			t.Fatal(r.State)
		}
	}
}

func TestPublicSingleLabelPages(t *testing.T) {
	var rows strings.Builder
	rows.WriteString("+.sample")
	for i := 0; i < 640; i++ {
		fmt.Fprintf(&rows, "\tx%04d.sample", i)
	}
	raw := testIndex(t, publicDoc("balanced"), "a", map[string]string{"ads_domain": rows.String()})
	g, why := readIndex(memoryFile(raw))
	if why != "" || len(g.blocks) < 2 || !g.point("x0639.sample") || g.suffixHits != g.bits["ads_domain"] {
		t.Fatal("cross-page suffix", why)
	}
	// Re-pin a directory whose second page starts inside the first page.
	var last string
	if !g.walk(0, func(row predicate) bool { last = row.key; return true }) {
		t.Fatal("first page")
	}
	next := g.blocks[1].first
	if len(last) != len(next) || last >= next {
		t.Fatal("fixture")
	}
	bad := bytes.Replace(raw, []byte("P\t"+next+"\t"), []byte("P\t"+last+"\t"), 1)
	if bytes.Equal(raw, bad) || RuleInputs(memoryFile(bad)) != nil {
		t.Fatal("overlapping pages")
	}
	raw[len(raw)-2] ^= 1
	if RuleInputs(memoryFile(raw)) != nil {
		t.Fatal("corrupt final page")
	}
}

func TestPublicSingleLabelEffects(t *testing.T) {
	d := publicDoc("balanced")
	x := PublicException{"pay.sample", "ads_domain", "telegram_domain"}
	a := testIndex(t, d, "a", map[string]string{x.Owner: x.Domain})
	b := testIndex(t, d, "b", map[string]string{x.Owner: x.Domain, x.Source: "+.sample"})
	for _, name := range []string{"pay.sample", "deep.sibling.sample", "pay.notsample", "sample.example"} {
		r := ReviewPublic(d, a, b, name, PublicException{})
		if r.State != "blocked" || r.Query == nil || !r.Evidence[1].Complete {
			t.Fatal("review", r.State)
		}
		want := strings.HasSuffix(name, ".sample")
		h := r.Query.After
		if (h.Traffic.Source == x.Source) != want || (h.DNS.Source == x.Source) != want {
			t.Fatal(name, h)
		}
		root, branch := false, false
		for _, c := range r.Changes {
			if c.Trial != "" {
				t.Fatal("exact trial for broad suffix")
			}
			if c.Domain == "sample" {
				root = c.After.Traffic.Target == "REJECT" && c.After.DNS.Target == "BLOCK"
			}
			if c.Example && strings.HasSuffix(c.Domain, ".sample") {
				branch = true
			}
		}
		if !root || !branch {
			t.Fatal("missing root or sibling")
		}
	}
	r := ReviewPublic(d, a, b, x.Domain, x)
	if r.State != "blocked" || r.Correction == nil || r.Correction.Form != "suffix_coverage" {
		t.Fatal("suffix bypass", r.State, r.Correction)
	}
	z := testIndex(t, d, "c", map[string]string{"private_domain": "+.local"})
	r = ReviewPublic(d, z, z, "pay.local", PublicException{})
	if r.Query == nil || r.Query.After.DNS.Target != "SYSTEM" || r.Query.After.Traffic.Source != "private_domain" {
		t.Fatal("system DNS", r.State)
	}
}

func TestPublicSingleLabelWithdrawal(t *testing.T) {
	d := publicDoc("balanced")
	x := PublicException{"pay.example", "ads_domain", "telegram_domain"}
	a := testIndex(t, d, "a", map[string]string{x.Owner: x.Domain})
	b := testIndex(t, d, "b", map[string]string{x.Source: "+.sample\tpay.example", x.Owner: x.Domain})
	r := ReviewPublic(d, a, b, x.Domain, x)
	if r.State != "reviewable" || r.Correction == nil || r.Correction.Form != "text" {
		t.Fatal(r.State, r.Correction)
	}
	f := memoryFile(b)
	var buf bytes.Buffer
	if !RebuildCut(f, &r.Correction.record, &buf) || buf.String() != "+.sample\n" {
		t.Fatal("retained suffix", buf.String())
	}
	files := [2]PublicFile{f, f}
	p := r.Recipe()
	bad := PublicException{"sample", x.Source, x.Owner}
	if q := ReviewWithdrawal(d, files, "", p, 0, &Withdrawal{Cuts: []PublicException{bad}}); q.State != "invalid_withdrawal" {
		t.Fatal("unrelated root", q.State)
	}
	w := &Withdrawal{Cuts: []PublicException{x}}
	q := ReviewWithdrawal(d, files, x.Domain, p, 0, w)
	if q.State != "reviewable" || q.Query == nil || q.Query.After.Traffic.Target != "REJECT" || q.Query.After.DNS.Target != "BLOCK" {
		t.Fatal("restore ad", q.State)
	}
	u := ReviewWithdrawal(d, files, "child.sample", p, 0, w)
	if u.State != "reviewable" || u.Query == nil || u.Query.Before != u.Query.After || u.Query.After.DNS.Target != "BLOCK" {
		t.Fatal("suffix must remain blocked", u.State)
	}
}
