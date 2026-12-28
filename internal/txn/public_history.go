// SPDX-License-Identifier: GPL-3.0-or-later
package txn

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strconv"

	"github.com/nbsean/HomeNet/internal/compiler"
	"github.com/nbsean/HomeNet/internal/intent"
	"github.com/nbsean/HomeNet/internal/platform"
)

// Retain the latest deliberately departed branch, independently of last and
// pending. A failed deployment never inserts its candidate here. No grant,
// secret bytes, provider copies or YAML are part of this record.
type PublicHistory struct {
	Rebuildable bool
	RecordOnly  bool
	Branch      *PublicGeneration
	Recipe      *compiler.PublicRecipe
	Docs        map[string]HistoryDoc
}
type HistoryDoc struct {
	Slot            int
	Intent, Secrets string
}

// The ledger publishes the only valid catalog digest. Two fixed catalog
// positions and five private intent slots bound disk use even after a crash:
// Next, Before, Last, branch, and one uncommitted copy. Unreachable slots
// are never discovered by scanning or read as alternative history.
func (e *Engine) historyPath(slot int) string {
	return platform.JoinPath(e.etcDir(), "public-history-"+strconv.Itoa(slot))
}

func (e *Engine) History(l *PublicLedger) *PublicHistory {
	return e.history(l, true)
}
func (e *Engine) history(l *PublicLedger, verify bool) *PublicHistory {
	var h PublicHistory
	if l.History == "" {
		if l.Claim != nil {
			return nil
		}
		return &h
	}
	if len(l.History) != 65 || l.History[0] < '0' || l.History[0] > '1' {
		return nil
	}
	p := e.historyPath(int(l.History[0] - '0'))
	b, err := platform.ReadRegularFile(p, ledgerLimit)
	if err != nil || platform.SHA256Hex(b) != l.History[1:] || !platform.MatchesPrivateFile(p, b) || json.Unmarshal(b, &h) != nil || len(h.Docs) > 4 {
		return nil
	}
	for id, d := range h.Docs {
		if d.Slot < 2 || d.Slot > 6 || verify && !(h.RecordOnly && h.Branch != nil && id == h.Branch.ID) && !e.validDoc(d) {
			return nil
		}
	}
	if a := h.Branch; a != nil {
		if a.Index == "" || h.Docs[a.ID].Intent == "" || h.Recipe.Key() != a.Fix || a.Modified != h.Recipe.Adjusted() {
			return nil
		}
		if h.Recipe != nil {
			h.Recipe.Scope = a.Effect
		}
	}
	return &h
}

func (e *Engine) validDoc(d HistoryDoc) bool {
	return platform.PrivateDigestMatches(e.historyPath(d.Slot), d.Intent, intent.MaxFileBytes)
}

func (e *Engine) HistoryIntent(h *PublicHistory, id string, lookup intent.RefLookup) (intent.Loaded, bool) {
	d := h.Docs[id]
	if d.Intent != "" {
		b, err := platform.ReadRegularFile(e.historyPath(d.Slot), intent.MaxFileBytes)
		if err == nil && platform.SHA256Hex(b) == d.Intent {
			doc, err := intent.LoadBytes(b, lookup)
			return doc, err == nil && doc.Valid
		}
	}
	return intent.Loaded{}, false
}

func (e *Engine) historyWrite(slot int, b []byte) string {
	if len(b) == 0 || len(b) > intent.MaxFileBytes {
		return "E_HISTORY_LIMIT"
	}
	fs, err := platform.Statfs(e.etcDir())
	if err != nil || !e.fitsProof(0, int64(len(b))+ledgerLimit, fs) {
		return "E_HISTORY_SPACE"
	}
	path := e.historyPath(slot)
	if st, err := os.Lstat(path); !os.IsNotExist(err) && (err != nil || !platform.PrivateRuleFile(st)) {
		return "E_HISTORY_STORE"
	}
	if platform.WritePrivateFile(path, b) != nil || !platform.MatchesPrivateFile(path, b) {
		return "E_HISTORY_STORE"
	}
	return ""
}

