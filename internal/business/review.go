// SPDX-License-Identifier: GPL-3.0-or-later
package business

import (
	"encoding/hex"
	"errors"
	"maps"
	"slices"
	"strings"
)

type Issue struct {
	Code     string `json:"code"`
	Severity string `json:"severity"`
	Target   string `json:"target"`
	Probe    string `json:"probe,omitempty"`
	By       string `json:"by,omitempty"`
	Scope    string `json:"scope,omitempty"`
}

type ReviewResult struct {
	Fingerprint        string       `json:"fingerprint"`
	Changes            []Difference `json:"changes"`
	Issues             []Issue      `json:"issues"`
	Checked            int          `json:"checked"`
	Blocked            bool         `json:"blocked"`
	RequiresPermission bool         `json:"requires_permission"`
}

type Confirmation struct {
	Fingerprint string `json:"fingerprint"`
	Changes     bool   `json:"changes"`
	Permission  bool   `json:"permission"`
}

var (
	ErrBlocked      = errors.New("BUSINESS_REVIEW_BLOCKED")
	ErrChanged      = errors.New("BUSINESS_REVIEW_STALE")
	ErrConfirmation = errors.New("BUSINESS_CONFIRM_CHANGES")
	ErrPermission   = errors.New("BUSINESS_CONFIRM_PERMISSION")
)

// PublicCandidate is an upsert against the active snapshot. An update has
// no input for personal draft fields, resources, presets or independent DNS.
// Any local grants must belong to a source included in this update.
func (p *Plan) PublicCandidate(replacements []Rule, grants []Exception) (*Plan, error) {
	if p == nil || len(replacements) == 0 || len(replacements) > maxRules || len(grants) > maxRules {
		return nil, ErrConfig
	}
	cfg := p.cfg
	cfg.Rules = cloneRules(cfg.Rules)
	index := map[string]int{}
	for i, r := range cfg.Rules {
		index[r.ID] = i
	}
	seen := map[string]bool{}
	for _, r := range replacements {
		if !r.public() || seen[r.ID] {
			return nil, ErrConfig
		}
		seen[r.ID] = true
		if i, ok := index[r.ID]; ok {
			old := cfg.Rules[i]
			if r.Kind != old.Kind || r.Owner != old.Owner {
				return nil, ErrConfig
			}
			cfg.Rules[i] = r
		} else {
			cfg.Rules = append(cfg.Rules, r)
		}
	}
	for _, e := range grants {
		if !seen[e.Source] {
			return nil, ErrException
		}
	}
	cfg.Exceptions = append(slices.Clone(cfg.Exceptions), grants...)
	return Compile(cfg, p.res)
}

// The approval covers the ordered rules, grants, opaque resource reference
// identities and viable alternatives, including currently unused bindings.
func (p *Plan) fingerprint() [32]byte {
	// ResourcesFrom shares one identity index across all exits.
	return digest([]any{p.firstInstall, p.cfg, p.res, p.res["DIRECT"].identities})
}

// Compare the set of permitted routes, not just today's preferred path.
type route struct {
	Path
	front, landing [32]byte
	direct         bool
}

type scope map[route]bool

func (p *Plan) scope(target, fallback string) scope {
	s := scope{}
	for _, id := range []string{target, fallback} {
		if id == "" || id == "REJECT" {
			continue
		}
		x := p.res.reviewExit(id)
		if x.Direct {
			s[route{direct: true}] = true
		}
		for _, path := range x.Paths {
			s[route{Path: path, front: x.identities[baseRef(path.Front)], landing: x.identities[baseRef(path.Landing)]}] = true
		}
	}
	return s
}
func (s scope) expands(old scope) bool {
	for item := range s {
		if !old[item] {
			return true
		}
	}
	return false
}

func (s scope) permitsBypass() bool {
	front, solo := false, false
	for item := range s {
		if item.Front == "" {
			solo = true
		} else {
			front = true
		}
	}
	return front && solo
}

