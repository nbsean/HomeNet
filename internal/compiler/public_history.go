// SPDX-License-Identifier: GPL-3.0-or-later
package compiler

import (
	"bytes"
	"encoding/json"
	"maps"
	"slices"
	"time"
)

// CompareHistory runs only after both independent replays have verified their
// own active sources and corrections. This report cannot be compiled: there
// is no fileBinding, receipt, authorization, or proposal behind it.
func CompareHistory(doc [2]map[string]any, files [2]PublicFile, recipes [2]*PublicRecipe, domain string, offset int) PublicReport {
	out := PublicReport{State: "incomplete"}
	var orders [2]*publicOrder
	var gens [2]*generation
	for i, p := range recipes {
		if p.downloads() {
			return PublicReport{State: "runtime_guard_required"}
		}
		g, why := readIndex(files[i])
		if why != "" {
			out.State = why
			return out
		}
		o, ok := publicSequence(doc[i])
		if !ok {
			return out
		}
		o.replay = p
		if p != nil && p.Order != nil {
			s, pos, why := subgroupPosition(doc[i], *p.Order, p.Subgroup, false)
			if why != "" {
				return out
			}
			o.priorOrder, ok = publicSequenceFor(doc[i], &PublicPreserve{PublicException: *p.Order, Subgroup: s, Effective: pos})
			if !ok {
				return out
			}
		}
		gens[i], orders[i] = g, o
	}
	a, b := gens[0], gens[1]
	o := orders[1]
	o.from = orders[0]
	out.CurrentLock, out.CandidateLock = a.version, b.version
	out.CurrentRevision, out.CandidateRevision = a.revision, b.revision
	if domain != "" {
		if !a.point(domain) || !b.point(domain) {
			return out
		}
		change := o.compare(domain, a, b, PublicException{})
		out.Query = &change
	}
	out.State = "compared"
	if why := o.sweep(a, b, nil, offset, &out, time.Now().Add(5*time.Second)); why != "" {
		return PublicReport{State: why}
	}
	o.pagePaths(&out)
	return out
}

func (o *publicOrder) pagePaths(delta *PublicReport) {
	// A comparison page need not have a point query. Resolve just the
	// displayed hits, from their own endpoint, after approval binding.
	if delta.Query == nil && len(delta.Changes) != 0 {
		var before, after []*PublicResult
		for i := range delta.Changes {
			c := &delta.Changes[i]
			before = append(before, &c.Before)
			after = append(after, &c.After)
		}
		delta.attachPaths(o.from.queryPaths(before...), o.queryPaths(after...))
	}
}

// CompareSaved reconstructs both endpoints against ONE retained file. Each
// endpoint must pass the normal replay checks before its private binding
// can be used. The third report is display-only, as in CompareHistory.
func CompareSaved(docs [2]map[string]any, file PublicFile, fix *PublicRecipe, domain string, offset int) (PublicReport, PublicReport, PublicReport) {
	return compareRetained(docs, file, fix, fix, domain, offset)
}

func compareRetained(docs [2]map[string]any, file PublicFile, fix, target *PublicRecipe, domain string, offset int) (PublicReport, PublicReport, PublicReport) {
	var old, next preparedReview
	var delta PublicReport
	g, why := readIndex(file)
	if why != "" {
		return PublicReport{}, PublicReport{State: why}, delta
	}
	files := [2]PublicFile{file, file}
	base := reviewBase{recipe: fix}
	// The same directory is used throughout. Private source markings are
	// per endpoint and may differ, even when the projection is unchanged.
	old.a, old.b = g, g
	old.prepare(docs[0], files, "", nil, PublicException{}, 0, false, base)
	if old.plan == nil {
		return old.out, PublicReport{State: "unproven_baseline"}, delta
	}
	prior := *g.evidence
	prior.Sources = append([]SourceEvidence(nil), prior.Sources...)
	old.out.Evidence = [2]*IndexEvidence{&prior, &prior}
	base.recipe = target
	next.a, next.b = g, g
	next.prepare(docs[1], files, domain, nil, PublicException{}, offset, false, base)
	if next.plan == nil {
		return PublicReport{}, next.out, delta
	}
	// A replay may not discard or replace a recipe item. Compare the
	// effective orders using the existing history semantics.
	o := *next.order
	o.compareRetainedFrom(old.order)
	if fix.downloads() && fix.Overlap != "" && fix.Key() == target.Key() {
		o.pause = singlePause(docs)
	}
	delta.CurrentLock, delta.CandidateLock = g.version, g.version
	delta.CurrentRevision, delta.CandidateRevision = g.revision, g.revision
	if domain != "" {
		// Preserve the saved replay's unmodified and pre-reorder witnesses
		// without replacing the actual before/after policy comparison.
		g.hits = next.queryHits
		change := o.compare(domain, g, g, PublicException{})
		change.Raw, change.Unordered = next.out.Query.Raw, next.out.Query.Unordered
		delta.attachPaths(old.order.queryPaths(&change.Before), next.order.queryPaths(&change.After, change.Raw, change.Unordered))
		delta.Query = &change
	}
	if o.pause != nil {
		// A single user query cannot establish a batch witness.
		o.pause.seen = false
	}
	delta.State = "compared"
	plan := o.planSweep(g, g, nil, offset, &delta)
	if why := walkSweeps(g, g, time.Now().Add(5*time.Second), old.plan, next.plan, plan); why != "" {
		return PublicReport{}, PublicReport{State: why}, PublicReport{}
	}
	prior.Complete, prior.Read = g.evidence.Complete, g.evidence.Read
	old.finish("")
	// Only the paired sweep can establish a new scope for a suspended
	// overlap. Never grant this exception to an isolated replay.
	if old.plan.reduced != next.plan.reduced {
		if o.pause != nil && o.pause.seen && o.pause.resume == old.plan.reduced &&
			delta.State == "compared" && old.out.DownloadPreview() && !old.out.ScopeChanged {
			next.plan.allowPause = true
		} else {
			why = "overlap_recheck_required"
		}
	}
	next.finish(why)
	// A comparison can be displayed while both reports still prohibit
	// activation. Never compare against a drifted registered download.
	guarded := old.out.DownloadPreview() && !old.out.ScopeChanged && next.out.DownloadPreview()
	ready := old.out.State == "reviewable" && next.out.State == "reviewable"
	if (!guarded && !ready) || next.out.Recipe().Key() != target.Key() {
		return old.out, next.out, PublicReport{}
	}
	o.pagePaths(&delta)
	delta.Evidence = [2]*IndexEvidence{&prior, g.evidence}
	return old.out, next.out, delta
}

