// SPDX-License-Identifier: GPL-3.0-or-later

package apk

import (
	"os"
	"path/filepath"
	"testing"
)

func TestAccessReleaseKey(t *testing.T) {
	key, err := os.ReadFile("../../../packaging/apk/keys/homenet.pub")
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	write := func(name string, data []byte) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, name), data, 0644); err != nil {
			t.Fatal(err)
		}
	}
	check := func(want bool) {
		t.Helper()
		calls := 0
		ok := (Driver{}).Preflight("access.apk", dir, func(_ string, _ ...string) (string, bool) {
			calls++
			return "", true
		})
		if ok != want || !want && calls != 0 || want && calls != 2 {
			t.Fatalf("preflight=%t calls=%d want trusted=%t", ok, calls, want)
		}
	}
	check(false)
	write("homenet.pub", []byte("test key"))
	check(false)
	write("homenet.pub", key)
	check(true)
	write("other.pub", []byte("test key"))
	check(false)
}

func TestInstalledFlagsAndQuery(t *testing.T) {
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Dir(db(root)), 0700); err != nil {
		t.Fatal(err)
	}
	for flag, want := range map[string]bool{"f:S": true, "": true, "f:Ss": false, "f:Sf": false, "f:s": false, "f:x": false} {
		body := "P:homenet\nV:1.0.0_rc4-r1\n" + flag + "\n\nP:other\nf:s\n"
		if err := os.WriteFile(db(root), []byte(body), 0600); err != nil {
			t.Fatal(err)
		}
		_, ok := (Driver{}).Metadata(root, []string{"homenet"})
		if ok != want {
			t.Fatalf("flag %q: %t", flag, ok)
		}
	}
	for _, bad := range []string{`null`, `[{"name":"homenet","arch":"x86_64","version":"1","status":["installed","broken-scripts"]}]`, `[{},{}]`} {
		if _, _, ok := (Driver{}).Installed("homenet", func(string, ...string) (string, bool) { return bad, true }); ok {
			t.Fatal("invalid native state")
		}
	}
}
