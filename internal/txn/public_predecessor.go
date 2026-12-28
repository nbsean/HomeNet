// SPDX-License-Identifier: GPL-3.0-or-later
package txn

import (
	"context"
	"path/filepath"
	"slices"

	"github.com/nbsean/HomeNet/internal/compiler"
	"github.com/nbsean/HomeNet/internal/intent"
	"github.com/nbsean/HomeNet/internal/platform"
	"github.com/nbsean/HomeNet/internal/runtime"
	"github.com/nbsean/HomeNet/internal/vault"
)

// The manifest selects the edge. A failed switch leaves Before running
// and Last as its only possible predecessor. A completed manual rollback
// consumes that edge even if another descriptor remains in the ledger.
func (e *Engine) Predecessor(l *PublicLedger, h *PublicHistory, active *PublicGeneration) (*PublicPoint, string) {
	c := l.Claim
	if e.ledgerPending() {
		return nil, "recovery_required"
	}
	if c == nil || active == nil || active.Index == "" {
		return nil, "unproven_baseline"
	}
	var p *PublicPoint
	switch {
	case active == &c.Next || active.Seal != "" && sameProjection(active, &c.Next):
		p = &c.PublicPoint
	case active == &c.Before || active.Seal != "" && sameProjection(active, &c.Before):
		p = c.Last
	}
	ref := markerRef(e.backup("last"))
	if p == nil || ref == "" || p.Snapshot != ref || p.Before.ID == active.ID {
		return nil, "no_predecessor"
	}
	if p.Barrier && (!e.predecessorTarget(&p.Before) || !e.sealed.current(active)) {
		return nil, "withdrawal_barrier"
	}
	if active.Seal != "" && !e.sealed.current(active) {
		return nil, "unproven_baseline"
	}
	if p.Before.Index == "" {
		return nil, "uncontrolled_target"
	}
	if !platform.RollbackSnapshotNameOK(ref) || !e.validRef(ref) {
		return nil, "missing_snapshot"
	}
	snap := e.backup(ref)
	m := e.restoreRecord(p, snap)
	d := h.Docs[p.Before.ID]
	if m == nil || m.IntentSHA256 != d.Intent || m.SecretsSHA256 != d.Secrets || !e.verifyArchive(snap) {
		return nil, "invalid_snapshot"
	}
	if p.Before.Seal != "" {
		if !e.predecessorTarget(&p.Before) {
			return nil, "unproven_predecessor"
		}
		// Pass the checked copy to the existing recipe and history consumers.
		// Never mark the ledger descriptor verified by decoding it.
		copy := *p
		copy.Before = e.fallback.source
		p = &copy
	}
	if _, ok := c.Recipe(&p.Before); !ok {
		return nil, "invalid_recipe"
	}
	if active.Origin != "" {
		var intentPlan eventRollback
		if !intentPlan.prepare(e, h, active, *m) {
			return nil, "saved_revision_conflict"
		}
	}
	return p, ""
}

// Probe the actual rendered pair. Do not require byte-identical OpenClash
// output and do not interpret a probe as observing a particular connection.
func (e *Engine) RegisteredRuntime(g *PublicGeneration, md compiler.Mode) bool {
	return e.matchesRuntime(e.publicContext(), g, md)
}
func (e *Engine) matchesRuntime(ctx context.Context, g *PublicGeneration, md compiler.Mode) bool {
	return e.runtimeInputs(ctx, g, md) != nil
}

// Retain the identity of the exact pair located and compared here. The
// running copy may legitimately differ from the installed YAML.
func (e *Engine) runtimeInputs(ctx context.Context, g *PublicGeneration, md compiler.Mode) []txFile {
	probe := e.ProbeEnv(true)
	id, why := runtime.Locate(ctx, probe.Locate, true, "")
	if why != "" {
		return nil
	}
	src, run := pinFile(e.v4Target()), pinFile(id.Cfg)
	if !src.matches(g.Sum) || !run.same() {
		return nil
	}
	v := runtime.PolicyEnv{Probe: probe, RuntimeCoreSmart: e.Env.RuntimeCoreSmart}
	if g.Seal != "" {
		if view := e.projectionFor(g); view == nil || !view.frozen.VerifyCopies(src.path, run.path, md, v.SmartAllowed(ctx)) {
			return nil
		}
	} else if compiler.FailCodes(compiler.VerifyRuntime(src.path, run.path, md, v.SmartAllowed(ctx), e.Env.OpenClashDir)) != "" {
		return nil
	}
	if !src.same() || !run.same() {
		return nil
	}
	return []txFile{src, run}
}

