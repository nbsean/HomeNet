// SPDX-License-Identifier: GPL-3.0-or-later
package compiler

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"maps"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"
)

// The stream is ordered by reversed labels with a trailing dot. Descendants
// form a contiguous range. Each frame retains the suffixes inherited at its
// root and one candidate for an unnamed branch, never the list of children.
type suffixFrame struct {
	key, child string
	inherited  [2]uint64
	local      bool
	next       int
}

// Inputs here have already passed either business validation or the
// public page validator. The provider depth cap does not apply to local IDs.
func sweepName(key string) string { return reverseKey(strings.TrimSuffix(key, ".")) }

func (f *suffixFrame) choose() bool {
	width := min(6, 253-len(f.key))
	if width <= 0 {
		return true
	}
	label := strconv.FormatInt(int64(f.next), 36)
	if len(label) > width {
		return false
	}
	f.child = strings.Repeat("0", width-len(label)) + label
	return true
}

// Per-boundary facts cannot be memoized by effective membership. An
// explicit exact row may appear or disappear underneath the same suffix.
type sweepPoint struct {
	hits                    [2]uint64
	suffix                  uint64
	local, example, changed bool
}

// A single authenticated input can feed several independent comparisons.
// Only identical local boundaries can share a suffix stack. A private edit
// must not add a witness to the scope digest of the registered policy.
type sweepPlan struct {
	verifyPrior bool
	reduced     bool
	allowPause  bool
	local       []string
	check       func(string, sweepPoint) bool
	finish      func() string
	cut         *correctionWriter
	downloads   []*correctionWriter
}

