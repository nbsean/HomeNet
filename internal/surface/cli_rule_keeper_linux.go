// SPDX-License-Identifier: GPL-3.0-or-later
//go:build linux

// Optional local maintenance tool. No remote action, daemon or RPC access.
package surface

import (
	"encoding/hex"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"

	"github.com/nbsean/HomeNet/internal/intent"
	"github.com/nbsean/HomeNet/internal/platform"
	"github.com/nbsean/HomeNet/internal/txn"
	"github.com/nbsean/HomeNet/internal/vault"
)

type ruleKeeper struct {
	parent, state, parentID string
	valid                   func() bool
	afterRemove             func(int) bool // interruption seam in tests
}
type ruleResult struct {
	Code                                 string
	Directories, Files, Retired          int
	Bytes, Allocated, Incoming, Reserved int64
}

func ruleDigest(s string) bool {
	_, err := hex.DecodeString(s)
	return err == nil && len(s) == 64 && strings.ToLower(s) == s
}
func ruleAbsent(path string) bool            { _, err := os.Lstat(path); return os.IsNotExist(err) }
func (k *ruleKeeper) tree(id string) string  { return platform.JoinPath(k.parent, "hn5-"+id) }
func (k *ruleKeeper) owner(id string) string { return platform.JoinPath(k.state, id) }
func ruleClean(path string) bool {
	if !filepath.IsAbs(path) || filepath.Clean(path) != path {
		return false
	}
	real, err := filepath.EvalSymlinks(path)
	return err == nil && real == path
}

// RunRuleKeeper is an offline CLI entry, not a remote management action.
func RunRuleKeeper(args []string) int {
	var r ruleResult
	r.Code = "E_ACTION"
	if len(args) == 2 && args[1] == "--rotate-cut" {
		r.Code = ruleAction(false, nil, &r, 0)
	} else if len(args) == 4 && args[1] == "--make-room" && args[2] == "--cut-bytes" {
		if n, err := strconv.ParseInt(args[3], 10, 32); err == nil && n > 0 && n <= 8<<20 {
			r.Code = ruleAction(true, os.Stdin, &r, n)
		}
	} else if len(args) == 2 && (args[1] == "--stage" || args[1] == "--make-room") {
		r.Code = ruleRun(args[1] == "--make-room", os.Stdin, &r)
	}
	if json.NewEncoder(os.Stdout).Encode(r) != nil || strings.HasPrefix(r.Code, "E_") {
		return 1
	}
	return 0
}

func ruleRun(allow bool, in io.Reader, r *ruleResult) string {
	return ruleAction(allow, in, r, 0)
}