type pauseReview struct {
	owner        string
	resume, seen bool
}

// Compare normalized documents with just one parent switch and the
// monotonic revision factored out. Never mutate the saved or live input.
func singlePause(docs [2]map[string]any) *pauseReview {
	left := listField(mapField(docs[0], "business"), "groups")
	cfg := mapField(docs[1], "business")
	right := listField(cfg, "groups")
	if len(left) != len(right) {
		return nil
	}
	for i, v := range left {
		a, b := asMap(v), asMap(right[i])
		if a["disabled"] == b["disabled"] {
			continue
		}
		g := maps.Clone(b)
		if a["disabled"] == true {
			g["disabled"] = true
		} else {
			delete(g, "disabled")
		}
		rows, cfg, doc := slices.Clone(right), maps.Clone(cfg), maps.Clone(docs[1])
		rows[i] = g
		cfg["groups"] = rows
		doc["business"] = cfg
		if rev, ok := docs[0]["revision"]; ok {
			doc["revision"] = rev
		} else {
			delete(doc, "revision")
		}
		// All other fields, including dormant rules and DNS overrides,
		// must still match the normalized JSON of the active endpoint.
		before, err := json.Marshal(docs[0])
		restored, restoreErr := json.Marshal(doc)
		if err == nil && restoreErr == nil && bytes.Equal(before, restored) {
			return &pauseReview{owner: strField(a, "id"), resume: a["disabled"] == true}
		}
		break
	}
	return nil
}

// Only the acknowledged personal owner may disappear behind the exact
// same claim on both lanes. Look through that claim on both sides so a
// takeover, another claim or an unknown DNS result remains blocking.
func (o *publicOrder) checkPause(c *PublicChange, g *generation) bool {
	live, quiet := &c.Before, &c.After
	active, paused := o.from, o
	if o.pause.resume {
		live, quiet, active, paused = quiet, live, paused, active
	}
	h := &live.Traffic
	if !h.claim() || h.Source != live.DNS.Source || h.Hidden == "" || h.Hidden != live.DNS.Hidden {
		return false
	}
	without := *live
	without.Traffic.Hidden, without.DNS.Hidden = "", ""
	if without != *quiet || h.Unknown != "" || live.DNS.Unknown != "" {
		return false
	}
	selected, err := active.policy.Query(c.Domain)
	if err != nil || selected.Kind != "personal" || "rule:"+selected.First != h.Hidden || selected.Owner != o.pause.owner {
		return false
	}
	after := paused.lookup(g, c.Domain, PublicException{Domain: c.Domain, Source: h.Source})
	return after.Traffic.Kind == "default" && after.DNS.Kind == "default"
}

func samePath(a, b ConfiguredPath) bool {
	if a.Path == nil || b.Path == nil {
		return a.Path == b.Path
	}
	return *a.Path == *b.Path
}

func (delta *PublicReport) attachPaths(previous, current map[string]ConfiguredPath) {
	delta.Paths = current
	for target, path := range previous {
		after, ok := delta.Paths[target]
		if !ok {
			delta.Paths[target] = path
		} else if path.Action != after.Action || path.Selection != after.Selection || !samePath(path, after) {
			if delta.PriorPaths == nil {
				delta.PriorPaths = map[string]ConfiguredPath{}
			}
			delta.PriorPaths[target] = path
		}
	}
}
