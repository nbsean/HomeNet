// SPDX-License-Identifier: GPL-3.0-or-later
package txn

import (
	"io"
	"os"
	"path/filepath"

	"github.com/nbsean/HomeNet/internal/compiler"
	"github.com/nbsean/HomeNet/internal/platform"
)

// An index receipt authenticates its page directory. The file hash also
// checks the retained bytes without interpreting an untrusted directory.
const proofDir = compiler.ProofDir
const proofSlots = 4

func (e *Engine) proofIntact(a *PublicGeneration) bool {
	if a.Index == "" {
		return a.Proof == ""
	}
	if len(a.Proof) != 64 || filepath.Base(a.Proof) != a.Proof {
		return false
	}
	dir := platform.JoinPath(e.etcDir(), proofDir)
	st, err := os.Lstat(dir)
	if err != nil || !platform.PrivateCacheDirectory(st) {
		return false
	}
	// The entire target digest was verified alongside the source. Only
	// this transaction and the original, still-open descriptor qualify.
	if v := e.sealed; v != nil && sameProjection(a, &v.target) {
		return v.proof.same()
	}
	return platform.PrivateDigestMatches(platform.JoinPath(dir, a.Proof), a.Proof, compiler.PublicIndexBytes)
}

func (e *Engine) fitsProof(used, size int64, fs platform.FsSpace) bool {
	if size <= 0 || size > compiler.PublicIndexBytes-used || fs.BlockSize == 0 || fs.BlockSize > 1<<30 {
		return false
	}
	// Leave room for filesystem metadata and the next journal record. Use
	// subtraction before converting to MiB so a large reserve cannot wrap.
	cost := uint64(size) + 8*fs.BlockSize + ledgerLimit
	return fs.AvailableBytes >= cost && (fs.AvailableBytes-cost)>>20 >= uint64(max(2, e.Env.MinFreeMiB))
}

// Only after the bound precheck and verified rollback snapshot.
func (e *Engine) retainIndex(l *PublicLedger, src string, stat func(string) (platform.FsSpace, error)) string {
	if e.public == nil {
		return "E_PRECHECK_FAILED"
	}
	a := &e.public.claim.Next
	sum, err := platform.RegularSHA256(src, compiler.PublicIndexBytes)
	if err != nil {
		return "E_CONFLICT"
	}
	a.Proof = sum
	dir := platform.JoinPath(e.etcDir(), proofDir)
	if err := os.Mkdir(dir, 0700); err != nil && !os.IsExist(err) {
		return "E_INDEX_STORE"
	}
	st, err := os.Lstat(dir)
	if err != nil || !platform.PrivateCacheDirectory(st) {
		return "E_INDEX_STORE"
	}
	d, err := os.Open(dir)
	if err != nil {
		return "E_INDEX_STORE"
	}
	defer d.Close()
	actual, err := d.Stat()
	if err != nil || !os.SameFile(st, actual) || !platform.PrivateCacheDirectory(actual) {
		return "E_INDEX_STORE"
	}
	entries, used, why := listProofs(d, dir)
	if why != "" {
		return why
	}
	kept := map[string]string{}
	found := false
	for _, x := range entries {
		if x.name == sum {
			found = true
		}
		if owner, ok := l.Owned[x.name]; ok {
			kept[x.name] = owner
		}
	}
	l.Owned = kept
	if found {
		if !e.proofIntact(a) {
			return "E_INDEX_STORE"
		}
		return ""
	}
	info, err := os.Lstat(src)
	if err != nil || !info.Mode().IsRegular() {
		return "E_CONFLICT"
	}
	fs, err := stat(dir)
	if err != nil || !e.fitsProof(0, info.Size(), fs) {
		return "E_INDEX_SPACE"
	}
	if code := e.makeRoom(l, d, entries, used, info.Size()); code != "" {
		return code
	}
	copyInfo := platform.CopyProof(d, src, sum, info.Size())
	if copyInfo == nil || d.Sync() != nil || platform.SyncDirectory(e.etcDir()) != nil || !e.proofIntact(a) {
		return "E_INDEX_STORE"
	}
	created, err := os.Lstat(platform.JoinPath(dir, sum))
	if err != nil || !platform.SameRevision(copyInfo, created) {
		return "E_INDEX_STORE"
	}
	e.public.newProof = created
	l.Owned[sum] = proofTicket(a.Index, created)
	return ""
}

func listProofs(d *os.File, dir string) ([]proofEntry, int64, string) {
	list, err := d.Readdirnames(proofSlots + 1)
	if err != nil && err != io.EOF {
		return nil, 0, "E_INDEX_STORE"
	}
	if len(list) > proofSlots {
		return nil, 0, "E_INDEX_LIMIT"
	}
	var entries []proofEntry
	var used int64
	for _, name := range list {
		info, err := os.Lstat(platform.JoinPath(dir, name))
		if err != nil || len(name) != 64 || !info.Mode().IsRegular() || info.Size() > compiler.PublicIndexBytes {
			return nil, 0, "E_INDEX_STORE"
		}
		entries = append(entries, proofEntry{name, info})
		used += info.Size()
	}
	if used > compiler.PublicIndexBytes {
		return nil, 0, "E_INDEX_LIMIT"
	}
	return entries, used, ""
}

// Do not create a proof store, retire old proofs, or credit future frees.
// Only a previously issued receipt/inode ticket and an intact private copy
// allow a capacity check to reuse an existing proof.
func (e *Engine) previewProof(l *PublicLedger, receipt, sum string, size int64) (int64, string) {
	return e.checkProof(l, receipt, sum, size, nil)
}

func (e *Engine) checkProof(l *PublicLedger, receipt, sum string, size int64, scanned os.FileInfo) (int64, string) {
	if l == nil || len(sum) != 64 || size <= 0 || size > compiler.PublicIndexBytes {
		return 0, "index_unavailable"
	}
	dir := platform.JoinPath(e.etcDir(), proofDir)
	st, err := os.Lstat(dir)
	if os.IsNotExist(err) {
		return size, ""
	}
	if err != nil || !platform.PrivateCacheDirectory(st) {
		return 0, "index_unavailable"
	}
	d, err := os.Open(dir)
	if err != nil {
		return 0, "index_unavailable"
	}
	defer d.Close()
	fi, err := d.Stat()
	if err != nil || !platform.SameRevision(st, fi) {
		return 0, "index_unavailable"
	}
	list, used, why := listProofs(d, dir)
	if why != "" {
		return 0, why
	}
	for _, x := range list {
		owner := l.Owned[x.name]
		if x.name == sum || len(owner) == 128 && owner[:64] == receipt {
			if x.name != sum || size != x.info.Size() || owner != proofTicket(receipt, x.info) {
				return 0, "index_unavailable"
			}
			if scanned != nil {
				if !platform.SameRevision(scanned, x.info) {
					return 0, "index_unavailable"
				}
			} else if !platform.PrivateDigestMatches(platform.JoinPath(dir, x.name), x.name, compiler.PublicIndexBytes) {
				return 0, "index_unavailable"
			}
			return 0, ""
		}
	}
	if len(list) >= proofSlots || size > compiler.PublicIndexBytes-used {
		return 0, "index_capacity"
	}
	return size, ""
}
