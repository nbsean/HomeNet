// SPDX-License-Identifier: GPL-3.0-or-later
//go:build linux

package platform

import "strings"

// Each of the 16 generation roots has a single receipt, two independent
// ad cuts and one full projection per download source. A rename to a
// recovery marker consumes the same slot.
const RuleTicketLimit = 16 * (1 + 2 + 2)

type ProjectionSlots struct{ ads, main, extra int }

func (s *ProjectionSlots) Add(source string) bool {
	switch source {
	case "ads_domain":
		s.ads++
		return s.ads <= 2
	case "sk_download":
		s.main++
		return s.main <= 1
	case "sk_download_extra":
		s.extra++
		return s.extra <= 1
	}
	return false
}

// Ads use their cut digest. A download stamp also names the exact source,
// including when two sources happen to project identical bytes.
func ProjectionKey(source, digest string) string {
	if !proofName(digest) {
		return ""
	}
	switch source {
	case "ads_domain":
		return digest
	case "sk_download", "sk_download_extra":
		return source + "-local-" + digest
	}
	return ""
}

func ParseProjectionKey(key string) (source, digest string) {
	if proofName(key) {
		return "ads_domain", key
	}
	src, sum, ok := strings.Cut(key, "-local-")
	if !ok || src == "ads_domain" || key != ProjectionKey(src, sum) {
		return "", ""
	}
	return src, sum
}

func ProjectionName(key string) string {
	src, _ := ParseProjectionKey(key)
	if src == "" {
		return ""
	}
	if src == "ads_domain" {
		return "ads_domain-cut-" + key + ".txt"
	}
	return key + ".txt"
}

func ProjectionLeaf(name string) (source, digest string) {
	key := strings.TrimSuffix(strings.TrimPrefix(name, "ads_domain-cut-"), ".txt")
	if name == "" || ProjectionName(key) != name {
		return "", ""
	}
	return ParseProjectionKey(key)
}
