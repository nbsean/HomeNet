// SPDX-License-Identifier: GPL-3.0-or-later

package compiler

import (
	"encoding/json"
	"slices"
	"strconv"
	"strings"

	"github.com/nbsean/HomeNet/internal/intent"
	"github.com/nbsean/HomeNet/internal/policy"
	"github.com/nbsean/HomeNet/internal/vault"
)

// A relay is imported only when the vault and the production emitter can
// reproduce the entire endpoint. Comparing the parsed output also covers
// unknown options, additional headers, multi-value paths and certificate pins.
func inlineFields(it *policy.BoundedNode, name, front string) map[string]string {
	var f map[string]string
	switch scalar(get(it, "type")) {
	case "vmess":
		if scalar(get(it, "network")) != "http" {
			return nil
		}
		f, _ = vmessFields(it)
	case "vless":
		f = map[string]string{"protocol": "vless-ws-tls", "transport": "xhttp"}
		for _, k := range []string{"server", "uuid", "port"} {
			f[k] = scalar(get(it, k))
		}
		for _, k := range []string{"path", "host"} {
			f[k] = scalar(get(get(it, "xhttp-opts"), k))
		}
		for _, kv := range [][2]string{{"sni", "servername"}, {"fingerprint", "client-fingerprint"}, {"ca_sha256", "fingerprint"}} {
			if v := scalar(get(it, kv[1])); v != "" {
				f[kv[0]] = v
			}
		}
		if _, errs := vault.Validate(vault.TypeNode, nil, f); len(errs) > 0 {
			return nil
		}
	}
	var e emitter
	if f == nil || e.node(selfNode{name: name, dialer: front}, f) != nil {
		return nil
	}
	root, err := policy.ParseBoundedYAML(e.b.Bytes(), policy.MaxRuntimePolicyBytes, 0)
	if err != nil || root == nil || len(root.Items) != 1 || !sameEndpoint(it, root.Items[0]) {
		return nil
	}
	return f
}

func (a *adoptCtx) inlineRelays(d adDoc, px []*policy.BoundedNode) (adDoc, string) {
	const invalid = "inline_relay_unsupported"
	gs, _ := seqOrEmpty(get(a.root, "proxy-groups"))
	if a.sh != nil || len(d.Airports) != 2 || len(gs) != len(a.order) || len(px) > intent.MaxSelfNodes || len(a.order) != len(a.groups) || len(a.order) > maxGroups {
		return d, invalid
	}
	front := scalar(get(px[0], "dialer-proxy"))
	ids := map[string]string{}
	creds := make([]intent.NewCred, 0, len(px))
	for i, node := range px {
		name := scalar(get(node, "name"))
		region := regionOf(name)
		fields := inlineFields(node, name, front)
		if fields == nil || front == "" || region == "" || ids[name] != "" || a.groups[name] != nil {
			return d, "inline_relay_endpoint"
		}
		id := "relay_" + strconv.Itoa(i+1)
		ids[name] = id
		n := adSelfNode{ID: id, Region: region, Mode: "relay", Ref: "sh_" + id}
		n.Via.Role = "standard"
		creds = append(creds, intent.NewCred{Ref: n.Ref, Cred: vault.Cred{Type: vault.TypeNode, Fields: fields}})
		d.Nodes = append(d.Nodes, n)
	}
	// Only a two-subscription automatic template maps to our built-in
	// standard and low-cost fronts. Order comes from references, never
	// YAML map order, similarity of labels or the current selected node.
	rename := map[string]string{front: gStd}
	subs, _ := strList(get(a.groups[gGlobal], "proxies"))
	if len(subs) != 2 || len(a.rep.Subscriptions) != 2 || a.groups[front] == nil || front == gGlobal {
		return d, invalid
	}
	d.Airports = slices.Clone(d.Airports)
	for i, group := range subs {
		use, _ := strList(get(a.groups[group], "use"))
		if len(use) != 1 {
			return d, invalid
		}
		if i == 0 && a.seeds[d.Airports[1].ID] == use[0] {
			d.Airports[0], d.Airports[1] = d.Airports[1], d.Airports[0]
		}
		sub := &d.Airports[i]
		provider := get(get(a.root, "proxy-providers"), use[0])
		if a.seeds[sub.ID] != use[0] || !inlineProvider(provider) {
			return d, invalid
		}
		sub.Priority = i + 1
		sub.Role = []string{"standard", "low_cost"}[i]
		rename[group] = subGroupPrefix + sub.ID
	}
	if !a.inlinePools(&d, ids, rename) || !a.inlineGraph(&d, ids, rename) {
		return d, invalid
	}
	a.creds = append(a.creds, creds...)
	for _, s := range d.Airports {
		for i := range a.rep.Subscriptions {
			if r := &a.rep.Subscriptions[i]; r.ID == s.ID {
				r.Role, r.Priority = s.Role, s.Priority
			}
		}
	}
	for i := range a.rep.Groups {
		r := &a.rep.Groups[i]
		r.V4, r.Status = orDefault(rename[r.Name], r.Name), "carry"
	}
	return d, ""
}

func inlineProvider(p *policy.BoundedNode) bool {
	if scalar(get(p, "type")) != "http" || scalar(get(p, "proxy")) != "DIRECT" || scalar(get(p, "exclude-filter")) != selfExclude {
		return false
	}
	for _, k := range p.Keys {
		switch k {
		case "url", "type", "path", "proxy", "interval", "health-check", "exclude-filter", "header":
		default:
			return false
		}
	}
	if h := get(p, "header"); h != nil {
		ua, _ := strList(get(h, "User-Agent"))
		return len(h.Keys) == 1 && len(ua) == 1 && ua[0] == providerUA
	}
	return true
}

