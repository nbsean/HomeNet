// SPDX-License-Identifier: GPL-3.0-or-later

package compiler

import (
	"slices"
	"strings"

	"github.com/nbsean/HomeNet/internal/intent"
	"github.com/nbsean/HomeNet/internal/policy"
)

type adFront struct {
	ID       string   `json:"id"`
	Label    string   `json:"label"`
	Members  []string `json:"members"`
	Fallback string   `json:"fallback"`
}

// Check every edge even when the first usable exit is a built-in. A cycle
// or a missing tail cannot be converted to a generic proxy implicitly.
func (a *adoptCtx) validEdges() bool {
	visited := map[string]bool{}
	var walk func(string) bool
	walk = func(name string) bool {
		if done, ok := visited[name]; ok {
			return done
		}
		g := a.groups[name]
		if g == nil {
			_, ok := a.direct[name]
			return ok || name == "DIRECT" || name == "REJECT" || name == "REJECT-DROP" || name == "PASS"
		}
		visited[name] = false
		use, ok := strList(get(g, "use"))
		if !ok {
			return false
		}
		for _, p := range use {
			if get(get(a.root, "proxy-providers"), p) == nil {
				return false
			}
		}
		members, ok := strList(get(g, "proxies"))
		if !ok {
			return false
		}
		for _, n := range members {
			if !walk(n) {
				return false
			}
		}
		visited[name] = true
		return true
	}
	for _, n := range a.order {
		if !walk(n) {
			return false
		}
	}
	return true
}

func (a *adoptCtx) hasSmart() bool {
	for _, g := range a.groups {
		if scalar(get(g, "type")) == "smart" {
			return true
		}
	}
	return false
}

func (a *adoptCtx) members(name string) []string {
	m, _ := strList(get(a.groups[name], "proxies"))
	return m
}

// Only follow MATCH through the exact two-way catch-all selector. No
// group ordering or choice currently pinned on the device is consulted.
func (a *adoptCtx) inlineRoot() string {
	if rules := get(a.root, "rules"); rules != nil && len(rules.Items()) > 0 {
		last := scalar(rules.Items()[len(rules.Items())-1])
		if name, ok := strings.CutPrefix(last, "MATCH,"); ok {
			if scalar(get(a.groups[name], "type")) == "fallback" {
				return name
			}
			if m := a.members(name); len(m) == 2 && m[1] == "DIRECT" {
				return m[0]
			}
		}
	}
	return gProxies
}

// Normalize private parsed nodes only. The confirmation still covers the
// original bytes. Conflicting evidence, duplicate names or an unresolved
// business leave the graph unmodified for the strict verifier to refuse.
func (a *adoptCtx) inlineAliases() {
	rules, ok := strList(get(a.root, "rules"))
	if !ok || len(rules) == 0 || len(rules) > intent.MaxRules || len(a.order) > maxGroups {
		return
	}
	root := a.inlineRoot()
	candidates := map[string]string{gProxies: root}
	for _, line := range rules {
		kind, tail, _ := strings.Cut(line, ",")
		key, tail, _ := strings.Cut(tail, ",")
		target, _, _ := strings.Cut(tail, ",")
		switch kind {
		case "MATCH":
			if key != root {
				candidates[gNoMatch] = key
			}
			continue
		case "RULE-SET":
			key = a.builtin[key]
		case "GEOSITE":
		default:
			continue
		}
		var role string
		switch strings.ToLower(key) {
		case "openai", "anthropic":
			role = gAI
		case "paypal":
			role = gHQ
		case "netflix":
			role = gNetflix
		case "youtube":
			role = gYouTube
		default:
			continue
		}
		if a.groups[role] != nil || a.groups[target] == nil {
			continue
		}
		if prev := candidates[role]; prev != "" && prev != target {
			return
		}
		candidates[role] = target
	}
	if a.groups[gCost] == nil {
		for n, g := range a.groups {
			if m := a.members(n); len(m) == 2 && m[1] == root && scalar(get(g, "type")) == "fallback" {
				if candidates[gCost] != "" {
					return
				}
				candidates[gCost] = n
			}
		}
	}
	alias := map[string]string{}
	for role, name := range candidates {
		if role == name {
			continue
		}
		if a.groups[role] != nil || a.groups[name] == nil || alias[name] != "" || businessTarget(name) != "" {
			return
		}
		alias[name] = role
	}
	if len(alias) == 0 {
		return
	}
	px, _ := seqOrEmpty(get(a.root, "proxies"))
	for _, node := range px {
		if a.groups[scalar(get(node, "name"))] != nil {
			return
		}
	}
	// An originally missing reference must never be satisfied by a new
	// canonical name. Check the entire graph before changing any edge.
	for _, g := range a.groups {
		members, _ := strList(get(g, "proxies"))
		for _, m := range members {
			if candidates[m] != "" && candidates[m] != m {
				return
			}
		}
	}
	for i, line := range rules {
		parts := strings.Split(line, ",")
		k := 2
		if parts[0] == "MATCH" {
			k = 1
		}
		if len(parts) <= k {
			continue
		}
		name := parts[k]
		if candidates[name] != "" && candidates[name] != name {
			return
		}
		if role := alias[name]; role != "" {
			parts[k] = role
			rules[i] = strings.Join(parts, ",")
		}
	}
	for i, n := range a.order {
		g := a.groups[n]
		if role := alias[n]; role != "" {
			a.order[i], a.groups[role] = role, g
			delete(a.groups, n)
		}
		if m := get(g, "proxies"); m != nil {
			for _, edge := range m.Items() {
				if role := alias[scalar(edge)]; role != "" {
					edge.Value = role
				}
			}
		}
	}
	for i, node := range get(a.root, "rules").Items() {
		node.Value = rules[i]
	}
}

