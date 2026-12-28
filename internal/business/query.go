// SPDX-License-Identifier: GPL-3.0-or-later
package business

import "strings"

type Result struct {
	Domain        string `json:"domain"`
	First         string `json:"first"`
	Owner         string `json:"owner"`
	Kind          string `json:"kind"`
	Exit          string `json:"exit"`
	Action        string `json:"action"`
	Path          *Path  `json:"path"`
	PathSelection string `json:"path_selection,omitempty"`
	DNS           string `json:"dns"`
	DNSSource     string `json:"dns_source"`
	DNSPath       *Path  `json:"dns_path"`
	DNSSelection  string `json:"dns_selection,omitempty"`
	DNSAllowed    bool   `json:"dns_allowed"`
	Reason        string `json:"reason"`
}

type Difference struct {
	Before  Result `json:"before"`
	After   Result `json:"after"`
	Changed bool   `json:"changed"`
}

// Select the actual first match and its highest-priority nonpublic owner.
// Exact grants suppress one source, never manufacture a new winning route.
func (p *Plan) selectRules(name string) (winner, owner *Rule) {
	for i := range p.rules {
		r := &p.rules[i]
		if !r.matches(name) || p.exceptions[name][r.ID] {
			continue
		}
		if winner == nil {
			winner = r
		}
		if !r.public() {
			owner = r
			break
		}
	}
	return
}

func (p *Plan) unavailable(ref string, down map[string]bool) bool {
	if ref == "" || len(down) == 0 {
		return false
	}
	if down[ref] || down[baseRef(ref)] {
		return true
	}
	// Whole-node failures follow the same opaque binding as impact
	// review. A single failed pair remains local to that path.
	if strings.HasPrefix(ref, "node:") {
		ids := p.res["DIRECT"].identities
		if digest, ok := ids[ref]; ok {
			for other, failed := range down {
				if failed && strings.HasPrefix(other, "node:") && ids[other] == digest {
					return true
				}
			}
		}
	}
	return false
}

func (p *Plan) resolve(id string, down map[string]bool) (action string, path *Path, reason, selection string) {
	x := p.res[id]
	switch {
	case x.emptySensitive:
		return "reject", nil, "empty_sensitive", ""
	case x.Reject:
		return "reject", nil, "denied", ""
	case !down[id] && x.Direct:
		return "direct", nil, "configured", ""
	case !down[id] && len(x.members) != 0:
		// A pool failure does not imply failure of the same landing in
		// a sibling pool. Follow only the declared edges, including an
		// explicitly configured PROXY tail, never a flattened shortcut.
		for _, ref := range x.members {
			if strings.HasPrefix(ref, "sub:") {
				if !p.unavailable(ref, down) && !down[">"+ref] {
					return "proxy", &Path{Landing: ref}, "configured", ""
				}
			} else if action, path, reason, mode := p.resolve(ref, down); action == "proxy" {
				return action, path, reason, mode
			}
		}
	case !down[id]:
		failedLanding := ""
		for _, choice := range x.Paths {
			if choice.Landing == failedLanding || p.unavailable(choice.Front, down) || p.unavailable(choice.Landing, down) {
				continue
			}
			if down[choice.Front+">"+choice.Landing] {
				// Each landing in a pool has just one dialer. Failure of
				// this pair cannot select another front on that dialer.
				// A sibling pool may supply a separate landing variant.
				if strings.HasPrefix(id, "pool:") {
					failedLanding = choice.Landing
				}
				continue
			}
			// A running core chooses the member of a dynamic pool.
			if mode := x.selection; mode != "" {
				return "proxy", nil, "configured", mode
			}
			return "proxy", &choice, "configured", ""
		}
	}
	return "reject", nil, "paths_unavailable", ""
}

// Query projects configured preference only. Without authoritative provider
// contents an unmatched name must remain unknown to this classifier.
func (p *Plan) Query(name string) (Result, error) { return p.QueryWithFailures(name, nil) }

// QueryWithFailures takes a caller-supplied outage set keyed by exit,
// exact resource reference or front>landing pair. A pair outage removes a
// landing candidate, not the shared front itself. This is a projection of
// eligible choices, not evidence of a running core's health or failover.
func (p *Plan) QueryWithFailures(name string, down map[string]bool) (Result, error) {
	if p == nil {
		return Result{}, ErrConfig
	}
	d, err := domain(strings.TrimSpace(name))
	if err != nil {
		return Result{}, err
	}
	first, _ := p.selectRules(d)
	return p.result(first, d, down), nil
}

