// SPDX-License-Identifier: GPL-3.0-or-later
package txn

import (
	"context"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/nbsean/HomeNet/internal/compiler"
	"github.com/nbsean/HomeNet/internal/platform"
)

type PublicClaim = compiler.PublicClaim
type PublicGeneration = compiler.PublicGeneration
type PublicPoint = compiler.PublicPoint

// A private projection must survive the same transaction as a plain
// generation. Only a fresh public grant or a confirmed same-proof edit may stage it.
type projectionSwitch interface {
	bind(compiler.Manifest, *PublicLedger, bool) *PublicGeneration
	intact(*Engine, *PublicLedger, *PublicGeneration) bool
	VerifyCopies(string, string, compiler.Mode, bool) bool
}

type publicSwitch struct {
	projection projectionSwitch
	rollback   *projectionView
	branch     *projectionIdentity
	prior      []txFile // valid only until the grant is consumed
	newProof   os.FileInfo
	history    *historyInput
	manifest   compiler.Manifest
	dir        string
	head       string
	claim      *PublicClaim
	valid      func(bool) bool
	storeError string
}

func (e *Engine) intact(a *PublicGeneration) bool {
	// Sealed endpoints require full document replay and all private tickets.
	// An MRS-only check can never authorize rollback or retirement.
	if a != nil && a.Seal != "" {
		return e.projectionFor(a) != nil
	}
	if a == nil || !e.proofIntact(a) {
		return false
	}
	if a.Index == "" {
		return len(a.Files) == 0
	}
	f, info, err := platform.OpenRegularRead(platform.JoinPath(e.etcDir(), a.ProofName()), compiler.PublicIndexBytes)
	if err != nil {
		return false
	}
	defer f.Close()
	work := compiler.RetainedFiles(compiler.PublicFile{Reader: f, Size: info.Size(), Receipt: a.Index}, a.Files, a.Cut)
	return len(work) > 0 && planFiles(e.Env.OpenClashDir, "", work, false)
}

func (e *Engine) ledgerPath() string { return platform.JoinPath(e.etcDir(), "public-plan") }

func (e *Engine) ordinaryAllowed() bool {
	l, key := ReadLedger(e.ledgerPath())
	if key == "" || l.Claim != nil {
		return false
	}
	_, ready := e.generationPaths().OrdinaryBase()
	return ready
}

func (e *Engine) ledgerPending() bool { return e.hasMarker("pending") || e.hasMarker("tx-state.json") }

// Never infer that the live process matches a durable registration.
func (e *Engine) PublicBase(c *PublicClaim) (*PublicGeneration, string) {
	if e.ledgerPending() {
		return nil, "recovery_required"
	}
	m, err := compiler.Applied(e.v4Staging())
	if err != nil || !pinFile(e.v4Target()).matches(m.ConfigSHA256) {
		return nil, "unknown"
	}
	a, state := c.Endpoint(m)
	if a != nil && (m.EditBinding != "") != (a.Seal != "") {
		return nil, "unknown"
	}
	if a == nil || c == nil {
		return a, state
	}
	if a.Seal != "" {
		v := e.projectionFor(a)
		if v == nil || len(v.live) == 0 {
			return nil, "runtime_guard_required"
		}
		copy := v.source
		a = &copy
	}
	if _, ok := c.Recipe(a); !ok || !e.intact(a) {
		return nil, "unknown"
	}
	return a, state
}

func (e *Engine) publicContext() context.Context {
	if e.PublicDeadline != nil {
		return e.PublicDeadline
	}
	return context.Background()
}

func (e *Engine) PublicExpired() bool {
	return e.PublicDeadline != nil && e.PublicDeadline.Err() != nil && !e.PublicCommitted
}

