// SPDX-License-Identifier: GPL-3.0-or-later
//go:build linux

package platform

import (
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
)

type projectionBuffer struct {
	file *os.File
	left int
}

func (b *projectionBuffer) Write(p []byte) (int, error) {
	if len(p) > b.left {
		return 0, io.ErrShortWrite
	}
	n, err := b.file.Write(p)
	b.left -= n
	return n, err
}

// Unlink the private scratch name immediately, before writing any text.
func projectionScratch(tmp string) *os.File {
	f, err := os.CreateTemp(tmp, ".hn5-text-")
	if err != nil {
		return nil
	}
	openInfo, oerr := f.Stat()
	named, nerr := os.Lstat(f.Name())
	if oerr != nil || nerr != nil || !SameRevision(openInfo, named) || !PrivateRuleFile(named) || os.Remove(f.Name()) != nil {
		f.Close()
		return nil
	}
	return f
}

// Each successfully sealed prefix is immediately reusable, never active.
// Retry validates all evidence again. An unsealed leaf after a hard stop
// is foreign: neither automatic deletion nor post-hoc adoption is safe.
func (b ProjectionBudget) Store(root, etc, tmp string, plan ProjectionPlan, verify func(string) string) string {
	if plan == nil {
		return projectionUnavailable
	}
	fileset := plan.ProjectionFiles()
	if len(b.Files) != 0 && !slices.Equal(b.Files, fileset) {
		return projectionUnavailable
	}
	b.Files = slices.Clone(fileset)
	if verify == nil || len(b.Files) < 1 || len(b.Files) > 3 {
		return projectionUnavailable
	}
	parent, why := LockProviders(root)
	if why != "" {
		return why
	}
	defer parent.Close()
	if why := b.checkLocked(root, etc, tmp, parent); why != "" {
		return why
	}
	target := filepath.Dir(b.Files[0].Rel)
	id := strings.TrimPrefix(target, "rule_provider/hn5-")
	dir, err := openAsset(root, target)
	if err != nil {
		return projectionUnavailable
	}
	defer dir.Close()
	tree, err := dir.Stat()
	if err != nil || !PrivateCacheDirectory(tree) {
		return projectionUnavailable
	}
	ticket := verify(id)
	if !proofName(ticket) {
		return "ownership_unproven"
	}
	meta, err := openAsset(etc, "public-rule-tickets")
	if err != nil {
		return "ownership_unproven"
	}
	defer meta.Close()
	state, err := meta.Stat()
	if err != nil || !PrivateCacheDirectory(state) {
		return "ownership_unproven"
	}
	etcInfo, err := os.Lstat(etc)
	if err != nil {
		return "ownership_unproven"
	}
	dev, _, _ := RuleStorage(state)
	volume, _, _ := RuleStorage(etcInfo)
	if dev != volume {
		return "ticket_volume"
	}
	owner := filepath.Join(etc, "public-rule-tickets", id)
	_, key, stamp, err := ReadRuleTicket(owner)
	if err != nil || key != ticket {
		return "ownership_unproven"
	}
	files := make([]projectionBuffer, len(b.Files))
	outputs := make([]io.Writer, len(files))
	fresh := make([]int, 0, len(files))
	var added int64
	var slots ProjectionSlots
	for i, p := range b.Files {
		if _, err := os.Lstat(JoinPath(root, p.Rel)); err == nil {
			outputs[i] = io.Discard
			continue
		} else if !os.IsNotExist(err) || !slots.Add(p.Source) {
			return projectionUnavailable
		}
		f := projectionScratch(tmp)
		if f == nil {
			return "scratch_space"
		}
		defer f.Close()
		files[i] = projectionBuffer{file: f, left: p.Bytes}
		outputs[i] = &files[i]
		fresh = append(fresh, p.Bytes)
		added += int64(p.Bytes)
	}
	if _, ok := plan.WriteProjections(root, outputs); !ok {
		return "projection_invalid"
	}
	for _, buf := range files {
		if buf.file != nil && (buf.left != 0 || buf.file.Sync() != nil) {
			return "projection_invalid"
		}
	}
	// Disk space may have changed during the stream. Scratch projections
	// already occupy their blocks, but the remaining reserves still apply.
	check := b
	check.Files = nil
	if why := check.volumes(JoinPath(root, target), etc, tmp, fresh); why != "" {
		return why
	}
	if !unchangedDirectory(root, target, tree, true) || !unchangedDirectory(etc, "public-rule-tickets", state, true) {
		return "ownership_unproven"
	}
	// Pure reuse publishes nothing. The final verification after the capacity
	// scan covers the whole generation. Even one new file needs both checks.
	if len(fresh) != 0 && verify(id) != ticket {
		return "ownership_unproven"
	}
	// A lock coordinates our writers, not foreign changes during emission.
	// Reopen the same directory: dup would share the exhausted offset.
	scan, err := openAsset(root, "rule_provider")
	if err != nil {
		return projectionUnavailable
	}
	defer scan.Close()
	a, ea := parent.Stat()
	z, ez := scan.Stat()
	if ea != nil || ez != nil || !os.SameFile(a, z) || !scanRuleRoom(root, scan, added, target, len(fresh), slots) {
		return "rule_capacity_unproven"
	}
	for i, p := range b.Files {
		if files[i].file == nil {
			continue
		}
		now, e := os.Lstat(owner)
		if e != nil || !SameRevision(stamp, now) || !unchangedDirectory(etc, "public-rule-tickets", state, false) || !unchangedDirectory(root, target, tree, false) {
			return "ownership_unproven"
		}
		if !publishProjection(root, id, ticket, dir, meta, tree, stamp, p, files[i].file) {
			return "projection_store"
		}
	}
	if !unchangedDirectory(etc, "public-rule-tickets", state, false) || !unchangedDirectory(root, target, tree, false) || verify(id) != ticket {
		return "ownership_unproven"
	}
	return ""
}