// Expands compares built-in provider targets against the same resource
// identities as explicit rules. DIRECT_FIRST can select either member, but
// this permission envelope never claims which member is live.
func Expands(before, after Resources, oldID, newID string) bool {
	a, b := &Plan{res: before}, &Plan{res: after}
	if newID == "" {
		return oldID != "" && a.protected(&Rule{Exit: oldID, DNS: "follow"})
	}
	if newID == "REJECT" || after[newID].Reject {
		return false
	}
	choices := func(p *Plan, id string) scope {
		if id == "DIRECT_FIRST" {
			return p.scope("DIRECT", "PROXY")
		}
		return p.scope(id, "")
	}
	next := choices(b, newID)
	if len(next) == 0 {
		return newID != oldID
	}
	return next.expands(choices(a, oldID))
}

// Ordering is deliberately kept out of the permission set. A reordering
// can change the preferred landing while authorizing exactly the same paths.
func SelectionChanged(before, after Resources, oldID, newID string) bool {
	if oldID != newID {
		return true
	}
	if oldID == "DIRECT_FIRST" {
		oldID = "PROXY"
	}
	a, b := before.reviewExit(oldID), after.reviewExit(oldID)
	if !slices.Equal(a.Paths, b.Paths) || !slices.Equal(a.members, b.members) || a.selection != b.selection {
		return true
	}
	// A secondary pool may reuse every path of an earlier member. Its
	// own order or strategy still applies when that first member fails.
	// ResourcesFrom builds these selectors in dependency order.
	for _, ref := range a.members {
		if !strings.HasPrefix(ref, "sub:") && SelectionChanged(before, after, ref, ref) {
			return true
		}
	}
	return false
}

func (p *Plan) dnsScope(r *Rule, probe string) scope {
	if p.res[r.Exit].Reject {
		return nil
	}
	if ref := p.dns[probe]; ref != "" {
		return p.scope(ref, "")
	}
	if r.DNS == "follow" {
		return p.scope(r.Exit, r.Fallback)
	}
	return p.scope(r.DNS, "")
}

// Report the binding that requires approval so a DNS-only change does
// not misleadingly name the unchanged traffic exit in the review.
func (p *Plan) expanded(old *Plan, a, b *Rule, probe string) (string, bool) {
	next := p.scope(b.Exit, b.Fallback)
	dns := p.dnsScope(b, probe)
	if a == nil {
		// An existing exit's grant does not cover a newly matched service.
		// Evaluate traffic and DNS separately: an independent resolver
		// can have a bypass of its own, including on an exact override.
		if b.Fallback != "REJECT" || next.permitsBypass() {
			return b.Exit, true
		}
		if !dns.permitsBypass() {
			return "", false
		}
	} else {
		if next.expands(old.scope(a.Exit, a.Fallback)) {
			return b.Exit, true
		}
		if !dns.expands(old.dnsScope(a, probe)) {
			return "", false
		}
	}
	if ref := p.dns[probe]; ref != "" {
		return ref, true
	}
	return b.dnsTarget(), true
}

// AddIssue records a finding and updates its decision flags for the entire
// review, including service defaults checked outside the domain plan.
func (result *ReviewResult) AddIssue(code, severity, target, probe, by string) {
	result.Issues = append(result.Issues, Issue{Code: code, Severity: severity, Target: target, Probe: probe, By: by})
	if severity == "block" {
		result.Blocked = true
	}
	if code == "PERMISSION_EXPANDED" {
		result.RequiresPermission = true
	}
}

// Explicitly removing an exact grant restores its original source. This
// cannot authorize another source, a broadened selector or a changed exit.
func (p *Plan) released(old *Plan, prior *Rule, source, owner *Rule, name string) bool {
	if prior == nil || !old.exceptions[name][source.ID] || digest(*prior) != digest(*source) {
		return false
	}
	for _, e := range old.cfg.Exceptions {
		if e.Domain != name || e.Source != source.ID || e.Owner != owner.ID {
			continue
		}
		return maps.Equal(p.scope(source.Exit, source.Fallback), old.scope(source.Exit, source.Fallback)) &&
			maps.Equal(p.dnsScope(source, name), old.dnsScope(source, name))
	}
	return false
}

