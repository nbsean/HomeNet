// SPDX-License-Identifier: GPL-3.0-or-later
//go:build linux

package compiler

import (
	"os"
	"path/filepath"
	"testing"
)

func openedProofs(t *testing.T, ab *[2]PublicFile) [2]string {
	t.Helper()
	var proof [2]string
	for i, f := range ab {
		data := make([]byte, f.Size)
		if _, err := f.Reader.ReadAt(data, 0); err != nil {
			t.Fatal(err)
		}
		proof[i] = sha256Hex(data)
		path := filepath.Join(t.TempDir(), "proof")
		if err := os.WriteFile(path, data, 0600); err != nil {
			t.Fatal(err)
		}
		file, err := os.Open(path)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { file.Close() })
		ab[i].Reader = file
	}
	return proof
}

// Exercise different page and suffix partitions. In particular, the
// predecessor has no download subgroup move or individual keeps.
func TestSealedIndependentSweeps(t *testing.T) {
	md, ab, _, items, move := mixedCase(t)
	doc := md.Intent.Doc
	initial := ReviewPublicBatch(doc, ab, "", items, move, 0, false)
	scope := mixedClaim(t, &initial)
	proof := openedProofs(t, &ab)
	a, b := ab[0], ab[1]
	for _, domain := range []string{"", items[0].Domain, items[1].Domain, items[2].Domain, move.Domain, "sibling." + move.Domain, "elsewhere.example"} {
		v := ProjectionComparison{Target: doc, File: a, Proof: proof[0], Domain: domain}
		got := v.replay(md, b, scope)
		if !got.DownloadPreview() || got.ScopeChanged || got.indexSum != proof[1] || got.Recipe().Key() != scope.Key() || v.Delta.State != "compared" || v.Delta.PermitPlan(true, true, true) {
			t.Fatal(domain, got.State, v.Delta.State)
		}
		for _, report := range []*PublicReport{&v.Before, &v.After} {
			index := report.Evidence[1]
			if !index.Complete || index.Read != index.Pages {
				t.Fatal("unexpected scan", index.Read, index.Pages)
			}
		}
		old := ReplayPublic(doc, [2]PublicFile{b, b}, domain, scope, 0)
		raw := ReplayPublic(doc, [2]PublicFile{a, a}, domain, nil, 0)
		if old.scope != got.scope || old.Checked != got.Checked || old.Preserve.Restored != got.Preserve.Restored || raw.Checked != v.After.Checked {
			t.Fatal("foreign partition", domain)
		}
		if domain != "" && (v.Delta.Query.Before != old.Query.Before || v.Delta.Query.After != raw.Query.After) {
			t.Fatal("not actual effective orders", domain)
		}
	}
	v := ProjectionComparison{Target: doc, File: a, Proof: proof[1]}
	if bad := v.replay(md, b, scope); bad.DownloadPreview() {
		t.Fatal("wrong predecessor proof")
	}
	v.Proof = proof[0]
	v.File = b
	if bad := v.replay(md, b, scope); bad.DownloadPreview() {
		t.Fatal("same receipt")
	}
}

// C has one more protected host. The target is B's actual rendering,
// including its own exact keeps, independent DNS and subgroup order.
func TestSealedRenewalEdge(t *testing.T) {
	md, ab, rows, items, move := mixedCase(t)
	d := md.Intent.Doc
	first := ReviewPublicBatch(d, ab, "", items, move, 0, false)
	fix := mixedClaim(t, &first)
	extra := PublicException{"second.msg.example", items[0].Source, items[0].Owner}
	rows[extra.Source] += "\t" + extra.Domain
	c, _ := downloadIndex(t, d, "c", "ip", rows)
	bc := [2]PublicFile{ab[1], c}
	proof := openedProofs(t, &bc)
	update := ReviewPublicUpdate(d, bc, "", append(items, extra), move, 0, false, fix)
	now := mixedClaim(t, &update)
	dest := PublicGeneration{ID: "previous", Seal: sha256Hex([]byte("bound")), Index: fix.Receipt, Proof: proof[0], Fix: fix.Key(), Effect: fix.Scope, Modified: true}
	b, c := bc[0], bc[1]
	pair := ProjectionComparison{Destination: &dest, Correction: fix, Target: d, File: b, Proof: dest.Proof}
	for _, name := range []string{"", extra.Domain, items[0].Domain, items[1].Domain, items[2].Domain, move.Domain, "other." + move.Domain} {
		pair.Domain = name
		active := pair.replay(md, c, now)
		if !active.DownloadPreview() || !pair.After.DownloadPreview() || pair.After.guarded.Key() != fix.Key() || pair.After.indexSum != dest.Proof || pair.Delta.State != "compared" {
			t.Fatal(name, active.State, pair.After.State)
		}
		for _, side := range []*PublicReport{&pair.Before, &pair.After} {
			if e := side.Evidence[1]; !e.Complete || e.Read != e.Pages {
				t.Fatal("unexpected scan", name, e)
			}
		}
		if name != "" {
			prev := ReplayPublic(d, [2]PublicFile{b, b}, name, fix, 0)
			curr := ReplayPublic(d, [2]PublicFile{c, c}, name, now, 0)
			if pair.Delta.Query.Before != curr.Query.After || pair.Delta.Query.After != prev.Query.After {
				t.Fatal("wrong endpoint", name)
			}
		}
	}
	distinct := [2]PublicFile{b, c}
	openedProofs(t, &distinct)
	if got, _ := dest.VerifyProjection(&pair, fix, md, distinct[0], skeleton(t), Env{}, "", func(*FrozenProjections) string {
		t.Fatal("reused a sweep on another file")
		return ""
	}); got != nil {
		t.Fatal("wrong handle")
	}
	pair.Correction = now
	if bad := pair.replay(md, c, now); bad.DownloadPreview() {
		t.Fatal("accepted C's recipe for B")
	}
	pair.Correction = fix
	pair.Proof = proof[1]
	if bad := pair.replay(md, c, now); bad.DownloadPreview() {
		t.Fatal("accepted C's proof for B")
	}
}
