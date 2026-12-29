// SPDX-License-Identifier: GPL-3.0-or-later
package redact

import (
	"math/rand/v2"
	"strings"
	"testing"
)

// Keep the unoptimized rule order as a differential oracle.
func TestMarkerEquivalence(t *testing.T) {
	// Build synthetic markers without storing credential-shaped literals in the tree.
	parts := []string{
		"", "-", "_", "0\n", "é", "授权", "ſ", "K",
		"PRIVATE KEY", "-----BEGIN", "https://x", "tRoJAn:" + "//x",
		"token=synthetic", "public_key:foo", "nzp_0123456789",
		"github_pat_" + strings.Repeat("1234567890", 2),
		"ghp_" + strings.Repeat("1234567890", 2),
		"authorization: demo",
		strings.Join([]string{"429cc9e0", "5d35", "4e33", "9637", "3edcfc325eda"}, "-"),
		"bearer\tsample", "bearer\fword", "bearer\r\nword", "\\", "\"",
	}
	rng := rand.New(rand.NewPCG(3, 7))
	parts = append(parts, "2026-12-29T00:00:00Z", "2026-12-29T00:00:00Z token=x", "123:-----BEGIN", "TT:09.05-02", "auth-str:TZ")
	for i := 0; i < 100000; i++ {
		s := parts[i%len(parts)]
		if i%2 == 0 {
			s = parts[rng.IntN(len(parts))] + s + parts[rng.IntN(len(parts))]
		}
		if i%3 == 0 {
			b := []byte(s)
			if len(b) > 0 {
				b[rng.IntN(len(b))] = byte(rng.Uint32())
			}
			s = string(b)
		}
		if Sensitive(s) != sensitiveReference(s) || Redact(s) != redactReference(s) {
			t.Fatalf("differential mismatch %d", i)
		}
	}
}

func sensitiveReference(s string) bool {
	prepareRules()
	return reScheme.MatchString(s) || reR2.MatchString(s) || reR3.MatchString(s) ||
		reUUID.MatchString(s) || reNZPAny.MatchString(s) || reBegin.MatchString(s) || reBearSp.MatchString(s)
}

// Redact applies R1–R6 in order to a single field value. The rules are applied
// case-insensitively as required by §2.4.
func redactReference(s string) string {
	if s == "" {
		return s
	}
	prepareRules()
	// R1: a private key block redacts the whole value.
	if rePrivateKey.MatchString(s) || reBegin.MatchString(s) {
		return Redacted
	}
	// R2 / R3: URL and proxy-scheme URIs.
	s = reR2.ReplaceAllString(s, Redacted)
	s = reR3.ReplaceAllString(s, Redacted)
	// R4: secret-like field assignments keep the field, redact the value.
	s = reR4.ReplaceAllString(s, "${1}"+Redacted)
	// R5: GitHub / fine-grained PAT tokens and Authorization headers.
	s = reR5gh.ReplaceAllString(s, Redacted)
	s = reR5pat.ReplaceAllString(s, Redacted)
	s = reR5auth.ReplaceAllString(s, Redacted)
	s = reNZP.ReplaceAllString(s, Redacted)
	s = reBearer.ReplaceAllString(s, Redacted)
	// R6: any surviving UUID redacts the whole value.
	if reUUID.MatchString(s) {
		return Redacted
	}
	return s
}
