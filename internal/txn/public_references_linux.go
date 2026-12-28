// SPDX-License-Identifier: GPL-3.0-or-later
//go:build linux

package txn

import (
	"os"
	"path/filepath"

	"github.com/nbsean/HomeNet/internal/compiler"
	"github.com/nbsean/HomeNet/internal/platform"
	"github.com/nbsean/HomeNet/internal/vault"
)

// ProjectionReferences is a retention veto, never permission to unlink.
// The caller holds the intent, transaction and heavy locks, before taking
// the provider lock. Slots and retirement still belong to the keeper.
// A failed check withholds the whole inventory, including on recovery.
func (e *Engine) ProjectionReferences(head string, owner func(string, string, string) string) map[string]bool {
	pins, _ := e.retainedRules(head, nil, owner)
	return pins
}

// RuleRetention is local to one keeper operation. The caller keeps the
// configuration, transaction, heavy and provider locks (in that order)
// until the last unlink. Neither the map nor its guard may be persisted.
func (e *Engine) RuleRetention(parent *os.File, owner func(string, string, string) string) (map[string]bool, func() bool) {
	if parent == nil {
		return nil, nil
	}
	_, head := ReadLedger(e.ledgerPath())
	return e.retainedRules(head, parent, owner)
}

func (e *Engine) retainedRules(head string, parent *os.File, owner func(string, string, string) string) (map[string]bool, func() bool) {
	dir := e.ledgerPath()
	staging := compiler.PendingDir(e.v4Staging())
	stage := pinFile(platform.JoinPath(staging, "active.json"))
	observed := []txFile{pinFile(e.Env.BackupDir), pinFile(e.backup("last")), pinFile(dir), pinFile(vault.Path(e.etcDir())), stage}
	if head != "empty" && len(head) == 64 && filepath.Base(head) == head {
		observed = appendPin(observed, pinFile(platform.JoinPath(dir, head)))
	}
	files := []txFile{pinFile(platform.JoinPath(e.v4Staging(), "applied.json")), pinFile(e.v4Target())}
	l, key := ReadLedger(dir)
	c := l.Claim
	if head == "" || head != key || owner == nil || e.release == nil || e.public != nil || e.sealed != nil || e.fallback != nil ||
		e.ledgerPending() || platform.PairPending(e.etcDir()) || platform.Upgrading() {
		return nil, nil
	}
	h := e.History(&l)
	m, err := compiler.SnapshotRecord(platform.JoinPath(e.v4Staging(), "applied.json"))
	active, _ := c.Endpoint(m)
	if err != nil || active == nil || h == nil || h.RecordOnly || parent == nil && active.Seal == "" {
		return nil, nil
	}
	if c != nil {
		last := markerRef(e.backup("last"))
		if active == &c.Next && (last == "" || last != c.Snapshot) || last != "" && last != c.Snapshot && !e.lastTarget(c, last) {
			return nil, nil
		}
	}
	if stage.info != nil {
		m, err := compiler.SnapshotRecord(stage.path)
		if err != nil {
			return nil, nil
		}
		cfg := pinFile(filepath.Join(staging, "generations", m.GenerationID, compiler.ConfigName))
		if !compiler.StagedRuleSet(cfg.path, e.Env.OpenClashDir, m) {
			return nil, nil
		}
		files = appendPin(files, cfg)
	}
	pins := e.archivePins(&l, &files)
	if pins == nil {
		return nil, nil
	}
	if active.Seal == "" {
		if plain, _ := e.PublicBase(c); plain == nil || !e.runtimePins(pins, active.Index, &files) {
			return nil, nil
		}
	} else if !e.pinStaging(pins) {
		return nil, nil
	}

	// Different roles can share all content. Neither the recipe nor the
	// fact that one endpoint opened successfully certifies another role.
	check := func(a *PublicGeneration, role ProjectionRole) bool {
		if a == nil || a.Index == "" {
			return true
		}
		pins[a.Index] = true
		if a.Seal == "" {
			// PublicBase verified the active plain generation. archivePins
			// used BranchReady, including explicitly rebuildable cuts.
			files = appendPin(files, pinFile(platform.JoinPath(e.etcDir(), a.ProofName())))
			return a == active || role == ProjectionBranch || e.intact(a)
		}
		if a == active {
			role = ProjectionActive
		}
		read := projectionRead{providers: parent}
		g, _, _ := e.readProjection(head, a.ID, role, nil, compiler.Env{}, owner, &read)
		if g == nil || !sameProjection(g, a) {
			return false
		}
		v := &read.view
		if role == ProjectionActive {
			release := e.holdProjection(v, nil)
			defer release()
			md := compiler.Mode{Kind: compiler.ModeV4, Intent: read.prior, IntentSHA256: m.IntentSHA256, SecretsSHA256: m.SecretsSHA256}
			live := e.runtimeInputs(e.publicContext(), g, md)
			if live == nil {
				return false
			}
			files = appendPins(files, live...)
		}
		files = appendPins(files, v.pins...)
		files = appendPins(files, v.live...)
		return true
	}
	if c != nil && (!check(&c.Next, ProjectionClaim) || !check(&c.Before, ProjectionClaim) || c.Last != nil && !check(&c.Last.Before, ProjectionClaim)) || !check(h.Branch, ProjectionBranch) {
		return nil, nil
	}
	valid := func() bool {
		if e.release == nil || e.ledgerPending() || e.hasMarker(".tx-active-snapshot") || platform.PairPending(e.etcDir()) || platform.Upgrading() {
			return false
		}
		for _, entry := range observed {
			st, err := os.Lstat(entry.path)
			if entry.info == nil && os.IsNotExist(err) {
				continue
			}
			if err != nil || entry.info == nil || !platform.SameRevision(entry.info, st) {
				return false
			}
		}
		return stableInputs(files)
	}
	if _, now := ReadLedger(dir); now != head || !valid() {
		return nil, nil
	}
	return pins, valid
}