// ApplyChecked uses an isolated, unadvertised staging slot. It cannot be
// replayed with apply --generation, even after a crash. The caller retains
// the intent/ledger writer lock until the transaction is finished.
func (e *Engine) ApplyChecked(head string, before *PublicGeneration, personalScope string, valid func(bool) bool) (int, string) {
	p := e.public
	if p == nil || e.PublicExpired() || !e.acquireLock() {
		return ExitErr, ""
	}
	defer func() { e.public = nil; e.releaseTemp(p.dir) }()
	if p.projection != nil && p.head != head {
		return ExitErr, ""
	}
	p.head = head
	p.claim.Before = *before
	p.claim.Scope = personalScope
	if p.projection != nil {
		if p.history == nil && (personalScope != "") != (before.Index == p.claim.Next.Index) || before.Index == "" || e.fallback != nil {
			return ExitErr, ""
		}
		if p.rollback != nil {
			if !p.rollback.current(before) || len(p.rollback.live) == 0 {
				return ExitErr, ""
			}
			// p.prior fences the running pair through claimPublic. The
			// recovery view is deliberately limited to retained evidence.
			e.fallback = p.rollback
			e.fallback.live = nil
			defer func() {
				if len(e.fallback.live) == 0 {
					e.fallback = nil
				}
			}()
		} else if before.Fix != "" || before.Seal != "" {
			return ExitErr, ""
		}
	}
	if personalScope != "" && p.history == nil {
		p.claim.Next.Proof = before.Proof
	}
	p.valid = valid
	e.WindowConfirmed = true
	e.GenerationID = p.claim.Next.ID
	if before.Index == "" || p.history != nil || p.projection != nil {
		e.Env.HotReloadOff = true
	}
	rc := e.Apply(e.publicContext())
	return rc, p.storeError
}

// Consume once, after snapshot verification and before writing pending or
// touching the controller. A crash in this interval leaves Before active
// and requires fresh consent; it cannot restore the spent permission.
func (e *Engine) claimPublic(snap string) bool {
	p := e.public
	if p == nil {
		return true
	}
	if e.PublicExpired() {
		return false
	}
	l, key := ReadLedger(e.ledgerPath())
	c := p.claim
	m, err := compiler.Applied(e.v4Staging())
	if key != p.head || err != nil || !stableInputs(p.prior) || !c.Before.Matches(&m) || !pinFile(e.v4Target()).matches(c.Before.Sum) || !p.valid(true) {
		return false
	}
	c.Snapshot = filepath.Base(snap)
	c.Archive = markerRef(snap + ".sha256")
	if !e.canRestore(&c.PublicPoint, snap) || e.PublicExpired() {
		return false
	}
	if p.history != nil {
		if c.Scope == "" || !e.historyClaim(&l, c) {
			return false
		}
		l.Last = "history_attempt"
	} else if c.Scope != "" {
		if p.projection != nil && (p.rollback == nil || c.Before.Seal == "" || c.Barrier != (c.Before.Fix != c.Next.Fix)) {
			return false
		}
		if !c.Barrier && (c.Before.Fix != c.Next.Fix || c.Before.Modified != c.Next.Modified) || c.Before.Index == "" || c.Before.Index != c.Next.Index || c.Before.Proof != c.Next.Proof {
			return false
		}
		l.Last = "personal"
		if c.Barrier {
			l.Last = "withdrawn"
		}
	} else {
		if l.Grant == nil || l.Grant.Candidate != c.Next.Index || l.Grant.Current != c.Before.Index && c.Before.Index != "" {
			return false
		}
		// Persist only after the rollback archive and its sidecar are verified.
		// Stat the proof filesystem now, with the backup already charged.
		if e.PublicExpired() {
			return false
		}
		defer func() {
			// Only undo a fresh copy if we did not attempt the ledger commit.
			// A pre-existing proof or an ambiguous commit must stay pinned.
			if p.newProof != nil && !e.PublicCommitted {
				d, err := os.Open(platform.JoinPath(e.etcDir(), proofDir))
				if err == nil {
					defer d.Close()
					if platform.RemoveCacheRevision(d, c.Next.Proof, p.newProof) {
						_ = d.Sync()
					}
				}
			}
		}()
		p.storeError = e.retainIndex(&l, platform.JoinPath(e.etcDir(), compiler.PublicCandidateFile), platform.Statfs)
		if p.storeError != "" || !p.valid(true) {
			return false
		}
		if p.projection != nil {
			p.prior = appendPin(p.prior, pinFile(platform.JoinPath(e.etcDir(), c.Next.ProofName())))
		}
		c.Grant, c.Scope = l.Grant.Sequence, l.Grant.Scope
	}
	if p.projection != nil {
		next := p.projection.bind(p.manifest, &l, c.Grant == 0)
		if next == nil || next.Proof != c.Next.Proof {
			return false
		}
		c.Next = *next
	}
	if c.Grant != 0 {
		l.Grant, l.Last = nil, "consumed"
	}
	if !e.checkNext(&l) {
		return false
	}
	// A failed attempt must not erase the last successful rollback point.
	// Retain only that endpoint, never its grant or an unbounded history.
	if old := l.Claim; old != nil {
		if old.Next.ID == c.Before.ID {
			c.Last = &old.PublicPoint
		} else if old.Before.ID == c.Before.ID {
			c.Last = old.Last
		}
	}
	// Freeze the recipe on each retained endpoint, separate from both
	// the grant and the draft. Share identical recipes across revisions.
	if old := l.Claim; old != nil {
		for _, point := range []*PublicPoint{&c.PublicPoint, c.Last} {
			if point == nil {
				continue
			}
			// Last is retention only. Copy its description, never a
			// checked endpoint. Recovery reopens its own proof and seal.
			if point == c.Last && point.Before.Seal != "" {
				fix := old.Recipes[point.Before.Fix]
				if fix == nil || fix.Key() != point.Before.Fix || fix.Receipt != point.Before.Index || fix.Adjusted() != point.Before.Modified {
					return false
				}
				c.Remember(fix)
				continue
			}
			fix, ok := old.Recipe(&point.Before)
			if !ok {
				return false
			}
			c.Remember(fix)
		}
	}
	if e.PublicExpired() {
		return false
	}
	p.storeError = e.captureIntent(&l, c, p.manifest)
	if p.storeError != "" || !p.valid(true) {
		return false
	}
	// A snapshot or preflight can outlive the previous runtime pair. Once
	// committed, normal restart and recovery must be free to replace it.
	if e.PublicExpired() || !stableInputs(p.prior) {
		return false
	}
	e.PublicCommitted = true
	l.Claim = c
	p.head = l.Commit(e.ledgerPath(), key)
	return p.head != ""
}