// Protected declarations can be hidden by an earlier rule or an unselected
// preset. Their removal must not evaporate from the first-match diff.
func (p *Plan) protected(r *Rule) bool {
	if r.Strict || r.Fixed || r.DNS != "follow" {
		return true
	}
	for _, id := range []string{r.Exit, r.DedicatedExit} {
		x := p.res.reviewExit(id)
		if x.Reject || x.Strict {
			return true
		}
		for _, path := range x.Paths {
			if path.Front != "" || !strings.HasPrefix(path.Landing, "sub:") {
				return true
			}
		}
	}
	return false
}

func losesScope(a, b *Rule) bool {
	if b == nil || !b.Enabled || a.Strict && !b.Strict || a.Fixed && !b.Fixed || !b.matches(a.Domain) {
		return true
	}
	if a.Match == "suffix" && len(a.Domain) <= 251 && b.Match != "suffix" {
		return true
	}
	for _, ex := range b.Exclude {
		if a.matches(ex) {
			return true
		}
	}
	return false
}

func dedicated(r *Rule) *Rule {
	d := *r
	if d.DedicatedExit != "" {
		d.Exit = d.DedicatedExit
	}
	return &d
}

func (out *ReviewResult) shadowed(p *Plan, first *Rule, name string) {
	if first == nil || first.Kind != "personal" {
		return
	}
	for i := range p.rules {
		r := &p.rules[i]
		if r.Kind != "personal" || r.Owner != first.Owner || r.ID == first.ID || r.Domain != name {
			continue
		}
		if r.Exit != first.Exit || r.Fallback != first.Fallback || p.dns[name] == "" && r.dnsTarget() != first.dnsTarget() {
			out.AddIssue("SUBGROUP_SHADOWED", "review", r.ID, name, first.ID)
		}
	}
}

func rulesByID(rules []Rule) map[string]*Rule {
	byID := make(map[string]*Rule, len(rules))
	for i := range rules {
		byID[rules[i].ID] = &rules[i]
	}
	return byID
}

