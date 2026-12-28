// SPDX-License-Identifier: GPL-3.0-or-later
package compiler

import (
	"encoding/hex"
	"encoding/json"
	"os"
	"time"
)

// ProjectionBinding is issued after assigning the generation and retaining
// the index. Neither the storage witness nor the checked endpoint is saved.
// The exact active subset is already committed by storage and recompiled
// from the proof. Omitting Files also prevents raw MRS-only fallback.
func (a PublicGeneration) ProjectionBinding(storage, ticket, intent, secrets string) string {
	if !ValidGenerationID(a.ID) || a.Origin != "" && (!ValidGenerationID(a.Origin) || a.ID == a.Origin) ||
		len(a.Files) != 0 || !hexID(storage, 64) || !hexID(a.Proof, 64) || !hexID(a.Index, 64) ||
		len(ticket) != 128 || ticket[:64] != a.Index || !hexID(ticket[64:], 64) || !hexID(intent, 64) || !hexID(secrets, 64) {
		return ""
	}
	a.Seal = ""
	b, _ := json.Marshal([]any{a, storage, ticket, intent, secrets})
	return sha256Hex(b)
}

// ProjectionComparison is an optional, internal comparison against a
// predecessor. Both sides must independently prove their own seals before
// the transaction exposes the comparison. It carries no execution permit.
type ProjectionComparison struct {
	HistoryBasis         string            `json:"-"`
	History              bool              `json:"-"`
	Reinstate            bool              `json:"-"`
	Remove               *Withdrawal       `json:"-"`
	Saved                bool              `json:"-"`
	Target               map[string]any    `json:"-"`
	Destination          *PublicGeneration `json:"-"`
	Correction           *PublicRecipe     `json:"-"`
	File                 PublicFile        `json:"-"`
	Proof, Domain        string
	Offset               int
	Before, After, Delta PublicReport
}

// VerifyProjection verifies a single selected endpoint. Replay and compile
// privately before calling the file verifier. Neither provisional registration
// nor a recipe escapes unless the recomputed storage witness matches the
// original binding. A history branch uses its own recipe, not the latest claim.
func (a PublicGeneration) VerifyProjection(pair *ProjectionComparison, r *PublicRecipe, md Mode, file PublicFile, skeleton []byte, env Env, ticket string, verify func(*FrozenProjections) string) (*PublicGeneration, *PublicRecipe) {
	target := pair != nil && pair.Destination != nil && pair.Destination.ID == a.ID
	if pair != nil && !target {
		pair.Before, pair.After, pair.Delta = PublicReport{}, PublicReport{}, PublicReport{}
	}
	if verify == nil || !r.downloads() || !hexID(a.Seal, 64) || a.Index != file.Receipt || !md.V4() {
		return nil, nil
	}
	p, ok := a.recipe(r)
	if !ok {
		return nil, nil
	}
	var check PublicReport
	var result *ProjectionComparison
	if pair == nil {
		check = ReplayPublic(md.Intent.Doc, [2]PublicFile{file, file}, "", p, 0)
	} else if target {
		// The previous sweep authenticated both descriptors. Reuse only
		// the target's own internal report on that very same open file.
		f, ok := file.Reader.(*os.File)
		check = pair.After
		if !ok || f == nil || check.index.Reader != f || check.index.Size != file.Size || !check.Replay {
			return nil, nil
		}
	} else {
		copy := *pair
		result = &copy
		check = result.replay(md, file, p)
	}
	if !check.DownloadPreview() || check.ScopeChanged || check.indexSum != a.Proof || check.guarded.Key() != a.Fix {
		return nil, nil
	}
	f, err := check.LocalProjections(md, skeleton, env, a.Index)
	if err != nil || a.Seal != a.ProjectionBinding(verify(f), ticket, md.IntentSHA256, md.SecretsSHA256) {
		return nil, nil
	}
	a.verified = a.identity()
	if result != nil {
		// The right side is usable only in a personal transaction against
		// this exact, authenticated endpoint. A replay alone cannot set it.
		if result.Saved && (result.Delta.State == "compared" || result.After.Withdrawal != nil && result.After.DownloadPreview()) {
			result.After.savedFrom = a.verified
		}
		*pair = *result
	}
	p.endpoint = a.verified
	return &a, p
}