// Re-resolve every component without following links. Until this batch
// creates its first file, even the directory revision must still match.
func unchangedDirectory(root, rel string, before os.FileInfo, pristine bool) bool {
	d, err := openAsset(root, rel)
	if err != nil {
		return false
	}
	defer d.Close()
	now, err := d.Stat()
	return err == nil && PrivateCacheDirectory(now) && os.SameFile(before, now) && (!pristine || SameRevision(before, now))
}

// Exclusive names and descriptor-relative operations. Never clean a prefix
// here. A failed file can only be removed while its opened revision matches.
func publishProjection(root, id, ticket string, dir, meta *os.File, tree, stamp os.FileInfo, p Projection, src *os.File) bool {
	key := ProjectionKey(p.Source, p.Digest)
	name := ProjectionName(key)
	leaf, ok := createChecked(dir, name, io.NewSectionReader(src, 0, int64(p.Bytes)), int64(p.Bytes))
	if !ok {
		return false
	}
	got, n := AssetDigest(root, p.Rel, "", p.Bytes)
	after, err := os.Lstat(JoinPath(root, p.Rel))
	if err != nil || !SameRevision(leaf, after) || got != p.Digest || n != p.Bytes {
		removeRevision(dir, name, leaf)
		return false
	}
	mark := id + "." + key
	f, err := newLeaf(meta, mark)
	if err != nil {
		removeRevision(dir, name, leaf)
		return false
	}
	info, err := f.Stat()
	if err != nil || !PrivateRuleFile(info) {
		finishLeaf(meta, f, false)
		removeRevision(dir, name, leaf)
		return false
	}
	seal := CutStamp(ticket, id, key, tree, stamp, info, leaf)
	n, writeErr := io.WriteString(f, seal)
	_, ok = finishLeaf(meta, f, writeErr == nil && n == len(seal))
	if !ok {
		removeRevision(dir, name, leaf)
	}
	return ok
}

func newLeaf(dir *os.File, name string) (*os.File, error) {
	fd, err := syscall.Openat(int(dir.Fd()), name, syscall.O_CREAT|syscall.O_EXCL|syscall.O_WRONLY|syscall.O_CLOEXEC, 0600)
	if err != nil {
		return nil, err
	}
	return os.NewFile(uintptr(fd), name), nil
}

func createChecked(dir *os.File, name string, src io.Reader, size int64) (os.FileInfo, bool) {
	f, err := newLeaf(dir, name)
	if err != nil {
		return nil, false
	}
	n, err := io.CopyN(f, src, size)
	return finishLeaf(dir, f, err == nil && n == size)
}
func finishLeaf(dir, f *os.File, ok bool) (os.FileInfo, bool) {
	ok = ok && f.Sync() == nil
	info, err := f.Stat()
	if f.Close() == nil && ok && err == nil && PrivateRuleFile(info) && dir.Sync() == nil {
		return info, true
	}
	if err == nil && PrivateRuleFile(info) {
		removeRevision(dir, f.Name(), info)
	}
	return nil, false
}
