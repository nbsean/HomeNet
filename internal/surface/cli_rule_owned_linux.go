// SPDX-License-Identifier: GPL-3.0-or-later
//go:build linux

package surface

import (
	"bytes"
	"encoding/json"
	"os"
	"sort"
	"strings"

	"github.com/nbsean/HomeNet/internal/compiler"
	"github.com/nbsean/HomeNet/internal/platform"
)

// Independent of snapshots. The journal is local to this filesystem and
// has no import/adoption path. The integrity prefix detects torn writes;
// as for the transaction ledger, the private administrator is trusted.
type ruleTicket struct {
	Batch                     ruleBatch
	Catalog                   string
	Parent, Directory, Ticket string
	Entries                   []string
	file                      os.FileInfo
	key                       string // verified envelope digest, private to this read and never serialized
}

func ruleKey(v any) string { b, _ := json.Marshal(v); return platform.SHA256Hex(b) }
func ruleIdentity(st os.FileInfo) string {
	dev, ino, _ := platform.RuleStorage(st)
	return ruleKey([]uint64{dev, ino})
}
func recordRuleTicket(k *ruleKeeper, b ruleBatch, created map[string]os.FileInfo) bool {
	path := k.tree(b.ID)
	st, err := os.Lstat(path)
	if err != nil || !platform.PrivateCacheDirectory(st) {
		return false
	}
	t := ruleTicket{Batch: b, Catalog: compiler.PublicCatalog, Parent: k.parentID, Directory: ruleIdentity(st)}
	for _, p := range b.Files {
		fi, err := os.Lstat(platform.JoinPath(path, p.Name))
		if err != nil || !platform.PrivateRuleFile(fi) || created[p.Name] == nil || !platform.SameRevision(fi, created[p.Name]) {
			return false
		}
		t.Entries = append(t.Entries, ruleKey(platform.RevisionKey(fi)))
	}
	if !matchesRuleTicket(k, &t, false) {
		return false
	}
	raw, _ := json.Marshal(t)
	// Reserve the fixed-size ticket identity and the envelope digest.
	if len(raw)+2*64 > 32<<10 {
		return false
	}
	out, err := os.OpenFile(k.owner(b.ID), os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return false
	}
	fi, err := out.Stat()
	if err != nil || !platform.PrivateRuleFile(fi) {
		out.Close()
		return false
	}
	t.Ticket = ruleIdentity(fi)
	raw, _ = json.Marshal(t)
	_, err = out.Write(append([]byte(platform.SHA256Hex(raw)), raw...))
	ok := err == nil && out.Sync() == nil
	return out.Close() == nil && ok && platform.SyncDirectory(k.state) == nil
}

func loadRuleTicket(k *ruleKeeper, id string, resume bool) *ruleTicket {
	path := k.owner(id)
	if resume {
		path += ".retiring"
	}
	b, key, stamp, err := platform.ReadRuleTicket(path)
	if err != nil {
		return nil
	}
	var t ruleTicket
	if json.Unmarshal(b, &t) != nil || t.Parent != k.parentID || t.Batch.ID != id || len(t.Batch.Files) != len(t.Entries) {
		return nil
	}
	raw, _ := json.Marshal(t)
	if !bytes.Equal(raw, b) {
		return nil
	}
	// An older catalog can have a different roster. Validate its sealed
	// local roster as data; never rebuild it from today's source list.
	if !ruleDigest(t.Catalog) || t.Ticket != ruleIdentity(stamp) || len(t.Entries) == 0 || len(t.Entries) > 127 {
		return nil
	}
	var total int64
	prev := ""
	for i, p := range t.Batch.Files {
		name, ok := strings.CutSuffix(p.Name, "-"+p.Sum+".mrs")
		if !ok || name <= prev || len(name) > 128 || !ruleDigest(p.Sum) || !ruleDigest(t.Entries[i]) || p.Size <= 0 || p.Size > 8<<20 {
			return nil
		}
		for _, ch := range name {
			if !(ch >= 'a' && ch <= 'z' || ch >= '0' && ch <= '9' || ch == '-' || ch == '_') {
				return nil
			}
		}
		prev = name
		total += p.Size
	}
	if total != t.Batch.Bytes || total > 16<<20 {
		return nil
	}
	t.key, t.file = key, stamp
	return &t
}