// Compare effective orders, including both endpoints' individual DNS
// choices and subgroup moves. One pass per open file.
func (v *ProjectionComparison) replay(md Mode, file PublicFile, fix *PublicRecipe) PublicReport {
	if v.Saved {
		if v.History || v.Reinstate || v.Destination != nil || v.File.Reader != nil || v.File.Receipt != "" || v.Proof != "" || v.Correction != nil || (v.Target == nil) != (v.Remove != nil) {
			return PublicReport{}
		}
		if v.Remove != nil {
			var active preparedReview
			v.After = reviewWithdrawal(md.Intent.Doc, [2]PublicFile{file, file}, v.Domain, fix, v.Offset, v.Remove, &active)
			v.Before = active.out
			return v.Before
		}
		v.Before, v.After, v.Delta = CompareSaved([2]map[string]any{md.Intent.Doc, v.Target}, file, fix, v.Domain, v.Offset)
		return v.Before
	}
	if v.Remove != nil || v.History && (v.Reinstate || v.Destination == nil) {
		return PublicReport{}
	}
	var target *PublicRecipe
	if v.Destination != nil {
		var ok bool
		target, ok = v.Destination.recipe(v.Correction)
		if !ok || !target.downloads() || target.Receipt != v.File.Receipt || v.Destination.Proof != v.Proof {
			return PublicReport{}
		}
	}
	if file.Receipt == v.File.Receipt {
		opened, ok := file.Reader.(*os.File)
		if !ok || opened == nil || v.File.Reader != opened || v.File.Size != file.Size || target == nil || !v.History && (fix.Key() != target.Key()) != v.Reinstate || v.Reinstate && !target.includes(fix) {
			return PublicReport{}
		}
		v.Before, v.After, v.Delta = compareRetained([2]map[string]any{md.Intent.Doc, v.Target}, file, fix, target, v.Domain, v.Offset)
		if v.Delta.State != "compared" || v.After.ScopeChanged || v.After.indexSum != v.Proof {
			return PublicReport{}
		}
		return v.Before
	}
	if v.Reinstate {
		return PublicReport{}
	}
	var before, after preparedReview
	before.prepare(md.Intent.Doc, [2]PublicFile{file, file}, v.Domain, nil, PublicException{}, 0, false, reviewBase{recipe: fix})
	after.prepare(v.Target, [2]PublicFile{v.File, v.File}, v.Domain, nil, PublicException{}, 0, false, reviewBase{recipe: target})
	if before.plan == nil || after.plan == nil || before.a != before.b || after.a != after.b {
		return PublicReport{}
	}
	a, b := before.a, after.a
	o := *after.order
	o.compareRetainedFrom(before.order)
	d := PublicReport{State: "compared", CurrentLock: a.version, CandidateLock: b.version, CurrentRevision: a.revision, CandidateRevision: b.revision}
	if v.Domain != "" {
		a.hits, b.hits = before.queryHits, after.queryHits
		row := o.compare(v.Domain, a, b, PublicException{})
		d.Query = &row
	}
	plan := o.planSweep(a, b, nil, v.Offset, &d)
	if walkTogether(a, b, time.Now().Add(5*time.Second), [2]*sweepPlan{before.plan, after.plan}, plan) != "" || hex.EncodeToString(b.prefix.Sum(nil)) != v.Proof {
		return PublicReport{}
	}
	before.finish("")
	after.finish("")
	if after.out.ScopeChanged || target == nil && (after.out.State != "reviewable" || after.out.Recipe() != nil) ||
		target != nil && (!after.out.DownloadPreview() || target.Key() != after.out.guarded.Key()) {
		return PublicReport{}
	}
	o.pagePaths(&d)
	v.Before, v.After, v.Delta = before.out, after.out, d
	return before.out
}