func (o *publicOrder) planSweep(a, b *generation, cuts []PublicException, offset int, out *PublicReport) *sweepPlan {
	var local []string
	for _, side := range []*publicOrder{o, o.from} {
		if side == nil {
			continue
		}
		// A rank change can change the positive rules used for holes.
		// Partition on both the original and the projected boundaries.
		for _, view := range []*publicOrder{side, side.priorOrder, side.reordered} {
			if view == nil {
				continue
			}
			for _, row := range view.lanes[0] {
				if row.term != "" {
					local = append(local, reverseKey(strings.TrimPrefix(row.term, "+."))+".")
				}
			}
		}
		if side.replay != nil {
			for _, x := range side.replay.Cuts {
				local = append(local, reverseKey(x.Domain)+".")
			}
		}
	}
	for _, x := range cuts {
		local = append(local, reverseKey(x.Domain)+".")
	}
	sort.Strings(local)
	plan := &sweepPlan{local: slices.Compact(local)}
	// Keep exact trial points in the partitions but out of the ad cut.
	// Project each active download provider once, without removing terms.
	physical := cuts
	// Local files remain dependencies even after the last point is
	// withdrawn. Both replays and renewals need the complete batch.
	// A two-endpoint delta has separate writers for its own sides.
	if len(out.Downloads) > 0 || o.from == nil && o.replay.downloads() {
		for _, src := range b.evidence.Sources {
			if src.Active && downloadSource(src.ID) {
				w := &correctionWriter{}
				w.Source = src.ID
				w.start(b, nil)
				plan.downloads = append(plan.downloads, w)
			}
		}
		physical = adItems(cuts)
	}
	if len(physical) > 0 {
		plan.cut = batchCorrection(b, physical, nil)
	}
	// Public-only names with identical membership have
	// identical winners. Never reuse a result across local predicates,
	// exceptions or system DNS. Keep at most 16 decisions keyed by membership, never by name.
	memo := make(map[[2]uint64]*PublicChange)
	scope := sha256.New()
	var last PublicResult
	// A previously acknowledged overlap is evidence, never a routing rule.
	// Recompute its exact boundary names and both winners on every sweep.
	// Separate new restorations so one cannot replace a missing old witness.
	prior, combined := sha256.New(), sha256.New()
	restored, orderRestored := 0, false
	var old string
	if o.replay != nil && o.from == nil {
		old = o.replay.Overlap
	}

	// An identical first hit does not prove identical coverage. Compare
	// explicit rows as well as inherited predicates, including memo hits.
	// A changed slot layout cannot be compared by bit position.
	renew := old != "" && !out.Replay && o.replay.downloads()
	sameSlots := !renew || maps.Equal(a.bits, b.bits)

	// Bind every affected partition, including memo hits and the unnamed
	// siblings. Unrelated ordinary domains do not count as new consent.
	include := func(c PublicChange, point sweepPoint) {
		c.Example = point.example
		if o.from != nil {
			out.include(c, offset)
			return
		}
		if c.Unordered != nil || len(cuts) > 0 && exactAt(cuts, c.Domain).Domain != "" {
			if last != c.After {
				last = c.After
				json.NewEncoder(scope).Encode(last)
			}
			scope.Write([]byte(c.Domain + "\n"))
		}
		hidden := c.After.Traffic.Hidden != "" || c.After.DNS.Hidden != ""
		if renew && (c.Before.Traffic.Hidden != "" || c.Before.DNS.Hidden != "") &&
			(point.changed || !sameSlots || c.Before != c.After) {
			c.Risks = append(slices.Clone(c.Risks), "OVERLAP_CHANGED")
			if out.Query != nil && out.Query.Domain == c.Domain {
				out.Query.Risks = c.Risks
			}
		}
		if hidden && (c.restored || old != "" && c.Before == c.After && len(c.Risks) == 0) {
			if len(plan.downloads) > 0 {
				// Hidden only carries a rule ID. Reconstruct the owner, path and
				// resolver beneath the restored claim, even on later removals.
				b.hits = point.hits[1] // a memo hit need not have run compare
				behind := o.lookup(b, c.Domain, PublicException{Domain: c.Domain, Source: c.After.Traffic.Source})
				json.NewEncoder(scope).Encode([]any{c.Domain, behind})
			}
			if c.restored {
				if exactAt(o.withdraw.Cuts, c.Domain).Domain != "" {
					restored++
				} else {
					orderRestored = true
				}
			} else {
				json.NewEncoder(prior).Encode([]any{c.Domain, c.After})
				out.Acknowledged++
			}
			json.NewEncoder(combined).Encode([]any{c.Domain, c.After})
			if !c.restored {
				out.Checked++
				return
			}
		}
		if o.withdraw == nil && out.Total >= offset && len(out.Changes) < PublicPage {
			c.Trial = c.trial(point.suffix, b)
		}
		out.include(c, offset)
	}
	plan.check = func(name string, point sweepPoint) bool {
		masks, local := point.hits, point.local
		if cached, ok := memo[masks]; !local && ok {
			if cached == nil {
				out.Checked++
				return true
			}
			c := *cached
			c.Domain = name
			include(c, point)
			return true
		}
		a.hits, b.hits = masks[0], masks[1]
		c := o.compare(name, a, b, exactAt(cuts, name))
		if c.After.Traffic.Source == "" || c.After.DNS.Source == "" || c.Before.Traffic.Source == "" || c.Before.DNS.Source == "" {
			return false
		}
		if !local && len(memo) < 16 {
			// Exact keeps and all local boundaries are excluded from memo.
			// An unchanged, unobstructed hit contributes only to Checked.
			// Keep the full decision for overlaps and every order witness.
			if c.Before == c.After && c.Unordered == nil && len(c.Risks) == 0 && !c.restored &&
				c.After.Traffic.Hidden == "" && c.After.DNS.Hidden == "" {
				memo[masks] = nil
			} else {
				entry := c
				memo[masks] = &entry
			}
		}
		include(c, point)
		return true
	}
	plan.finish = func() string {
		correction := plan.cut
		if old != "" && (out.Acknowledged == 0 || old != hex.EncodeToString(prior.Sum(nil))) {
			if out.Replay && o.withdraw == nil && len(plan.downloads) != 0 {
				// Retain the original withdrawal barrier. Commit the actual
				// reduced witness set and dormant declarations separately to
				// this endpoint's scope. The caller must still verify it.
				plan.reduced = true
				out.Overlap = old
				scope.Write(prior.Sum(nil))
				// The endpoint binds every group. For this scope, membership
				// and inherited exits are explicit on rules, and switch
				// effects on either lane are already in the witness set.
				cfg := o.policy.Config()
				cfg.Groups = nil
				json.NewEncoder(scope).Encode(cfg)
			} else if !renew {
				return "overlap_recheck_required"
			} else {
				// Keep the bounded impact page, but never sign a changed set.
				out.State = "overlap_recheck_required"
			}
		} else if restored != 0 || orderRestored || old != "" {
			out.Overlap = hex.EncodeToString(combined.Sum(nil))
		}
		if w := o.withdraw; o.from == nil && w != nil && (len(w.Cuts) != restored || (w.Order.Domain != "") != orderRestored) {
			return "withdrawal_unproven"
		}
		if o.from == nil && (len(cuts) != 0 || o.move != nil || o.replay != nil) {
			if len(plan.downloads) > 0 {
				// Exact source and owner are significant even for identical targets.
				json.NewEncoder(scope).Encode(cuts)
			}
			// Resource changes need explicit revalidation even when
			// both symbolic targets keep the same display name.
			json.NewEncoder(scope).Encode(o.resources.ResourceBinding())
			out.scope = hex.EncodeToString(scope.Sum(nil))
		}
		if correction != nil {
			cut := correction.result()
			if (cut.Form == "text" || cut.Form == "omit_empty") && !o.uniqueAd(cut.Source) {
				cut.Form = "ambiguous_binding"
			}
			out.Correction = &cut
		}
		if len(plan.downloads) > 0 {
			out.indexSum = hex.EncodeToString(b.prefix.Sum(nil))
			// A shared stream can have different active source sets per view.
			ev := out.Evidence[1]
			ev.Complete = b.evidence.Complete
			return plan.finishDownloads(ev, out.Correction)
		}
		return ""
	}
	return plan
}