// Resolve each policy independently. Only an identical source pool may
// be shared. Keep the source order even for the two reject-first policies.
func (a *adoptCtx) inlinePools(d *adDoc, ids, rename map[string]string) bool {
	used := map[string]bool{}
	d.Sensitive = map[string]any{}
	for i, name := range []string{gProxies, gCost, gAI, gHQ} {
		members, _ := strList(get(a.groups[name], "proxies"))
		if len(members) != 2 {
			return false
		}
		source := members[0]
		if i >= 2 {
			source = members[1]
		}
		if rename[source] == "" {
			g := a.groups[source]
			strategy := scalar(get(g, "type"))
			items, _ := strList(get(g, "proxies"))
			if len(items) == 0 || len(items) > intent.MaxPoolMember || (strategy != "fallback" && strategy != "url-test") {
				return false
			}
			pool := adPool{ID: []string{"land", "land_low", "land_ai", "land_hq"}[i], Strategy: strategy}
			for _, item := range items {
				if ids[item] == "" || slices.Contains(pool.Members, ids[item]) {
					return false
				}
				used[item] = true
				appendMember(&pool.Members, ids[item])
			}
			d.Pools = append(d.Pools, pool)
			rename[source] = poolGroupPrefix + pool.ID
		}
		id, ok := strings.CutPrefix(rename[source], poolGroupPrefix)
		if !ok {
			return false
		}
		switch i {
		case 0:
			d.General.Landing = id
		case 1:
			d.General.LowCost = id
		default:
			d.Sensitive[sensitiveTable[i-2].key] = map[string]any{"pools": []string{id}, "fail_closed": true, "fallback": "REJECT"}
		}
	}
	return len(used) == len(ids)
}

// Rebuild the template with the same group builder used by compilation.
// Compare every edge including the tails, not just the active selection.
func (a *adoptCtx) inlineGraph(d *adDoc, ids, rename map[string]string) bool {
	raw, _ := json.Marshal(d)
	p := newPlan(decodeObj(raw))
	expected := p.build()
	for i, it := range d.Nodes {
		rename[scalar(get(get(a.root, "proxies").Items[i], "name"))] = p.nodeName(it.ID)
	}
	seen := map[string]bool{}
	for _, name := range a.order {
		g := a.groups[name]
		to := orDefault(rename[name], name)
		i, ok := expected.gidx[to]
		if !ok || name == "REJECT" || name == "DIRECT" || seen[to] || !inlineOptions(g) {
			return false
		}
		seen[to] = true
		match := expected.groups[i]
		members, mok := strList(get(g, "proxies"))
		use, uok := strList(get(g, "use"))
		if !mok || !uok || match.typ != scalar(get(g, "type")) || len(use) != len(match.use) || len(members) != len(match.proxies) {
			return false
		}
		if match.typ == "url-test" {
			t := orDefault(scalar(get(g, "tolerance")), urlTestTolerance)
			light := scalar(get(g, "uselightgbm")) == "true"
			if t != urlTestTolerance && t != weakTolerance {
				return false
			}
			if d.General.Preset == "" {
				d.General.Preset = "standard"
				if t == weakTolerance {
					d.General.Preset = "weak"
				}
				d.General.LightGBM = light
			}
			if (t == weakTolerance) != (d.General.Preset == "weak") || light != d.General.LightGBM {
				return false
			}
		}
		for j, member := range members {
			if orDefault(rename[member], member) != match.proxies[j] || (ids[member] == "" && a.groups[member] == nil && member != "DIRECT" && member != "REJECT") {
				return false
			}
		}
	}
	for _, k := range []string{gGlobal, gStd, gLow, gProxies, gCost, gAI, gHQ} {
		if !seen[k] {
			return false
		}
	}
	// Only exact compiler headers at their original positions are rebuilt.
	// A different IN-TYPE rule or an unmapped business must never disappear.
	rules, ok := strList(get(a.root, "rules"))
	if !ok {
		return false
	}
	for i, r := range a.rep.Rules {
		if r.Target == gDownload {
			if i != 1 || rules[i] != innerDownload || !seen[gDownload] || rename[gDownload] != "" {
				return false
			}
			continue
		}
		if r.Type == "MATCH" {
			if i != len(rules)-1 || rules[i] != "MATCH,"+r.Target || (r.Target != gProxies && r.Target != gNoMatch) {
				return false
			}
		} else if r.Status == "approx" || r.Status == "drop" || ids[r.Target] != "" || rename[r.Target] != "" {
			return false
		}
	}
	return true
}

func inlineOptions(g *policy.BoundedNode) bool {
	for _, k := range g.Keys {
		switch k {
		case "name", "type", "use", "proxies", "interval", "timeout", "lazy", "max-failed-times", "tolerance":
		case "uselightgbm":
			if v := scalar(get(g, k)); v != "true" && v != "false" {
				return false
			}
		case "url":
			if scalar(get(g, k)) != probeURL {
				return false
			}
		case "empty-fallback":
			if scalar(get(g, k)) != "REJECT" || get(g, "use") == nil {
				return false
			}
		default:
			return false
		}
	}
	return true
}
