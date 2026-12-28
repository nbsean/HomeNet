// SPDX-License-Identifier: GPL-3.0-or-later

package intent

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/nbsean/HomeNet/internal/platform"
	"github.com/nbsean/HomeNet/internal/vault"
)

// Reproduce a crash after both renames or while only the vault was published.
// The digest-valid journal must never authorize a cross-schema restoration.
func TestSchema5RecoverPairBeforeEitherRename(t *testing.T) {
	const old5 = `{"schema_version":5,"revision":1}`
	const new5 = `{"schema_version":5,"revision":2}`
	const foreign = `{"schema_version":1}`
	for _, tc := range []struct {
		name, old, next string
		pending, reject bool
	}{
		{"old-backup", foreign, new5, false, true},
		{"foreign-live", old5, foreign, false, true},
		{"foreign-staged", old5, foreign, true, true},
		{"malformed-backup", `{"schema_version":5,"schema_version":5}`, new5, false, true},
		{"recover-committed-pair", old5, new5, false, false},
		{"recover-first-rename", old5, new5, true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			live := filepath.Join(dir, ".cfg-txn")
			if err := os.Mkdir(live, 0700); err != nil {
				t.Fatal(err)
			}
			put := func(path, s string) {
				t.Helper()
				if err := os.WriteFile(path, []byte(s), 0600); err != nil {
					t.Fatal(err)
				}
			}
			sum := func(s string) string { return platform.SHA256Hex([]byte(s)) }
			oldSecret, newSecret := "previous", "next"
			put(filepath.Join(live, "old0"), oldSecret)
			put(filepath.Join(live, "old1"), tc.old)
			put(vault.Path(dir), newSecret)
			current := tc.next
			if tc.pending {
				current = tc.old
				put(filepath.Join(live, "new1"), tc.next)
			}
			put(Path(dir), current)
			body := strings.Join([]string{"1", FileName, sum(oldSecret), sum(tc.old), sum(newSecret), sum(tc.next)}, "\n")
			put(filepath.Join(live, "journal"), sum(body)+"\n"+body)
			err := Recover(dir)
			if (err != nil) != tc.reject || platform.PairPending(dir) != tc.reject {
				t.Fatalf("unexpected recovery result: %v", err)
			}
			want, secret := tc.old, oldSecret
			if tc.reject {
				want, secret = current, newSecret
			}
			got, _ := os.ReadFile(Path(dir))
			stored, _ := os.ReadFile(vault.Path(dir))
			if string(got) != want || string(stored) != secret {
				t.Fatal("inconsistent recovery")
			}
		})
	}
}
