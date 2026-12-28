// SPDX-License-Identifier: GPL-3.0-or-later
//go:build linux

package platform

import (
	"crypto/sha256"
	"encoding/hex"
	"io"
	"os"
	"path/filepath"
	"strings"
	"syscall"
)

const assetFlags = syscall.O_NOFOLLOW | syscall.O_CLOEXEC | syscall.O_RDONLY | syscall.O_NONBLOCK

// Open every component relative to the previous descriptor. Checking only
// the final basename would still follow a substituted generation directory.
func openAsset(root, rel string) (*os.File, error) {
	if !filepath.IsAbs(root) || filepath.Clean(root) != root || !filepath.IsLocal(rel) || filepath.Clean(rel) != rel || rel == "." {
		return nil, os.ErrInvalid
	}
	flags := assetFlags
	fd, err := syscall.Open("/", flags|syscall.O_DIRECTORY, 0)
	if err != nil {
		return nil, err
	}
	parts := strings.Split(strings.TrimPrefix(JoinPath(root, rel), "/"), "/")
	for i, s := range parts {
		mode := flags
		if i < len(parts)-1 {
			mode |= syscall.O_DIRECTORY
		}
		next, err := syscall.Openat(fd, s, mode, 0)
		syscall.Close(fd)
		if err != nil {
			return nil, err
		}
		fd = next
		// Check the directory we actually opened, not a path re-resolved after
		// the open. The OpenClash root and ordinary cache directories may be shared.
		if i == len(parts)-2 && strings.HasPrefix(rel, "rule_provider/hn5-") {
			var st syscall.Stat_t
			if syscall.Fstat(fd, &st) != nil || int(st.Uid) != os.Geteuid() || st.Mode&0022 != 0 {
				syscall.Close(fd)
				return nil, os.ErrPermission
			}
		}
	}
	return os.NewFile(uintptr(fd), rel), nil
}

