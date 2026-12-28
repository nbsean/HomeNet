// SPDX-License-Identifier: GPL-3.0-or-later
//go:build linux

package txn

import (
	"encoding/json"
	"os"
	"path/filepath"

	"github.com/nbsean/HomeNet/internal/compiler"
	"github.com/nbsean/HomeNet/internal/intent"
	"github.com/nbsean/HomeNet/internal/platform"
	"github.com/nbsean/HomeNet/internal/vault"
)

// Storage precedes assignment of the generation ID and index ownership.
// Keep the preparation witness in memory only. Do not patch a signed record
// in place or accept a decoded record as evidence of a successful store.
func (r *ProjectionRecord) preparation(intent, secrets string) string {
	b, _ := json.Marshal([]any{r, intent, secrets})
	return platform.SHA256Hex(b)
}

func (r *ProjectionRecord) prepare(p *compiler.FrozenProjections) *ProjectionRecord {
	stamp := r.preparation(p.Document())
	r.prepared = &stamp
	return r
}

func (r *ProjectionRecord) Endpoint(m compiler.Manifest, origin string, l *PublicLedger) *PublicGeneration {
	if r == nil || l == nil || r.prepared == nil || *r.prepared != r.preparation(m.IntentSHA256, m.SecretsSHA256) {
		return nil
	}
	a := r.Generation
	a.ID, a.Origin, a.Files = m.GenerationID, origin, nil
	if m.SchemaVersion != compiler.GenerationSchema || !a.Matches(&m) {
		return nil
	}
	a.Seal = a.ProjectionBinding(r.Seal, l.Owned[a.Proof], m.IntentSHA256, m.SecretsSHA256)
	if a.Seal == "" {
		return nil
	}
	*r.prepared = "" // one immutable assignment per preparation
	return &a
}

type ProjectionRole int

const (
	ProjectionClaim ProjectionRole = iota + 1 // retained dependency, not proof of execution
	ProjectionBranch
	ProjectionActive // additionally verify applied manifest and both policy copies
)

// ReadProjection is an internal, read-only operation. Hold intent, transaction
// and heavy locks, never the provider lock. Choose one exact endpoint from the
// private head. No recovery, proposal, execution permit or staging side effect.
func (e *Engine) ReadProjection(head, id string, role ProjectionRole, skel []byte, env compiler.Env, owner func(root, etc, id string) string) (*PublicGeneration, *compiler.PublicRecipe, string) {
	return e.readProjection(head, id, role, skel, env, owner, nil)
}

type projectionRead struct {
	view      projectionView
	prior     intent.Loaded
	pair      *compiler.ProjectionComparison
	recovery  string
	proof     *os.File
	providers *os.File
}