// Ticket identity survives renaming to .retiring. Directory timestamps
// legitimately change with cuts. Only directory identity plus every
// original file revision and every extra stamp can establish ownership.
// A cut has a separate sealed receipt. Never infer ownership from
// a name, an ad digest or a changed directory timestamp. Keep the
// receipts until the entire content prefix has been removed and synced.
type ownedCut struct {
	sum   string
	stamp os.FileInfo
	leaf  os.FileInfo
}

func ownedCuts(k *ruleKeeper, t *ruleTicket, dir os.FileInfo, resume bool) ([]ownedCut, bool) {
	names, ok := ruleNames(k.state, platform.RuleTicketLimit)
	if !ok {
		return nil, false
	}
	sort.Strings(names)
	id := t.Batch.ID
	var cuts []ownedCut
	var slots platform.ProjectionSlots
	for _, n := range names {
		sum, found := strings.CutPrefix(n, id+".")
		if !found || resume && sum == "retiring" {
			continue
		}
		src, digest := platform.ParseProjectionKey(sum)
		if t.key == "" || !slots.Add(src) {
			return nil, false
		}
		data, stamp, err := platform.ReadRegularFileInfo(platform.JoinPath(k.state, n), 128)
		if err != nil || !platform.PrivateRuleFile(stamp) || len(data) != 128 {
			return nil, false
		}
		path := platform.JoinPath(k.tree(id), platform.ProjectionName(sum))
		leaf, err := os.Lstat(path)
		if !(resume && os.IsNotExist(err)) {
			if err != nil || !platform.PrivateRuleFile(leaf) || !platform.PrivateDigestMatches(path, digest, 8<<20) {
				return nil, false
			}
		}
		if !cutProof(data, t, sum, dir, stamp, leaf) {
			return nil, false
		}
		cuts = append(cuts, ownedCut{sum, stamp, leaf})
	}
	return cuts, true
}

func cutName(sum string) string { return platform.ProjectionName(sum) }

func cutProof(b []byte, t *ruleTicket, sum string, dir, stamp, fi os.FileInfo) bool {
	return len(b) == 128 && t.key != "" && strings.HasPrefix(string(b), platform.CutStamp(t.key, t.Batch.ID, sum, dir, t.file, stamp, fi)) && ruleDigest(string(b[64:]))
}

// Only a missing prefix of the recorded raw files followed by the
// lexicographically ordered cuts is legal after durable retirement.
func retiringContents(k *ruleKeeper, t *ruleTicket, resume bool) ([]ownedCut, bool) {
	path := k.tree(t.Batch.ID)
	st, err := os.Lstat(path)
	if os.IsNotExist(err) && resume {
		names, ok := ruleNames(k.state, platform.RuleTicketLimit)
		for _, n := range names {
			if strings.HasPrefix(n, t.Batch.ID+".") && n != t.Batch.ID+".retiring" {
				return nil, false
			}
		}
		return nil, ok
	}
	if err != nil || !platform.PrivateCacheDirectory(st) || ruleIdentity(st) != t.Directory {
		return nil, false
	}
	cuts, ok := ownedCuts(k, t, st, resume)
	if !ok {
		return nil, false
	}
	names, ok := ruleNames(path, 127)
	if !ok {
		return nil, false
	}
	start := len(t.Entries) + len(cuts) - len(names)
	if start < 0 || !resume && start != 0 {
		return nil, false
	}
	for i, c := range cuts {
		if (len(t.Entries)+i < start) != (c.leaf == nil) {
			return nil, false
		}
	}
	for i := start; i < len(t.Entries); i++ {
		p := t.Batch.Files[i]
		name := platform.JoinPath(path, p.Name)
		fi, err := os.Lstat(name)
		if err != nil || !platform.PrivateRuleFile(fi) || fi.Size() != p.Size || ruleKey(platform.RevisionKey(fi)) != t.Entries[i] || !platform.PrivateDigestMatches(name, p.Sum, 8<<20) {
			return nil, false
		}
	}
	after, err := os.Lstat(path)
	return cuts, err == nil && platform.SameRevision(st, after)
}

