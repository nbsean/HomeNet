// SPDX-License-Identifier: GPL-3.0-or-later
//go:build linux

package txn

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/nbsean/HomeNet/internal/platform"
)

func TestPublicPrecheckTree(t *testing.T) {
	root, tmp := t.TempDir(), t.TempDir()
	hash := platform.SHA256Hex([]byte("fixture"))
	base := "rule_provider/hn5-" + strings.Repeat("1", 64)
	leaf := "telegram_domain-" + hash + ".mrs"
	rel := base + "/" + leaf
	file := filepath.Join(root, rel)
	if err := os.MkdirAll(filepath.Dir(file), 0700); err != nil {
		t.Fatal(err)
	}
	put := func(path, value string) {
		if err := os.WriteFile(path, []byte(value), 0600); err != nil {
			t.Fatal(err)
		}
	}
	put(file, "fixture")
	// An unrelated old cache with the same basename must not be used.
	put(filepath.Join(root, "rule_provider", leaf), "old")
	paths := map[string]string{rel: hash}
	if !planFiles(root, tmp, paths, true) || !planFiles(tmp, "", paths, false) {
		t.Fatal("nested copy")
	}
	if planFiles(root, tmp, paths, true) {
		t.Fatal("overwritten")
	}
	put(filepath.Join(tmp, rel), "changed")
	if planFiles(tmp, "", paths, false) {
		t.Fatal("same-size mutation")
	}
	if !planFiles(root, "", paths, false) {
		t.Fatal("source was affected")
	}
	raw := []byte("    path: \"./" + rel + "\"\n")
	e := Engine{}
	e.Env.CoreBin = file
	e.Env.RuleDir = filepath.Join(root, "rule_provider")
	if e.precheckKey(raw) != "" || copyRuleCaches(e.Env.RuleDir, tmp, raw) {
		t.Fatal("legacy precheck reused")
	}
	for _, unsafe := range []string{"/" + rel, "../" + rel, base + "/../" + leaf, "./" + rel} {
		if planFiles(root, t.TempDir(), map[string]string{unsafe: hash}, true) {
			t.Fatal("unsafe relative path")
		}
	}
	if err := os.Link(file, filepath.Join(root, "alias")); err != nil {
		t.Fatal(err)
	}
	if planFiles(root, "", paths, false) {
		t.Fatal("hard link")
	}
	if err := os.Remove(filepath.Join(root, "alias")); err != nil {
		t.Fatal(err)
	}
	if err := os.Truncate(file, 16<<20+1); err != nil {
		t.Fatal(err)
	}
	if planFiles(root, t.TempDir(), map[string]string{rel: ""}, true) {
		t.Fatal("oversize")
	}
	put(file, "fixture")
	dir := filepath.Dir(file)
	if err := os.Rename(dir, dir+"-real"); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(dir+"-real", dir); err != nil {
		t.Fatal(err)
	}
	if planFiles(root, "", paths, false) {
		t.Fatal("followed parent link")
	}
}

func TestPublicInventoryReservation(t *testing.T) {
	root := t.TempDir()
	f, err := os.Create(filepath.Join(root, "cache"))
	if err != nil || f.Truncate((16<<20)-3) != nil || f.Close() != nil {
		t.Fatal("fixture")
	}
	for _, tmp := range []string{"", t.TempDir()} {
		if inventoryFiles(root, tmp, map[string]string{"cache": ""}, 4) {
			t.Fatal("missed derived file")
		}
		if !inventoryFiles(root, tmp, map[string]string{"cache": ""}, 3) {
			t.Fatal("exact budget")
		}
	}
}
