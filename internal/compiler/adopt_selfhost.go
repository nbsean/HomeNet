// SPDX-License-Identifier: GPL-3.0-or-later

package compiler

import (
	"bytes"
	"encoding/json"
	"regexp"
	"slices"

	"github.com/nbsean/HomeNet/internal/intent"
	"github.com/nbsean/HomeNet/internal/platform"
	"github.com/nbsean/HomeNet/internal/policy"
	"github.com/nbsean/HomeNet/internal/vault"
)

// v1.6.0 PR V: a self-hosted provider (proxy-provider with an
// override.dialer-proxy) is adopted as v4 relay nodes instead of being a
// blocker. Its nodes come from the provider's cached file on the router
// (AdoptInput.ProviderFiles), selected by the provider filter and
// de-duplicated by full endpoint across providers: one vault node per
// distinct node, one self_node per (node, front role). The dialer-proxy
// group decides the role: a front whose name marks cost (成本 / low / cost)
// is low_cost, anything else standard.

type adVia struct {
	Role  string `json:"role,omitempty"`
	Front string `json:"front_group,omitempty"`
}

type adSelfNode struct {
	ID     string `json:"id"`
	Region string `json:"region"`
	Ref    string `json:"node_ref"`
	Mode   string `json:"mode"`
	Via    *adVia `json:"via"`
	Label  string `json:"label,omitempty"`
}

type adPool struct {
	ID       string   `json:"id"`
	Label    string   `json:"label,omitempty"`
	Members  []string `json:"members"`
	Strategy string   `json:"strategy"`
}

// shState collects the adopted self-hosted nodes across providers.
type shState struct {
	creds    []intent.NewCred
	daily    string
	refs     map[string]string // identity -> vault ref
	nodes    []adSelfNode
	seen     map[string]bool   // identity|role
	n        map[string]int    // region -> count
	from     map[string]string // standard self_node id -> provider name
	sensPool string            // the pool AI / HQ are pinned to
}

var reCost = platform.LazyRegexp(`(?i)成本|low|cost`)

// selfHosted adopts one self-hosted provider; false = blocker (reported).
func (a *adoptCtx) selfHosted(name string, p *policy.BoundedNode, row *adSub) bool {
	if a.sh == nil {
		a.sh = &shState{refs: map[string]string{}, seen: map[string]bool{}, n: map[string]int{}, from: map[string]string{}, daily: uniqueAdoptID("daily", "p", a.used, 16)}
	}
	b, ok := a.in.ProviderFiles[name]
	root, err := policy.ParseBoundedYAML(b, policy.MaxRuntimePolicyBytes, 0)
	items, _ := seqOrEmpty(get(root, "proxies"))
	if !ok || err != nil || len(items) == 0 {
		row.Reason = "self_hosted_cache_missing"
		return false
	}
	role := "standard"
	if reCost().MatchString(scalar(get(get(p, "override"), "dialer-proxy"))) || reCost().MatchString(name) {
		role = "low_cost"
	}
	f := scalar(get(p, "filter"))
	var rx *regexp.Regexp
	if f != "" {
		if rx, err = regexp.Compile(f); err != nil {
			row.Reason = "self_hosted_unsupported"
			return false
		}
	}
	added, matched := 0, false
	for _, it := range items {
		nm := scalar(get(it, "name"))
		if rx != nil && !rx.MatchString(nm) {
			continue
		}
		matched = true
		fields, ok := vmessFields(it)
		if scalar(get(it, "type")) == "naive" {
			override := get(p, "override")
			if override == nil {
				row.Reason = "naive_dialer"
				return false
			}
			for _, k := range override.Keys() {
				if k != "dialer-proxy" && k != "additional-prefix" {
					row.Reason = "naive_field"
					return false
				}
			}
			if get(it, "dialer-proxy") != nil {
				row.Reason = "naive_dialer"
				return false
			}
			var reason string
			if fields, reason = naiveFields(it); reason != "" {
				row.Reason = reason
				return false
			}
		} else if !ok || !endpointMatches(it, nm, scalar(get(it, "dialer-proxy")), fields, true) {
			row.Reason = "self_hosted_unsupported"
			return false
		}
		region := regionOf(nm)
		if region == "" {
			region = regionOf(name)
		}
		if region == "" {
			row.Reason = "self_hosted_unsupported"
			return false
		}
		raw, _ := json.Marshal(fields)
		key := string(raw)
		if a.sh.seen[key+"|"+role] {
			continue
		}
		if len(a.sh.nodes) >= intent.MaxSelfNodes {
			row.Reason = "self_hosted_unsupported"
			return false
		}
		a.sh.seen[key+"|"+role] = true
		a.sh.n[region]++
		id, label := a.nodeName(nm, region, a.sh.n[region])
		ref, have := a.sh.refs[key]
		if !have {
			ref = "sh_" + id
			a.sh.refs[key] = ref
			a.sh.creds = append(a.sh.creds, intent.NewCred{Ref: ref, Cred: vault.Cred{Type: vault.TypeNode, Fields: fields}})
		}
		sn := adSelfNode{ID: id, Region: region, Ref: ref, Mode: "relay", Label: label, Via: &adVia{Role: role}}
		if role == "standard" {
			a.sh.from[sn.ID] = name
		}
		a.sh.nodes = append(a.sh.nodes, sn)
		added++
	}
	if !matched {
		row.Reason = "self_hosted_cache_missing"
		return false
	}
	row.Status, row.Role, row.Priority = "carry", role, added
	return true
}

