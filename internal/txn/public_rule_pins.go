// SPDX-License-Identifier: GPL-3.0-or-later
package txn

import (
	"context"
	"os"
	"path/filepath"

	"github.com/nbsean/HomeNet/internal/compiler"
	"github.com/nbsean/HomeNet/internal/platform"
	"github.com/nbsean/HomeNet/internal/runtime"
)

// RulePins is for the one-shot maintenance binary only. Caller holds
// the intent, transaction and provider locks. The two independent review
// slots are checked by the caller. Never infer an active tree from a slot.
func (e *Engine) RulePins() map[string]bool {
	l, head := ReadLedger(e.ledgerPath())
	if head == "" || platform.PairPending(e.etcDir()) || platform.Upgrading() {
		return nil
	}
	base, _ := e.PublicBase(l.Claim)
	if base == nil {
		return nil
	}
	pins := e.archivePins(&l, nil)
	if pins == nil || !e.runtimePins(pins, base.Index, nil) {
		return nil
	}
	// Ownership is not a recovery reference. Claims, their last point,
	// actual retained archives, proposals and staging are. Keep unreferenced
	// index bytes in the separate proof store, not a fifth large MRS tree.
	return pins
}

func (e *Engine) archivePins(l *PublicLedger, files *[]txFile) map[string]bool {
	// The manifest alone cannot prove the contents of a damaged archive.
	// Use the restore guard for every retained reference before planned removal.
	return e.proofReferences(l, func(path string, m compiler.Manifest) bool {
		if e.guardSnapshot(path) != "" {
			return false
		}
		if c := l.Claim; c != nil {
			for _, pt := range []*PublicPoint{&c.PublicPoint, c.Last} {
				if pt != nil && filepath.Base(path) == pt.Snapshot {
					if !pt.Before.Matches(&m) || pt.Archive == "" || markerRef(path+".sha256") != pt.Archive {
						return false
					}
					if pt.Before.Cut != "" && (m.Cut == nil || m.Cut.Sum != pt.Before.Cut) {
						return false
					}
				}
			}
		}
		return true
	}, files)
}

// Check staging and the real running rule set before releasing evidence
// of an unsuccessful activation, just as for directory retirement.
func (e *Engine) runtimePins(pins map[string]bool, index string, watch *[]txFile) bool {
	if !e.pinStaging(pins) {
		return false
	}
	env := e.ProbeEnv(true).Locate
	if env.RuntimeProcCmd != "" {
		return false
	}
	id, reason := runtime.Locate(context.Background(), env, true, "")
	if reason == "" && watch != nil {
		*watch = appendPin(*watch, pinFile(id.Cfg))
	}
	return reason == "" && compiler.RuntimeRuleSet(e.v4Target(), id.Cfg, e.Env.OpenClashDir, index)
}

func (e *Engine) pinStaging(pins map[string]bool) bool {
	if m, err := compiler.Active(e.v4Staging()); err == nil {
		pins[m.PublicIndex] = true
	} else if _, err := os.Lstat(platform.JoinPath(compiler.PendingDir(e.v4Staging()), "active.json")); !os.IsNotExist(err) {
		return false
	}
	return true
}