func ruleAction(allow bool, in io.Reader, r *ruleResult, cutBytes int64) string {
	etc := platform.EtcDir()
	e := txn.Engine{Env: platform.LoadCLIEnv(), Err: func(string) {}, Log: func(string) {}, Warn: func(string) {}}
	env := e.Env
	k := ruleKeeper{parent: platform.JoinPath(env.OpenClashDir, "rule_provider"), state: platform.JoinPath(etc, "public-rule-tickets")}
	if !ruleClean(etc) || !ruleClean(k.parent) || !ruleClean(env.BackupDir) || env.RuleDir != k.parent {
		return "E_ROOT"
	}
	cfg, err := platform.TryLockFileNoFollow(platform.JoinPath(etc, intent.LockName))
	if err != nil {
		return "E_BUSY"
	}
	defer cfg.Close()
	if !e.AcquireLock() {
		return "E_BUSY"
	}
	defer e.Close()
	heavy, err := platform.LockHeavy(etc)
	if err != nil {
		return "E_BUSY"
	}
	defer heavy.Close()
	if kb, _ := platform.AvailableKB(platform.LoadPaths().MeminfoPath); kb < 24*1024 {
		return "E_MEMORY"
	}
	parent, err := os.Open(k.parent)
	if err != nil {
		return "E_ROOT"
	}
	defer parent.Close()
	if !platform.LockRuleDirectory(parent) {
		return "E_BUSY"
	}
	st, err := parent.Stat()
	if err != nil {
		return "E_ROOT"
	}
	k.parentID = ruleIdentity(st)
	if platform.Upgrading() || platform.PairPending(etc) || !ruleAbsent(platform.JoinPath(env.BackupDir, "pending")) || !ruleAbsent(platform.JoinPath(env.BackupDir, "tx-state.json")) {
		return "E_RECOVERY"
	}
	if in == nil {
		return rotateCut(&k, &e, etc, r)
	}
	before := slotRevision(etc)
	b, slots, ok := ruleInput(etc, in)
	if !ok || before == "" {
		return "E_INPUT"
	}
	existing := !ruleAbsent(k.tree(b.ID))
	if (allow || existing) && !b.receive(in, "", nil) {
		return "E_CONTENT"
	}
	if cutBytes > 0 && !existing {
		return "E_TREE"
	}
	r.Incoming = b.Bytes
	writeFiles := len(b.Files)
	if existing {
		if code := k.reuse(b); code != "REUSED" {
			return code
		}
		if cutBytes == 0 {
			if !ruleAbsent(k.state) {
				if pending, code := retirement(&k, false); code != "" || pending != "" {
					return "E_RECOVERY"
				}
			}
			return "REUSED"
		}
		items, ok := ruleNames(k.tree(b.ID), 127)
		if !ok || len(items) >= 127 || !adRoom(items) {
			return "E_DERIVED_LIMIT"
		}
		// Only the incremental cost of one cut. The HNR1 bundle is still
		// verified against both local slots and all installed inputs.
		r.Incoming = cutBytes
		writeFiles = 1
		t := loadRuleTicket(&k, b.ID, false)
		if t == nil || ruleKey(t.Batch) != ruleKey(b) || !matchesRuleTicket(&k, t, false) {
			return "E_OWNERSHIP"
		}
	}
	if !ruleSpace(k.parent, etc, r.Incoming, writeFiles, env.MinFreeMiB, r) {
		return "E_SPACE"
	}
	if ruleAbsent(k.state) && !allow {
		if os.Mkdir(k.state, 0700) != nil || platform.SyncDirectory(etc) != nil {
			return "E_STORE"
		}
	}
	if st, err := os.Lstat(k.state); err != nil || !platform.PrivateCacheDirectory(st) {
		return "E_OWNERSHIP"
	}
	var pins map[string]bool
	if allow {
		journal, code := retirement(&k, false)
		if code != "" {
			return code
		}
		meta, err := os.Lstat(k.state)
		if err != nil || !platform.PrivateCacheDirectory(meta) {
			return "E_OWNERSHIP"
		}
		saved, err := os.Lstat(intent.Path(etc))
		if err != nil || !saved.Mode().IsRegular() {
			return "E_REFERENCES"
		}
		v, err := vault.Load(etc)
		if err != nil {
			return "E_REFERENCES"
		}
		doc, err := intent.Load(etc, v)
		if err != nil || !doc.Present || !doc.Valid {
			return "E_REFERENCES"
		}
		// A durable journal can be resumed only after a fresh proof that its
		// own tree is unreferenced. It cannot certify a retained endpoint.
		owner := func(root, dir, id string) string {
			if root != env.OpenClashDir || dir != etc || id == journal {
				return ""
			}
			return k.verifiedOwner(id)
		}
		var current func() bool
		pins, current = e.RuleRetention(parent, owner)
		k.valid = func() bool {
			top, a := os.Lstat(k.parent)
			now, b := os.Lstat(k.state)
			intentFile, c := os.Lstat(intent.Path(etc))
			return a == nil && b == nil && c == nil && platform.SameRevision(intentFile, saved) &&
				os.SameFile(top, st) && platform.LockRuleDirectory(parent) && os.SameFile(now, meta) &&
				platform.PrivateCacheDirectory(now) && before == slotRevision(etc) && current != nil && current()
		}
		if again, code := retirement(&k, false); pins == nil || code != "" || again != journal || !k.valid() {
			return "E_REFERENCES"
		}
		for _, id := range slots {
			pins[id] = true
		}
	}
	if code := k.resume(pins, r); code != "" {
		return code
	}
	if !existing && !ruleAbsent(k.owner(b.ID)) {
		return "E_OWNERSHIP"
	}
	if pins != nil && !k.valid() {
		return "E_REFERENCES"
	}
	code := k.planSpace(ruleBatch{ID: b.ID, Bytes: r.Incoming}, pins, r, !existing)
	if code != "" {
		return code
	}
	if allow {
		return "READY"
	}
	return k.stage(b, in)
}

