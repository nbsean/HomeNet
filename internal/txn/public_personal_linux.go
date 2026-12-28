// SPDX-License-Identifier: GPL-3.0-or-later
//go:build linux

package txn

import (
	"context"
	"maps"
	"os"
	"path/filepath"
	"time"

	"github.com/nbsean/HomeNet/internal/compiler"
	"github.com/nbsean/HomeNet/internal/intent"
	"github.com/nbsean/HomeNet/internal/platform"
)

// OpenSavedProjection accepts the already opened, retained proof, not a
// candidate slot. Compare both intents in the same sweep that verifies the
// registered policy. The caller owns all three locks and the descriptor.
func (e *Engine) OpenSavedProjection(head, id string, file compiler.PublicFile, pair *compiler.ProjectionComparison, owner func(string, string, string) string) (*PublicGeneration, intent.Loaded, func()) {
	f, ok := file.Reader.(*os.File)
	if !ok || f == nil || e.release == nil || e.sealed != nil || e.fallback != nil || pair == nil || !pair.Saved {
		return nil, intent.Loaded{}, nil
	}
	r := projectionRead{pair: pair, proof: f}
	g, _, _ := e.readProjection(head, id, ProjectionActive, nil, compiler.Env{}, owner, &r)
	if g == nil || g.Index != file.Receipt || r.view.frozen.IndexBytes() != file.Size {
		return nil, intent.Loaded{}, nil
	}
	return g, r.prior, e.holdProjection(&r.view, nil)
}

// Personal changes never add files. Withdrawal can replace only the ad
// cut. Bind the confirmed inputs to retained assets and the new YAML;
// the generated file is verified separately, including its own ticket.
func (e *Engine) SavedProjection(md compiler.Mode, r *compiler.PublicReport) (*compiler.FrozenProjections, map[string]string, string) {
	v := e.sealed
	if v == nil || len(v.live) == 0 || !v.current(&v.source) || r == nil || !r.Replay || !r.DownloadPreview() {
		return nil, nil, ""
	}
	skel, env, ok := e.publicEnv(e.publicContext(), md)
	if !ok {
		return nil, nil, ""
	}
	p, err := r.LocalProjections(md, skel, env, v.source.Index)
	if err != nil {
		return nil, nil, ""
	}
	a, work := p.Retained()
	g := &v.source
	count := len(v.assets)
	if r.Withdrawal == nil {
		if a.Fix != g.Fix || a.Modified != g.Modified || a.Cut != g.Cut {
			return nil, nil, ""
		}
	} else {
		if g.Cut != "" && g.Cut != a.Cut {
			count--
		}
		if cut := p.ReplacementCut(g); cut != nil {
			// Recheck the whole batch. Count the sealed texts only once,
			// with their own slots, never as HTTP inputs or new copies.
			inputs := p.Inputs()
			inputs.Assets = maps.Clone(work)
			for _, f := range inputs.Batch {
				delete(inputs.Assets, f.Rel)
			}
			l, key := ReadLedger(e.ledgerPath())
			if key == "" {
				return nil, nil, ""
			}
			if _, _, why := e.checkInventory(e.publicContext(), inputs, &l, a.Index); why != "" {
				return nil, nil, ""
			}
			rel, _, _ := cut.Derived()
			delete(work, rel)
		}
	}
	if a.Proof != g.Proof || a.Index != g.Index || len(work) != count {
		return nil, nil, ""
	}
	for name, sum := range work {
		prior := v.assets[name]
		if prior == "" || sum != "" && sum != prior {
			return nil, nil, ""
		}
		work[name] = prior
	}
	if !v.current(g) || e.ledgerPending() {
		return nil, nil, ""
	}
	return p, work, a.Sum
}

// CheckSavedProjection stages a personal edit from the active sweep only.
// No candidate slots, download caches or public grant.
// Prove the existing rollback target with its private intent, not the edit.
func (e *Engine) CheckSavedProjection(head string, md compiler.Mode, prior intent.Loaded, r *compiler.PublicReport, match func(map[string]string, string) bool, owner func(string, string, string) string) bool {
	if e.public != nil || e.PublicExpired() || match == nil || owner == nil || e.sealed == nil || e.fallback != nil || platform.PairPending(e.etcDir()) {
		return false
	}
	v := e.sealed
	doc, secrets := v.frozen.Document()
	if prior.SHA256 != doc || r == nil || (doc == md.IntentSHA256) != (r.Withdrawal != nil) || md.SecretsSHA256 != secrets {
		return false
	}
	f, work, sum := e.SavedProjection(md, r)
	if f == nil || !match(work, sum) {
		return false
	}
	ctx, cancel := context.WithTimeout(e.publicContext(), 45*time.Second)
	defer cancel()
	l, key := ReadLedger(e.ledgerPath())
	a := &v.source
	if key == "" || key != head || !v.current(a) || e.ledgerPending() {
		return false
	}
	p := &ProjectionCandidate{frozen: f, owner: owner, ticket: pinFile(filepath.Join(e.etcDir(), "public-rule-tickets", a.Index))}
	live := md
	live.Intent, live.IntentSHA256 = prior, doc
	pins := e.runtimeInputs(ctx, a, live)
	if pins == nil || !p.pinBranch(e, &l, head, owner) || !v.preflight(live) {
		return false
	}
	inputs := work
	matchCut := func(files map[string]string, key string) bool {
		return v.current(a) && p.current() && match(files, key)
	}
	work = e.preflightRetained(ctx, f, md, inputs, sum, f.ReplacementCut(a), matchCut)
	if work == nil {
		return false
	}
	pins = appendPins(pins, v.live...)
	pins = appendPins(pins, v.pins...)
	raw := f.Generation()
	seal := e.checkProjectionFiles(f, &l, &raw, work, owner, v.proof.info, nil)
	if seal == "" || !stableInputs(pins) || !p.current() || !match(inputs, sum) || e.ledgerPending() {
		return false
	}
	p.record = (&ProjectionRecord{Generation: raw, Seal: seal}).prepare(f)
	return p.stage(e, ctx, head, r, a, pins)
}
