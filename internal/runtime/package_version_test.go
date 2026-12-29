// SPDX-License-Identifier: GPL-3.0-or-later
package runtime

import (
	"github.com/nbsean/HomeNet/internal/pkgmgr"
	"os"
	"path/filepath"
	"testing"
)

func TestReleaseCandidatePackageVersion(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "lib/apk/db")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	for _, v := range []string{"1.0.0_rc4-r1", "1.0.0-r1", "1.0.0-rc.4-r1", "1.0.0_rc0-r1", "1.0.0_rc4-1"} {
		if err := os.WriteFile(filepath.Join(dir, "installed"), []byte("P:homenet\nV:"+v+"\n"), 0600); err != nil {
			t.Fatal(err)
		}
		want := ""
		if v == "1.0.0_rc4-r1" || v == "1.0.0-r1" {
			want = v
		}
		if got := pkgmgr.Version(root); got != want {
			t.Fatalf("package %s: got %s", v, got)
		}
	}
}