func (e *Engine) checkNext(l *PublicLedger) bool {
	p := e.public
	if p.projection != nil {
		return p.projection.intact(e, l, &p.claim.Next)
	}
	return e.intact(&p.claim.Next)
}

func (e *Engine) checkClaim() bool {
	p := e.public
	if p == nil {
		return true
	}
	l, key := ReadLedger(e.ledgerPath())
	if p.history != nil && (e.History(&l) == nil || !e.intact(&p.claim.Before)) {
		return false
	}
	if p.projection != nil && (l.Claim == nil || l.Claim.Next.Seal != p.claim.Next.Seal || p.claim.Grant != 0 && l.Grant != nil || e.History(&l) == nil || e.v4.running.path == "" || p.rollback != nil && !p.rollback.current(&p.claim.Before)) {
		return false
	}
	return key != "" && key == p.head && p.valid(false) && e.checkNext(&l)
}

func (e *Engine) canRestore(c *PublicPoint, snap string) bool {
	return e.restoreRecord(c, snap) != nil
}

func (e *Engine) restoreRecord(c *PublicPoint, snap string) *compiler.Manifest {
	if c.Snapshot != filepath.Base(snap) || c.Archive == "" || markerRef(snap+".sha256") != c.Archive {
		return nil
	}
	record := snap + ".applied.json"
	m, err := compiler.SnapshotRecord(record)
	if err != nil || !c.Before.Matches(&m) {
		return nil
	}
	a := &c.Before
	if a.Seal == "" {
		if m.EditBinding != "" || !e.intact(a) {
			return nil
		}
		return &m
	}
	v := e.projectionFor(a)
	if v == nil || v.frozen == nil {
		return nil
	}
	doc, vault := v.frozen.Document()
	if vault != m.SecretsSHA256 {
		return nil
	}
	if doc != m.IntentSHA256 {
		// Recovery can resume after rollbackIntent advanced the document
		// revision. Verify the snapshot's original seal on the same files.
		if markerRef(e.backup("pending")) != c.Snapshot || v.proof.info == nil {
			return nil
		}
		original := *a
		original.Seal = a.ProjectionBinding(v.storage, proofTicket(a.Index, v.proof.info), m.IntentSHA256, vault)
		a = &original
	}
	if !v.frozen.MatchesRegistration(a, &m, e.Env.OpenClashDir, e.etcDir()) {
		return nil
	}
	return &m
}

// A historical descriptor alone is not a rollback target. After a
// successful commit the new last marker supersedes the old one.
func (e *Engine) lastTarget(c *PublicClaim, ref string) bool {
	return c.Last != nil && ref != "" && c.Last.Snapshot == ref && markerRef(e.backup("last")) == ref
}

// One atomic pending record binds a freshly approved reversal to the
// exact two sealed endpoints. A copied last marker is never sufficient.
func renewedMarker(p *PublicPoint, leaving *PublicGeneration) string {
	return p.Snapshot + "\nreinstate " + platform.SHA256Hex([]byte(p.Archive+leaving.Seal+p.Before.Seal))
}
func (e *Engine) resumingReinstatement(p *PublicPoint, leaving *PublicGeneration) bool {
	return p.Before.Seal != "" && leaving.Seal != "" && p.Before.Index == leaving.Index &&
		platform.MatchesPrivateFile(e.backup("pending"), []byte(renewedMarker(p, leaving)+"\n"))
}

