// SPDX-License-Identifier: GPL-3.0-or-later

package txn

import (
	"context"
	"os"
	"testing"

	"github.com/nbsean/HomeNet/internal/intent"
	"github.com/nbsean/HomeNet/internal/vault"
)

func TestSchema5ChangedBetweenInitialReadAndLockedPreflight(t *testing.T) {
	b := newBox(t)
	e, log := b.engine(true)
	defer e.Close()
	md, ok, _ := e.modeGate("apply")
	if !ok || !e.acquireLock() {
		t.Fatal(log.text())
	}
	path := intent.Path(b.etc)
	foreign := `{"schema_version":1}`
	if err := os.WriteFile(path, []byte(foreign), 0600); err != nil {
		t.Fatal(err)
	}
	live, state := b.liveSHAs(), b.stateFiles()
	if e.applyV4Preflight(md) || !e.Stale || e.v4 != nil {
		t.Fatalf("preflight reused the previously valid version: %s", log.text())
	}
	got, _ := os.ReadFile(path)
	if string(got) != foreign || live != b.liveSHAs() || !sameMap(state, b.stateFiles()) {
		t.Fatal("stale preflight modified configuration or backups")
	}
}

func TestSchema5SnapshotAndRollback(t *testing.T) {
	ctx := context.Background()
	b := newBox(t)
	previous := b.liveSHAs()
	e, log := b.engine(true)
	if e.Apply(ctx) != ExitOK {
		t.Fatal(log.text())
	}
	ref := e.tx.snapBase
	e.Close()
	path := intent.Path(b.etc)
	current, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	stored := shaOf(t, vault.Path(b.etc))
	for _, raw := range []string{`{"schema_version":1}`, `{"schema_version":6}`, `{}`, `{"schema_version":5.0}`, `{"schema_version":4,"schema_version":5}`, "{"} {
		if err := os.WriteFile(path, []byte(raw), 0600); err != nil {
			t.Fatal(err)
		}
		live, state := b.liveSHAs(), b.stateFiles()
		init, uci := shaOf(t, b.initLog), shaOf(t, b.uciLog)
		r, log := b.engine(true)
		if r.createSnapshot() != "" || r.Rollback(ctx, ref) != ExitErr ||
			r.Rollback(ctx, "") != ExitErr || r.restoreSnapshot(ctx, r.backup(ref)) {
			t.Fatalf("accepted foreign intent: %s", log.text())
		}
		r.Close()
		got, err := os.ReadFile(path)
		if err != nil || string(got) != raw || shaOf(t, vault.Path(b.etc)) != stored ||
			!sameMap(state, b.stateFiles()) || live != b.liveSHAs() ||
			init != shaOf(t, b.initLog) || uci != shaOf(t, b.uciLog) {
			t.Fatal("rejection modified managed files, credentials, backups or services")
		}
	}
	if err := os.WriteFile(path, current, 0600); err != nil {
		t.Fatal(err)
	}
	r, log := b.engine(true)
	defer r.Close()
	if r.Rollback(ctx, ref) != ExitOK || previous != b.liveSHAs() {
		t.Fatalf("schema 5 rollback failed: %s", log.text())
	}
	got, err := os.ReadFile(path)
	if err != nil || string(got) != string(current) || shaOf(t, vault.Path(b.etc)) != stored {
		t.Fatal("rollback replaced draft or credentials")
	}
}