func (e *Engine) storeHistory(l *PublicLedger, h *PublicHistory, c *PublicClaim) string {
	docs := map[string]HistoryDoc{}
	for _, a := range []*PublicGeneration{&c.Before, &c.Next, h.Branch} {
		if a != nil && a.Index != "" {
			d := h.Docs[a.ID]
			if d.Intent == "" {
				return "E_HISTORY_INCOMPLETE"
			}
			docs[a.ID] = d
		}
	}
	if c.Last != nil && c.Last.Before.Index != "" {
		id := c.Last.Before.ID
		if h.Docs[id].Intent == "" {
			return "E_HISTORY_INCOMPLETE"
		}
		docs[id] = h.Docs[id]
	}
	h.Docs = docs
	b, err := json.Marshal(h)
	if err != nil || len(b) > ledgerLimit {
		return "E_HISTORY_LIMIT"
	}
	slot := 0
	if l.History != "" && l.History[0] == '0' {
		slot = 1
	}
	if code := e.historyWrite(slot, b); code != "" {
		return code
	}
	l.History = strconv.Itoa(slot) + platform.SHA256Hex(b)
	return ""
}

func (e *Engine) captureIntent(l *PublicLedger, c *PublicClaim, m compiler.Manifest) string {
	h := e.History(l)
	if h == nil || !c.Next.Matches(&m) || m.IntentSHA256 == "" {
		return "E_HISTORY_INCOMPLETE"
	}
	if h.Docs == nil {
		h.Docs = map[string]HistoryDoc{}
	}
	if h.Branch != nil && !h.RecordOnly && !e.BranchReady(h) {
		return "E_HISTORY_INCOMPLETE"
	}
	var input []byte
	if e.public != nil && e.public.history != nil {
		input = e.public.history.data
	}
	if err := e.keepDoc(h, m, input); err != "" {
		return err
	}
	// A withdrawal can leave its former projection sharing a history
	// branch. Keep the original recipe and inputs pinned. Only the
	// reproducible text may later be rotated by the keeper.
	if a := h.Branch; a != nil && a.Seal == "" && !h.RecordOnly && c.Barrier && a.Index == c.Before.Index && a.Cut != "" && a.Cut == c.Before.Cut {
		h.Rebuildable = true
	}
	return e.storeHistory(l, h, c)
}

func (e *Engine) keepDoc(h *PublicHistory, m compiler.Manifest, raw []byte) string {
	d := HistoryDoc{Intent: m.IntentSHA256, Secrets: m.SecretsSHA256}
	var used [7]bool
	for _, old := range h.Docs {
		used[old.Slot] = true
		if old.Intent == d.Intent && e.validDoc(old) {
			d.Slot = old.Slot
		}
	}
	if d.Slot == 0 {
		for d.Slot = 2; used[d.Slot]; d.Slot++ {
		}
		if raw == nil {
			var err error
			raw, err = platform.ReadRegularFile(intent.Path(e.etcDir()), intent.MaxFileBytes)
			if err != nil {
				return "E_HISTORY_INCOMPLETE"
			}
		}
		if platform.SHA256Hex(raw) != d.Intent {
			return "E_CONFLICT"
		}
		if code := e.historyWrite(d.Slot, raw); code != "" {
			return code
		}
	}
	h.Docs[m.GenerationID] = d
	return ""
}