// After a failed attempt Last can still identify a different live edge.
// Use the selected point for the barrier, the departing ID and the target.
func (e *Engine) rollbackPoint(c *PublicClaim, ref string) (*PublicPoint, *PublicGeneration) {
	if e.lastTarget(c, ref) {
		return c.Last, &c.Before
	}
	return &c.PublicPoint, &c.Next
}

func (e *Engine) restoreAllowed(snap string) bool {
	return e.checkRestore(snap, false)
}

// Opening a manual rollback (including a retry) checks mutable inputs
// before pinning or stopping services. The journal checks during recovery
// are followed by a fresh verifyRestoredRuntime before reconciliation.
func (e *Engine) checkRestore(snap string, opening bool) bool {
	l, key := ReadLedger(e.ledgerPath())
	if key == "" {
		return false
	}
	if c := l.Claim; c != nil {
		ref := filepath.Base(snap)
		pending := markerRef(e.backup("pending"))
		// Apply journals a fresh snapshot and retires its state before
		// promoting pending to last. A journal claiming last conflicts
		// with manual departure, even if both name the same archive.
		manual := markerRef(e.backup("last")) == ref
		point, leaving := e.rollbackPoint(c, ref)
		if manual && e.hasMarker("tx-state.json") || e.hasMarker("pending") && pending != ref || point.Snapshot != ref {
			return false
		}
		if point.Barrier {
			if manual {
				if pending == "" {
					if e.predecessorCheck == nil || !e.predecessorTarget(&point.Before) || e.sealed.reinstate != renewedMarker(point, leaving) {
						return false
					}
				} else if e.resumeSource == nil && e.predecessorCheck == nil || !e.resumingReinstatement(point, leaving) {
					return false
				}
			} else if pending != ref {
				return false
			}
		}
		if pending == "" {
			m, _ := compiler.Applied(e.v4Staging())
			if !leaving.Matches(&m) || leaving.Seal != "" && (e.predecessorCheck == nil || !e.sealed.current(leaving)) {
				return false
			}
		}
		target := &point.Before
		m := e.restoreRecord(point, snap)
		if _, ok := c.Recipe(e.provenTarget(target)); !ok || m == nil {
			return false
		}
		if opening && manual && e.predecessorCheck == nil && target.Index != "" && target.Seal == "" {
			if e.restoreMode(&l, target, m, true) == nil {
				e.Warn("无法核实目标配置或动态缓存，请核对上一代的规则和文件后重试")
				return false
			}
		}
		return true
	}
	m, err := compiler.SnapshotRecord(snap + ".applied.json")
	if err != nil && err != compiler.ErrNoStaging || m.PublicIndex != "" {
		return false
	}
	// During recovery the source may already have been promoted or
	// restored. Check the optional record independently of those bytes.
	current, err := compiler.Applied(e.v4Staging())
	return (err == nil || err == compiler.ErrNoStaging) && current.PublicIndex == ""
}

func (e *Engine) stagePublic(plan *compiler.PublicPreview, work map[string]string, sum string, report *compiler.PublicReport) bool {
	dir, err := e.newTempDir("homenet-switch.", nil)
	if err != nil {
		return false
	}
	m, err := plan.StageChecked(dir, sum)
	if err != nil {
		e.releaseTemp(dir)
		return false
	}
	fix := report.Recipe()
	next := PublicGeneration{ID: m.GenerationID, Sum: sum, Index: m.PublicIndex, Modified: fix.Adjusted(), Fix: fix.Key()}
	if fix != nil {
		next.Effect = fix.Scope
	}
	for path, digest := range work {
		if strings.HasPrefix(path, "rule_provider/hn5-") {
			base := filepath.Base(path)
			if base == "ads_domain-cut-"+digest+".txt" {
				next.Cut = digest
				continue
			}
			id, ok := strings.CutSuffix(base, "-"+digest+".mrs")
			if !ok {
				e.releaseTemp(dir)
				return false
			}
			next.Files = append(next.Files, id)
		}
	}
	sort.Strings(next.Files)
	claim := &PublicClaim{Next: next}
	claim.Barrier = report.Withdrawal != nil
	claim.Remember(fix)
	e.public = &publicSwitch{dir: dir, claim: claim, manifest: m}
	return true
}
