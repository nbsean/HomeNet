//go:build linux

package platform

import (
	"fmt"
	"io"
	"os"
	"syscall"
	"time"
)

// TryExistingLock never creates or chmods the target on an inspection.
func TryExistingLock(path string) (*os.File, error) {
	f, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NONBLOCK|syscall.O_NOFOLLOW, 0)
	if err != nil {
		return nil, err
	}
	if st, err := f.Stat(); err != nil || !st.Mode().IsRegular() {
		f.Close()
		return nil, ErrNotRegular
	}
	if err := flockExclusiveNB(f); err != nil {
		f.Close()
		return nil, err
	}
	return f, nil
}

func openNoFollow(path string) (*os.File, error) {
	return os.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW, 0)
}

func privateOwner(fi os.FileInfo) bool {
	st, ok := fi.Sys().(*syscall.Stat_t)
	return ok && st.Nlink == 1 && int(st.Uid) == os.Geteuid()
}

func PrivateCacheDirectory(fi os.FileInfo) bool {
	st, ok := fi.Sys().(*syscall.Stat_t)
	return ok && fi.Mode() == os.ModeDir|0700 && int(st.Uid) == os.Geteuid()
}

// Renaming a live provider cache into holding changes ctime but can
// preserve a very old mtime. Do not start its grace period too early.
func oldPrivateCache(fi os.FileInfo, cutoff time.Time) bool {
	st, ok := fi.Sys().(*syscall.Stat_t)
	return ok && privateOwner(fi) && fi.ModTime().Before(cutoff) &&
		time.Unix(int64(st.Ctim.Sec), int64(st.Ctim.Nsec)).Before(cutoff)
}

func SameRevision(a, b os.FileInfo) bool {
	x, ok := a.Sys().(*syscall.Stat_t)
	y, ok2 := b.Sys().(*syscall.Stat_t)
	return ok && ok2 && os.SameFile(a, b) && a.Size() == b.Size() && x.Mtim == y.Mtim && x.Ctim == y.Ctim
}

// AccessTime is fi's atime (fi.ModTime() if fi carries no Stat_t).
func AccessTime(fi os.FileInfo) time.Time {
	if st, ok := fi.Sys().(*syscall.Stat_t); ok {
		return time.Unix(int64(st.Atim.Sec), int64(st.Atim.Nsec))
	}
	return fi.ModTime()
}

// TryLockFileNoFollow is TryLockFile for the v4 configuration lock: the lock
// path is opened with O_NOFOLLOW, so a symlink planted at .cfg.lock fails
// instead of creating or locking its target.
func TryLockFileNoFollow(path string) (*os.File, error) {
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_APPEND|syscall.O_NOFOLLOW, 0o600)
	if err != nil {
		return nil, fmt.Errorf("open lock: %w", err)
	}
	if st, err := f.Stat(); err != nil || !st.Mode().IsRegular() {
		f.Close()
		return nil, ErrNotRegular
	} else if st.Mode() != 0o600 {
		if err := f.Chmod(0o600); err != nil {
			f.Close()
			return nil, err
		}
	}
	if err := flockExclusiveNB(f); err != nil {
		f.Close()
		return nil, err
	}
	return f, nil
}

// RevisionKey excludes access time. Replacing a file by an identical copy
// or writing back identical bytes invalidates a pending local approval.
func RevisionKey(info os.FileInfo) any {
	st := info.Sys().(*syscall.Stat_t)
	return []any{st.Dev, st.Ino, st.Size, st.Mtim, st.Ctim}
}

// CopyProof returns the identity of the descriptor we created. Do not
// certify a same-content replacement installed between close and readback.
func CopyProof(d *os.File, src, name string, size int64) os.FileInfo {
	if !proofName(name) {
		return nil
	}
	fd, err := syscall.Openat(int(d.Fd()), name, syscall.O_CLOEXEC|syscall.O_WRONLY|syscall.O_CREAT|syscall.O_EXCL, 0600)
	if err != nil {
		return nil
	}
	f := os.NewFile(uintptr(fd), name)
	ok := VisitInspectionCache(src, int(size), func(r io.Reader) bool {
		n, err := io.CopyN(f, r, size)
		return err == nil && n == size && f.Sync() == nil
	})
	info, err := f.Stat()
	if f.Close() != nil || !ok || err != nil {
		if err == nil {
			RemoveCacheRevision(d, name, info)
		}
		return nil
	}
	return info
}

func proofName(name string) bool {
	if len(name) != 64 {
		return false
	}
	for _, b := range name {
		if !(b >= '0' && b <= '9' || b >= 'a' && b <= 'f') {
			return false
		}
	}
	return true
}

// RemoveCacheRevision only operates inside the same locked, private directory
// inspected by the caller. Never resolve the parent again through a link.
func RemoveCacheRevision(d *os.File, name string, expected os.FileInfo) bool {
	if !proofName(name) || !privateOwner(expected) || expected.Mode() != 0600 {
		return false
	}
	return removeRevision(d, name, expected)
}

// RemoveRuleRevision retains the proof cache's narrow name contract.
// MRS entries have their own restricted leaf grammar and require a ticket
// check in the caller before rechecking the inode on the locked descriptor.
func RemoveRuleRevision(d *os.File, name string, expected os.FileInfo) bool {
	const suffix = 1 + 64 + 4
	n := len(name) - suffix
	if n < 1 || n > 128 || name[n] != '-' || !proofName(name[n+1:n+65]) || name[n+65:] != ".mrs" || !PrivateRuleFile(expected) {
		return false
	}
	for _, ch := range name[:n] {
		if !(ch >= 'a' && ch <= 'z' || ch >= '0' && ch <= '9' || ch == '-' || ch == '_') {
			return false
		}
	}
	return removeRevision(d, name, expected)
}

func PrivateRuleFile(fi os.FileInfo) bool { return fi.Mode() == 0600 && privateOwner(fi) }

func RuleStorage(fi os.FileInfo) (dev, ino uint64, allocated int64) {
	st := fi.Sys().(*syscall.Stat_t)
	return uint64(st.Dev), uint64(st.Ino), int64(st.Blocks) * 512
}

func LockRuleDirectory(d *os.File) bool {
	return lockRuleDirectory(d) == nil
}

func lockRuleDirectory(d *os.File) error {
	fi, err := d.Stat()
	if err != nil || !fi.IsDir() || fi.Mode().Perm()&0022 != 0 || int(fi.Sys().(*syscall.Stat_t).Uid) != os.Geteuid() {
		return ErrNotRegular
	}
	return flockExclusiveNB(d)
}

func removeRevision(d *os.File, name string, expected os.FileInfo) bool {
	dir, err := d.Stat()
	if err != nil || !PrivateCacheDirectory(dir) {
		return false
	}
	fd, err := syscall.Openat(int(d.Fd()), name, syscall.O_CLOEXEC|syscall.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return false
	}
	f := os.NewFile(uintptr(fd), name)
	defer f.Close()
	now, err := f.Stat()
	return err == nil && privateOwner(now) && SameRevision(expected, now) && syscall.Unlinkat(int(d.Fd()), name) == nil
}
