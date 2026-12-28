// SPDX-License-Identifier: GPL-3.0-or-later
//go:build linux

package txn

import (
	"context"
	"io"
	"maps"
	"os"
	"path/filepath"
	"time"

	"github.com/nbsean/HomeNet/internal/compiler"
	"github.com/nbsean/HomeNet/internal/platform"
)

// One invocation only, while both review files and the heavy slot are
// held. Never pass the rendered plan or a switch handle through JSON.
type ProjectionCandidate struct {
	frozen *compiler.FrozenProjections
	branch *projectionIdentity
	record *ProjectionRecord
	owner  func(string, string, string) string
	origin string
	grant  uint64
	basis  string
	ticket txFile
}

// OpenProjectionReview binds one heavy-slot invocation to the verified
// live endpoint. Recheck all pinned inputs after the candidate preflight.
// Never carry the view into a later save, approval or execution.
func (e *Engine) OpenProjectionReview(head, id string, owner func(string, string, string) string) (func() *PublicGeneration, func()) {
	if e.release == nil || e.sealed != nil || e.fallback != nil {
		return nil, nil
	}
	var read projectionRead
	g, _, _ := e.readProjection(head, id, ProjectionActive, nil, compiler.Env{}, owner, &read)
	if g == nil {
		return nil, nil
	}
	return func() *PublicGeneration {
		if e.sealed != &read.view || !read.view.current(g) || e.ledgerPending() {
			return nil
		}
		return g
	}, e.holdProjection(&read.view, nil)
}

func (e *Engine) InspectProjection(md compiler.Mode, receipt string, report *compiler.PublicReport, l *PublicLedger, head string, owner func(string, string, string) string) (*ProjectionCandidate, map[string]string, string, string) {
	ctx, cancel := context.WithTimeout(e.publicContext(), 45*time.Second)
	defer cancel()
	skel, env, ok := e.publicEnv(ctx, md)
	if !ok || l == nil || l.Claim == nil || report == nil || report.Withdrawal != nil || report.Retired || !report.DownloadPreview() {
		return nil, nil, "", "inputs_unavailable"
	}
	if e.sealed != nil {
		if !report.RenewsProjection(&e.sealed.source) || !e.sealed.current(&e.sealed.source) {
			return nil, nil, "", "inputs_unavailable"
		}
	} else if len(report.Downloads) == 0 || report.ScopeChanged || len(report.Continuity) != 0 {
		// Initial sealing requires a new exact keep. Only a verified
		// predecessor can renew the files after the final withdrawal.
		return nil, nil, "", "inputs_unavailable"
	}
	f, err := report.LocalProjections(md, skel, env, receipt)
	if err != nil {
		return nil, nil, "", "inputs_unavailable"
	}
	inputs := f.Inputs()
	assets, sum, why := e.checkInventory(ctx, inputs, l, receipt)
	if why != "" {
		return nil, nil, "", why
	}
	ticket := pinFile(filepath.Join(e.etcDir(), "public-rule-tickets", receipt))
	if !ticket.same() {
		// Unowned observations cannot mint candidates. Bind any observed
		// text identity to this page only, never to an installable grant.
		for _, file := range inputs.Batch {
			if _, err := os.Lstat(platform.JoinPath(e.Env.OpenClashDir, file.Rel)); err == nil {
				assets[file.Rel] = file.Digest
			} else if !os.IsNotExist(err) {
				return nil, nil, "", "files_unavailable"
			}
		}
		return nil, assets, sum, "ownership_unverified"
	}
	p := &ProjectionCandidate{frozen: f, ticket: ticket}
	if !p.pinBranch(e, l, head, owner) {
		return nil, nil, "", "inputs_unavailable"
	}
	return p, assets, sum, ""
}

