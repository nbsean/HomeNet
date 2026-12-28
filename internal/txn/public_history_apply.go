// SPDX-License-Identifier: GPL-3.0-or-later
package txn

import (
	"path/filepath"

	"github.com/nbsean/HomeNet/internal/compiler"
	"github.com/nbsean/HomeNet/internal/intent"
	"github.com/nbsean/HomeNet/internal/platform"
)

// A history selection is not an ordinary saved edit or an upstream grant.
// Keep its proposed intent in private staging until commitReady has checked
// the loaded runtime. The pending snapshot and both sealed documents remain
// available through registration, including recovery in a different process.
type historyInput struct {
	source string
	mode   compiler.Mode
	data   []byte
}

func (e *Engine) CheckHistory(md compiler.Mode, raw []byte, from, to *PublicGeneration, report *compiler.PublicReport, match func(map[string]string, string) bool) bool {
	old := compiler.DetectMode(e.etcDir())
	m, err := compiler.Applied(e.v4Staging())
	if err != nil || !from.Matches(&m) || !old.V4() || old.IntentSHA256 != m.IntentSHA256 || old.SecretsSHA256 != md.SecretsSHA256 ||
		m.SecretsSHA256 != old.SecretsSHA256 || md.IntentSHA256 != platform.SHA256Hex(raw) || !e.intact(to) || !e.runtimePins(map[string]bool{}, from.Index, nil) {
		return false
	}
	if !e.checkForSwitch(md, old, to.Index, report, match, true) {
		return false
	}
	p := e.public
	p.history = &historyInput{source: old.IntentSHA256, mode: md, data: raw}
	p.claim.Next.Proof = to.Proof
	p.claim.Next.Origin = to.ID
	return true
}

func (e *Engine) historyClaim(l *PublicLedger, c *PublicClaim) bool {
	h := e.History(l)
	if h == nil || h.Branch == nil || h.RecordOnly || !e.BranchReady(h) {
		return false
	}
	a, b := h.Branch, &c.Next
	return a.ID == b.Origin && a.ID != b.ID && a.Proof == b.Proof && a.Index == b.Index && a.Fix == b.Fix && a.Cut == b.Cut && a.Sum == b.Sum && a.Effect == b.Effect &&
		h.Docs[c.Before.ID].Intent == e.public.history.source
}

func (h *historyInput) publish(e *Engine) bool {
	p := intent.Path(e.etcDir())
	return platform.PrivateDigestMatches(p, h.source, intent.MaxFileBytes) && platform.WritePrivateFile(p, h.data) == nil && platform.MatchesPrivateFile(p, h.data)
}

// A history event also publishes an intent. Restore its predecessor only
// when that event still owns the saved revision. A later saved edit belongs
// to its author. Re-encode deterministically so recovery can resume after
// either atomic write without reverting the revision (ABA).
func (e *Engine) rollbackIntent(snap string, m compiler.Manifest) (string, bool) {
	l, key := ReadLedger(e.ledgerPath())
	if key == "" {
		return "", false
	}
	c := l.Claim
	if c == nil {
		return m.IntentSHA256, true
	}
	point, from := e.rollbackPoint(c, filepath.Base(snap))
	if from.Origin == "" {
		return m.IntentSHA256, true
	}
	dir := e.etcDir()
	if e.public == nil && e.predecessorCheck == nil && e.resumeSource == nil {
		lock, err := platform.TryLockFileNoFollow(platform.JoinPath(dir, intent.LockName))
		if err != nil {
			return "", false
		}
		defer lock.Close()
	}
	if _, now := ReadLedger(e.ledgerPath()); now != key || platform.PairPending(dir) {
		return "", false
	}
	h := e.history(&l, false)
	if h == nil {
		return "", false
	}
	plan := eventRollback{}
	if !plan.prepare(e, h, from, m) {
		return "", false
	}
	if plan.independent {
		e.Warn("保留独立保存稿，未应用。请重新复核后再生效")
	}
	if plan.data == nil {
		return h.Docs[m.GenerationID].Intent, true
	}
	path := intent.Path(dir)
	raw := plan.data
	if plan.write && (platform.WritePrivateFile(path, raw) != nil || !platform.MatchesPrivateFile(path, raw)) {
		return "", false
	}
	d := h.Docs[m.GenerationID]
	digest := platform.SHA256Hex(raw)
	if d.Intent != digest {
		m.IntentSHA256 = digest
		if a := &point.Before; a.Seal != "" {
			// Rolling back a history event advances the saved revision.
			// Rebind the same verified target, never the departing branch.
			if !a.Matches(&m) || !e.fallback.current(a) {
				return "", false
			}
			a.Seal = a.ProjectionBinding(e.fallback.storage, l.Owned[a.Proof], digest, m.SecretsSHA256)
			if a.Seal == "" {
				return "", false
			}
		}
		if e.keepDoc(h, m, raw) != "" || e.storeHistory(&l, h, c) != "" || l.Commit(e.ledgerPath(), key) == "" {
			return "", false
		}
	}
	return digest, true
}

// Plan the saved-document part without mutating it, both before approval
// and on recovery. An already written successor is safe to finish.
type eventRollback struct {
	data               []byte
	write, independent bool
}

func (plan *eventRollback) prepare(e *Engine, h *PublicHistory, from *PublicGeneration, m compiler.Manifest) bool {
	dir := e.etcDir()
	d := h.Docs[m.GenerationID]
	path := intent.Path(dir)
	if d.Intent == m.IntentSHA256 && platform.PrivateDigestMatches(path, d.Intent, intent.MaxFileBytes) {
		// Startup failed before the saved document changed.
		return true
	}
	if !e.validDoc(d) || d.Secrets != m.SecretsSHA256 {
		return false
	}
	prior, ok := e.HistoryIntent(h, m.GenerationID, nil)
	if !ok {
		return false
	}
	event, ok := e.HistoryIntent(h, from.ID, nil)
	if !ok {
		return false
	}
	raw, err := intent.Encode(prior.Doc, event.Revision+1)
	if err != nil {
		return false
	}
	digest := platform.SHA256Hex(raw)
	if d.Intent != m.IntentSHA256 && d.Intent != digest {
		return false
	}
	if platform.PrivateDigestMatches(path, event.SHA256, intent.MaxFileBytes) {
		plan.write = true
	} else if !platform.MatchesPrivateFile(path, raw) {
		// A different document may have been saved by an earlier writer in
		// the interruption window, using the revision reserved for the
		// unpublished event. It does not own either endpoint. Preserve its
		// exact bytes, register only the snapshot intent and require review.
		saved, err := intent.Load(dir, nil)
		if err != nil || !saved.Valid || saved.SHA256 == event.SHA256 ||
			!platform.PrivateDigestMatches(path, saved.SHA256, intent.MaxFileBytes) {
			return false
		}
		collision := saved.Revision == event.Revision && prior.Revision+1 == event.Revision &&
			d.Intent == m.IntentSHA256 && h.Docs[from.ID].Secrets == d.Secrets
		if !collision && saved.Revision <= event.Revision {
			return false
		}
		plan.independent = true
		return true
	}
	plan.data = raw
	return true
}