func matchesRuleTicket(k *ruleKeeper, t *ruleTicket, resume bool) bool {
	_, ok := retiringContents(k, t, resume)
	return ok
}

func retireRuleTree(k *ruleKeeper, id string, resume bool) bool {
	t := loadRuleTicket(k, id, resume)
	return t != nil && retireSelected(k, t, resume)
}

// Keep the selected ticket identity across planning and execution. The
// contents still need a fresh verification immediately before journaling.
func retireSelected(k *ruleKeeper, t *ruleTicket, resume bool) bool {
	id := t.Batch.ID
	cuts, ok := retiringContents(k, t, resume)
	if !ok || k.valid != nil && !k.valid() {
		return false
	}
	journal := k.owner(id) + ".retiring"
	if !resume {
		now, err := os.Lstat(k.owner(id))
		if err != nil || !platform.SameRevision(now, t.file) || !ruleAbsent(journal) || os.Rename(k.owner(id), journal) != nil || platform.SyncDirectory(k.state) != nil {
			return false
		}
	}
	stamp, err := os.Lstat(journal)
	if err != nil || !os.SameFile(stamp, t.file) || !platform.PrivateRuleFile(stamp) || resume && !platform.SameRevision(stamp, t.file) {
		return false
	}
	valid := func() bool {
		now, err := os.Lstat(journal)
		return err == nil && platform.SameRevision(stamp, now) && (k.valid == nil || k.valid())
	}
	path := k.tree(id)
	if !ruleAbsent(path) {
		d, err := os.Open(path)
		if err != nil {
			return false
		}
		defer d.Close()
		if st, err := d.Stat(); err != nil || !platform.PrivateCacheDirectory(st) || ruleIdentity(st) != t.Directory {
			return false
		}
		for i, p := range t.Batch.Files {
			fi, err := os.Lstat(platform.JoinPath(path, p.Name))
			if resume && os.IsNotExist(err) {
				continue
			}
			if err != nil || !platform.PrivateRuleFile(fi) || ruleKey(platform.RevisionKey(fi)) != t.Entries[i] || !valid() || !platform.RemoveRuleRevision(d, p.Name, fi) {
				return false
			}
			if k.afterRemove != nil && k.afterRemove(i) {
				return false
			}
		}
		for i, c := range cuts {
			if c.leaf != nil {
				if !valid() || !platform.RemoveCutRevision(d, c.sum, c.leaf) {
					return false
				}
				if k.afterRemove != nil && k.afterRemove(len(t.Entries)+i) {
					return false
				}
			}
		}
		if d.Sync() != nil {
			return false
		}
		if len(cuts) > 0 {
			meta, err := os.Open(k.state)
			if err != nil {
				return false
			}
			defer meta.Close()
			for i, c := range cuts {
				if !valid() || !platform.RemoveCutStamp(meta, id, c.sum, c.stamp) {
					return false
				}
				if k.afterRemove != nil && k.afterRemove(len(t.Entries)+len(cuts)+i) {
					return false
				}
			}
			if meta.Sync() != nil {
				return false
			}
		}
		st, err := os.Lstat(path)
		if err != nil || ruleIdentity(st) != t.Directory || platform.SyncDirectory(path) != nil || !valid() || os.Remove(path) != nil {
			return false
		}
	}
	return platform.SyncDirectory(k.parent) == nil && valid() && os.Remove(journal) == nil && platform.SyncDirectory(k.state) == nil
}
