// SPDX-License-Identifier: GPL-3.0-or-later

package platform

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

func TestRecoveryRetryBinding(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "pending")
	write := func(path, body string) {
		t.Helper()
		if err := os.WriteFile(path, []byte(body), 0600); err != nil {
			t.Fatal(err)
		}
	}
	state := func(name string) map[string]any { return map[string]any{"snapshot": name} }
	const normal = "openclash-backup-AB.tar.gz"
	const ambiguous = "openclash-backup-A B.tar.gz"
	for _, name := range []string{normal, ambiguous} {
		write(filepath.Join(dir, name), "archive")
		write(filepath.Join(dir, name+".sha256"), strings.Repeat("a", 64))
	}
	if !regexp.MustCompile("^rollback:[0-9a-f]{64}$").MatchString(RecoveryRetry(p, state(normal))) || RecoveryRetry(p, state(ambiguous)) != "" {
		t.Fatal("state-only selection")
	}
	write(p, ambiguous+"\n")
	if RecoveryRetry(p, nil) != "" {
		t.Fatal("implicit selection would strip spaces")
	}
	write(p, normal+"\n")
	key := RecoveryRetry(p, nil)
	if key == "" || key == RecoveryRetry(p, state(normal)) || RecoveryRetry(p, state(ambiguous)) != "" || RecoveryRetry(p, map[string]any{}) != "" {
		t.Fatal("conflicting observations")
	}
	write(filepath.Join(dir, normal+".sha256"), strings.Repeat("b", 64))
	if RecoveryRetry(p, nil) == key {
		t.Fatal("changed proof")
	}
	write(p, normal+"\nreinstate "+strings.Repeat("0", 64)+"\n")
	if RecoveryRetry(p, nil) != "" {
		t.Fatal("extended protected retry")
	}
	const ref = "adopt-20261101T123456.000000000Z"
	if err := os.Mkdir(filepath.Join(dir, ref), 0700); err != nil {
		t.Fatal(err)
	}
	write(filepath.Join(dir, ref, "MANIFEST.sha256"), strings.Repeat("b", 64))
	write(p, ref+"\n")
	last := filepath.Join(dir, "adopt-last")
	write(last, "other\n")
	if RecoveryRetry(p, nil) != "" {
		t.Fatal("wrong adoption record")
	}
	write(last, ref+"\n")
	if !regexp.MustCompile("^adopt_restore:[0-9a-f]{64}$").MatchString(RecoveryRetry(p, nil)) || RecoveryRetry(p, state(ref)) != "" {
		t.Fatal("adoption binding")
	}
}