func (p *ProjectionCandidate) pinBranch(e *Engine, l *PublicLedger, head string, owner func(string, string, string) string) bool {
	h := e.History(l)
	if h == nil {
		return false
	}
	if b := h.Branch; b != nil && !h.RecordOnly && b.Seal != "" {
		// Use the branch's private intent, not md or the current review slots.
		// Its dynamic inputs must still match. Download HTTP belongs to C.
		var read projectionRead
		g, _, _ := e.readProjection(head, b.ID, ProjectionBranch, nil, compiler.Env{}, owner, &read)
		if g == nil || !sameProjection(b, g) || !p.ticket.same() {
			return false
		}
		id := read.view.projectionIdentity
		p.branch = &id
	}
	return true
}

// Approval generates disposable text only. At activation the authorized
// batch is materialized once, then copied verbatim into the private workspace.
func (p *ProjectionCandidate) workspace(root, tmp string, work map[string]string, stored bool) (ok bool) {
	files := p.frozen.ProjectionFiles()
	writers := make([]io.Writer, len(files))
	for i, f := range files {
		dst := platform.JoinPath(tmp, f.Rel)
		if err := os.MkdirAll(filepath.Dir(dst), 0700); err != nil {
			return false
		}
		work[f.Rel] = f.Digest
		if stored {
			if sum, n := platform.AssetDigest(root, f.Rel, dst, f.Bytes); sum != f.Digest || n != f.Bytes {
				return false
			}
			continue
		}
		w, err := os.OpenFile(dst, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
		if err != nil {
			return false
		}
		defer func() {
			if w.Close() != nil {
				ok = false
			}
		}()
		writers[i] = w
	}
	if stored {
		return true
	}
	_, ok = p.frozen.WriteProjections(root, writers)
	return ok
}

// Bind the frozen rendering once. A valid scope cannot be transplanted
// from a different selection or from the normal public-plan path.
func (p *ProjectionCandidate) BindScope(basis string) string {
	if p == nil || p.basis != "" {
		return ""
	}
	p.basis = basis
	return p.frozen.GrantScope(basis)
}

// match runs again on the exact inputs immediately before the kernel
// and after its readback. Only a current, independently approved proposal
// can leave this call with a staged generation.
func (e *Engine) CheckProjection(p *ProjectionCandidate, md compiler.Mode, r *compiler.PublicReport, head string, prepare bool, match func(map[string]string, string) bool, owner func(string, string, string) string) bool {
	if p == nil || p.basis == "" || p.frozen == nil || !p.current() || match == nil || owner == nil || r == nil || !r.DownloadPreview() || e.public != nil || e.PublicExpired() {
		return false
	}
	ctx, cancel := context.WithTimeout(e.publicContext(), 45*time.Second)
	defer cancel()
	l, key := ReadLedger(e.ledgerPath())
	if key == "" || key != head || l.Claim == nil || e.ledgerPending() || platform.PairPending(e.etcDir()) {
		return false
	}
	v := p.frozen.Inputs()
	root := e.Env.OpenClashDir
	var prior []txFile
	var a *PublicGeneration
	if !prepare {
		// Do not issue a grant against a foreign or incomplete base.
		d, why := platform.LockProviders(root)
		if why != "" {
			return false
		}
		key := owner(root, e.etcDir(), p.frozen.Receipt())
		d.Close()
		if key == "" {
			return false
		}
	} else {
		reg := pinFile(platform.JoinPath(e.v4Staging(), "applied.json"))
		a, _ = e.PublicBase(l.Claim)
		if a == nil || a.Index == "" || !p.frozen.ValidGrant((*compiler.PublicLedger)(&l), p.basis, r, a) {
			return false
		}
		prior = e.runtimeInputs(ctx, a, md)
		if prior == nil || !reg.same() {
			return false
		}
		prior = appendPins(prior, reg, p.ticket)
		if a.Seal != "" {
			if !e.sealed.current(a) || !e.sealed.preflight(md) {
				return false
			}
			prior = appendPins(prior, e.sealed.live...)
			prior = appendPins(prior, e.sealed.pins...)
		}
		rec, why := e.StoreProjections(p.frozen, &l, func(assets map[string]string, sum string) bool {
			return p.current() && stableInputs(prior) && match(assets, sum)
		}, owner)
		if why != "" || ctx.Err() != nil {
			return false
		}
		// The receipt and on-disk projections were verified by Store. Pin
		// each installed leaf and its own ownership record through commit.
		for _, f := range p.frozen.ProjectionFiles() {
			key := platform.ProjectionKey(f.Source, f.Digest)
			prior = appendPins(prior, pinFile(platform.JoinPath(root, f.Rel)), pinFile(p.ticket.path+"."+key))
		}
		p.grant, p.record, p.owner = l.Grant.Sequence, rec, owner
	}
	tmp, err := e.newTempDir("homenet-public.", nil)
	if err != nil {
		return false
	}
	defer e.releaseTemp(tmp)
	cfg := platform.JoinPath(tmp, compiler.ConfigName)
	if p.frozen.WriteConfig(cfg) != nil || !inventoryFiles(root, tmp, v.Assets, v.Reserve) || !match(v.Assets, v.Sum) {
		return false
	}
	work := maps.Clone(v.Assets)
	if !p.workspace(root, tmp, work, prepare) || ctx.Err() != nil || !e.checkWorkspace(ctx, md, cfg, tmp, v.Sum, v.Assets, work, match) {
		return false
	}
	if !p.current() || !stableInputs(prior) {
		return false
	}
	if !prepare {
		return true
	}
	return p.stage(e, ctx, head, r, a, prior)
}

func (p *ProjectionCandidate) stage(e *Engine, ctx context.Context, head string, r *compiler.PublicReport, a *PublicGeneration, prior []txFile) bool {
	dir, err := e.newTempDir("homenet-switch.", nil)
	if err != nil {
		return false
	}
	var m compiler.Manifest
	if p.origin != "" {
		m, err = p.frozen.StageHistory(dir, r, &p.branch.source)
	} else if p.grant == 0 {
		m, err = p.frozen.StageSaved(dir, r, a)
	} else {
		m, err = p.frozen.StageGrant(dir, e.ledgerPath(), head, p.basis, r, a)
	}
	if err != nil || m.ConfigSHA256 != p.record.Generation.Sum || ctx.Err() != nil {
		e.releaseTemp(dir)
		return false
	}
	if p.branch != nil {
		prior = appendPins(prior, p.branch.pins...)
	}
	claim := &PublicClaim{Next: p.record.Generation}
	claim.Barrier = r.Withdrawal != nil
	claim.Next.ID, claim.Next.Origin = m.GenerationID, p.origin
	claim.Remember(r.Recipe())
	e.public = &publicSwitch{projection: p, rollback: e.sealed, branch: p.branch, prior: prior, dir: dir, manifest: m, claim: claim, head: head}
	return true
}

func (p *ProjectionCandidate) VerifyCopies(src, run string, md compiler.Mode, smart bool) bool {
	return p.frozen.VerifyCopies(src, run, md, smart)
}

func (p *ProjectionCandidate) bind(m compiler.Manifest, l *PublicLedger, personal bool) *PublicGeneration {
	if personal != (p.grant == 0) || !personal && (l.Grant == nil || l.Grant.Sequence != p.grant || l.Grant.Scope != p.frozen.GrantScope(p.basis) || l.Grant.Sequence <= l.Revoked) {
		return nil
	}
	return p.record.Endpoint(m, p.origin, l)
}

func (p *ProjectionCandidate) current() bool {
	return p.ticket.same() && (p.branch == nil || stableInputs(p.branch.pins))
}

func (p *ProjectionCandidate) intact(e *Engine, l *PublicLedger, a *PublicGeneration) bool {
	doc, secrets := p.frozen.Document()
	return a.Seal != "" && a.Seal == a.ProjectionBinding(p.record.Seal, l.Owned[a.Proof], doc, secrets) &&
		e.CheckProjections(p.frozen, l, p.record, p.owner) && p.current()
}
