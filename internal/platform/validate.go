// SPDX-License-Identifier: GPL-3.0-or-later
package platform

import (
	"regexp"
	"strings"
	"sync"
)

// LazyRegexp defers compilation of a constant pattern until its own path
// is used. The result is shared safely by concurrent readers.
func LazyRegexp(pattern string) func() *regexp.Regexp {
	return sync.OnceValue(func() *regexp.Regexp { return regexp.MustCompile(pattern) })
}

func decimal(c byte) bool { return '0' <= c && c <= '9' }

// ValidIdentifier accepts [a-z][a-z0-9_]* within the field's byte bound.
func ValidIdentifier(s string, maxLen int) bool {
	if len(s) == 0 || len(s) > maxLen || s[0] < 'a' || s[0] > 'z' {
		return false
	}
	for i := 1; i < len(s); i++ {
		c := s[i]
		if !decimal(c) && (c < 'a' || c > 'z') && c != '_' {
			return false
		}
	}
	return true
}

// ValidHex tests only the alphabet. The caller enforces its own length.
func ValidHex(s string, upper bool) bool {
	for i := 0; i < len(s); i++ {
		c := s[i]
		if !decimal(c) && (c < 'a' || c > 'f') && !(upper && 'A' <= c && c <= 'F') {
			return false
		}
	}
	return true
}

// ValidSHA256 checks the canonical lowercase spelling of a SHA-256 digest.
func ValidSHA256(s string) bool { return len(s) == 64 && ValidHex(s, false) }

// ValidUUID checks the textual form without imposing a version or variant.
func ValidUUID(s string) bool {
	return len(s) == 36 && s[8] == '-' && s[13] == '-' && s[18] == '-' && s[23] == '-' &&
		ValidHex(s[:8], true) && ValidHex(s[9:13], true) && ValidHex(s[14:18], true) &&
		ValidHex(s[19:23], true) && ValidHex(s[24:], true)
}

// ValidStampedID checks the historical task/generation shape. Dates are
// opaque digits here, including on old records.
func ValidStampedID(s, prefix string) bool {
	tail, ok := strings.CutPrefix(s, prefix)
	if !ok || len(tail) != 25 || tail[8] != 'T' || tail[15] != 'Z' || tail[16] != '-' {
		return false
	}
	for i := 0; i < 15; i++ {
		if i != 8 && !decimal(tail[i]) {
			return false
		}
	}
	return ValidHex(tail[17:], false)
}