// The Smart overlay affects every url-test group. Import it only when
// the entire source agrees with that rewrite, including the model flag.
func inlineType(g *policy.BoundedNode, smart bool) string {
	t := scalar(get(g, "type"))
	if smart {
		switch t {
		case "smart":
			return "url-test"
		case "url-test":
			return ""
		}
	}
	return t
}

// A reject-first regional exit targeted by rules is independent from
// the relay dialer. Only accept the exact filters and provider ownership
// supported by v5. inlineGraph verifies the resulting order and guards.
func (a *adoptCtx) inlineExits(d *adDoc) {
	rules, _ := strList(get(a.root, "rules"))
	if len(rules) > intent.MaxRules {
		return
	}
	for _, line := range rules {
		_, tail, _ := strings.Cut(line, ",")
		_, tail, _ = strings.Cut(tail, ",")
		name, _, _ := strings.Cut(tail, ",")
		name = strings.TrimSpace(name)
		g := a.groups[name]
		if g == nil || businessTarget(name) != "" || a.exits[name] != "" || scalar(get(g, "type")) != "fallback" {
			continue
		}
		m := a.members(name)
		if len(m) < 2 || len(m) > 17 || m[0] != "REJECT" || len(d.Exits) >= 8 {
			continue
		}
		var members []string
		region := ""
		for _, n := range m[1:] {
			group := a.groups[n]
			use, _ := strList(get(group, "use"))
			if len(use) != 1 || scalar(get(group, "empty-fallback")) != "REJECT" {
				return
			}
			r := ""
			for _, row := range regionTable {
				if row.filter == scalar(get(group, "filter")) {
					r = row.code
					break
				}
			}
			if r == "" || region != "" && region != r {
				return
			}
			region = r
			for id, provider := range a.seeds {
				if provider == use[0] {
					appendMember(&members, "sub:"+id+":"+region)
				}
			}
		}
		if len(members) != len(m)-1 {
			return
		}
		if a.exits == nil {
			a.exits = map[string]string{}
		}
		id := uniqueAdoptID(strings.ToLower(region), "out", a.used, 16)
		a.exits[name] = id
		d.Exits = append(d.Exits, map[string]any{"id": id, "label": a.label(regionTable[regionRow(region)].flag + " " + regionZH(region) + "出口"), "members": members, "fail_closed": true})
	}
}

// A guarded front may refer only to subscriptions. Guarded media groups
// may refer only to pools. Verify every reconstructed edge in inlineGraph.
func (a *adoptCtx) inlineGuards(d *adDoc, front string, rename map[string]string) bool {
	for name, g := range a.groups {
		filter := scalar(get(g, "filter"))
		if filter == "" {
			continue
		}
		use, _ := strList(get(g, "use"))
		if len(use) != 1 || rename[name] != "" {
			return false
		}
		for _, row := range regionTable {
			if filter == row.filter {
				for id, provider := range a.seeds {
					if provider == use[0] {
						rename[name] = regionGroup(row.code, id)
					}
				}
			}
		}
		if rename[name] == "" {
			return false
		}
	}
	for name, id := range a.exits {
		if name == front || rename[name] != "" {
			return false
		}
		rename[name] = exitPrefix + id
	}
	for i, name := range [...]string{front, gYouTube, gNetflix, gStream} {
		items := a.members(name)
		closed := len(items) > 0 && items[0] == "REJECT"
		if !closed && (i == 0 || len(items) < 2 || items[len(items)-1] != gProxies || scalar(get(a.groups[name], "type")) != "fallback") {
			if i == 0 {
				rename[front] = gStd
			}
			continue
		}
		if len(items) < 2 || len(items) > 17 {
			return false
		}
		var members []string
		var region string
		if closed {
			items = items[1:]
		} else {
			if scalar(get(a.groups[name], "fail_closed")) == "true" {
				return false
			}
			items = items[:len(items)-1]
		}
		for j, item := range items {
			to := rename[item]
			id, ok := strings.CutPrefix(to, poolGroupPrefix)
			ref := "pool:" + id
			if i == 0 {
				id, ok = strings.CutPrefix(to, subGroupPrefix)
				r := ""
				if !ok && regionGroupID(to) != "" {
					r = regionOf(to)
					id, ok = regionGroupID(to)+":"+r, r != ""
				}
				if j == 0 {
					region = r
				} else if region != r {
					region = ""
				}
				ref = "sub:" + id
			}
			if !ok || slices.Contains(members, ref) {
				return false
			}
			appendMember(&members, ref)
		}
		if i != 0 {
			if d.General.Media == nil {
				d.General.Media = map[string]any{}
			}
			key := mediaKey(name)
			want, status := mediaEndpoint(key)
			g := a.groups[name]
			service := scalar(get(g, "url")) == want && scalar(get(g, "expected-status")) == status
			d.General.Media[key] = map[string]any{"members": members, "fail_closed": closed, "service_probe": service}
			continue
		}
		id, label := "std", gStd
		if region != "" {
			id, label = strings.ToLower(region), regionTable[regionRow(region)].flag+" "+regionZH(region)+"前置"
		}
		id = uniqueAdoptID(id, "f", a.used, 16)
		d.Fronts = []adFront{{ID: id, Label: label, Fallback: "reject", Members: members}}
		rename[front] = frontPrefix + id
		for k := range d.Nodes {
			if via := d.Nodes[k].Via; via != nil {
				via.Role, via.Front = "", id
			}
		}
	}
	return true
}
