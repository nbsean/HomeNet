// SPDX-License-Identifier: GPL-3.0-or-later
package opkg

import (
	"os"
	"path/filepath"
	"testing"
)

func TestReleaseCandidatePackageVersion(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("HOMENET_OPKG_INFO", dir)
	for _, v := range []string{"1.0.0~rc1-1", "1.0.0-1", "1.0.0~rc0-1", "1.0.0-rc.1-1", "1.0.0~rc1-extra"} {
		if err := os.WriteFile(filepath.Join(dir, "homenet.control"), []byte("Version: "+v+"\n"), 0600); err != nil {
			t.Fatal(err)
		}
		want := ""
		if v == "1.0.0~rc1-1" || v == "1.0.0-1" {
			want = v
		}
		data, _ := (Driver{}).Metadata("", []string{"homenet"})
		got := data["homenet"]
		if got != want {
			t.Fatalf("package %q: got %q, want %q", v, got, want)
		}
	}
}
