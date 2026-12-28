// SPDX-License-Identifier: GPL-3.0-or-later
package txn

import (
	"os"

	"github.com/nbsean/HomeNet/internal/compiler"
	"github.com/nbsean/HomeNet/internal/platform"
)

// CutSpare is used only by the offline keeper. Unlike a package deletion,
// this drops one reproducible text projection, never the index, its inputs,
// the recipe or a rollback record. The caller holds the same locks as RulePins.
func (e *Engine) CutSpare() (index, sum string) {
	l, head := ReadLedger(e.ledgerPath())
	c := l.Claim
	if head == "" || c == nil || !c.Barrier || e.RulePins() == nil {
		return
	}
	base, state := e.PublicBase(c)
	if base == nil || base.Cut == "" || base.Index == "" || state != "registered" && state != "previous" {
		return
	}
	if m, err := compiler.Active(e.v4Staging()); err == nil && m.PublicIndex == base.Index {
		return
	}
	var spare *PublicGeneration
	// A pending transaction, or a manually restorable point, always
	// needs its original materialization. Failure leaves Before live.
	if state == "previous" {
		spare = &c.Next
	} else if c.Before.Cut != base.Cut {
		spare = &c.Before
	} else if c.Last != nil && c.Last.Barrier {
		spare = &c.Last.Before
	}
	if spare == nil || spare.Index != base.Index || spare.Proof != base.Proof || spare.Cut == "" || spare.Cut == base.Cut {
		return
	}
	// Pending is excluded by PublicBase. Only the Before endpoint
	// can select Last when it still owns the actual rollback marker.
	if state == "registered" && markerRef(e.backup("last")) != c.Snapshot {
		return
	}
	if state == "previous" && c.Last != nil && e.lastTarget(c, c.Last.Snapshot) && !c.Last.Barrier && c.Last.Before.Index == base.Index && c.Last.Before.Cut == spare.Cut {
		return
	}
	h := e.History(&l)
	if h == nil {
		return
	}
	recipe, ok := c.Recipe(spare)
	if !ok {
		return
	}
	proof := platform.JoinPath(e.etcDir(), base.ProofName())
	f, st, err := platform.OpenRegularRead(proof, compiler.PublicIndexBytes)
	if err != nil {
		return
	}
	defer f.Close()
	file := compiler.PublicFile{Reader: f, Size: st.Size(), Receipt: base.Index}
	// Check all retained archives, including those outside the current
	// three ledger endpoints. One bounded streaming rebuild suffices for
	// all identical descriptors. Ambiguous or missing metadata pins the file.
	rebuilt := make(map[string]*compiler.CutRecord)
	inspect := func(_ string, m compiler.Manifest) bool {
		if m.PublicIndex != base.Index {
			return true
		}
		if m.Cut == nil {
			// A known raw endpoint is not a user of either derived file.
			for _, g := range []*PublicGeneration{base, &c.Before, &c.Next} {
				if g.Matches(&m) && g.Cut == "" {
					return true
				}
			}
			return false
		}
		if earlier := rebuilt[m.Cut.Sum]; earlier != nil {
			return sameCut(earlier, m.Cut)
		}
		// Failed attempts leave the previous barrier snapshot in the archive.
		// Check its own retained descriptor, not the failed candidate's digest.
		if len(rebuilt) >= compiler.PublicMaxExceptions {
			return false
		}
		rebuilt[m.Cut.Sum] = m.Cut
		return true
	}
	if e.proofReferences(&l, inspect, nil) == nil || state == "registered" && rebuilt[spare.Cut] == nil {
		return
	}
	if a := h.Branch; a != nil && a.Index == spare.Index && a.Cut == spare.Cut {
		if h.RecordOnly || !h.Rebuildable || !compiler.ProveCuts(file, a.Cut, h.Recipe, nil) {
			return
		}
	}
	if !compiler.ProveCuts(file, spare.Cut, recipe, rebuilt) {
		return
	}
	after, err := os.Lstat(proof)
	if err != nil || !platform.SameRevision(st, after) {
		return
	}
	return base.Index, spare.Cut
}

func sameCut(a, b *compiler.CutRecord) bool {
	if a.Sum != b.Sum || len(a.Skipped) != len(b.Skipped) {
		return false
	}
	for i, n := range a.Skipped {
		if n != b.Skipped[i] {
			return false
		}
	}
	return true
}