// vmessFields maps one cached Mihomo vmess proxy to the vault field set;
// anything outside it (alterId != 0, grpc / h2, skip-cert-verify, reality)
// is unsupported.
func vmessFields(it *policy.BoundedNode) (map[string]string, bool) {
	if scalar(get(it, "type")) != "vmess" || atoiOr(scalar(get(it, "alterId")), 0) != 0 || scalar(get(it, "skip-cert-verify")) == "true" {
		return nil, false
	}
	f := map[string]string{"protocol": "vmess", "server": scalar(get(it, "server")), "port": scalar(get(it, "port")),
		"uuid": scalar(get(it, "uuid")), "network": scalar(get(it, "network"))}
	if f["network"] == "" {
		f["network"] = "tcp"
	}
	if c := scalar(get(it, "cipher")); c != "" && c != "auto" {
		f["cipher"] = c
	}
	if scalar(get(it, "tls")) == "true" {
		f["tls"] = "true"
		if s := scalar(get(it, "servername")); s != "" {
			f["sni"] = s
		}
	}
	switch f["network"] {
	case "http":
		o := get(it, "http-opts")
		ps, _ := strList(get(o, "path"))
		if len(ps) != 1 || (scalar(get(o, "method")) != "" && scalar(get(o, "method")) != "GET") {
			return nil, false
		}
		f["path"] = ps[0]
		if hs, _ := strList(get(get(o, "headers"), "Host")); len(hs) == 1 {
			f["host"] = hs[0]
		}
	case "ws":
		o := get(it, "ws-opts")
		f["path"] = scalar(get(o, "path"))
		if h := scalar(get(get(o, "headers"), "Host")); h != "" {
			f["host"] = h
		}
	case "tcp":
	default:
		return nil, false
	}
	if _, errs := vault.Validate(vault.TypeNode, nil, f); len(errs) > 0 {
		return nil, false
	}
	return f, true
}

// SelfHostedProviderPaths (v1.6.0 PR V) lists, by provider name, the
// cached file path of every self-hosted provider of the source config, as
// the running copy names it (relative "./x" paths are under the OpenClash
// directory; the caller joins and reads them). Names / paths only.
func SelfHostedProviderPaths(source, running []byte) map[string]string {
	return ProviderPaths(source, running, true)
}

// ProviderPaths lists the cached file path of every proxy provider of the
// source config (only the self-hosted ones when selfOnly), as the running
// copy names it. Names / paths only.
func ProviderPaths(source, running []byte, selfOnly bool) map[string]string {
	out := map[string]string{}
	src := providerIndex(source, selfOnly)
	if len(src) == 0 {
		return out
	}
	run := src
	if !(selfOnly && len(running) == 0) && !bytes.Equal(source, running) {
		run = providerIndex(running, false)
	}
	if run == nil {
		return out
	}
	for name, info := range src {
		active, present := run[name]
		if (!selfOnly && (!present || info.url == "")) || (present && info.url != active.url) {
			continue // a same-named provider in an older running copy
		}
		if path := orDefault(active.path, info.path); path != "" {
			out[name] = path
		}
	}
	return out
}

type providerInfo struct{ url, path string }