// Simulate checks only the chosen exit and, for a matching personal rule,
// its resolver. A bare exit has no domain or DNS policy to report.
func (p *Plan) Simulate(target, name string, down map[string]bool) (*Result, []string, error) {
	if p == nil || !p.res[target].valid(false) {
		return nil, nil, ErrExit
	}
	out := Result{Exit: target}
	if name != "" {
		var err error
		out, err = p.QueryWithFailures(name, down)
		if err != nil || out.Kind != "personal" || out.Exit != target {
			return nil, nil, ErrTarget
		}
	} else {
		out.Action, out.Path, out.Reason, out.PathSelection = p.resolve(target, down)
	}

	// Enumerate selector edges as well as paths: a whole pool outage is
	// different from losing its landing. Bound the menu, not validation.
	options := []string{}
	seen := map[string]bool{}
	add := func(id string) {
		if id != "" && !seen[id] {
			seen[id] = true
			if len(options) < 64 {
				options = append(options, id)
			}
		}
	}
	var collect func(string)
	collect = func(id string) {
		x := p.res[id]
		if id == "" || seen[id] || x.Direct || x.Reject {
			return
		}
		add(id)
		for _, ref := range x.members {
			if !strings.HasPrefix(ref, "sub:") {
				collect(ref)
			}
		}
		for _, path := range x.Paths {
			for _, ref := range [...]string{
				path.Front, baseRef(path.Front), path.Landing, baseRef(path.Landing),
				path.Front + ">" + path.Landing,
			} {
				add(ref)
			}
		}
	}
	collect(target)
	collect(out.DNS)
	for id := range down {
		if !seen[id] {
			return nil, nil, ErrTarget
		}
	}
	return &out, options, nil
}

// ProviderResult projects an already established provider match. It does
// not search a provider, accept a domain or guess a selector's live value.
func (p *Plan) ProviderResult(id, target string) (Result, error) {
	if p == nil || !validID(id) {
		return Result{}, ErrConfig
	}
	x, ok := p.res[target]
	if !ok || !x.valid(false) {
		return Result{}, ErrExit
	}
	r := Rule{Kind: "builtin", ID: id, Owner: id, Exit: target, DNS: "follow", Fallback: "REJECT"}
	return p.result(&r, "", nil), nil
}

func (p *Plan) result(first *Rule, d string, down map[string]bool) Result {
	if first == nil {
		return Result{Domain: d, Action: "unmatched", Reason: "unmatched"}
	}
	out := Result{Domain: d}
	out.First, out.Kind, out.Owner, out.Exit = first.ID, first.Kind, first.Owner, first.Exit
	out.Action, out.Path, out.Reason, out.PathSelection = p.resolve(out.Exit, down)
	if out.Reason == "paths_unavailable" && first.Fallback != "REJECT" {
		out.Exit = first.Fallback
		out.Action, out.Path, out.Reason, out.PathSelection = p.resolve(out.Exit, down)
		if out.Action != "reject" {
			out.Reason = "fallback"
		}
	}
	out.DNS, out.DNSSource = out.Exit, "follow"
	if id := p.dns[d]; id != "" {
		out.DNS, out.DNSSource = id, "standalone"
	} else if first.DNS != "follow" {
		out.DNS, out.DNSSource = first.DNS, "independent"
	}
	if out.Action == "reject" {
		return out
	}
	dnsAction, dnsPath, _, mode := p.resolve(out.DNS, down)
	if dnsAction == "reject" {
		out.Reason = "dns_unavailable"
		return out
	}
	out.DNSAllowed = true
	out.DNSPath, out.DNSSelection = dnsPath, mode
	return out
}

func equalResult(a, b Result) bool {
	if a.Path != nil && b.Path != nil && *a.Path == *b.Path {
		b.Path = a.Path
	}
	if a.DNSPath != nil && b.DNSPath != nil && *a.DNSPath == *b.DNSPath {
		b.DNSPath = a.DNSPath
	}
	return a == b
}

func Compare(active, candidate *Plan, name string) (Difference, error) {
	a, err := active.Query(name)
	if err != nil {
		return Difference{}, err
	}
	b, err := candidate.Query(name)
	if err != nil {
		return Difference{}, err
	}
	return Difference{Before: a, After: b, Changed: !equalResult(a, b)}, nil
}
