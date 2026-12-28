// SPDX-License-Identifier: GPL-3.0-or-later
package compiler

import (
	"bytes"
	"io"
	"strings"
	"testing"
)

func TestPublicRebuildCut(t *testing.T) {
	d := publicDoc("balanced")
	rows := map[string]string{"ads_domain": "+.block.example\tad.example\tone.example\ttwo.example", "telegram_domain": "one.example"}
	b := testIndex(t, d, "b", rows)
	x := PublicException{Domain: "one.example", Source: "ads_domain", Owner: "telegram_domain"}
	r := ReviewPublic(d, testIndex(t, d, "a", map[string]string{"telegram_domain": "one.example"}), b, x.Domain, x)
	if r.Correction == nil || r.Correction.Form != "text" {
		t.Fatal(r.State, r.Correction)
	}
	f := memoryFile(b)
	v := PublicPreview{rel: "test", cut: *r.Correction, index: f}
	rec := &v.cut.record
	var expected, got bytes.Buffer
	if !v.WriteDerived(&expected) || !RebuildCut(f, rec, &got) || !bytes.Equal(got.Bytes(), expected.Bytes()) || strings.Contains(got.String(), x.Domain) {
		t.Fatal(got.String())
	}
	v.cut.Bytes = 0
	if v.WriteDerived(io.Discard) {
		t.Fatal("size bypass")
	}
	p := &PublicRecipe{Receipt: f.Receipt, Cuts: []PublicException{x}}
	if !ProveCuts(f, rec.Sum, p, map[string]*CutRecord{rec.Sum: rec}) {
		t.Fatal("proof")
	}
	for _, skips := range [][]uint32{nil, {0}, {1}, {2, 2}, {3}, {4}} {
		if RebuildCut(f, &CutRecord{Sum: rec.Sum, Skipped: skips}, io.Discard) {
			t.Fatal(skips)
		}
	}
	p.Receipt = strings.Repeat("0", 64)
	if ProveCuts(f, rec.Sum, p, nil) {
		t.Fatal("receipt mismatch")
	}
	b[len(b)-1] ^= 1
	if RebuildCut(f, rec, io.Discard) {
		t.Fatal("damaged evidence")
	}
}
