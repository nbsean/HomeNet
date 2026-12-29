// SPDX-License-Identifier: GPL-3.0-or-later
package compiler

import "strings"

const inlinePrefix = "hn-dns-"

// DNS overrides come from validated intent only, never from a resolver URL
// or the generated YAML. Keep the first occurrence in routing priority order.
func customDNS(doc map[string]any) map[string]string {
	var via map[string]string
	rules := asList(doc["custom_rules"])
	for _, x := range rules {
		r := asMap(x)
		if r["disabled"] != true && r["dns_target"] != nil {
			via = map[string]string{}
			break
		}
	}
	if via == nil {
		return nil
	}
	seen := map[string]bool{}
	for _, tier := range []uint8{segCustom, segNormal, segExtra} {
		for _, x := range rules {
			r := asMap(x)
			if r["disabled"] == true || customTier(r, true) != tier {
				continue
			}
			line := customRule(r)
			if !seen[line] && r["dns_target"] != nil {
				via[line] = resolveRuleTarget(asStr(r["dns_target"]))
			}
			seen[line] = true
		}
	}
	return via
}

// Use ordered domain providers throughout. Mixing a domain trie with provider
// policies can let a more specific suffix outrank an earlier service choice.
// Inline entries need neither a download nor a persistent provider cache.
func layerDNS(m *model, compact bool) (dnsModel, map[string][]string) {
	d := baseDNS()
	payloads := map[string][]string{}
	seen := map[string]bool{}
	last, group := "", ""
	var joined strings.Builder
	extend := func(key string) {
		current := &d.policy[len(d.policy)-1].key
		if joined.Len() == 0 {
			joined.WriteString(*current)
		}
		joined.WriteByte(',')
		joined.WriteString(key)
		*current = joined.String()
	}
	// A DNS run may contain both MRS and inline providers. Fold only
	// adjacent equal resolvers, never across a different policy.
	prefix := inlinePrefix
	var literals map[string]bool
	if compact {
		prefix += "b"
		literals = make(map[string]bool, min(len(m.rules), 512))
	}

	for i, r := range m.rules {
		kind, key, target, ok := ruleFields(r)
		if !ok || target == "REJECT" && m.dnsVia[r] != blockedResolver {
			continue
		}
		if via := m.dnsVia[r]; via != "" {
			// An explicit refusal also covers direct resolver lookups.
			// Never let the direct-nameserver shortcut bypass the blocker.
			if via == blockedResolver || dnsDirectFirst(target) && !dnsDirectFirst(via) {
				d.followDirect = true
			}
			target = via
		}
		if compact && dnsDirectFirst(target) {
			target = "DIRECT"
		}
		if compact && last != target && (kind == "DOMAIN" || kind == "DOMAIN-SUFFIX") {
			group = ""
		}
		switch kind {
		case "RULE-SET":
			if !m.domainPolicy(key) || seen[key] {
				continue
			}
			seen[key] = true
			// A later literal must not join an inline provider on the
			// other side of this source, even for the same resolver.
			group = ""
			if !compact && last == target && len(d.policy) > 0 && !strings.HasPrefix(d.policy[len(d.policy)-1].key, "rule-set:"+inlinePrefix) {
				extend(key)
				continue
			}
		case "DOMAIN", "DOMAIN-SUFFIX":
			if kind == "DOMAIN-SUFFIX" {
				key = "+." + key
			}
			if compact {
				if literals[key] {
					continue
				}
				literals[key] = true
			}
			if group != "" && last == target {
				payloads[group] = append(payloads[group], key)
				continue
			}
			group = prefix + itoa(i)
			payloads[group] = []string{key}
			key = group
		default:
			continue
		}
		if compact && last == target {
			extend(key)
			continue
		}
		last = target
		joined.Reset()
		d.addSet(key, last)
	}
	return d, payloads
}
