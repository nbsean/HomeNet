// SPDX-License-Identifier: GPL-3.0-or-later
package txn

import (
	"io"
	"os"
	"sort"

	"github.com/nbsean/HomeNet/internal/compiler"
	"github.com/nbsean/HomeNet/internal/platform"
)

// Only copies created exclusively by this writer may acquire a ticket.
// It is committed along with the claim, never reconstructed from a filename.
// A matching foreign file can be read but is never adopted for deletion.
func proofTicket(index string, fi os.FileInfo) string { return compiler.ProofTicket(index, fi) }

// A consumed claim identifies an attempt, not necessarily an active or
// recoverable Next. Only a newly approved switch can retire that claim's
// pin, after proving the previous endpoint (or its own rollback) survived.
// All independent pins, including staged files, still apply.
func (e *Engine) failedAttempt(l *PublicLedger, pins map[string]bool) bool {
	c, p := l.Claim, e.public
	if p == nil || l.Grant == nil || c.Last == nil || c.Snapshot == c.Last.Snapshot ||
		!e.lastTarget(c, c.Last.Snapshot) || c.Next.Index == l.Grant.Candidate || p.claim.Next.Index != l.Grant.Candidate {
		return false
	}
	base, state := e.PublicBase(c)
	if base == nil || (state != "previous" && state != "rolled_back") ||
		base.ID != p.claim.Before.ID || base.Index != l.Grant.Current || base.Index == "" {
		return false
	}
	snap := e.backup(c.Last.Snapshot)
	return e.intact(&c.Next) && e.canRestore(c.Last, snap) && e.guardSnapshot(snap) == "" && e.runtimePins(pins, base.Index, nil)
}

// Older retained archives also pin evidence. A partial scan never
// authorizes reclamation.
func (e *Engine) proofPins(l *PublicLedger) map[string]bool {
	return e.proofReferences(l, nil, nil)
}

func (e *Engine) proofReferences(l *PublicLedger, inspect func(string, compiler.Manifest) bool, watch *[]txFile) map[string]bool {
	if e.Env.BackupDir == "" || e.ledgerPending() || e.hasMarker(".tx-active-snapshot") {
		return nil
	}
	pinned := map[string]bool{"": true}
	branch := false
	if l.History != "" {
		h := e.History(l)
		if h == nil {
			return nil
		}
		if b := h.Branch; b != nil {
			// Pin a sealed branch in full even if its private verifier is
			// unavailable. This is a veto on deletion, never a readiness claim.
			if b.Seal == "" && !h.RecordOnly && !e.BranchReady(h) {
				return nil
			}
			branch = true
			pinned[b.Index] = true
		}
	}
	if c := l.Claim; c != nil {
		if inspect != nil || !branch || !e.failedAttempt(l, pinned) {
			pinned[c.Next.Index] = true
		}
		pinned[c.Before.Index] = true
		if c.Last != nil {
			// Last is the predecessor of Before during failure recovery.
			// Only a proven successful successor and a superseding last marker
			// retire that fallback. All remaining archives are scanned below.
			if !branch || !e.superseded(c) {
				pinned[c.Last.Before.Index] = true
			}
		}
	}
	for _, p := range []*PublicProposal{l.Grant, l.Draft} {
		if p != nil {
			pinned[p.Current] = true
			pinned[p.Candidate] = true
		}
	}
	if e.public != nil {
		pinned[e.public.claim.Before.Index] = true
		pinned[e.public.claim.Next.Index] = true
	}
	dir, err := os.Open(e.Env.BackupDir)
	if err != nil {
		return nil
	}
	defer dir.Close()
	last := markerRef(e.backup("last"))
	if last == "" && e.hasMarker("last") {
		return nil
	}
	for n := 0; n < 1024; n += 32 {
		names, err := dir.Readdirnames(32)
		if err == io.EOF && last == "" {
			return pinned
		}
		if err != nil {
			return nil
		}
		for _, name := range names {
			if !platform.RollbackSnapshotNameOK(name) {
				continue
			}
			ref := e.backup(name)
			st, err := os.Lstat(ref)
			if err != nil || !st.Mode().IsRegular() {
				return nil
			}
			if watch != nil {
				*watch = appendPins(*watch, txFile{ref, st}, pinFile(ref+".sha256"), pinFile(ref+".applied.json"))
			}
			m, err := compiler.SnapshotRecord(ref + ".applied.json")
			if err != nil || inspect != nil && !inspect(ref, m) {
				return nil
			}
			pinned[m.PublicIndex] = true
			if name == last {
				last = ""
			}
		}
	}
	return nil
}

type proofEntry struct {
	name string
	info os.FileInfo
}

// Both transaction and intent locks are held throughout. Plan the entire
// eviction before unlinking anything. Never count future free blocks as
// available on flash (especially on copy-on-write filesystems).
func (e *Engine) makeRoom(l *PublicLedger, d *os.File, entries []proofEntry, used, size int64) string {
	if len(entries) < proofSlots && used+size <= compiler.PublicIndexBytes {
		return ""
	}
	pins := e.proofPins(l)
	if pins == nil {
		return "E_INDEX_REFERENCES"
	}
	sort.SliceStable(entries, func(i, j int) bool {
		a, b := entries[i], entries[j]
		if a.info.ModTime().Equal(b.info.ModTime()) {
			return a.name < b.name
		}
		return a.info.ModTime().Before(b.info.ModTime())
	})
	var remove []proofEntry
	for _, x := range entries {
		ticket := l.Owned[x.name]
		if len(ticket) != 128 || pins[ticket[:64]] {
			continue
		}
		if ticket != proofTicket(ticket[:64], x.info) || !platform.PrivateDigestMatches(platform.JoinPath(d.Name(), x.name), x.name, compiler.PublicIndexBytes) {
			continue
		}
		remove = append(remove, x)
		used -= x.info.Size()
		if len(entries)-len(remove) < proofSlots && used+size <= compiler.PublicIndexBytes {
			break
		}
	}
	if len(entries)-len(remove) >= proofSlots || used+size > compiler.PublicIndexBytes {
		return "E_INDEX_PINNED"
	}
	for _, x := range remove {
		if !platform.RemoveCacheRevision(d, x.name, x.info) {
			return "E_INDEX_STORE"
		}
		delete(l.Owned, x.name)
	}
	if d.Sync() != nil {
		return "E_INDEX_STORE"
	}
	return ""
}
