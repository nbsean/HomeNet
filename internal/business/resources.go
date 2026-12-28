// SPDX-License-Identifier: GPL-3.0-or-later
package business

import (
	"crypto/sha256"
	"encoding/json"
	"slices"
	"sort"
	"strings"
)

// Path is a configured choice, not a measurement. An empty Front means
// the landing is contacted without a relay. DIRECT has no Path at all.
type Path struct {
	Front   string `json:"front,omitempty"`
	Landing string `json:"landing"`
}

type Exit struct {
	Paths          []Path `json:"paths,omitempty"`
	Reject         bool   `json:"reject,omitempty"`
	Direct         bool   `json:"direct,omitempty"`
	Strict         bool   `json:"strict,omitempty"`
	emptySensitive bool
	// Keep the ordered selector edges as well as the physical permission
	// set. Two pools may share a path but fail independently.
	members    []string
	selection  string // local pool strategy, never inherited by sibling pools
	identities map[string][32]byte
	// Like the identity index, the comparison-only selectors are held
	// on DIRECT. They are not valid personal rule or resolver targets.
	selectors map[string]Exit
}
type Resources map[string]Exit

func (res Resources) reviewExit(id string) Exit {
	if x, ok := res[id]; ok {
		return x
	}
	return res["DIRECT"].selectors[id]
}

func cloneResources(in Resources) Resources {
	res := make(Resources, len(in))
	for k, v := range in {
		v.Paths = slices.Clone(v.Paths)
		v.members = slices.Clone(v.members)
		res[k] = v
	}
	return res
}

func (x Exit) valid(strict bool) bool {
	if x.Direct || x.Reject {
		return x.Direct != x.Reject && len(x.Paths) == 0 && (!(strict || x.Strict) || x.emptySensitive)
	}
	if len(x.Paths) == 0 {
		return false
	}
	first := x.Paths[0]
	for _, path := range x.Paths {
		if path.Landing == "" || path.Front == path.Landing {
			return false
		}
		if strict || x.Strict {
			// A subscription identifies a changing set, not one landing.
			if strings.HasPrefix(path.Landing, "sub:") || path.Landing != first.Landing ||
				(path.Front == "") != (first.Front == "") {
				return false
			}
		}
	}
	return true
}

func (res Resources) dnsExit(id string) bool {
	x, ok := res[id]
	return id != "REJECT" && ok && !x.Reject && x.valid(false)
}

func (p *Plan) checkExit(r *Rule) error {
	x, ok := p.res[r.Exit]
	if !ok || !x.valid(false) {
		return ErrExit
	}
	if r.Kind == "ad" && !x.Reject || (r.Kind == "download" || r.Kind == "accelerator") && x.Reject {
		return ErrExit
	}
	if r.Strict && (!x.valid(true) || r.Fallback != "REJECT") {
		return ErrStrict
	}
	if r.Fallback != "REJECT" {
		if x.Reject || x.Direct || x.Strict || r.Fallback == r.Exit || !p.res.dnsExit(r.Fallback) {
			return ErrExit
		}
	}
	if r.DNS != "follow" && !p.res.dnsExit(r.DNS) {
		return ErrDNS
	}
	return nil
}

type object = map[string]any

func obj(v any) object { m, _ := v.(object); return m }
func list(v any) []any { s, _ := v.([]any); return s }
func str(v any) string { s, _ := v.(string); return s }
func number(v any) int {
	switch n := v.(type) {
	case int:
		return n
	case int64:
		return int(n)
	case json.Number:
		i, _ := n.Int64()
		return int(i)
	case float64:
		return int(n)
	}
	return 0
}

func digest(v any) [32]byte {
	b, _ := json.Marshal(v)
	return sha256.Sum256(b)
}

