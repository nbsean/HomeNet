// SPDX-License-Identifier: GPL-3.0-or-later
package vault

import (
	"math/rand/v2"
	"regexp"
	"strings"
	"testing"

	"github.com/nbsean/HomeNet/internal/platform"
)

func TestASCIIEquivalence(t *testing.T) {
	for _, tc := range []struct {
		name, pattern, seed string
		check               func(string) bool
	}{
		{"ref", `^[a-z][a-z0-9_]{0,31}$`, "a" + strings.Repeat("0_", 15) + "z", ValidRef},
		{"id", `^[a-z][a-z0-9_]{0,15}$`, "a9c0123456_abcde", func(s string) bool { return platform.ValidIdentifier(s, 16) }},
		{"public", `^[A-Za-z0-9_-]{43}$`, strings.Repeat("A_2-", 10) + "xyz", validPublicKey},
		{"short", `^([0-9a-fA-F]{2}){0,8}$`, "00ABcdEF56789abc", validShortID},
		{"token", `^nzp_[A-Za-z0-9_-]{16,256}$`, "nzp_" + strings.Repeat("A-2_", 64), func(s string) bool { return ValidPAT([]byte(s)) }},
		{"uuid", `^[0-9a-fA-F]{8}-([0-9a-fA-F]{4}-){3}[0-9a-fA-F]{12}$`, strings.Join([]string{"F0abcd01", "a8af", "0B13", "5fF8", "00aa22334455"}, "-"), validUUID},
		{"digest", `^[0-9a-f]{64}$`, strings.Repeat("a02f", 16), platform.ValidSHA256},
		{"task", `^t-[0-9]{8}T[0-9]{6}Z-[0-9a-f]{8}$`, "t-20260000T999999Z-1abcd000", func(s string) bool { return platform.ValidStampedID(s, "t-") }},
		{"generation", `^g4-[0-9]{8}T[0-9]{6}Z-[0-9a-f]{8}$`, "g4-20261229T092234Z-012345af", func(s string) bool { return platform.ValidStampedID(s, "g4-") }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			re := regexp.MustCompile(tc.pattern)
			if !tc.check(tc.seed) || testing.AllocsPerRun(1000, func() { tc.check(tc.seed) }) != 0 {
				t.Fatal("positive case or allocation regression")
			}
			rng := rand.New(rand.NewPCG(42, 1))
			for i := 0; i < 100000; i++ {
				b := []byte(tc.seed)
				switch i % 5 {
				case 0:
					b = b[:rng.IntN(len(b)+1)]
				case 1:
					b = append(b, byte(i))
				case 2:
					b[rng.IntN(len(b))] = byte(rng.Uint32())
				case 3:
					for j := range b {
						b[j] = byte(rng.Uint32())
					}
				case 4:
					b[rng.IntN(len(b))] = "0Af9_-\n"[rng.IntN(7)]
				}
				s := string(b)
				if tc.check(s) != re.MatchString(s) {
					t.Fatalf("differential mismatch %d", i)
				}
			}
		})
	}
}
