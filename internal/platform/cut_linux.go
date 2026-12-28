// SPDX-License-Identifier: GPL-3.0-or-later
//go:build linux

package platform

import (
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
)

// ReadRuleTicket verifies the bounded private envelope only. The keeper
// separately checks the canonical roster and every member. Preserve ENOENT:
// an unowned ad directory is allowed, a malformed ticket is never optional.
func ReadRuleTicket(path string) ([]byte, string, os.FileInfo, error) {
	b, st, err := ReadRegularFileInfo(path, 32<<10)
	if err != nil {
		return nil, "", nil, err
	}
	if !PrivateRuleFile(st) || len(b) <= 64 {
		return nil, "", nil, os.ErrInvalid
	}
	key := SHA256Hex(b[64:])
	if key != string(b[:64]) {
		return nil, "", nil, os.ErrInvalid
	}
	return b[64:], key, st, nil
}

// One exclusive ownership stamp per physical cut. Neither content reuse
// nor a keeper stage of an existing directory may issue such a stamp.
func cutContext(ticket, receipt, sum string, dir, root os.FileInfo) string {
	dev, ino, _ := RuleStorage(dir)
	rd, ri, _ := RuleStorage(root)
	b, _ := json.Marshal([]any{ticket, receipt, sum, dev, ino, rd, ri})
	return SHA256Hex(b)
}

// The two ticket identities survive .retiring and .dropping renames.
// Keep the leaf revision separate so recovery can verify a missing prefix.
func sealCut(context string, stamp, created os.FileInfo) string {
	dev, ino, _ := RuleStorage(stamp)
	b, _ := json.Marshal([]any{context, dev, ino})
	seal := SHA256Hex(b)
	if created != nil {
		b, _ = json.Marshal(RevisionKey(created))
		seal += SHA256Hex(b)
	}
	return seal
}

func CutStamp(ticket, receipt, sum string, dir, root, stamp, created os.FileInfo) string {
	return sealCut(cutContext(ticket, receipt, sum, dir, root), stamp, created)
}

func cutOwner(etc string, dir os.FileInfo, rel, sum string, keep int, cost uint64) (string, string, bool) {
	id := strings.TrimPrefix(filepath.Base(filepath.Dir(rel)), "hn5-")
	if !proofName(id) || filepath.Base(rel) != "ads_domain-cut-"+sum+".txt" {
		return "", "", true
	}
	state := JoinPath(etc, "public-rule-tickets")
	st, err := os.Lstat(state)
	if os.IsNotExist(err) {
		return "", "", true
	}
	if err != nil || !PrivateCacheDirectory(st) {
		return "", "", false
	}
	// A cut can already have been unlinked while its journal still
	// occupies the second slot. Never grant a third stamp in that window.
	d, err := os.Open(state)
	if err != nil {
		return "", "", false
	}
	names, err := d.Readdirnames(RuleTicketLimit + 1)
	d.Close()
	if err != nil && err != io.EOF || len(names) >= RuleTicketLimit {
		return "", "", false
	}
	var slots ProjectionSlots
	slots.Add("ads_domain")
	for _, n := range names {
		if strings.HasSuffix(n, ".retiring") || strings.HasSuffix(n, ".dropping") {
			return "", "", false
		}
		if rest, ok := strings.CutPrefix(n, id+"."); ok {
			src, _ := ParseProjectionKey(rest)
			if rest == sum || !slots.Add(src) {
				return "", "", false
			}
		}
	}
	_, key, root, err := ReadRuleTicket(JoinPath(state, id))
	if os.IsNotExist(err) {
		return "", "", true
	}
	if err != nil {
		return "", "", false
	}
	fs, err := Statfs(state)
	dev, _, _ := RuleStorage(st)
	target, _, _ := RuleStorage(dir)
	if dev != target {
		cost = 0
	}
	cost += 8 * fs.BlockSize
	if err != nil || fs.BlockSize == 0 || fs.AvailableBytes < cost || (fs.AvailableBytes-cost)>>20 < uint64(max(keep, 2)) {
		return "", "", false
	}
	path := JoinPath(state, id+"."+sum)
	return path, cutContext(key, id, sum, dir, root), true
}

func recordCut(path, seal string, created os.FileInfo) bool {
	if path == "" {
		return true
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return false
	}
	stamp, err := f.Stat()
	if err == nil && PrivateRuleFile(stamp) {
		_, err = f.WriteString(sealCut(seal, stamp, created))
	} else {
		f.Close()
		return false
	}
	ok := err == nil && f.Sync() == nil
	return f.Close() == nil && ok && SyncDirectory(filepath.Dir(path)) == nil
}

func RemoveCutRevision(dir *os.File, sum string, created os.FileInfo) bool {
	name := ProjectionName(sum)
	return name != "" && PrivateRuleFile(created) && removeRevision(dir, name, created)
}

func RemoveCutStamp(dir *os.File, id, sum string, st os.FileInfo) bool {
	return proofName(id) && ProjectionName(sum) != "" && PrivateRuleFile(st) && removeRevision(dir, id+"."+sum, st)
}