// Review checks the finite predicate partition before any approval. A
// takeover cannot be accepted by toggling a confirmation bit. Its scope
// must be corrected and checked again.
func Review(active, candidate *Plan) (ReviewResult, error) {
	out := ReviewResult{Changes: []Difference{}, Issues: []Issue{}}
	if active == nil || candidate == nil || active.cfg.Preset == "" && !active.firstInstall || candidate.cfg.Preset == "" {
		out.Blocked = true
		return out, ErrConfig
	}
	parts, err := partitions(active, candidate)
	if err != nil {
		out.AddIssue("COVERAGE_UNKNOWN", "block", "", "", "")
		return out, err
	}
	hash := digest([][32]byte{active.fingerprint(), candidate.fingerprint()})
	out.Fingerprint = hex.EncodeToString(hash[:])
	if _, err := candidate.Emit(); err != nil {
		out.AddIssue(err.Error(), "block", "", "", "")
	}
	prior := rulesByID(active.rules)
	// Reusing a rule ID in another business or another upstream package
	// must not silently transfer an existing exact grant to the new owner.
	if len(candidate.cfg.Exceptions) > 0 {
		current := rulesByID(candidate.rules)
		for _, grant := range candidate.cfg.Exceptions {
			if !slices.Contains(active.cfg.Exceptions, grant) {
				continue
			}
			for _, id := range []string{grant.Owner, grant.Source} {
				a, b := prior[id], current[id]
				if a == nil || b == nil || a.Owner != b.Owner || a.Kind != b.Kind {
					out.AddIssue("INVALID_EXCEPTION", "block", grant.Owner, grant.Domain, grant.Source)
					break
				}
			}
		}
	}
	// The same rule pair normally governs many partition witnesses.
	// Reuse the comparison unless one has an exact DNS override.
	type pair struct {
		before, after  *Rule
		oldDNS, newDNS string
	}
	checked := map[pair]bool{}
	flagged := map[string]bool{}
	checkPermission := func(a, b *Rule, name string) {
		if b == nil || flagged[b.ID] {
			return
		}
		key := pair{a, b, active.dns[name], candidate.dns[name]}
		if checked[key] {
			return
		}
		checked[key] = true
		if ref, expanded := candidate.expanded(active, a, b, name); expanded {
			flagged[b.ID] = true
			out.AddIssue("PERMISSION_EXPANDED", "review", b.ID, name, ref)
		}
	}
	// Compare both declared presets and their underlying resources, even
	// when the active projection has no reference to the other preset.
	declared := rulesByID(candidate.cfg.Rules)
	for i := range active.cfg.Rules {
		a := &active.cfg.Rules[i]
		if !a.Enabled || active.cfg.Paused(a) {
			continue
		}
		b := declared[a.ID]
		if b != nil && candidate.cfg.Paused(b) {
			b = nil
		}
		droppedByPreset := b != nil && a.Kind == "builtin" && b.Kind == "builtin" && !b.Fixed && active.cfg.Preset != "blank" && candidate.cfg.Preset == "blank"
		if active.protected(a) && (droppedByPreset || losesScope(a, b)) {
			flagged[a.ID] = true
			out.AddIssue("PERMISSION_EXPANDED", "review", a.ID, a.Domain, "")
			continue
		}
		if b == nil || !b.Enabled || a.Kind != "builtin" || b.Kind != "builtin" {
			continue
		}
		checkPermission(a, b, "")
		if a.DedicatedExit != "" || b.DedicatedExit != "" {
			checkPermission(dedicated(a), dedicated(b), "")
		}
	}
	for i := range candidate.rules {
		r := &candidate.rules[i]
		checkPermission(prior[r.ID], r, "")
	}
	selection := map[string]bool{}
	for _, part := range parts {
		for _, name := range []string{part.root, part.child} {
			if name == "" {
				continue
			}
			out.Checked++
			// Compare the same first matches used for ownership and scope.
			// Both sides share this validated partition witness only.
			name, err := domain(name)
			if err != nil {
				out.Blocked = true
				return out, err
			}
			a, oldOwner := active.selectRules(name)
			b, owner := candidate.selectRules(name)
			d := Difference{Before: active.result(a, name, nil), After: candidate.result(b, name, nil)}
			d.Changed = !equalResult(d.Before, d.After)
			if d.Changed {
				out.Changes = append(out.Changes, d)
			}
			checkPermission(a, b, name)
			// A different backup order can leave the preferred path intact.
			// Surface it once per winning rule. Do not turn an unchanged
			// first match into a fabricated before/after difference.
			if !d.Changed && b != nil && d.After.Action != "reject" && !flagged[b.ID] && !selection[b.ID] {
				for _, ref := range []string{d.After.Exit, d.After.DNS, b.Fallback} {
					if ref != "" && ref != "REJECT" && SelectionChanged(active.res, candidate.res, ref, ref) {
						out.AddIssue("DEFAULT_SELECTION_CHANGED", "review", b.ID, name, ref)
						selection[b.ID] = true
						break
					}
				}
			}
			out.shadowed(candidate, b, name)
			if b == nil || !b.public() || owner == nil {
				continue
			}
			if !d.Changed && oldOwner != nil && oldOwner.ID == owner.ID && oldOwner.Owner == owner.Owner &&
				oldOwner.Exit == owner.Exit && oldOwner.DNS == owner.DNS && oldOwner.Fallback == owner.Fallback {
				continue
			}
			if candidate.released(active, prior[b.ID], b, owner, name) {
				out.AddIssue("EXCEPTION_RELEASED", "review", owner.ID, name, b.ID)
			} else if b.Kind == "ad" {
				out.AddIssue("NEW_AD_BLOCK", "block", owner.ID, name, b.ID)
			} else if b.Exit != owner.Exit || b.Fallback != owner.Fallback || candidate.dns[name] == "" && b.dnsTarget() != owner.dnsTarget() {
				out.AddIssue("UPSTREAM_TAKEOVER", "block", owner.ID, name, b.ID)
			} else {
				out.AddIssue("OWNERSHIP_CHANGED", "review", owner.ID, name, b.ID)
			}
		}
	}
	return out, nil
}

// Admit must run on the actual active and candidate snapshots under the
// caller's commit lock. Approvals are transient and never part of Config.
func Admit(active, candidate *Plan, c Confirmation) error {
	r, err := Review(active, candidate)
	switch {
	case err != nil:
		return err
	case r.Blocked:
		return ErrBlocked
	case c.Fingerprint != r.Fingerprint:
		return ErrChanged
	case !c.Changes:
		return ErrConfirmation
	case r.RequiresPermission && !c.Permission:
		return ErrPermission
	}
	return nil
}
