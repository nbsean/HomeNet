// SPDX-License-Identifier: GPL-3.0-or-later
package business

import (
	"errors"
	"slices"
	"sort"
	"strconv"
	"strings"
)

type partition struct {
	root  string
	child string
}

// A finite partition of exact/suffix predicates. Each named trie node is
// tested separately from one unnamed child. All other unnamed descendants
// have precisely that child's suffixes and cannot equal an exact predicate.
// Include exclusions and both plans' boundaries before choosing witnesses.
func partitions(plans ...*Plan) ([]partition, error) {
	children := map[string]map[string]bool{}
	add := func(name string) error {
		label := ""
		for strings.Contains(name, ".") {
			if children[name] == nil {
				children[name] = map[string]bool{}
			}
			if len(children) > maxPartitions {
				return ErrCoverage
			}
			if label != "" {
				children[name][label] = true
			}
			label, name, _ = strings.Cut(name, ".")
		}
		return nil
	}
	for _, p := range plans {
		if p == nil {
			return nil, ErrConfig
		}
		for i := range p.rules {
			r := &p.rules[i]
			if err := add(r.Domain); err != nil {
				return nil, err
			}
			for _, x := range r.Exclude {
				if err := add(x); err != nil {
					return nil, err
				}
			}
		}
		for x := range p.exceptions {
			if err := add(x); err != nil {
				return nil, err
			}
		}
		for x := range p.dns {
			if err := add(x); err != nil {
				return nil, err
			}
		}
	}
	count := len(children)
	parts := make([]partition, 0, count)
	for root, set := range children {
		part := partition{root: root}
		if len(root) <= 251 {
			for i := 0; i <= len(set); i++ {
				label := strconv.FormatInt(int64(i), 36)
				if !set[label] && len(label)+1+len(root) <= 253 {
					part.child = label + "." + root
					break
				}
			}
			count++
			if part.child == "" || count > maxPartitions {
				return nil, ErrCoverage
			}
		}
		parts = append(parts, part)
	}
	sort.SliceStable(parts, func(i, j int) bool {
		a, b := parts[i].root, parts[j].root
		if x, y := strings.Count(a, "."), strings.Count(b, "."); x != y {
			return x < y
		}
		return a < b
	})
	return parts, nil
}

// Emit projects the same classifier onto positive ordered exact/suffix
// rules. A hole delegating to unknown downstream providers inside an
// already matched suffix is not representable. Refuse that projection.
func (p *Plan) Emit() ([]Rule, error) {
	if p == nil {
		return nil, ErrConfig
	}
	if len(p.dns) == 0 && len(p.exceptions) == 0 {
		simple := true
		for i := range p.rules {
			if len(p.rules[i].Exclude) > 0 {
				simple = false
				break
			}
		}
		if simple {
			return p.Rules(), nil
		}
	}
	parts, err := partitions(p)
	if err != nil {
		return nil, err
	}
	var out []Rule
	// Traverse parents first, then reverse for longest scope first.
	// Synthetic child names are witnesses only and never emitted.
	inherited := map[string]string{}
	for _, part := range parts {
		root := part.root
		_, parent, _ := strings.Cut(root, ".")
		base := inherited[parent]
		if part.child != "" {
			r, _ := p.selectRules(part.child)
			if r == nil {
				if base != "" {
					return nil, ErrDelegate
				}
			} else if r.ID != base {
				next := *r
				next.Domain, next.Match, next.Exclude = root, "suffix", nil
				out = append(out, next)
				base = r.ID
			}
		}
		inherited[root] = base
		r, _ := p.selectRules(root)
		if r == nil {
			if base != "" || p.dns[root] != "" {
				return nil, ErrDelegate
			}
			continue
		}
		if r.ID != base || p.dns[root] != "" {
			next := *r
			next.Domain, next.Match, next.Exclude = root, "exact", nil
			if dns := p.dns[root]; dns != "" {
				next.DNS = dns
			}
			out = append(out, next)
		}
	}
	slices.Reverse(out)
	return out, nil
}

var ErrForcedDeny = errors.New("FORCED_DENY_CONFLICT")

// CheckForcedDeny protects earlier local refusals. Include forced suffixes
// when partitioning, so a broad denial cannot be cleared by an exception
// at its root or by a more specific blocked child. No external source is
// consulted. A nonrepresentable intersection is refused conservatively.
func (p *Plan) CheckForcedDeny(exact, suffix, keywords []string) error {
	if p == nil {
		return ErrConfig
	}
	if len(p.rules) == 0 || len(exact)+len(suffix)+len(keywords) == 0 {
		return nil
	}
	allowed := func(name string) bool {
		first, _ := p.selectRules(name)
		return first != nil && !p.res[first.Exit].Reject
	}
	for _, name := range exact {
		if allowed(strings.ToLower(strings.TrimSuffix(name, "."))) {
			return ErrForcedDeny
		}
	}
	for _, word := range keywords {
		for i := range p.rules {
			r := &p.rules[i]
			if !p.res[r.Exit].Reject && (r.Match == "suffix" || strings.Contains(r.Domain, strings.ToLower(word))) {
				return ErrForcedDeny
			}
		}
	}
	if len(suffix) == 0 {
		return nil
	}
	guard := &Plan{}
	for _, name := range suffix {
		root := strings.ToLower(strings.TrimSuffix(strings.TrimPrefix(name, "+."), "."))
		if !strings.Contains(root, ".") {
			for i := range p.rules {
				r := &p.rules[i]
				if subtree(r.Domain, root) && !p.res[r.Exit].Reject {
					return ErrForcedDeny
				}
			}
			continue
		}
		guard.rules = append(guard.rules, Rule{Domain: root, Match: "suffix"})
	}
	parts, err := partitions(p, guard)
	if err != nil {
		return err
	}
	for _, part := range parts {
		for i := range guard.rules {
			r := &guard.rules[i]
			if r.matches(part.root) && (allowed(part.root) || part.child != "" && allowed(part.child)) {
				return ErrForcedDeny
			}
		}
	}
	return nil
}
