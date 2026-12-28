// SPDX-License-Identifier: GPL-3.0-or-later
//go:build linux

package txn

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"time"

	"github.com/nbsean/HomeNet/internal/compiler"
	"github.com/nbsean/HomeNet/internal/intent"
	"github.com/nbsean/HomeNet/internal/platform"
	"github.com/nbsean/HomeNet/internal/vault"
)

// Predecessors come from last. A historical branch is neither selected
// nor authorized by the last rollback marker. Both share one proof pass.
func (e *Engine) OpenProjectionEdge(head, domain string, offset int, owner func(string, string, string) string) (*compiler.ProjectionComparison, func(), string) {
	return e.OpenProjectionPair(head, domain, offset, ProjectionClaim, owner)
}

// The caller holds the intent, transaction and heavy locks.
func (e *Engine) OpenProjectionPair(head, domain string, offset int, role ProjectionRole, owner func(string, string, string) string) (*compiler.ProjectionComparison, func(), string) {
	const unavailable = "projection_unverified"
	l, key := ReadLedger(e.ledgerPath())
	c := l.Claim
	if e.ledgerPending() {
		return nil, nil, "recovery_required"
	}
	if key == "" || key != head || c == nil || e.sealed != nil || e.fallback != nil || e.release == nil || c.Next.Seal == "" {
		return nil, nil, unavailable
	}
	m, err := compiler.Applied(e.v4Staging())
	h := e.History(&l)
	if err != nil || h == nil {
		return nil, nil, unavailable
	}
	source, _ := c.Endpoint(m)
	if source == nil || source.Seal == "" {
		return nil, nil, "unproven_baseline"
	}
	var a *PublicGeneration
	var fix *compiler.PublicRecipe
	var barrier bool
	switch role {
	case ProjectionBranch:
		a, fix = h.Branch, h.Recipe
		if a == nil || h.RecordOnly || a.Seal == "" || a.ID == source.ID {
			return nil, nil, "record_only"
		}
	case ProjectionClaim:
		ref := markerRef(e.backup("last"))
		point, leaving := e.rollbackPoint(c, ref)
		if ref == "" || ref != point.Snapshot || source != leaving {
			return nil, nil, "no_predecessor"
		}
		a, barrier = &point.Before, point.Barrier
		fix = c.Recipes[a.Fix]
		if barrier && (a.Seal == "" || a.Index != source.Index || a.Proof != source.Proof) {
			return nil, nil, "withdrawal_barrier"
		}
	default:
		return nil, nil, unavailable
	}
	if a.Index == "" || a.Seal == "" && (a.Modified || a.Fix != "") || len(a.Proof) != 64 || filepath.Base(a.Proof) != a.Proof {
		return nil, nil, "unsupported_predecessor"
	}
	st, sum, err := vault.LoadWithDigest(e.etcDir(), true)
	d := h.Docs[a.ID]
	if barrier && d.Intent != h.Docs[source.ID].Intent {
		return nil, nil, unavailable
	}
	if err != nil || sum != d.Secrets {
		return nil, nil, "credentials_changed"
	}
	doc, ok := e.HistoryIntent(h, a.ID, st)
	if !ok {
		return nil, nil, "invalid_history_intent"
	}
	f, info, err := platform.OpenRegularRead(platform.JoinPath(e.etcDir(), a.ProofName()), compiler.PublicIndexBytes)
	if err != nil {
		return nil, nil, "missing_files"
	}
	keep := false
	defer func() {
		if !keep {
			f.Close()
		}
	}()
	if !platform.PrivateRuleFile(info) || l.Owned[a.Proof] != proofTicket(a.Index, info) {
		return nil, nil, unavailable
	}
	var r projectionRead
	r.pair = &compiler.ProjectionComparison{
		Target: doc.Doc, Reinstate: barrier, History: role == ProjectionBranch || source.Origin != "" && !barrier && a.Seal != "",
		Domain: domain, Offset: offset, Proof: a.Proof,
		File: compiler.PublicFile{Reader: f, Size: info.Size(), Receipt: a.Index},
	}
	if a.Seal != "" {
		r.pair.Destination, r.pair.Correction = a, fix
	}
	// A personal successor shares the exact retained proof. Reuse its
	// one open descriptor, while checking each policy and seal separately.
	if a.Index == source.Index && a.Seal != "" && a.Proof == source.Proof {
		r.proof = f
	}
	g, _, why := e.readProjection(head, source.ID, ProjectionActive, nil, compiler.Env{}, owner, &r)
	if g == nil {
		return nil, nil, why
	}
	v := &r.view
	v.pins = appendPins(v.pins, txFile{f.Name(), info}, pinFile(e.historyPath(d.Slot)))
	var target *projectionView
	if a.Seal != "" {
		to := projectionRead{pair: r.pair, proof: f}
		b, _, why := e.readProjection(head, a.ID, role, nil, compiler.Env{}, owner, &to)
		if b == nil {
			if r.proof != f {
				r.proof.Close()
			}
			return nil, nil, why
		}
		target = &to.view
		target.branch = role == ProjectionBranch
		target.document = to.prior
		// A manual return from a history event may publish the prior
		// personal settings at a new revision. Only a new proof can
		// certify that changed seal in the rollback receipt.
		if role == ProjectionClaim && source.Origin != "" {
			target.refresh = func(ref string) bool {
				_, key := ReadLedger(e.ledgerPath())
				next := projectionRead{recovery: ref}
				g, _, _ := e.readProjection(key, a.ID, ProjectionClaim, nil, compiler.Env{}, owner, &next)
				if g == nil || !stableInputs(target.live) {
					return false
				}
				next.view.live = target.live
				e.fallback = &next.view
				return true
			}
		}
	}
	if role == ProjectionBranch {
		r.pair.HistoryBasis = e.historyBasis(v, target, c)
	}
	if !v.current(source) || role == ProjectionBranch && r.pair.HistoryBasis == "" {
		r.proof.Close()
		return nil, nil, unavailable
	}
	keep = true
	e.fallback = target
	v.target, v.proof = *a, txFile{f.Name(), info}
	return r.pair, e.holdProjection(v, func() {
		f.Close()
		if r.proof != f {
			r.proof.Close()
		}
	}), ""
}

