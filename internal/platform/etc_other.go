//go:build !linux

package platform

import (
	"os"
	"time"
)

func openNoFollow(path string) (*os.File, error) { return os.Open(path) }

func privateOwner(os.FileInfo) bool               { return false }
func PrivateRuleFile(os.FileInfo) bool            { return false }
func PrivateCacheDirectory(os.FileInfo) bool      { return false }
func oldPrivateCache(os.FileInfo, time.Time) bool { return false }
func SameRevision(a, b os.FileInfo) bool          { return false }

// AccessTime falls back to the modification time off Linux.
func AccessTime(fi os.FileInfo) time.Time { return fi.ModTime() }

// TryLockFileNoFollow is unavailable off Linux.
func TryLockFileNoFollow(path string) (*os.File, error) { return nil, errLinuxOnly }

func LockHeavy(dir string) (*os.File, error) { return nil, errLinuxOnly }

func AssetDigest(root, rel, dst string, limit int) (string, int) { return "", 0 }

func RevisionKey(info os.FileInfo) any { return nil }

func DerivedFull(root, rel, want string) bool { return true }

func InstallDerived(root, tmp, rel, want string, keep int) bool {
	return InstallDerivedAt(root, EtcDir(), tmp, rel, want, keep)
}

func InstallDerivedAt(root, etc, tmp, rel, want string, keep int) bool { return false }

func RemoveCacheRevision(*os.File, string, os.FileInfo) bool { return false }

func CopyProof(*os.File, string, string, int64) os.FileInfo { return nil }

func TryExistingLock(string) (*os.File, error) { return nil, errLinuxOnly }

func (b ProjectionBudget) Check(root, etc, tmp string) string { return "files_unavailable" }
