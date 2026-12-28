// SPDX-License-Identifier: GPL-3.0-or-later
//go:build linux

package surface

import (
	"os"
	"path/filepath"
	"strings"

	"github.com/nbsean/HomeNet/internal/intent"
	"github.com/nbsean/HomeNet/internal/platform"
	"github.com/nbsean/HomeNet/internal/txn"
	"github.com/nbsean/HomeNet/internal/vault"
)

func cutMarker(name string) bool {
	a, b, ok := strings.Cut(name, ".")
	return ok && ruleDigest(a) && ruleDigest(b)
}

func validSlots(etc string) bool {
	raw, st, err := platform.ReadRegularFileInfo(platform.JoinPath(etc, publicReceipt), 130)
	if err != nil || st.Mode().Perm()&0022 != 0 || len(raw) != 130 {
		return false
	}
	for i, name := range publicSlots {
		at := i * 65
		id := string(raw[at : at+64])
		if raw[at+64] != '\n' || !ruleDigest(id) || ruleReadSlot(etc, name, id) == nil {
			return false
		}
	}
	return true
}

func rotateCut(k *ruleKeeper, e *txn.Engine, etc string, r *ruleResult) string {
	slots := slotRevision(etc)
	if slots == "" || !validSlots(etc) {
		return "E_INPUT"
	}
	store, err := vault.Load(etc)
	if err != nil {
		return "E_REFERENCES"
	}
	doc, err := intent.Load(etc, store)
	if err != nil || !doc.Valid || !doc.Present {
		return "E_REFERENCES"
	}
	id, sum := e.CutSpare()
	if id == "" {
		return "E_CUT_PINNED"
	}
	if st, err := os.Lstat(k.state); err != nil || !platform.PrivateCacheDirectory(st) {
		return "E_OWNERSHIP"
	}
	t := loadRuleTicket(k, id, false)
	if t == nil {
		return "E_OWNERSHIP"
	}
	marker := k.owner(id) + "." + sum
	interrupted, code := retirement(k, true)
	if code != "" {
		return code
	}
	if interrupted != "" && interrupted != filepath.Base(marker) {
		return "E_RECOVERY"
	}
	pending := marker + ".dropping"
	resuming := !ruleAbsent(pending)
	if resuming {
		if !ruleAbsent(marker) {
			return "E_RECOVERY"
		}
	} else if ruleAbsent(marker) {
		return "E_CUT_UNOWNED"
	}
	path := k.tree(id)
	dir, err := os.Open(path)
	if err != nil {
		return "E_TREE"
	}
	defer dir.Close()
	st, err := dir.Stat()
	if err != nil || !platform.PrivateCacheDirectory(st) || ruleIdentity(st) != t.Directory {
		return "E_OWNERSHIP"
	}
	// Neither a reformatted source nor a byte-identical replacement is a match.
	for i, p := range t.Batch.Files {
		name := platform.JoinPath(path, p.Name)
		fi, err := os.Lstat(name)
		if err != nil || !platform.PrivateRuleFile(fi) || ruleKey(platform.RevisionKey(fi)) != t.Entries[i] || !platform.PrivateDigestMatches(name, p.Sum, int(p.Size)) {
			return "E_OWNERSHIP"
		}
	}
	if k.reuse(t.Batch) != "REUSED" {
		return "E_TREE"
	}
	leaf := platform.JoinPath(path, cutName(sum))
	fi, err := os.Lstat(leaf)
	absent := os.IsNotExist(err)
	if absent && !resuming || !absent && (err != nil || !platform.PrivateRuleFile(fi)) {
		return "E_OWNERSHIP"
	}
	src := marker
	if resuming {
		src = pending
	}
	b, rev, err := platform.ReadRegularFileInfo(src, 128)
	if err != nil || len(b) != 128 || !platform.PrivateRuleFile(rev) {
		return "E_OWNERSHIP"
	}
	if !cutProof(b, t, sum, st, rev, fi) {
		return "E_CUT_UNOWNED"
	}
	now, err := os.Lstat(path)
	if err != nil || !platform.SameRevision(st, now) || slotRevision(etc) != slots || platform.Upgrading() {
		return "E_REFERENCES"
	}
	if !resuming {
		if os.Rename(marker, pending) != nil || platform.SyncDirectory(k.state) != nil {
			return "E_RECOVERY"
		}
	}
	journal, err := os.Lstat(pending)
	if err != nil || !os.SameFile(rev, journal) || !platform.PrivateRuleFile(journal) || !platform.MatchesPrivateFile(pending, b) {
		return "E_RECOVERY"
	}
	if !absent {
		if !platform.RemoveCutRevision(dir, sum, fi) {
			return "E_RECOVERY"
		}
		r.Bytes = fi.Size()
		_, _, r.Allocated = platform.RuleStorage(fi)
	}
	finish, err := os.Lstat(pending)
	if err != nil || !platform.SameRevision(journal, finish) || dir.Sync() != nil || !ruleAbsent(leaf) || !platform.MatchesPrivateFile(pending, b) || os.Remove(pending) != nil || platform.SyncDirectory(k.state) != nil {
		return "E_RECOVERY"
	}
	r.Retired = 1
	return "CUT_ROTATED"
}
