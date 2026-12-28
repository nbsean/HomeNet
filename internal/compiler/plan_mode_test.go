// SPDX-License-Identifier: GPL-3.0-or-later
package compiler

import (
	"os"
	"path/filepath"
	"testing"
)

func TestAuditPlanHint(t *testing.T) {
	p := Paths{Etc: t.TempDir(), Staging: t.TempDir()}
	assert := func(want string) {
		t.Helper()
		m, err := Applied(p.Staging)
		if got := new(auditParse).planMode(p, m, err); got != want {
			t.Fatalf("mode %s, want %s", got, want)
		}
	}
	assert("ordinary")
	if new(auditParse).planMode(p, Manifest{PublicIndex: "missing"}, nil) != "unknown" {
		t.Fatal("orphaned endpoint")
	}
	if err := os.WriteFile(filepath.Join(p.Staging, appliedName), []byte("bad"), 0600); err != nil {
		t.Fatal(err)
	}
	assert("unknown")
	if err := os.Mkdir(filepath.Join(p.Etc, "public-plan"), 0700); err != nil {
		t.Fatal(err)
	}
	if new(auditParse).planMode(p, Manifest{}, nil) != "unknown" {
		t.Fatal("invalid ledger")
	}
}