// No parse tree escapes this call. In particular the source is no longer
// live when parsing the running copy. nil means invalid input.
func providerIndex(data []byte, selfOnly bool) map[string]providerInfo {
	root, err := policy.ParseBoundedYAML(data, policy.MaxRuntimePolicyBytes, 0)
	if err != nil {
		return nil
	}
	out := map[string]providerInfo{}
	pp := get(root, "proxy-providers")
	if pp == nil || pp.Kind != policy.YMap {
		return out
	}
	for i, n := range pp.Keys() {
		p := pp.Vals()[i]
		if selfOnly && scalar(get(get(p, "override"), "dialer-proxy")) == "" {
			continue
		}
		out[n] = providerInfo{scalar(get(p, "url")), scalar(get(p, "path"))}
	}
	return out
}

// selfBlocked: a self-hosted provider stayed a blocker.
func (a *adoptCtx) selfBlocked() bool {
	for _, d := range a.rep.Drops {
		if d.Kind == "self_hosted_provider" {
			return true
		}
	}
	return false
}

// Expand each provider once, in the order the policy reaches it. Source
// order is stable inside a provider and among the unreferenced members.
func (a *adoptCtx) orderedMembers(members []string, group string) []string {
	var out []string
	seen := map[string]bool{}
	var walk func(n string) bool
	walk = func(n string) bool {
		if done, visited := seen[n]; visited {
			return done
		}
		g := a.groups[n]
		if g == nil {
			return n == "DIRECT" || n == "REJECT" || n == "REJECT-DROP"
		}
		seen[n] = false // still on the current recursion stack
		use, ok := strList(get(g, "use"))
		if !ok {
			return false
		}
		for _, u := range use {
			if get(get(a.root, "proxy-providers"), u) == nil {
				return false
			}
			for _, id := range members {
				if a.sh.from[id] == u && !slices.Contains(out, id) {
					appendMember(&out, id)
				}
			}
		}
		px, ok := strList(get(g, "proxies"))
		for _, p := range px {
			if !walk(p) {
				return false
			}
		}
		seen[n] = true
		return ok
	}
	if a.groups[group] != nil && !walk(group) {
		return nil
	}
	for _, id := range members {
		if !slices.Contains(out, id) {
			appendMember(&out, id)
		}
	}
	if group == gProxies {
		for _, name := range a.order {
			if !walk(name) {
				return nil
			}
		}
		for provider := range a.selfPPs {
			p := get(get(a.root, "proxy-providers"), provider)
			front := scalar(get(get(p, "override"), "dialer-proxy"))
			if a.groups[front] == nil || a.reachesSelf(front, map[string]bool{}) {
				return nil
			}
		}
	}
	return out
}

// selfHostedDoc completes the adopted doc with nodes, pools and the pinned
// defaults; ok=false when nothing self-hosted was adopted. The landing pool
// keeps the preference order of the source Proxies group; AI / HQ get their
// own pool when their source group prefers another order.
func (a *adoptCtx) selfHostedDoc(d *adDoc) bool {
	if a.sh == nil || len(a.sh.nodes) == 0 || a.selfBlocked() {
		return false
	}
	land := adPool{ID: a.sh.daily, Label: "🛡️ 日常落地", Strategy: "fallback"}
	low := a.newPool(1, "fallback")
	for _, n := range a.sh.nodes {
		if n.Via.Role == "low_cost" {
			appendMember(&low.Members, n.ID)
		} else {
			appendMember(&land.Members, n.ID)
		}
	}
	if len(land.Members) == 0 {
		land.Members, low.Members = low.Members, nil
	}
	if len(a.order) > maxGroups || len(a.order) != len(a.groups) || len(land.Members) > intent.MaxPoolMember || len(low.Members) > intent.MaxPoolMember {
		land.Members = nil
	} else {
		land.Members = a.orderedMembers(land.Members, gProxies)
	}
	if len(land.Members) == 0 {
		a.drop("groups", "self_hosted_provider", DropBlocker, "self_hosted_unsupported", 1)
		return false
	}
	a.creds = append(a.creds, a.sh.creds...)
	d.Nodes = a.sh.nodes
	d.Pools = []adPool{land}
	d.General.Landing = land.ID
	if len(low.Members) > 0 {
		d.Pools = append(d.Pools, low)
		d.General.LowCost = low.ID
	}
	a.sh.sensPool = land.ID
	if ai := a.orderedMembers(land.Members, "AI专用"); !sameList(ai, land.Members) {
		pool := a.newPool(2, "fallback")
		pool.Members = ai
		a.sh.sensPool = pool.ID
		d.Pools = append(d.Pools, pool)
	}
	return true
}