func ruleSpace(parent, etc string, size int64, n, reserve int, r *ruleResult) bool {
	fs, err := platform.Statfs(parent)
	meta, e := platform.Statfs(etc)
	left, u := os.Stat(parent)
	right, v := os.Stat(etc)
	if err != nil || e != nil || u != nil || v != nil {
		return false
	}
	dev, _, _ := platform.RuleStorage(left)
	other, _, _ := platform.RuleStorage(right)
	same := dev == other
	return ruleFits(fs, meta, same, size, n, reserve, r)
}

// Count both writes on the same volume but never reserve external provider
// bytes against an unrelated internal overlay. No credit for future unlinks.
func ruleFits(fs, meta platform.FsSpace, same bool, size int64, n, reserve int, r *ruleResult) bool {
	if fs.BlockSize == 0 || meta.BlockSize == 0 || fs.BlockSize > 1<<30 || meta.BlockSize > 1<<30 || size <= 0 || size > 16<<20 || n <= 0 || n > 127 {
		return false
	}
	data := size + int64(n+8)*int64(fs.BlockSize)
	ruleTicket := int64(32<<10) + 10*int64(meta.BlockSize)
	r.Reserved = data + ruleTicket
	enough := func(f platform.FsSpace, cost int64) bool {
		return f.AvailableBytes >= uint64(cost) && (f.AvailableBytes-uint64(cost))>>20 >= uint64(max(2, reserve))
	}
	if same {
		return enough(fs, r.Reserved) && enough(meta, r.Reserved)
	}
	return enough(fs, data) && enough(meta, ruleTicket)
}

// Resolve ownership only from the transaction's roots. No subprocess or
// second flock: the transaction already holds this provider directory.
func projectionOwner(root, etc, id string) string {
	return projectionRecoveryOwner(root, etc, id, "")
}

// Only the pending rollback resolver supplies a failed receipt. The target
// must still prove its entire ticket, directory and every sealed leaf.
func projectionRecoveryOwner(root, etc, id, failed string) string {
	k := ruleKeeper{parent: platform.JoinPath(root, "rule_provider"), state: platform.JoinPath(etc, "public-rule-tickets")}
	if !ruleClean(k.parent) || !ruleClean(k.state) {
		return ""
	}
	st, err := os.Lstat(k.parent)
	meta, merr := os.Lstat(k.state)
	if err != nil || merr != nil || !st.IsDir() || !platform.PrivateCacheDirectory(meta) {
		return ""
	}
	k.parentID = ruleIdentity(st)
	return k.checkOwner(id, failed)
}

// Used only for private projection storage. The parent flock is already
// held. A valid but unowned cache may be read, never extended or claimed.
func (k *ruleKeeper) projectionOwner(id string) string {
	return k.checkOwner(id, "")
}

func (k *ruleKeeper) checkOwner(id, failed string) string {
	if k.valid != nil && !k.valid() {
		return ""
	}
	if pending, code := checkJournal(k, false, failed); code != "" || pending != "" {
		return ""
	}
	return k.verifiedOwner(id)
}

func (k *ruleKeeper) verifiedOwner(id string) string {
	t := loadRuleTicket(k, id, false)
	if t == nil || !matchesRuleTicket(k, t, false) {
		return ""
	}
	return t.key
}