func (o *publicOrder) sweep(a, b *generation, cuts []PublicException, offset int, out *PublicReport, deadline time.Time) string {
	return walkSweeps(a, b, deadline, o.planSweep(a, b, cuts, offset, out))
}

type partitions struct {
	local []string
	stack []suffixFrame
	plans []*sweepPlan
}

// A memoized winner can have both exact and suffix witnesses. Classify
// each occurrence after memo lookup, independently of the previous witness.
func (c *PublicChange) trial(suffix uint64, b *generation) string {
	old, hit := &c.Before.Traffic, &c.After.Traffic
	if !old.protected() || !hit.claim() || !slices.Contains(strings.Split(hit.Hidden, ","), old.Source) {
		return ""
	}
	mask := b.bits[hit.Source]
	if mask != 0 && suffix&mask != 0 && downloadSource(hit.Source) &&
		(strings.HasSuffix(old.Source, "_domain") || strings.HasPrefix(old.Source, "rule:")) {
		return "order"
	}
	if mask != 0 && hit.Source == "ads_domain" {
		if suffix&mask == 0 {
			return "exact"
		}
		c.Limit = "ad_suffix"
	} else if mask != 0 && suffix&mask == 0 && downloadSource(hit.Source) {
		c.Limit = "exact_download"
	}
	return ""
}

func (p *partitions) check(name string, point sweepPoint) bool {
	if name == "" {
		return false
	}
	for _, term := range dnsSystemKeys {
		if termHit(term, name) {
			point.local = true
			break
		}
	}
	for _, plan := range p.plans {
		if !plan.check(name, point) {
			return false
		}
	}
	return true
}

func (p *partitions) visit(key string, exact, suffixMasks [2]uint64, deadline time.Time) string {
	for len(p.local) > 0 && (key == "" || p.local[0] < key) {
		if len(p.local)%128 == 0 && time.Now().After(deadline) {
			return "budget"
		}
		k := p.local[0]
		p.local = p.local[1:]
		if why := p.boundary(k, [2]uint64{}, [2]uint64{}, true); why != "" {
			return why
		}
	}
	local := len(p.local) > 0 && p.local[0] == key
	if local {
		p.local = p.local[1:]
	}
	return p.boundary(key, exact, suffixMasks, local)
}

func (p *partitions) boundary(key string, exact, suffixMasks [2]uint64, local bool) string {
	stack := p.stack
	for len(stack) > 0 && !strings.HasPrefix(key, stack[len(stack)-1].key) {
		last := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		if last.child != "" && !p.check(last.child+"."+sweepName(last.key), sweepPoint{
			hits: last.inherited, suffix: last.inherited[1], local: last.local, example: true,
			changed: last.inherited[0] != last.inherited[1],
		}) {
			return "incomplete"
		}
	}

	if key == "" {
		return ""
	}
	frame := suffixFrame{key: key}
	if len(stack) > 0 {
		frame.local = stack[len(stack)-1].local
		frame.inherited = stack[len(stack)-1].inherited
		// A descendant can be the first explicit term in a branch several
		// labels deeper. Account for it at every open ancestor.
		for i := range stack {
			f := &stack[i]
			label, _, _ := strings.Cut(key[len(f.key):], ".")
			if label == f.child {
				f.next++
				if !f.choose() {
					return "budget"
				}
			}
		}
	}
	suffix := local || suffixMasks != [2]uint64{}

	frame.local = frame.local || local
	for i := range suffixMasks {
		frame.inherited[i] |= suffixMasks[i]
	}
	if !p.check(sweepName(key), sweepPoint{
		hits:   [2]uint64{frame.inherited[0] | exact[0], frame.inherited[1] | exact[1]},
		suffix: frame.inherited[1], local: frame.local,
		changed: exact[0] != exact[1] || suffixMasks[0] != suffixMasks[1] || frame.inherited[0] != frame.inherited[1],
	}) {
		return "incomplete"
	}
	if suffix {
		if !frame.choose() {
			return "budget"
		}
		stack = append(stack, frame)
	}
	p.stack = stack
	return ""
}

