// SPDX-License-Identifier: GPL-3.0-or-later
package surface

import (
	"net/netip"
	"strconv"
	"strings"

	"github.com/nbsean/HomeNet/internal/business"
)

type customPath struct {
	kind, value, target, dns string
	index, tier              int
	independent, noResolve   bool
	prefix                   netip.Prefix
	lo, hi                   int
}

// Schema 5 always uses compiler.customTier's layered order. Retain the
// original one-based row number, including gaps left by disabled entries.
func customPaths(doc map[string]any, res business.Resources) []customPath {
	rows, _ := doc["custom_rules"].([]any)
	var paths []customPath
	for i, raw := range rows {
		r := raw.(map[string]any)
		if r["disabled"] == true {
			continue
		}
		p := customPath{kind: r["type"].(string), value: r["value"].(string),
			target: r["target"].(string), index: i + 1, noResolve: r["no_resolve"] == true}
		switch {
		case r["priority"] == "force":
			p.tier = 0
		case r["priority"] == "extra" || r["late"] == true:
			p.tier = 2
		default:
			p.tier = 1
		}
		switch p.kind {
		case "DOMAIN-KEYWORD":
			p.value = strings.ToLower(p.value)
		case "IP-CIDR", "IP-CIDR6":
			p.prefix, _ = netip.ParsePrefix(p.value)
		case "DST-PORT":
			lo, hi, ranged := strings.Cut(p.value, "-")
			p.lo, _ = strconv.Atoi(lo)
			p.hi = p.lo
			if ranged {
				p.hi, _ = strconv.Atoi(hi)
			}
		}
		if res[p.target].Reject {
			p.target = "REJECT"
		} else if p.target == "CHINA" {
			p.target = "DIRECT_FIRST" // both select DIRECT or PROXY
		}
		if p.target != "REJECT" && (p.kind == "DOMAIN" || p.kind == "DOMAIN-SUFFIX") {
			p.dns, p.independent = r["dns_target"].(string)
			if !p.independent {
				p.dns = p.target
				if p.dns == "DIRECT_FIRST" {
					p.dns = "DIRECT"
				}
			}
		}
		paths = append(paths, p)
	}
	return paths
}

// Resolve only locally established overlaps. A suffix probe denotes its
// descendants, the root itself is checked as a separate exact probe. For
// opaque providers compare the same binding without guessing its contents.
func firstCustomPath(paths []customPath, probe customPath) customPath {
	var first customPath
	for _, p := range paths {
		if first.index != 0 && p.tier >= first.tier {
			continue
		}
		match := p.kind == probe.kind && p.value == probe.value
		switch probe.kind {
		case "DOMAIN", "DOMAIN-SUFFIX":
			switch p.kind {
			case "DOMAIN-SUFFIX":
				match = probe.value == p.value || strings.HasSuffix(probe.value, "."+p.value)
			case "DOMAIN-KEYWORD":
				match = strings.Contains(probe.value, p.value)
			}
		case "DOMAIN-KEYWORD":
			match = p.kind == probe.kind && strings.Contains(probe.value, p.value)
		case "IP-CIDR", "IP-CIDR6":
			match = p.kind == probe.kind && p.prefix.Contains(probe.prefix.Addr())
		case "DST-PORT":
			match = p.kind == probe.kind && p.lo <= probe.lo && probe.lo <= p.hi
		}
		if match {
			first = p
		}
	}
	return first
}

// Prefixes are masked by intent validation. The first address after each
// range is also a boundary: a narrower first rule may hide the start.
func afterCustomPrefix(p netip.Prefix) netip.Addr {
	ip := p.Addr()
	last := ip.As16()
	for bit := 0; bit < ip.BitLen()-p.Bits(); bit++ {
		last[15-bit/8] |= 1 << (bit % 8)
	}
	if ip.Is4() {
		return netip.AddrFrom4([4]byte(last[12:])).Next()
	}
	return netip.AddrFrom16(last).Next()
}

// Check both sets of boundaries: a newly inserted child may supersede a
// saved suffix even when its root and all other descendants are unchanged.
// Pure additions outside any prior custom scope have no previous path here.
func checkCustomPaths(saved, draft map[string]any, prev, next business.Resources, result *business.ReviewResult) {
	before := customPaths(saved, prev)
	if len(before) == 0 {
		return
	}
	after := customPaths(draft, next)
	rows := make([]business.Issue, before[len(before)-1].index)
	seen := map[[2]int]bool{}
	check := func(probe customPath) {
		a := firstCustomPath(before, probe)
		if a.index == 0 {
			return
		}
		b := firstCustomPath(after, probe)
		pair := [2]int{a.index, b.index}
		if seen[pair] || rows[a.index-1].Code == "PERMISSION_EXPANDED" {
			return
		}
		seen[pair] = true
		by := b.target
		expanded := business.Expands(prev, next, a.target, b.target)
		changed := business.SelectionChanged(prev, next, a.target, b.target) ||
			a.tier != b.tier || a.noResolve != b.noResolve
		if b.index == 0 {
			// Releasing an explicit DNS binding loses its protection too.
			expanded = expanded || a.independent
		} else if b.dns != "" && !expanded {
			expanded = business.Expands(prev, next, a.dns, b.dns)
			if expanded || !changed && (a.independent != b.independent || business.SelectionChanged(prev, next, a.dns, b.dns)) {
				by, changed = b.dns, true
			}
		}
		if !expanded && !changed {
			return
		}
		code := "DEFAULT_SELECTION_CHANGED"
		if expanded {
			result.RequiresPermission = true
			code = "PERMISSION_EXPANDED"
		}
		// One finding per saved row. Never put private predicates in RPC output.
		rows[a.index-1] = business.Issue{Code: code, Severity: "review", Target: "custom:#" + strconv.Itoa(a.index), By: by}
	}
	for _, paths := range [][]customPath{before, after} {
		for _, probe := range paths {
			check(probe)
			switch probe.kind {
			case "DOMAIN-SUFFIX":
				probe.kind = "DOMAIN"
				check(probe)
			case "IP-CIDR", "IP-CIDR6":
				if ip := afterCustomPrefix(probe.prefix); ip.IsValid() {
					probe.prefix = netip.PrefixFrom(ip, ip.BitLen())
					check(probe)
				}
			case "DST-PORT":
				probe.lo = probe.hi + 1
				check(probe)
			}
		}
	}
	for _, issue := range rows {
		if issue.Code != "" {
			result.Issues = append(result.Issues, issue)
		}
	}
}
