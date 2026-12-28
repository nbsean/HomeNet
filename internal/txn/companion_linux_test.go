// SPDX-License-Identifier: GPL-3.0-or-later
//go:build linux

package txn

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/nbsean/HomeNet/internal/compiler"
)

// A canonical record from another generation cannot describe these
// archived bytes. In particular, the first failed attempt must not set
// pending, and retrying an existing pending must not repeat stop/start.
func TestSnapshotCompanionBinding(t *testing.T) {
	for _, mode := range []string{"manual", "pending", "no_record", "no_yaml", "prune"} {
		t.Run(mode, func(t *testing.T) {
			b, gen, run := hotBox(t)
			if mode != "no_yaml" {
				e, _ := hotEngine(b, run, &ctlRec{putOK: true, revOK: true, ver: "200"})
				e.GenerationID = gen
				if e.Apply(context.Background()) != ExitOK {
					t.Fatal("second publish")
				}
				e.Close()
			}
			r, s := b.engine(true)
			defer r.Close()
			ref := markerRef(r.backup("last"))
			archive := r.backup(ref)
			side := archive + ".applied.json"
			original, err := os.ReadFile(side)
			if mode == "no_yaml" && !os.IsNotExist(err) || mode != "no_yaml" && err != nil {
				t.Fatal("unexpected companion", err)
			}
			applied := filepath.Join(r.v4Staging(), "applied.json")
			replacement := shaFile(t, applied)
			if mode == "no_record" {
				if os.Remove(side) != nil || r.Rollback(context.Background(), "") != ExitOK {
					t.Fatal("missing optional record", s.text())
				}
				return
			}
			if string(original) == replacement || os.WriteFile(side, []byte(replacement), 0600) != nil {
				t.Fatal("could not swap records")
			}
			if _, err := compiler.SnapshotRecord(side); err != nil {
				t.Fatal("must be valid in isolation", err)
			}
			want := ExitErr
			if mode == "pending" {
				if writeMarker(r.backup("pending"), ref) != nil {
					t.Fatal("pin pending")
				}
				want = ExitRestoreF
			}
			before, logs := b.liveOnly(), b.stateFiles()
			events := func() [3]string {
				return [3]string{shaOf(t, b.initLog), shaOf(t, b.uciLog), shaOf(t, applied)}
			}
			prior := events()
			if mode == "prune" {
				if removeSnapshot(archive) || !sameMap(logs, b.stateFiles()) {
					t.Fatal("removed snapshot with another generation's record")
				}
				return
			}
			rc := r.Rollback(context.Background(), "")
			if rc != want || before != b.liveOnly() || prior != events() || !sameMap(logs, b.stateFiles()) {
				t.Fatalf("rc=%d want=%d service or UCI touched=%v\n%s", rc, want, prior != events(), s.text())
			}
			if mode == "no_yaml" {
				return
			}
			if os.WriteFile(side, original, 0600) != nil || r.Rollback(context.Background(), "") != ExitOK || r.hasMarker("pending") {
				t.Fatal("valid companion should recover", s.text())
			}
		})
	}
}