// Pointer identity means the caller supplied one opened receipt. Two
// different files with equal headers must still be verified independently.
func walkSweeps(a, b *generation, deadline time.Time, plans ...*sweepPlan) string {
	return walkTogether(a, b, deadline, [2]*sweepPlan{}, plans...)
}

// Independent endpoint replays consume only their own rows. Feeding either
// replay the union of boundaries would change its scope and overlap hashes.
func walkTogether(a, b *generation, deadline time.Time, sides [2]*sweepPlan, plans ...*sweepPlan) string {
	var groups []*partitions
	var writers []*correctionWriter
	for _, plan := range plans {
		if plan.cut != nil {
			if len(writers) > 0 && slices.Equal(plan.cut.cuts, writers[0].cuts) {
				plan.cut = writers[0]
			} else {
				writers = append(writers, plan.cut)
			}
		}
		// Multiple saved views share this one candidate stream. The complete
		// download text depends only on its source, never on the exact keeps.
		for i, w := range plan.downloads {
			n := slices.IndexFunc(writers, func(v *correctionWriter) bool { return v.Source == w.Source })
			if n < 0 {
				writers = append(writers, w)
			} else {
				plan.downloads[i] = writers[n]
			}
		}
		var group *partitions
		for _, g := range groups {
			if slices.Equal(plan.local, g.local) {
				group = g
				break
			}
		}
		if group == nil {
			group = &partitions{local: plan.local}
			groups = append(groups, group)
		}
		group.plans = append(group.plans, plan)
	}
	streams := []*stream{newStream(a)}
	if a != b {
		streams = append(streams, newStream(b))
	}
	var single [2]*partitions
	for i, p := range sides {
		if p != nil {
			single[i] = &partitions{local: p.local, plans: []*sweepPlan{p}}
			streams[i].proof = streams[i].g.prefix
		}
	}
	// Continue the header digest with each authenticated candidate page
	// in physical order, never with point lookups or a second full read.
	for _, plan := range plans {
		if plan.verifyPrior {
			streams[0].proof = a.prefix
		}
		if len(plan.downloads) > 0 {
			streams[len(streams)-1].proof = b.prefix
		}
	}
	for steps := 0; ; steps++ {
		if steps%128 == 0 && time.Now().After(deadline) {
			return "budget"
		}
		key := ""
		for i, s := range streams {
			if len(s.rows) == 0 && !s.g.evidence.Complete {
				if !s.advance() {
					return "integrity"
				}
				if one := single[i]; one != nil {
					if why := one.replayPage(s, deadline); why != "" {
						return why
					}
				}
			}
			if len(s.rows) > 0 && (key == "" || s.rows[0].key < key) {
				key = s.rows[0].key
			}
		}

		var exact, suffix [2]uint64
		for i, s := range streams {
			if len(s.rows) == 0 || s.rows[0].key != key {
				continue
			}
			row := s.rows[0]
			s.rows = s.rows[1:]
			exact[i], suffix[i] = row.exact, row.suffix
			if a == b {
				exact[1], suffix[1] = row.exact, row.suffix
			}
			if a == b || i == 1 {
				for _, w := range writers {
					w.row(row)
				}
			}
		}
		for _, group := range groups {
			if why := group.visit(key, exact, suffix, deadline); why != "" {
				return why
			}
		}
		if key == "" {
			break
		}
	}
	if time.Now().After(deadline) {
		return "budget"
	}
	for _, plan := range plans {
		if why := plan.finish(); why != "" {
			return why
		}
	}
	return ""
}

func (p *partitions) replayPage(s *stream, deadline time.Time) string {
	plan := p.plans[0]
	for _, row := range s.rows {
		if plan.cut != nil {
			plan.cut.row(row)
		}
		for _, w := range plan.downloads {
			w.row(row)
		}
		if why := p.visit(row.key, [2]uint64{row.exact, row.exact}, [2]uint64{row.suffix, row.suffix}, deadline); why != "" {
			return why
		}
	}
	if s.g.evidence.Complete {
		if why := p.visit("", [2]uint64{}, [2]uint64{}, deadline); why != "" {
			return why
		}
		return plan.finish()
	}
	return ""
}
