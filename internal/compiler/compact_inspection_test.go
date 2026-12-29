// SPDX-License-Identifier: GPL-3.0-or-later
package compiler

import (
	"encoding/json"
	"math/rand/v2"
	"strconv"
	"testing"
)

func TestSingleDomainMatchesFullIndex(t *testing.T) {
	rng := rand.New(rand.NewPCG(1, 33))
	for n := 0; n < 100; n++ {
		list := make([]domainMatcher, 0, 500)
		for j := 0; j < 500; j++ {
			name := strconv.Itoa(rng.IntN(151)) + ".a.example"
			if j%11 == 0 {
				name = "b.example"
			}
			list = append(list, domainMatcher{"sf"[rng.IntN(2)], name})
		}
		idx, limited := domainIndex(list)
		if limited {
			t.Fatal("fixture")
		}
		var scratch []uint32
		for _, name := range []string{"example", "a.example", "b.example", "12.a.example", "0.12.a.example", "badexample", "missing.invalid"} {
			for _, kind := range []byte{'f', 's'} {
				q := domainMatcher{kind, name}
				full := domainCovered(q, idx)
				want := 0
				if full {
					want = 1
				} else if kind == 's' {
					for s, bits := range idx {
						if s == q.v || childDomain(s, q.v) {
							want++
							if bits == suffixBit|exactBit {
								want++
							}
						}
					}
				}
				got, covered := scanSingleDomain(list, q, &scratch)
				if got != want || covered != full {
					t.Fatalf("indexed (%d,%t), scan (%d,%t)", want, full, got, covered)
				}
			}
		}
	}
}

func TestScalarEmissionIsByteExact(t *testing.T) {
	for _, s := range []string{"", "simple", "foo:bar", "<>&", "a\x00b\n", "x\u2028\u2029", "a\\b\"c", "中文", "\xff"} {
		reference, _ := json.Marshal(s)
		var e emitter
		e.item(2, s)
		if q(s) != string(reference) || e.b.String() != "  - "+string(reference)+"\n" {
			t.Error("quoted scalar mismatch")
		}
	}
}