// Recheck the retained assets and the matching renderer under the same
// proof revision. The outgoing generation never reads new download HTTP.
func (e *Engine) checkSealed(v *projectionView, md compiler.Mode, l *PublicLedger, raw *PublicGeneration, owner func(string, string, string) string, scanned os.FileInfo) bool {
	ctx, cancel := context.WithTimeout(e.publicContext(), 45*time.Second)
	defer cancel()
	p := v.frozen
	doc, secrets := p.Document()
	if doc != md.IntentSHA256 || secrets != md.SecretsSHA256 || e.preflightRetained(ctx, p, compiler.DetectMode(e.etcDir()), v.assets, raw.Sum, nil, nil) == nil {
		return false
	}
	g := &v.source
	seal := e.checkProjectionFiles(p, l, raw, v.assets, owner, scanned, nil)
	return g.Seal == g.ProjectionBinding(seal, l.Owned[g.Proof], doc, secrets) && v.current(g)
}

func (e *Engine) preflightRetained(ctx context.Context, p *compiler.FrozenProjections, current compiler.Mode, files map[string]string, sum string, cut *compiler.PublicPreview, match func(map[string]string, string) bool) map[string]string {
	tmp, err := e.newTempDir("homenet-public.", nil)
	if err != nil {
		return nil
	}
	defer e.releaseTemp(tmp)
	cfg := platform.JoinPath(tmp, compiler.ConfigName)
	reserve := 0
	if cut != nil {
		_, _, reserve = cut.Derived()
	}
	if p.WriteConfig(cfg) != nil || !inventoryFiles(e.Env.OpenClashDir, tmp, files, reserve) {
		return nil
	}
	if cut != nil {
		return e.checkDerived(ctx, current, cut, tmp, cfg, sum, files, match, true)
	}
	if !e.checkWorkspace(ctx, current, cfg, tmp, sum, files, files, nil) {
		return nil
	}
	return files
}

// ResumeProjection uses the ordinary pending-only restore path. A failure
// between pinRestore and rememberDeparture may need the old live source.
// The hook is invoked only there, under the transaction and intent locks.
func (e *Engine) ResumeProjection(ctx context.Context, owner func(root, etc, id, failed string) string) int {
	if !e.ledgerPending() || e.resumeSource != nil || owner == nil {
		return ExitErr
	}
	cfg, err := platform.TryLockFileNoFollow(platform.JoinPath(e.etcDir(), intent.LockName))
	if err != nil {
		return ExitErr
	}
	defer cfg.Close()
	if !e.AcquireLock() || platform.PairPending(e.etcDir()) {
		return ExitErr
	}
	l, key := ReadLedger(e.ledgerPath())
	ref := markerRef(e.backup("pending"))
	c := l.Claim
	if key == "" || c == nil || c.Next.Seal == "" || ref == "" || e.sealed != nil || e.fallback != nil {
		return ExitErr
	}
	point, _ := e.rollbackPoint(c, ref)
	if point.Snapshot != ref {
		return ExitErr
	}
	resolve := func(root, etc, id string) string {
		// A failed candidate is never a dependency of its own recovery.
		// Do not exempt a manual departure or a different missing receipt.
		failed := ""
		if point == &c.PublicPoint && ref != markerRef(e.backup("last")) && id == point.Before.Index && id != c.Next.Index {
			failed = c.Next.Index
		}
		return owner(root, etc, id, failed)
	}
	if point.Before.Seal != "" {
		lock, err := platform.LockHeavy(e.etcDir())
		if err != nil {
			return ExitErr
		}
		// Reopen only the exact pending target. The failed, untrusted
		// candidate and its live HTTP download caches need not be intact.
		read := projectionRead{recovery: ref}
		g, _, _ := e.readProjection(key, point.Before.ID, ProjectionClaim, nil, compiler.Env{}, resolve, &read)
		lock.Close()
		if g == nil {
			return ExitRestoreF
		}
		e.fallback = &read.view
		defer func() { e.fallback = nil }()
	}
	e.resumeSource = func(head, id, ref string) *PublicGeneration {
		if head != key {
			return nil
		}
		lock, err := platform.LockHeavy(e.etcDir())
		if err != nil {
			return nil
		}
		defer lock.Close()
		g, _, _ := e.readProjection(head, id, ProjectionActive, nil, compiler.Env{}, resolve, &projectionRead{recovery: ref})
		return g
	}
	defer func() { e.resumeSource = nil }()
	return e.WebRollback(ctx, "")
}