// AssetDigest optionally stages an exclusive copy in a new private workspace.
// dst must be a child of that empty workspace, never a live cache path.
func AssetDigest(root, rel, dst string, limit int) (string, int) {
	f, err := openAsset(root, rel)
	if err != nil {
		return "", 0
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil || !st.Mode().IsRegular() || st.Size() <= 0 || st.Size() > int64(limit) {
		return "", 0
	}
	if strings.HasPrefix(rel, "rule_provider/hn5-") && (!privateOwner(st) || st.Mode().Perm()&0022 != 0 || strings.HasSuffix(rel, ".txt") && st.Mode() != 0600) {
		return "", 0
	}
	h := sha256.New()
	var w io.Writer = h
	var out *os.File
	if dst != "" {
		out, err = os.OpenFile(dst, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
		if err != nil {
			return "", 0
		}
		w = io.MultiWriter(out, h)
	}
	n, err := io.CopyBuffer(w, io.LimitReader(f, st.Size()), make([]byte, 8192))
	if out != nil && out.Close() != nil {
		return "", 0
	}
	after, e := f.Stat()
	if err != nil || e != nil || n != st.Size() || !SameRevision(st, after) {
		return "", 0
	}
	return hex.EncodeToString(h.Sum(nil)), int(n)
}

// Diagnostic only. The installer rechecks under the provider lock.
// Count foreign entries conservatively, never claim or remove them.
func DerivedFull(root, rel, want string) bool {
	dir, err := openAsset(root, filepath.Dir(rel))
	if err != nil {
		return false
	}
	defer dir.Close()
	if derivedSlot(dir) {
		return false
	}
	got, _ := AssetDigest(root, rel, "", 8<<20)
	return got != want
}

func derivedSlot(dir *os.File) bool {
	names, err := dir.Readdirnames(128)
	if err != nil && err != io.EOF || len(names) >= 127 {
		return false
	}
	cuts := 0
	for _, n := range names {
		if strings.HasPrefix(n, "ads_domain-cut-") {
			cuts++
		}
	}
	return cuts < 2
}

// InstallDerived streams a checked text provider from the private preflight
// tree. Do not open the final path for writing or truncate a retained file.
func InstallDerived(root, tmp, rel, want string, keep int) bool {
	return InstallDerivedAt(root, EtcDir(), tmp, rel, want, keep)
}

func InstallDerivedAt(root, etc, tmp, rel, want string, keep int) bool {
	if src, digest := ProjectionLeaf(filepath.Base(rel)); src != "ads_domain" || digest != want || !strings.HasPrefix(rel, "rule_provider/hn5-") || !proofName(strings.TrimPrefix(filepath.Dir(rel), "rule_provider/hn5-")) || filepath.Clean(rel) != rel {
		return false
	}
	if got, _ := AssetDigest(root, rel, "", 8<<20); got == want {
		return true
	}
	parent, err := openAsset(root, "rule_provider")
	if err != nil {
		return false
	}
	defer parent.Close()
	if syscall.Flock(int(parent.Fd()), syscall.LOCK_EX|syscall.LOCK_NB) != nil {
		return false
	}
	dir, err := openAsset(root, filepath.Dir(rel))
	if err != nil {
		return false
	}
	defer dir.Close()
	st, err := dir.Stat()
	if err != nil || !st.IsDir() || st.Mode().Perm()&0022 != 0 || int(st.Sys().(*syscall.Stat_t).Uid) != os.Geteuid() {
		return false
	}
	if !derivedSlot(dir) {
		return false
	}
	src, err := openAsset(tmp, rel)
	if err != nil {
		return false
	}
	defer src.Close()
	in, err := src.Stat()
	if err != nil || !in.Mode().IsRegular() || !ruleRoom(root, parent, in.Size()) {
		return false
	}
	fs, err := Statfs(JoinPath(root, filepath.Dir(rel)))
	cost := uint64(in.Size()) + 8*fs.BlockSize
	if err != nil || fs.AvailableBytes < cost || (fs.AvailableBytes-cost)>>20 < uint64(max(keep, 2)) {
		return false
	}
	owner, seal, allowed := cutOwner(etc, st, rel, want, keep, cost)
	if !allowed {
		return false
	}
	name := filepath.Base(rel)
	created, ok := createChecked(dir, name, src, in.Size())
	if !ok {
		return false
	}
	got, _ := AssetDigest(root, rel, "", 8<<20)
	after, err := os.Lstat(JoinPath(root, rel))
	return got == want && err == nil && SameRevision(created, after) && PrivateRuleFile(after) && recordCut(owner, seal, created)
}

// Match the trusted stage writer. Include interrupted batches, unrecognised
// regular files and previous corrections. This scan never grants ownership.
// The caller holds the provider directory flock across scan and install.
func ruleRoom(root string, parent *os.File, need int64) bool {
	return need > 0 && need <= 8<<20 && scanRuleRoom(root, parent, need, "", 0, ProjectionSlots{})
}

// One bounded scan, including foreign entries and incomplete generations.
// A preview can require zero additional bytes, but may not skip the caps.
func scanRuleRoom(root string, parent *os.File, need int64, target string, add int, slots ProjectionSlots) bool {
	found := target == ""
	names, err := parent.Readdirnames(4097)
	if err != nil || len(names) > 4096 {
		return false
	}
	count := 0
	for _, n := range names {
		if !strings.HasPrefix(n, "hn5-") && !strings.HasPrefix(n, ".hn5-") {
			continue
		}
		count++
		if count > 16 {
			return false
		}
		rel := JoinPath("rule_provider", n)
		sub, err := openAsset(root, rel)
		if err != nil {
			return false
		}
		rows, err := sub.Readdirnames(128)
		ok := (err == nil || err == io.EOF) && len(rows) < 128 && addRuleSizes(sub, rows, &need)
		sub.Close()
		if !ok {
			return false
		}
		if rel == target {
			found = true
			if len(rows)+add >= 128 {
				return false
			}
			for _, row := range rows {
				src, _ := ProjectionLeaf(row)
				if src != "" {
					if !slots.Add(src) {
						return false
					}
				} else if strings.HasSuffix(row, ".txt") || strings.HasPrefix(row, "ads_domain-cut-") {
					return false
				}
			}
		}
	}
	return found
}

// The scan already holds the directory descriptor. Never resolve the full
// path again per entry. Retain the same owner, no-link and type checks.
func addRuleSizes(dir *os.File, rows []string, total *int64) bool {
	d := int(dir.Fd())
	var st syscall.Stat_t
	if syscall.Fstat(d, &st) != nil || int(st.Uid) != os.Geteuid() || st.Mode&0022 != 0 {
		return false
	}
	for _, row := range rows {
		fd, err := syscall.Openat(d, row, assetFlags, 0)
		if err != nil {
			return false
		}
		err = syscall.Fstat(fd, &st)
		syscall.Close(fd)
		if err != nil || st.Mode&syscall.S_IFMT != syscall.S_IFREG || st.Size < 0 || st.Size > (64<<20)-*total {
			return false
		}
		*total += st.Size
	}
	return true
}
