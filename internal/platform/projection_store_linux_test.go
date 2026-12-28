// SPDX-License-Identifier: GPL-3.0-or-later
//go:build linux

package platform

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestProjectionShortWrite(t *testing.T) {
	root := t.TempDir()
	if os.Chmod(root, 0700) != nil {
		t.Fatal("private")
	}
	d, e := os.Open(root)
	if e != nil {
		t.Fatal(e)
	}
	defer d.Close()
	name := ProjectionName(ProjectionKey("sk_download", SHA256Hex([]byte("ab"))))
	if _, ok := createChecked(d, name, strings.NewReader("a"), 2); ok {
		t.Fatal("short read was published")
	}
	if _, err := os.Lstat(filepath.Join(root, name)); !os.IsNotExist(err) {
		t.Fatal("partial not removed")
	}
	if err := os.WriteFile(filepath.Join(root, name), []byte("foreign"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, ok := createChecked(d, name, strings.NewReader("ab"), 2); ok {
		t.Fatal("overwrote")
	}
	if b, e := os.ReadFile(filepath.Join(root, name)); e != nil || string(b) != "foreign" {
		t.Fatal("removed foreign file")
	}
}

// Isolate the extra post-stream metadata pass from hashing or compilation.
func BenchmarkProjectionRecount(b *testing.B) {
	for _, count := range []int{1, 16} {
		b.Run(fmt.Sprint(count), func(b *testing.B) {
			root := b.TempDir()
			target := "rule_provider/hn5-" + strings.Repeat("0", 64)
			for i := 0; i < count; i++ {
				dir := filepath.Join(root, fmt.Sprintf("rule_provider/hn5-%064x", i))
				if os.MkdirAll(dir, 0700) != nil {
					b.Fatal("dir")
				}
				for j := 0; j < 21; j++ {
					if os.WriteFile(filepath.Join(dir, fmt.Sprint(j, ".mrs")), []byte("proof"), 0600) != nil {
						b.Fatal("files")
					}
				}
			}
			var slots ProjectionSlots
			slots.Add("sk_download")
			slots.Add("sk_download_extra")
			b.ReportAllocs()
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				d, e := openAsset(root, "rule_provider")
				if e != nil || !scanRuleRoom(root, d, 20, target, 2, slots) || d.Close() != nil {
					b.Fatal("scan")
				}
			}
		})
	}
}

func TestRuleTicketEnvelope(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "ticket")
	if _, _, _, err := ReadRuleTicket(path); !os.IsNotExist(err) {
		t.Fatal("missing ticket must remain distinguishable")
	}
	payload := strings.Repeat("x", (32<<10)-64)
	key := SHA256Hex([]byte(payload))
	check := func(ok bool) {
		t.Helper()
		body, got, fi, err := ReadRuleTicket(path)
		if ok {
			if err != nil || string(body) != payload || got != key || !PrivateRuleFile(fi) {
				t.Fatal("valid envelope", err)
			}
		} else if err == nil || os.IsNotExist(err) || body != nil || got != "" || fi != nil {
			t.Fatal("bad ticket became optional or usable", err)
		}
	}
	for _, raw := range []string{key, key + payload + "x", strings.Repeat("0", 64) + payload, key + payload} {
		if err := os.WriteFile(path, []byte(raw), 0600); err != nil {
			t.Fatal(err)
		}
		check(raw == key+payload)
	}
	if os.Chmod(path, 0644) != nil {
		t.Fatal("chmod")
	}
	check(false)
	if os.Chmod(path, 0600) != nil || os.Link(path, path+".link") != nil {
		t.Fatal("link")
	}
	check(false)
	if os.Remove(path+".link") != nil || os.Rename(path, path+".file") != nil || os.Symlink(path+".file", path) != nil {
		t.Fatal("symlink")
	}
	check(false)
}