// An optional comparison consumes the same authenticated pages as the
// source verification. Do not keep the view past the caller's lock scope.
func (e *Engine) readProjection(head, id string, role ProjectionRole, skel []byte, env compiler.Env, owner func(string, string, string) string, read *projectionRead) (*PublicGeneration, *compiler.PublicRecipe, string) {
	const unavailable = "projection_unverified"
	etc := e.etcDir()
	ready := func() bool {
		if platform.PairPending(etc) || platform.Upgrading() || e.publicContext().Err() != nil {
			return false
		}
		if read != nil && read.recovery != "" {
			return e.release != nil && markerRef(e.backup("pending")) == read.recovery &&
				(role == ProjectionClaim || role == ProjectionActive && !e.hasMarker("tx-state.json") && markerRef(e.backup("last")) == read.recovery)
		}
		return !e.ledgerPending()
	}
	if !ready() {
		if e.ledgerPending() || platform.PairPending(etc) {
			return nil, nil, "recovery_required"
		}
		return nil, nil, unavailable
	}
	l, key := ReadLedger(e.ledgerPath())
	if key == "" || key != head || l.Claim == nil || !compiler.ValidGenerationID(id) {
		return nil, nil, unavailable
	}
	if read != nil && read.recovery != "" {
		point, leaving := e.rollbackPoint(l.Claim, read.recovery)
		if point.Snapshot != read.recovery || point.Barrier && markerRef(e.backup("last")) == read.recovery && !e.resumingReinstatement(point, leaving) ||
			role == ProjectionClaim && point.Before.ID != id || role == ProjectionActive && leaving.ID != id {
			return nil, nil, unavailable
		}
	}
	if len(l.History) != 65 || l.History[0] < '0' || l.History[0] > '1' {
		return nil, nil, unavailable
	}
	catalog := pinFile(e.historyPath(int(l.History[0] - '0')))
	h := e.History(&l)
	if h == nil {
		return nil, nil, unavailable
	}
	a, fix := selectProjection(l.Claim, h, role, id)
	if a == nil || a.ID != id || a.Seal == "" || len(a.Proof) != 64 || filepath.Base(a.Proof) != a.Proof {
		return nil, nil, unavailable
	}
	if role == ProjectionBranch && h.RecordOnly {
		return nil, nil, "record_only"
	}
	if fix == nil {
		return nil, nil, unavailable
	}
	d := h.Docs[id]
	pins := []txFile{pinFile(vault.Path(etc)), pinFile(e.historyPath(d.Slot)), catalog}
	// Publication replaces these three, not the retained file dependencies.
	var live []txFile
	var applied compiler.Manifest
	if role == ProjectionActive {
		if e.Env.ConfigDir == "" || e.Env.RuntimeActiveCfg == "" || e.Env.StagingDir == "" {
			return nil, nil, unavailable
		}
		live = appendPin(live, pinFile(platform.JoinPath(e.v4Staging(), "applied.json")))
		var err error
		applied, err = compiler.Applied(e.v4Staging())
		if err != nil || !a.Matches(&applied) || applied.IntentSHA256 != d.Intent || applied.SecretsSHA256 != d.Secrets {
			return nil, nil, unavailable
		}
		live = appendPins(live, pinFile(e.v4Target()), pinFile(e.Env.RuntimeActiveCfg))
	}
	st, sum, err := vault.LoadWithDigest(etc, true)
	if err != nil || sum != d.Secrets {
		return nil, nil, unavailable
	}
	doc, ok := e.HistoryIntent(h, id, st)
	if !ok || doc.SHA256 != d.Intent {
		return nil, nil, unavailable
	}
	md := compiler.Mode{Kind: compiler.ModeV4, Intent: doc, IntentSHA256: d.Intent, Vault: st, SecretsSHA256: sum}
	dir, err := os.Lstat(platform.JoinPath(etc, proofDir))
	if err != nil || !platform.PrivateCacheDirectory(dir) {
		return nil, nil, unavailable
	}
	var f *os.File
	var info os.FileInfo
	if read != nil && read.proof != nil {
		f = read.proof
		info, err = f.Stat()
		if read.pair == nil || !(role == ProjectionClaim || role == ProjectionBranch && read.pair.History || role == ProjectionActive && (read.pair.Saved || read.pair.Destination != nil && read.pair.File.Reader == f)) || f.Name() != platform.JoinPath(etc, a.ProofName()) {
			return nil, nil, unavailable
		}
	} else {
		f, info, err = platform.OpenRegularRead(platform.JoinPath(etc, a.ProofName()), compiler.PublicIndexBytes)
	}
	if err != nil {
		return nil, nil, unavailable
	}
	defer func() {
		if read == nil || read.proof != f {
			f.Close()
		}
	}()
	ticket := l.Owned[a.Proof]
	if !platform.PrivateRuleFile(info) || ticket != proofTicket(a.Index, info) {
		return nil, nil, unavailable
	}
	held := compiler.PublicFile{Reader: f, Size: info.Size(), Receipt: a.Index}
	var pair *compiler.ProjectionComparison
	if read != nil {
		pair = read.pair
		skel, env, ok = e.publicEnv(e.publicContext(), md)
		if !ok {
			return nil, nil, unavailable
		}
	}
	g, recipe := a.VerifyProjection(pair, fix, md, held, skel, env, ticket, func(p *compiler.FrozenProjections) string {
		raw, work := p.Retained()
		if raw.Sum != a.Sum || raw.Cut != a.Cut || raw.Modified != a.Modified || raw.Fix != a.Fix || raw.Effect != a.Effect {
			return ""
		}
		if role == ProjectionActive && (!p.MatchesRegistration(a, &applied, e.Env.OpenClashDir, etc) ||
			!p.VerifyCopies(e.v4Target(), e.Env.RuntimeActiveCfg, md, e.Env.RuntimeCoreSmart == "1")) {
			return ""
		}
		if read != nil {
			read.view.proof = txFile{f.Name(), info}
			pins = appendPin(pins, read.view.proof)
			pins = appendPins(pins, pinInputs(e.Env.OpenClashDir, work)...)
			base := filepath.Join(etc, "public-rule-tickets", a.Index)
			pins = appendPin(pins, pinFile(base))
			for _, x := range p.ProjectionFiles() {
				pins = appendPin(pins, pinFile(base+"."+platform.ProjectionKey(x.Source, x.Digest)))
			}
			read.view.pins, read.view.live = pins, live
			if role != ProjectionBranch || pair != nil {
				read.view.frozen, read.view.assets = p, work
				read.view.preflight = func(current compiler.Mode) bool {
					return e.checkSealed(&read.view, current, &l, &raw, owner, info)
				}
			}
		}
		var heldDir *os.File
		if read != nil {
			heldDir = read.providers
		}
		storage := e.checkProjectionFiles(p, &l, &raw, work, owner, info, heldDir)
		if read != nil {
			read.view.storage = storage
		}
		return storage
	})
	if g == nil {
		return nil, nil, unavailable
	}
	if _, now := ReadLedger(e.ledgerPath()); now != head || !stableInputs(pins) || !stableInputs(live) || !ready() {
		return nil, nil, unavailable
	}
	if read != nil {
		read.view.source = *g
		read.prior = md.Intent
		if pair != nil {
			read.proof = f
		}
	}
	return g, recipe, "verified"
}

// Do not infer execution from the most recent attempt. The branch is
// independent and must not borrow a matching key from the claim.
func selectProjection(c *PublicClaim, h *PublicHistory, role ProjectionRole, id string) (*PublicGeneration, *compiler.PublicRecipe) {
	var a *PublicGeneration
	var fix *compiler.PublicRecipe
	switch role {
	case ProjectionBranch:
		a, fix = h.Branch, h.Recipe
	case ProjectionActive, ProjectionClaim:
		for _, pt := range []*PublicPoint{&c.PublicPoint, c.Last} {
			if pt != nil && pt.Before.ID == id {
				if a != nil {
					return nil, nil
				}
				a = &pt.Before
			}
		}
		if c.Next.ID == id {
			if a != nil {
				return nil, nil
			}
			a = &c.Next
		}
		if a != nil {
			fix = c.Recipes[a.Fix]
		}
	}
	return a, fix
}