// ResourcesFrom consumes normalized intent only. No vault lookup, provider
// fetch, health probe or implicit network fallback is performed. Bind the
// approval to opaque reference identities, never return them in query data.
func ResourcesFrom(doc map[string]any) Resources {
	res := Resources{"DIRECT": {Direct: true}, "REJECT": {Reject: true}}
	identity := map[string][32]byte{}
	// Strategy, recovery and inactive bindings can change without changing
	// the currently preferred path. Invalidate any pending approval too.
	identity["@resources"] = digest([]any{doc["airports"], doc["self_nodes"], doc["self_pools"],
		doc["front_groups"], doc["exit_groups"], doc["general"], doc["sensitive"]})
	subs := slices.Clone(list(doc["airports"]))
	sort.SliceStable(subs, func(i, j int) bool {
		return number(obj(subs[i])["priority"]) < number(obj(subs[j])["priority"])
	})
	var all, standard, low []string
	byRole := map[string][]string{}
	for _, raw := range subs {
		sub := obj(raw)
		id, role := "sub:"+str(sub["id"]), str(sub["role"])
		identity[id] = digest([]any{sub["subscription_ref"], sub["filter"]})
		all = append(all, id)
		byRole[role] = append(byRole[role], id)
	}
	for _, role := range []string{"standard", "low_cost", "fallback"} {
		standard = append(standard, byRole[role]...)
	}
	low = append(low, byRole["low_cost"]...)
	for _, id := range standard {
		if !slices.Contains(low, id) {
			low = append(low, id)
		}
	}
	nodes := map[string]object{}
	for _, raw := range list(doc["self_nodes"]) {
		n := obj(raw)
		id := str(n["id"])
		nodes[id] = n
		identity["node:"+id] = digest(n["node_ref"])
	}
	fronts := map[string][]string{}
frontLoop:
	for _, raw := range list(doc["front_groups"]) {
		g := obj(raw)
		var ids []string
		for _, ref := range list(g["members"]) {
			hop := str(ref)
			switch {
			case strings.HasPrefix(hop, "node:"):
				n := nodes[strings.TrimPrefix(hop, "node:")]
				if n["mode"] != "direct" || n["via"] != nil {
					continue frontLoop
				}
			case strings.HasPrefix(hop, "sub:"):
				if _, ok := identity[baseRef(hop)]; !ok {
					continue frontLoop
				}
			default:
				continue frontLoop
			}
			ids = append(ids, hop)
		}
		if len(ids) == 0 {
			continue
		}
		switch g["fallback"] {
		case "direct":
			ids = append(ids, "")
		case "standard":
			if len(standard) == 0 {
				continue
			}
			ids = append(ids, standard...)
		case "reject", nil:
		default:
			continue
		}
		fronts[str(g["id"])] = ids
	}
	choices := func(pool, n object) []string {
		if id := str(pool["front_group"]); id != "" {
			return fronts[id]
		}
		via := obj(n["via"])
		role := str(pool["front"])
		if role == "" {
			if n["mode"] == "direct" {
				return []string{""}
			}
			if n["mode"] != "relay" {
				return nil
			}
			if id := str(via["front_group"]); id != "" {
				return fronts[id]
			}
			role = str(via["role"])
			if role == "" && str(via["airport"]) == "" && str(via["region"]) == "" {
				return nil
			}
			ids := all
			if id := str(via["airport"]); id != "" {
				ids = []string{"sub:" + id}
			} else if role != "" {
				ids = byRole[role]
			}
			if region := str(via["region"]); region != "" {
				var scoped []string
				for _, id := range ids {
					scoped = append(scoped, id+":"+region)
				}
				return scoped
			}
			if role == "" {
				return ids
			}
		}
		switch role {
		case "direct":
			return []string{""}
		case "standard":
			return standard
		case "low_cost":
			return low
		case "low_cost_only":
			return byRole["low_cost"]
		}
		return nil
	}
	// A missing member invalidates the whole exit. Never silently shorten
	// an ordered list to whatever happens to be present.
	join := func(refs []string) Exit {
		x := Exit{members: slices.Clone(refs)}
		seen := map[Path]bool{}
		for _, ref := range refs {
			y := res.reviewExit(ref)
			if strings.HasPrefix(ref, "sub:") && identity[baseRef(ref)] != ([32]byte{}) {
				y = Exit{Paths: []Path{{Landing: ref}}}
			}
			if !y.valid(false) || len(y.Paths) == 0 {
				return Exit{}
			}
			for _, path := range y.Paths {
				if !seen[path] {
					x.Paths = append(x.Paths, path)
					seen[path] = true
				}
			}
		}
		return x
	}
	for _, raw := range list(doc["self_pools"]) {
		pool := obj(raw)
		members := list(pool["members"])
		if auto := obj(pool["auto"]); auto != nil {
			members = nil
			for _, item := range list(doc["self_nodes"]) {
				n := obj(item)
				if (auto["region"] == nil || auto["region"] == n["region"]) && (auto["mode"] == nil || auto["mode"] == n["mode"]) && !slices.Contains(list(auto["exclude"]), n["id"]) {
					members = append(members, n["id"])
				}
			}
		}
		var x Exit
		for _, item := range members {
			id := str(item)
			hops := choices(pool, nodes[id])
			if nodes[id] == nil || len(hops) == 0 {
				x = Exit{}
				break
			}
			for _, hop := range hops {
				x.Paths = append(x.Paths, Path{Front: hop, Landing: "node:" + id})
			}
		}
		if mode := str(pool["strategy"]); len(members) > 1 && (mode == "url-test" || mode == "load-balance") {
			x.selection = mode
		}
		res["pool:"+str(pool["id"])] = x
	}
	proxy := standard
	if id := str(obj(doc["general"])["default_landing_pool"]); id != "" {
		proxy = append([]string{"pool:" + id}, proxy...)
	}
	res["PROXY"] = join(proxy)
	cost := []string{"PROXY"}
	if id := str(obj(doc["general"])["low_cost_pool"]); id != "" {
		cost = append([]string{"pool:" + id}, cost...)
	}
	res["LOW_COST"] = join(cost)
	named := func(g object) Exit {
		var refs []string
		for _, ref := range list(g["members"]) {
			id := str(ref)
			if !strings.HasPrefix(id, "sub:") && !strings.HasPrefix(id, "pool:") {
				return Exit{}
			}
			refs = append(refs, id)
		}
		if len(refs) > 0 && g["fail_closed"] == false {
			refs = append(refs, "PROXY")
		}
		return join(refs)
	}
	for _, raw := range list(doc["exit_groups"]) {
		g := obj(raw)
		res["exit:"+str(g["id"])] = named(g)
	}
	for _, key := range []string{"AI", "HQ_IP"} {
		cfg := obj(obj(doc["sensitive"])[strings.ToLower(key)])
		var refs []string
		for _, id := range list(cfg["pools"]) {
			refs = append(refs, "pool:"+str(id))
		}
		if cfg["fail_closed"] == false && cfg["fallback"] == "PROXY" {
			refs = append(refs, "PROXY")
		}
		if len(refs) == 0 {
			res[key] = Exit{Reject: true, emptySensitive: true}
		} else {
			res[key] = join(refs)
		}
	}
	for key, x := range res {
		for _, path := range x.Paths {
			if path.Front != "" {
				if _, ok := identity[baseRef(path.Front)]; !ok {
					x = Exit{}
					break
				}
			}
		}
		x.identities = identity
		res[key] = x
	}
	// Mirror compiler.businessGroups for review of every active
	// media selector. A manual selector can choose either
	// member. Do not project a live choice or add a new default service.
	general := obj(doc["general"])
	if general["rule_profile"] != "minimal" {
		direct := res["DIRECT"]
		direct.selectors = map[string]Exit{}
		res["DIRECT"] = direct
		for _, id := range []string{"STREAM", "NETFLIX", "YOUTUBE"} {
			cfg := obj(obj(general["media_exits"])[strings.ToLower(id)])
			var x Exit
			if len(cfg) == 0 {
				x = join([]string{"PROXY", "LOW_COST"})
				x.selection = "select"
			} else {
				x = named(cfg)
				if cfg["service_probe"] == true {
					x.selection = "service_probe"
				}
			}
			x.identities = identity
			direct.selectors[id] = x
		}
		if len(all) != 0 {
			for _, region := range []string{"JP", "HK", "TW"} {
				var refs []string
				for _, sub := range all {
					refs = append(refs, sub+":"+region)
				}
				x := join(append(refs, "STREAM"))
				x.identities = identity
				direct.selectors["MEDIA_"+region] = x
			}
		}
	}
	return res
}

func baseRef(ref string) string {
	if tail, ok := strings.CutPrefix(ref, "sub:"); ok {
		sub, _, _ := strings.Cut(tail, ":")
		return "sub:" + sub
	}
	return ref
}

// ResourceBinding covers inactive selectors, strategy and opaque identities,
// not just the selected path. The digest never leaves local plan validation.
func (res Resources) ResourceBinding() [32]byte { return res["DIRECT"].identities["@resources"] }
