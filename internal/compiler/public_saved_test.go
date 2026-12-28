// SPDX-License-Identifier: GPL-3.0-or-later
package compiler

import (
	"fmt"
	"io"
	"reflect"
	"strings"
	"testing"

	"github.com/nbsean/HomeNet/tests/indexfixture"
)

type countedIndex struct {
	io.ReaderAt
	payloadReads int
}

func (r *countedIndex) ReadAt(dst []byte, off int64) (int, error) {
	if off > 0 {
		r.payloadReads++
	}
	return r.ReaderAt.ReadAt(dst, off)
}

func savedTerms(n int) string {
	a := make([]string, n)
	for i := range a {
		a[i] = fmt.Sprintf("block%06d.example", i)
	}
	return strings.Join(a, "\t")
}

func TestPublicSavedOneAuthenticatedStream(t *testing.T) {
	before, after := publicDoc("balanced"), publicDoc("balanced")
	after["service_routes"] = map[string]any{"telegram": "LOW_COST"}
	asMap(after["business"])["rules"] = []any{map[string]any{"id": "voice", "owner": "calls", "kind": "personal", "enabled": true, "domain": "talk.example", "match": "suffix", "exit": "PROXY", "dns": "DIRECT"}}
	raw := testIndex(t, before, "a", map[string]string{"ads_domain": savedTerms(12000), "telegram_domain": "+.msg.example"})
	f := memoryFile(raw)
	docs := [2]map[string]any{before, after}
	pair := [2]PublicFile{f, f}
	counter := &countedIndex{ReaderAt: f.Reader}
	f.Reader = counter
	for _, name := range []string{"", "alt.msg.example", "child.talk.example", "block011999.example"} {
		counter.payloadReads = 0
		l, r, d := CompareSaved(docs, f, nil, name, 0)
		if l.State != "reviewable" || r.State != "reviewable" || d.State != "compared" || d.fileBinding != "" || d.authorized {
			t.Fatal(l.State, r.State, d.State)
		}
		ev := d.Evidence[0]
		if ev.Pages < 10 || !ev.Complete || !d.Evidence[1].Complete || counter.payloadReads != ev.Read || name == "" && ev.Read != ev.Pages {
			t.Fatal("expected one full pass", counter.payloadReads, ev.Read, ev.Pages)
		}
		if l.fileBinding != l.binding(before, f.Receipt) || r.fileBinding != r.binding(after, f.Receipt) {
			t.Fatal("private binding lost")
		}
		for i, report := range []*PublicReport{&l, &r} {
			ref := ReplayPublic(docs[i], pair, "", nil, 0)
			if report.Checked != ref.Checked || report.scope != ref.scope {
				t.Fatal("local predicates crossed endpoints")
			}
		}
		ref := CompareHistory(docs, pair, [2]*PublicRecipe{}, name, 0)
		if !reflect.DeepEqual(d.Query, ref.Query) || !reflect.DeepEqual(d.Changes, ref.Changes) || d.Checked != ref.Checked || d.Permission != ref.Permission {
			t.Fatal("different policy comparison", name, d.Query, ref.Query)
		}
	}
	// Matching directory, different bytes in the last page. A point answer
	// and an earlier successful request cannot establish an execution proof.
	raw[len(raw)-2] ^= 1
	_, r, d := CompareSaved(docs, f, nil, "first.example", 0)
	if r.State != "integrity" || r.Query != nil || r.fileBinding != "" || d.State == "compared" {
		t.Fatal("accepted damaged tail", r.State)
	}
	other := memoryFile(append([]byte(nil), raw...))
	raw[len(raw)-2] ^= 1
	if out := ReplayPublic(before, [2]PublicFile{f, other}, "", nil, 0); out.State != "integrity" {
		t.Fatal("distinct input skipped", out.State)
	}
}

func BenchmarkPublicSaved(b *testing.B) {
	before, after := publicDoc("balanced"), publicDoc("balanced")
	after["service_routes"] = map[string]any{"telegram": "LOW_COST"}
	o, _ := publicSequence(before)
	paths := map[string]string{}
	for id := range o.active {
		paths[id] = indexPath(id)
	}
	f := memoryFile(indexfixture.Build(paths, map[string]string{"ads_domain": savedTerms(100000), "telegram_domain": "+.msg.example"}, "a", PublicCatalog))
	pair := [2]PublicFile{f, f}
	docs := [2]map[string]any{before, after}
	for _, name := range []string{"separate", "shared"} {
		b.Run(name, func(b *testing.B) {
			b.ReportAllocs()
			for b.Loop() {
				var l, r, d PublicReport
				if name == "shared" {
					l, r, d = CompareSaved(docs, f, nil, "a.msg.example", 0)
				} else {
					l = ReplayPublic(before, pair, "", nil, 0)
					r = ReplayPublic(after, pair, "a.msg.example", nil, 0)
					d = CompareHistory(docs, pair, [2]*PublicRecipe{}, "a.msg.example", 0)
				}
				if l.State != "reviewable" || r.State != "reviewable" || d.State != "compared" || d.Query.After.DNS.Target != "LOW_COST" {
					b.Fatal(l.State, r.State, d.State)
				}
			}
		})
	}
}

func TestPublicSavedSamePoolDifferentPath(t *testing.T) {
	docs := [2]map[string]any{publicDoc("balanced"), publicDoc("balanced")}
	for i, d := range docs {
		d["service_routes"] = map[string]any{"telegram": "pool:main"}
		asMap(d["self_pools"].([]any)[0])["members"] = []any{[]string{"hk1", "us1"}[i]}
	}
	f := memoryFile(testIndex(t, docs[0], "a", map[string]string{"telegram_domain": "chat.example"}))
	l, r, d := CompareSaved(docs, f, nil, "chat.example", 0)
	left, right := d.PriorPaths["pool:main"], d.Paths["pool:main"]
	if l.State != "reviewable" || r.State != "reviewable" || left.Path == nil || right.Path == nil || left.Path.Landing == right.Path.Landing || left.Path.Front == right.Path.Front {
		t.Fatal(l.State, r.State, d.State, left, right)
	}
	if !d.Permission || d.Query.Before.DNS.Target != "pool:main" || d.Query.After.DNS.Target != "pool:main" {
		t.Fatal(d.Query)
	}
	_, _, page := CompareSaved(docs, f, nil, "", 0)
	if page.Query != nil || len(page.Changes) == 0 || !samePath(page.PriorPaths["pool:main"], left) || !samePath(page.Paths["pool:main"], right) {
		t.Fatal("saved review missing actual path evidence")
	}
	docs[0] = docs[1]
	_, _, d = CompareSaved(docs, f, nil, "chat.example", 0)
	if d.PriorPaths != nil || len(d.Paths) != 1 {
		t.Fatal("duplicated identical paths")
	}
}