// The caller holds intent, transaction and heavy locks in that order.
// Preflight never installs derivatives or publishes a staged generation.
func (e *Engine) CheckRetained(md compiler.Mode, g *PublicGeneration, r *compiler.PublicReport) bool {
	if g.Seal != "" {
		v := e.projectionFor(g)
		return v != nil && v.preflight(md)
	}
	if g.Modified && !r.PermitPlan(true, r.Permission, r.Preserve != nil) {
		return false
	}
	return e.checkForSwitch(md, compiler.DetectMode(e.etcDir()), g.Index, r, func(_ map[string]string, sum string) bool { return sum == g.Sum }, false)
}

func (e *Engine) RollbackPredecessor(head string, point *PublicPoint, modes [2]compiler.Mode, valid func(bool) bool) int {
	l, key := ReadLedger(e.ledgerPath())
	if e.DryRun || head != key || !e.snapshotVersionOK() {
		return ExitErr
	}
	a, _ := e.PublicBase(l.Claim)
	h := e.History(&l)
	if h == nil {
		return ExitErr
	}
	p, why := e.Predecessor(&l, h, a)
	if why != "" || point == nil || p.Snapshot != point.Snapshot || point.Barrier != p.Barrier || !sameProjection(&point.Before, &p.Before) || !e.RegisteredRuntime(a, modes[0]) || !valid(true) || e.PublicExpired() {
		return ExitErr
	}
	e.predecessorCheck = func(ctx context.Context) bool {
		return valid(false) && e.restoredPair(ctx, &p.Before, modes[1]) && valid(false)
	}
	if p.Barrier {
		v := e.sealed
		v.reinstate = renewedMarker(p, a)
		defer func() { v.reinstate = "" }()
	}
	defer func() { e.predecessorCheck = nil }()
	return e.rollbackLocked(e.publicContext(), e.backup(p.Snapshot))
}

// Pin the new pair only after matching the registered rollback endpoint.
// ReconcileApplied still has to verify the snapshot before publication.
func (e *Engine) restoredPair(ctx context.Context, g *PublicGeneration, md compiler.Mode) bool {
	pins := e.runtimeInputs(ctx, g, md)
	if pins == nil {
		return false
	}
	if g.Seal != "" {
		if !e.fallback.current(g) {
			return false
		}
		e.fallback.live = pins
	}
	return true
}

// Always use the target's retained intent. An unapplied edit must neither
// stand in for that intent nor be overwritten by a rollback.
func (e *Engine) restoreMode(l *PublicLedger, target *PublicGeneration, m *compiler.Manifest, manual bool) *compiler.Mode {
	h := e.history(l, false)
	if h == nil || !target.Matches(m) || !e.validDoc(h.Docs[m.GenerationID]) {
		return nil
	}
	doc, ok := e.HistoryIntent(h, m.GenerationID, nil)
	if !ok {
		return nil
	}
	md := &compiler.Mode{Kind: compiler.ModeV4, Intent: doc, IntentSHA256: doc.SHA256, SecretsSHA256: m.SecretsSHA256}
	if manual && target.Seal == "" && (doc.SHA256 != m.IntentSHA256 || !e.verifyFloatingTarget(l, *md, target)) {
		return nil
	}
	return md
}

func (e *Engine) verifyRestoredRuntime(ctx context.Context, m compiler.Manifest, ref string) bool {
	l, head := ReadLedger(e.ledgerPath())
	if head == "" || l.Claim == nil {
		return false
	}
	// A deliberate rollback must still prove the target's HTTP inputs on
	// retry. Emergency recovery can promise only the old configuration.
	manual := markerRef(e.backup("last")) == ref
	if !manual && l.Claim.Next.Seal == "" {
		return true
	}
	point, _ := e.rollbackPoint(l.Claim, ref)
	target := &point.Before
	md := e.restoreMode(&l, target, &m, manual)
	if md == nil {
		return false
	}
	if target.Seal != "" {
		return e.restoredPair(ctx, target, *md)
	}
	return e.matchesRuntime(ctx, target, *md)
}

