// SPDX-License-Identifier: GPL-3.0-or-later
//go:build linux

package platform

import (
	"os"
	"path/filepath"
	"strings"
)

const projectionUnavailable = "files_unavailable"

// LockProviders resolves the actual target tree without following links.
// Closing the returned directory releases the lock.
func LockProviders(root string) (*os.File, string) {
	parent, err := openAsset(root, "rule_provider")
	if err != nil {
		return nil, projectionUnavailable
	}
	if err := lockRuleDirectory(parent); err != nil {
		parent.Close()
		if err == ErrLocked {
			return nil, "provider_busy"
		}
		return nil, projectionUnavailable
	}
	return parent, ""
}

// Only a sizing observation. Reuse here means no second allocation for an
// identical private file. It does not confer ownership or allow deletion.
func (b ProjectionBudget) Check(root, etc, tmp string) string {
	if len(b.Files) == 0 || len(b.Files) > 3 {
		return projectionUnavailable
	}
	parent, why := LockProviders(root)
	if why != "" {
		return why
	}
	defer parent.Close()
	return b.checkLocked(root, etc, tmp, parent)
}

func (b *ProjectionBudget) checkLocked(root, etc, tmp string, parent *os.File) string {
	target := filepath.Dir(b.Files[0].Rel)
	if !strings.HasPrefix(target, "rule_provider/hn5-") || !proofName(strings.TrimPrefix(target, "rule_provider/hn5-")) {
		return projectionUnavailable
	}
	dir, err := openAsset(root, target)
	if err != nil {
		return projectionUnavailable
	}
	defer dir.Close()
	st, err := dir.Stat()
	if err != nil || !st.IsDir() || st.Mode().Perm()&0022 != 0 {
		return projectionUnavailable
	}
	remaining := 16 << 20
	for _, n := range b.Scratch {
		if n <= 0 || n > remaining {
			return projectionUnavailable
		}
		remaining -= n
	}
	total, added := 0, 0
	var slots ProjectionSlots
	seen := map[string]bool{}
	var fresh []int
	for _, v := range b.Files {
		key := ProjectionKey(v.Source, v.Digest)
		if key == "" || seen[v.Source] || v.Rel != target+"/"+ProjectionName(key) ||
			v.Bytes <= 0 || v.Bytes > (8<<20)-total {
			return projectionUnavailable
		}
		seen[v.Source] = true
		total += v.Bytes
		if total > remaining {
			return projectionUnavailable
		}
		// openAsset checks the generation owner even if the leaf is absent.
		f, err := openAsset(root, v.Rel)
		if os.IsNotExist(err) {
			added += v.Bytes
			fresh = append(fresh, v.Bytes)
			if !slots.Add(v.Source) {
				return projectionUnavailable
			}
			if v.Source == "ads_domain" {
				if _, _, ok := cutOwner(etc, st, v.Rel, v.Digest, b.Keep, 0); !ok {
					return "correction_unavailable"
				}
			}
			continue
		}
		if err != nil {
			return projectionUnavailable
		}
		info, err := f.Stat()
		f.Close()
		if err != nil || !PrivateRuleFile(info) || info.Size() != int64(v.Bytes) {
			return projectionUnavailable
		}
		digest, n := AssetDigest(root, v.Rel, "", v.Bytes)
		after, err := os.Lstat(JoinPath(root, v.Rel))
		if err != nil || !SameRevision(info, after) || digest != v.Digest || n != v.Bytes {
			return projectionUnavailable
		}
	}
	if !scanRuleRoom(root, parent, int64(added), target, len(fresh), slots) {
		return "rule_capacity_unproven"
	}
	path := JoinPath(root, target)
	after, err := os.Lstat(path)
	if err != nil || !SameRevision(st, after) {
		return projectionUnavailable
	}
	return b.volumes(path, etc, tmp, fresh)
}

// Prepare copies every input plus every projection. The switch staging
// workspace overlaps the temporary check; proof retention happens later.
type volumeLoad struct {
	FsSpace
	device                  uint64
	common, prepare, retain uint64
}

func (v *volumeLoad) blocks(n int) uint64 {
	b := v.BlockSize
	return (uint64(n) + b - 1) / b * b
}

func (b *ProjectionBudget) volumes(path, etc, tmp string, fresh []int) string {
	var vols [3]volumeLoad
	for i, p := range []string{path, etc, tmp} {
		fi, err := os.Lstat(p)
		if err != nil || !fi.IsDir() {
			return projectionUnavailable
		}
		v := &vols[i]
		v.device, _, _ = RuleStorage(fi)
		fs, err := Statfs(p)
		if err != nil || fs.BlockSize == 0 || fs.BlockSize > 1<<30 {
			return "space_unknown"
		}
		v.FsSpace = fs
	}
	if b.ProofDir != "" {
		st, err := os.Lstat(b.ProofDir)
		if err == nil {
			dev, _, _ := RuleStorage(st)
			if !PrivateCacheDirectory(st) || dev != vols[1].device {
				return "index_volume"
			}
		} else if !os.IsNotExist(err) {
			return "index_unavailable"
		}
	}
	return b.fits(vols, fresh)
}

func (b *ProjectionBudget) fits(vols [3]volumeLoad, fresh []int) string {
	rules, local, tmp := &vols[0], &vols[1], &vols[2]
	for _, n := range fresh {
		rules.common += rules.blocks(n) + 8*rules.BlockSize
		// Reserve private metadata separately, even on a split rule volume.
		local.common += 8 * local.BlockSize
	}
	// After proof retention, keepDoc can write one new intent. Even
	// reusing a document, storeHistory writes the alternate catalog and
	// historyWrite reserves two ledger limits beyond that catalog.
	local.retain = local.blocks(int(b.Proof)) + local.blocks(b.Intent) + 8*local.BlockSize + 3*local.blocks(b.Ledger)
	tmp.common = tmp.blocks(b.YAML) + 8*tmp.BlockSize
	tmp.prepare = tmp.blocks(b.YAML) + 8*tmp.BlockSize
	for _, n := range b.Scratch {
		tmp.prepare += tmp.blocks(n)
	}
	for _, f := range b.Files {
		tmp.prepare += tmp.blocks(f.Bytes)
	}
	for i, v := range vols {
		var fixed, prep, proof uint64
		for _, part := range vols {
			if part.device == v.device {
				fixed += part.common
				prep += part.prepare
				proof += part.retain
			}
		}
		peak := fixed + max(prep, proof)
		if peak > v.AvailableBytes || (v.AvailableBytes-peak)>>20 < uint64(max(2, b.Keep)) {
			return [...]string{"rule_space", "local_space", "scratch_space"}[i]
		}
	}
	return ""
}
