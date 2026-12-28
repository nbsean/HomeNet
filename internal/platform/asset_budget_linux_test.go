// SPDX-License-Identifier: GPL-3.0-or-later
//go:build linux

package platform

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
)

func TestPublicCutBound(t *testing.T) {
	root, tmp := t.TempDir(), t.TempDir()
	data := []byte("example\n")
	rel := "rule_provider/hn5-" + strings.Repeat("a", 64) + "/ads_domain-cut-" + SHA256Hex(data) + ".txt"
	for _, dir := range []string{root, tmp} {
		if err := os.MkdirAll(filepath.Join(dir, filepath.Dir(rel)), 0700); err != nil {
			t.Fatal(err)
		}
	}
	if os.WriteFile(filepath.Join(tmp, rel), data, 0600) != nil {
		t.Fatal("fixture")
	}
	path := filepath.Join(root, rel)
	parent := filepath.Join(root, "rule_provider")
	lock, err := os.Open(parent)
	if err != nil {
		t.Fatal(err)
	}
	defer lock.Close()
	install := func(keep int) bool { return InstallDerived(root, tmp, rel, SHA256Hex(data), keep) }
	if syscall.Flock(int(lock.Fd()), syscall.LOCK_EX) != nil || install(2) {
		t.Fatal("concurrent install")
	}
	if syscall.Flock(int(lock.Fd()), syscall.LOCK_UN) != nil || install(1<<30) {
		t.Fatal("reserve")
	}
	old := filepath.Join(filepath.Dir(path), "other.mrs")
	f, err := os.Create(old)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	for i := 0; i < 126; i++ {
		if err := os.WriteFile(filepath.Join(filepath.Dir(path), strconv.Itoa(i)), nil, 0600); err != nil {
			t.Fatal(err)
		}
	}
	if install(2) {
		t.Fatal("created entry 128")
	}
	if err := os.Remove(filepath.Join(filepath.Dir(path), "125")); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 16; i++ {
		if err := os.Mkdir(filepath.Join(parent, "hn5-"+strconv.Itoa(i)), 0700); err != nil {
			t.Fatal(err)
		}
	}
	if install(2) {
		t.Fatal("generation overflow")
	}
	if err := os.Remove(filepath.Join(parent, "hn5-15")); err != nil {
		t.Fatal(err)
	}
	limit := int64(64<<20 - len(data))
	if f.Truncate(limit+1) != nil || install(2) {
		t.Fatal("over aggregate limit")
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatal("wrote cut")
	}
	if f.Truncate(limit) != nil || !install(2) || !install(1<<30) {
		t.Fatal("boundary/reuse")
	}
	if rows, err := os.ReadDir(filepath.Dir(path)); err != nil || len(rows) != 127 {
		t.Fatal("count after reuse")
	}
	if info, err := os.Stat(old); err != nil || info.Size() != limit {
		t.Fatal("altered sibling")
	}
}
