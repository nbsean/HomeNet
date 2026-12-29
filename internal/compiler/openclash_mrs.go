// SPDX-License-Identifier: GPL-3.0-or-later
package compiler

import (
	"strings"

	"github.com/nbsean/HomeNet/internal/policy"
)

const cnMRS = "oc-cn-domain"

// OpenClash 0.48.002 yml_change.sh:749-776 owns this one pair. Its
// blacklist appends the selector, rule mode prepends the real-IP rule.
// Neither the generated source nor a whitelist can supply this pair.
func checkCNFilter(root *policy.BoundedNode, live bool) (injected, valid bool) {
	p := get(get(root, "rule-providers"), cnMRS)
	d := get(root, "dns")
	f := get(d, "fake-ip-filter")
	found := false
	if f != nil {
		if f.Kind != policy.YSeq {
			return false, false
		}
		for i, item := range f.Items() {
			if item.Kind != policy.YScalar {
				return false, false
			}
			v := scalar(item)
			if v != "rule-set:"+cnMRS && !strings.HasPrefix(v, "RULE-SET,"+cnMRS+",") {
				continue
			}
			if found || p == nil {
				return false, false
			}
			mode := get(d, "fake-ip-filter-mode")
			switch {
			case mode == nil || scalar(mode) == "blacklist":
				found = i == len(f.Items())-1 && v == "rule-set:"+cnMRS
			case scalar(mode) == "rule":
				found = i == 0 && v == "RULE-SET,"+cnMRS+",real-ip"
			}
			if !found {
				return false, false
			}
		}
	}
	if p == nil {
		return false, true
	}
	if !live || !found || scalar(get(d, "enhanced-mode")) != "fake-ip" || len(p.Keys()) != 6 {
		return false, false
	}
	for _, attr := range [...]struct{ key, value string }{
		{"type", "http"}, {"behavior", "domain"}, {"format", "mrs"}, {"interval", "43200"},
		{"path", "./rule_provider/oc-cn-domain.mrs"},
		{"url", "https://raw.githubusercontent.com/MetaCubeX/meta-rules-dat/meta/geo/geosite/cn.mrs"},
	} {
		if scalar(get(p, attr.key)) != attr.value {
			return false, false
		}
	}
	return true, true
}

// Recognize only the verified runtime filter. It gives no authority to
// reference the provider in a traffic rule or a resolver policy.
func (m *model) runtimeProviders(root *policy.BoundedNode, live bool) bool {
	injected, ok := checkCNFilter(root, live)
	if injected && ok {
		delete(m.ruleShapes, cnMRS)
		delete(m.ruleSets, cnMRS)
	}
	return ok
}