func adRoom(names []string) bool {
	var slots platform.ProjectionSlots
	for _, name := range names {
		if src, _ := platform.ProjectionLeaf(name); src != "" && !slots.Add(src) {
			return false
		}
	}
	return slots.Add("ads_domain")
}
func (k *ruleKeeper) reuse(b ruleBatch) string {
	st, err := os.Lstat(k.tree(b.ID))
	if err != nil || !platform.PrivateCacheDirectory(st) {
		return "E_TREE"
	}
	for _, p := range b.Files {
		if !platform.PrivateDigestMatches(platform.JoinPath(k.tree(b.ID), p.Name), p.Sum, int(p.Size)) {
			return "E_TREE"
		}
	}
	items, ok := ruleNames(k.tree(b.ID), 127)
	if !ok || len(items) < len(b.Files) || len(items) > len(b.Files)+4 {
		return "E_TREE"
	}
	var slots platform.ProjectionSlots
	required := map[string]bool{}
	for _, p := range b.Files {
		required[p.Name] = true
	}
	for _, name := range items {
		if required[name] {
			continue
		}
		src, hash := platform.ProjectionLeaf(name)
		if !slots.Add(src) || !platform.PrivateDigestMatches(platform.JoinPath(k.tree(b.ID), name), hash, 8<<20) {
			return "E_TREE"
		}
	}
	// An existing valid set can serve as input. Never create a ticket for it.
	return "REUSED"
}
func (k *ruleKeeper) stage(b ruleBatch, in io.Reader) string {
	tmp, err := os.MkdirTemp(k.parent, ".hn5-")
	if err != nil {
		return "E_STORE"
	}
	created := map[string]os.FileInfo{}
	if !b.receive(in, tmp, created) {
		// Only discard this invocation's scratch files, never existing trees.
		for n, before := range created {
			path := platform.JoinPath(tmp, n)
			if st, err := os.Lstat(path); err == nil && platform.PrivateRuleFile(st) && platform.SameRevision(st, before) {
				os.Remove(path)
			}
		}
		os.Remove(tmp)
		return "E_CONTENT"
	}
	for n, before := range created {
		fi, err := os.Lstat(platform.JoinPath(tmp, n))
		if err != nil || !platform.SameRevision(fi, before) {
			return "E_STORE"
		}
	}
	if platform.SyncDirectory(tmp) != nil || !ruleAbsent(k.tree(b.ID)) || os.Rename(tmp, k.tree(b.ID)) != nil || platform.SyncDirectory(k.parent) != nil || !recordRuleTicket(k, b, created) {
		return "E_STORE"
	}
	return "STAGED"
}

func ruleNames(path string, limit int) ([]string, bool) {
	d, err := os.Open(path)
	if err != nil {
		return nil, false
	}
	defer d.Close()
	entries, err := d.Readdirnames(limit + 1)
	return entries, (err == nil || err == io.EOF) && len(entries) <= limit
}

// Validate the entire journal namespace before resuming a single unlink.
// Whole-tree retirement and single-cut rotation cannot share a journal.
// An interrupted action must be resumed explicitly with its original verb.
func retirement(k *ruleKeeper, rotating bool) (string, string) {
	return checkJournal(k, rotating, "")
}

func checkJournal(k *ruleKeeper, rotating bool, failed string) (string, string) {
	list, ok := ruleNames(k.state, platform.RuleTicketLimit)
	if !ok {
		return "", "E_OWNERSHIP"
	}
	roots := make(map[string]bool)
	stamps := make(map[string]platform.ProjectionSlots)
	journal, drop := "", ""
	for _, n := range list {
		id, tail, _ := strings.Cut(n, ".")
		if !ruleDigest(id) {
			return "", "E_OWNERSHIP"
		}
		switch {
		case n == id || tail == "retiring":
			if roots[id] {
				return "", "E_RECOVERY"
			}
			roots[id] = true
			if tail == "retiring" {
				if journal != "" {
					return "", "E_RECOVERY"
				}
				journal = id
			} else if id != failed && ruleAbsent(k.tree(id)) {
				return "", "E_OWNERSHIP"
			}
		default:
			name, open := strings.CutSuffix(n, ".dropping")
			_, key, _ := strings.Cut(name, ".")
			src, _ := platform.ParseProjectionKey(key)
			slots := stamps[id]
			if !slots.Add(src) || (open && !cutMarker(name)) {
				return "", "E_OWNERSHIP"
			}
			stamps[id] = slots
			if open {
				if drop != "" {
					return "", "E_RECOVERY"
				}
				drop = name
			}
		}
	}
	if len(roots) > 16 {
		return "", "E_OWNERSHIP"
	}
	for id := range stamps {
		if !roots[id] {
			return "", "E_OWNERSHIP"
		}
	}
	if rotating {
		if journal != "" {
			return "", "E_RECOVERY"
		}
		return drop, ""
	}
	if drop != "" {
		return "", "E_RECOVERY"
	}
	return journal, ""
}