// CheckProjectionHistory is called only on the independent branch after
// both private preflights. A new event owns the new revision, never the
// public grant. Preserve the active side for recovery before replacing
// the branch view with the candidate.
func (e *Engine) CheckProjectionHistory(head string, live compiler.Mode, raw []byte, r *compiler.PublicReport, owner func(string, string, string) string) bool {
	v, target := e.sealed, e.fallback
	if e.public != nil || e.release == nil || e.PublicExpired() || target == nil || !target.branch || v == nil ||
		!target.current(&v.target) || !v.current(&v.source) || e.ledgerPending() || platform.PairPending(e.etcDir()) {
		return false
	}
	l, key := ReadLedger(e.ledgerPath())
	original, secrets := v.frozen.Document()
	if key != head || key == "" || original != live.IntentSHA256 || secrets != live.SecretsSHA256 || !e.currentInputs(live) {
		return false
	}
	doc, err := intent.LoadBytes(raw, live.Vault)
	if err != nil || !doc.Valid || doc.Revision != live.Intent.Revision+1 {
		return false
	}
	b := &target.source
	f := target.frozen.HistoryRevision(b, r, target.document, doc)
	if f == nil || b.Seal != b.ProjectionBinding(target.storage, l.Owned[b.Proof], target.document.SHA256, secrets) {
		return false
	}
	record := (&ProjectionRecord{Generation: f.Generation(), Seal: target.storage}).prepare(f)
	p := &ProjectionCandidate{origin: b.ID, branch: &target.projectionIdentity, frozen: f, record: record, owner: owner,
		ticket: pinFile(filepath.Join(e.etcDir(), "public-rule-tickets", b.Index))}
	prior := appendPins(v.live, v.pins...)
	if !p.current() || !p.stage(e, e.publicContext(), head, r, &v.source, prior) {
		return false
	}
	live.Intent, live.IntentSHA256 = doc, doc.SHA256
	e.public.history = &historyInput{source: original, mode: live, data: raw}
	e.fallback = nil
	return true
}

// Include the current rollback point in the confirmation, without using
// it to select the independent branch. Its identity must remain stable
// through the final pre-commit check.
func (e *Engine) historyBasis(active, target *projectionView, c *PublicClaim) string {
	if e.hasMarker("last") {
		marker := pinFile(e.backup("last"))
		ref := markerRef(marker.path)
		if !platform.RollbackSnapshotNameOK(ref) {
			return ""
		}
		path := e.backup(ref)
		active.pins = appendPins(active.pins, marker, pinFile(path), pinFile(path+".sha256"), pinFile(path+".applied.json"))
		point, _ := e.rollbackPoint(c, ref)
		m, err := compiler.SnapshotRecord(path + ".applied.json")
		if err != nil || e.guardSnapshot(path) != "" {
			return ""
		}
		if point.Snapshot == ref {
			if !point.Before.Matches(&m) || markerRef(path+".sha256") != point.Archive {
				return ""
			}
		} else if !active.source.Matches(&m) {
			// After manual rollback then a failed attempt, last may still
			// describe the active endpoint itself. It is not another edge.
			return ""
		}
	}
	ids := make(map[string]any)
	for _, pins := range [][]txFile{active.pins, target.pins} {
		for _, f := range pins {
			if f.info == nil {
				return ""
			}
			ids[f.path] = platform.RevisionKey(f.info)
		}
	}
	b, err := json.Marshal(ids)
	if err != nil {
		return ""
	}
	return platform.SHA256Hex(b)
}