// Only an actual manual rollback selects last. During failed activation
// pending points at a new snapshot and must not certify an attempted endpoint.
func (e *Engine) rememberDeparture() string {
	ref := markerRef(e.backup("pending"))
	if ref == "" || ref != markerRef(e.backup("last")) {
		return ""
	}
	l, key := ReadLedger(e.ledgerPath())
	if key == "" {
		return "E_HISTORY_INCOMPLETE"
	}
	if l.Claim == nil {
		return ""
	}
	if e.predecessorCheck == nil && e.resumeSource == nil {
		lock, err := platform.TryLockFileNoFollow(platform.JoinPath(e.etcDir(), intent.LockName))
		if err != nil {
			return "E_BUSY"
		}
		defer lock.Close()
	}
	if _, now := ReadLedger(e.ledgerPath()); now != key || platform.PairPending(e.etcDir()) {
		return "E_CONFLICT"
	}
	m, err := compiler.Applied(e.v4Staging())
	a, state := l.Claim.Endpoint(m)
	if err != nil || !(state == "registered" && l.Claim.Snapshot == ref || state == "previous" && e.lastTarget(l.Claim, ref)) {
		return ""
	}
	// A different, damaged historical document cannot prevent emergency
	// recovery of a verified snapshot. Only the departing branch is retained.
	h := e.history(&l, false)
	if h == nil {
		return "E_HISTORY_INCOMPLETE"
	}
	if h.Branch != nil && h.Branch.ID == a.ID {
		return ""
	}
	d := h.Docs[a.ID]
	ready := e.intact(a)
	if a.Seal != "" {
		switch {
		case ready && e.sealed.current(a):
			a = &e.sealed.source
		case e.resumeSource != nil && e.predecessorCheck == nil:
			checked := e.resumeSource(key, a.ID, ref)
			if checked == nil || !sameProjection(a, checked) {
				return "E_HISTORY_INCOMPLETE"
			}
			a, ready = checked, true
		default:
			return "E_HISTORY_INCOMPLETE"
		}
	}
	h.RecordOnly = d.Intent != m.IntentSHA256 || d.Secrets != m.SecretsSHA256 || !e.validDoc(d) || !pinFile(e.v4Target()).matches(a.Sum) || !ready
	fix, ok := l.Claim.Recipe(a)
	if !ok {
		return "E_HISTORY_INCOMPLETE"
	}
	h.Branch, h.Recipe, h.Rebuildable = a, fix, false
	if code := e.storeHistory(&l, h, l.Claim); code != "" {
		return code
	}
	if l.Commit(e.ledgerPath(), key) == "" {
		return "E_HISTORY_STORE"
	}
	return ""
}

func (e *Engine) superseded(c *PublicClaim) bool {
	m, err := compiler.Applied(e.v4Staging())
	return err == nil && c.Next.Seal == "" && c.Next.Matches(&m) && pinFile(e.v4Target()).matches(c.Next.Sum) && c.Snapshot != "" && c.Last.Snapshot != c.Snapshot && markerRef(e.backup("last")) == c.Snapshot && e.canRestore(&c.PublicPoint, e.backup(c.Snapshot))
}

func (e *Engine) HistoryIntact(a *PublicGeneration) bool { return e.intact(a) }

// A retained projection can be physically absent only when we have
// permission to rematerialize it. A present but untrusted file never
// qualifies. No valid history entry makes an exception executable.
func (e *Engine) BranchReady(h *PublicHistory) bool {
	a := h.Branch
	if a == nil || h.RecordOnly {
		return false
	}
	if a.Seal != "" {
		return e.public != nil && e.public.branch.current(a) || e.fallback.current(a) && (e.fallback.branch || e.predecessorTarget(a))
	}
	if e.intact(a) {
		return true
	}
	if !h.Rebuildable || a.Cut == "" {
		return false
	}
	path := filepath.Join(e.Env.RuleDir, "hn5-"+a.Index, "ads_domain-cut-"+a.Cut+".txt")
	if _, err := os.Lstat(path); !os.IsNotExist(err) {
		return false
	}
	raw := *a
	raw.Cut = ""
	if !e.intact(&raw) {
		return false
	}
	f, st, err := platform.OpenRegularRead(platform.JoinPath(e.etcDir(), a.ProofName()), compiler.PublicIndexBytes)
	if err != nil {
		return false
	}
	defer f.Close()
	return compiler.ProveCuts(compiler.PublicFile{Reader: f, Size: st.Size(), Receipt: a.Index}, a.Cut, h.Recipe, nil)
}