func (k *ruleKeeper) resume(pins map[string]bool, r *ruleResult) string {
	id, code := retirement(k, false)
	if code != "" || id == "" {
		return code
	}
	if pins == nil || pins[id] || !ruleAbsent(k.owner(id)) || !retireRuleTree(k, id, true) {
		return "E_RECOVERY"
	}
	r.Retired++
	return ""
}

type ruleVictim struct {
	id        string
	size, age int64
}

func (k *ruleKeeper) plan(b ruleBatch, pins map[string]bool, r *ruleResult) string {
	return k.planSpace(b, pins, r, true)
}

func (k *ruleKeeper) planSpace(b ruleBatch, pins map[string]bool, r *ruleResult, newTree bool) string {
	entries, ok := ruleNames(k.parent, 4096)
	if !ok {
		return "E_SCAN"
	}
	var options []ruleVictim
	for _, n := range entries {
		if !strings.HasPrefix(n, "hn5-") && !strings.HasPrefix(n, ".hn5-") {
			continue
		}
		path := platform.JoinPath(k.parent, n)
		st, err := os.Lstat(path)
		if err != nil || !st.IsDir() {
			return "E_SCAN"
		}
		r.Directories++
		_, _, alloc := platform.RuleStorage(st)
		r.Allocated += alloc
		rows, ok := ruleNames(path, 127)
		if !ok {
			return "E_SCAN"
		}
		var total int64
		for _, row := range rows {
			fi, err := os.Lstat(platform.JoinPath(path, row))
			if err != nil || !fi.Mode().IsRegular() || fi.Size() > (64<<20)-r.Bytes {
				return "E_SCAN"
			}
			r.Files++
			total += fi.Size()
			r.Bytes += fi.Size()
			_, _, alloc := platform.RuleStorage(fi)
			r.Allocated += alloc
		}
		id, managed := strings.CutPrefix(n, "hn5-")
		if managed && id != b.ID && ruleDigest(id) && pins != nil && !pins[id] {
			options = append(options, ruleVictim{id, total, st.ModTime().UnixNano()})
		}
	}
	if r.Directories > 16 {
		return "E_SCAN"
	}
	needed := func(removed int, bytes int64) bool {
		return newTree && (r.Directories-removed >= 16 || len(entries)-removed >= 4096) || r.Bytes-bytes+b.Bytes > 64<<20
	}
	if !needed(0, 0) {
		return ""
	}
	if pins == nil {
		return "E_NEED_ROOM"
	}
	sort.SliceStable(options, func(i, j int) bool { return options[i].age < options[j].age })
	var selected []*ruleTicket
	var ruleSpace int64
	for _, v := range options {
		t := loadRuleTicket(k, v.id, false)
		if t == nil || !matchesRuleTicket(k, t, false) {
			continue
		}
		selected = append(selected, t)
		ruleSpace += v.size
		if !needed(len(selected), ruleSpace) {
			break
		}
	}
	if needed(len(selected), ruleSpace) {
		return "E_PINNED"
	}
	for _, t := range selected {
		if !retireSelected(k, t, false) {
			return "E_RECOVERY"
		}
		r.Retired++
	}
	return ""
}