func (e *Engine) verifyFloatingTarget(l *PublicLedger, md compiler.Mode, g *PublicGeneration) bool {
	fix, ok := l.Claim.Recipe(g)
	if !ok || g.Seal != "" || len(g.Proof) != 64 || filepath.Base(g.Proof) != g.Proof {
		return false
	}
	lock, err := platform.LockHeavy(e.etcDir())
	if err != nil {
		return false
	}
	defer lock.Close()
	st, sum, err := vault.LoadWithDigest(e.etcDir(), true)
	if err != nil || sum != md.SecretsSHA256 {
		return false
	}
	md.Vault = st
	f, info, err := platform.OpenRegularRead(platform.JoinPath(e.etcDir(), g.ProofName()), compiler.PublicIndexBytes)
	if err != nil {
		return false
	}
	defer f.Close()
	if !platform.PrivateRuleFile(info) || l.Owned[g.Proof] != proofTicket(g.Index, info) {
		return false
	}
	file := compiler.PublicFile{Reader: f, Size: info.Size(), Receipt: g.Index}
	r := compiler.ReplayPublic(md.Intent.Doc, [2]compiler.PublicFile{file, file}, "", fix, 0)
	if r.State != "reviewable" || r.ScopeChanged || r.Recipe().Key() != g.Fix {
		return false
	}
	assets, render := e.PublicInventory(md, g.Index, &r)
	return render == g.Sum && len(assets) > 0 && (txFile{f.Name(), info}).same()
}

func sameProjection(a, b *PublicGeneration) bool {
	return a.Index == b.Index && a.Proof == b.Proof && a.ID == b.ID && a.Origin == b.Origin &&
		a.Sum == b.Sum && a.Modified == b.Modified && a.Fix == b.Fix && a.Effect == b.Effect &&
		a.Seal == b.Seal && a.Cut == b.Cut && slices.Equal(a.Files, b.Files)
}

// A transaction-local, read-only witness. Only a complete replay can
// construct it. It expires when the caller leaves the lock scope.
type projectionView struct {
	projectionIdentity
	branch     bool
	storage    string
	refresh    func(string) bool
	document   intent.Loaded
	live       []txFile
	closeFiles func()
	reinstate  string
	target     PublicGeneration
	proof      txFile
	frozen     *compiler.FrozenProjections
	assets     map[string]string
	preflight  func(compiler.Mode) bool
}

// The view expires on either caller release or engine shutdown, whichever
// comes first. A deferred release from a prior transaction cannot unbind
// a later view, even if the same generation has been reopened.
func (e *Engine) holdProjection(v *projectionView, closeFiles func()) func() {
	v.closeFiles = closeFiles
	e.sealed = v
	return func() { e.dropProjection(v) }
}

func (e *Engine) dropProjection(v *projectionView) {
	if v != nil && e.sealed == v {
		e.sealed, e.fallback = nil, nil
		if v.closeFiles != nil {
			v.closeFiles()
		}
	}
}

// A retained history witness is never an active view or execution grant.
type projectionIdentity struct {
	source PublicGeneration
	pins   []txFile
}

func (v *projectionView) current(g *PublicGeneration) bool {
	return v != nil && v.projectionIdentity.current(g) && stableInputs(v.live)
}

func (e *Engine) predecessorTarget(a *PublicGeneration) bool {
	return e.sealed != nil && sameProjection(a, &e.sealed.target) && e.fallback.current(a) && !e.fallback.branch
}

func (e *Engine) projectionFor(g *PublicGeneration) *projectionView {
	if e.sealed.current(g) {
		return e.sealed
	}
	if e.fallback.current(g) {
		return e.fallback
	}
	return nil
}

// The ledger descriptor itself is not a verified recipe witness.
func (e *Engine) provenTarget(g *PublicGeneration) *PublicGeneration {
	if v := e.projectionFor(g); v != nil {
		return &v.source
	}
	return g
}

func (v *projectionIdentity) current(g *PublicGeneration) bool {
	return v != nil && g != nil && g.Seal != "" && sameProjection(&v.source, g) && stableInputs(v.pins)
}
