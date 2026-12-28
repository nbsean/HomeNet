// SPDX-License-Identifier: GPL-3.0-or-later
//go:build linux

package txn

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/nbsean/HomeNet/internal/compiler"
	"github.com/nbsean/HomeNet/internal/runtime"
)

func TestCommitGenerationDrift(t *testing.T) {
	for _, when := range []string{"start-pair", "start-copy", "commit-source", "commit-copy", "same-bytes", "commit-stage"} {
		t.Run(when, func(t *testing.T) {
			b := newV4Box(t)
			writeV4(t, b.etc, v4Doc(false), 1)
			gen := b.sync(t)
			run := filepath.Join(b.oc, compiler.ConfigName)
			src := b.v4Target()
			cmd := "cat '" + src + "' > '" + run + "'"
			if when == "start-pair" {
				cmd = "sed 's/203[.]0[.]113[.]9/203.0.113.8/g' '" + src + "' > '" + run + "' && cp '" + run + "' '" + src + "'"
			}
			if when == "start-copy" {
				cmd = "sed 's/203[.]0[.]113[.]9/203.0.113.8/g' '" + src + "' > '" + run + "'"
			}
			b.setInit("if [ \"$1\" = start ] && [ -s '" + src + "' ]; then " + cmd + "; fi\nexit 0")
			e, s := b.engine(true)
			defer e.Close()
			e.GenerationID = gen
			e.Env.RuntimeActiveCfg, e.Env.RuntimeCoreSmart = run, "0"
			e.Verify = nil
			injected := false
			e.Probe = func(ctx context.Context, cfg string) (runtime.CoreIdentity, bool) {
				if when == "start-copy" && strings.Contains(shaFile(t, run), "203.0.113.8") {
					injected = true
				}
				if when == "start-pair" && strings.Contains(shaFile(t, run), "203.0.113.8") && shaFile(t, src) == shaFile(t, run) {
					injected = true
				}
				id, tok := runtime.Locate(ctx, e.ProbeEnv(true).Locate, true, "")
				return id, tok == ""
			}
			e.commitHook = func() {
				if strings.HasPrefix(when, "start-") {
					return
				}
				path := src
				if when == "commit-copy" {
					path = run
				}
				if when == "commit-stage" {
					path = e.v4.staged.Config
				}
				data := shaFile(t, path)
				if !strings.Contains(data, "203.0.113.9") {
					t.Fatal("fixture")
				}
				if when != "same-bytes" {
					data = strings.ReplaceAll(data, "203.0.113.9", "203.0.113.8")
				}
				if os.WriteFile(path, []byte(data), 0600) != nil {
					t.Fatal("fixture")
				}
				injected = true
			}
			rc := e.Apply(context.Background())
			m, _ := compiler.Applied(e.v4Staging())
			if !injected || rc != ExitRestored || m.GenerationID == gen || strings.Contains(s.text(), "APPLIED:") {
				t.Fatalf("injected %t status %d registered %t", injected, rc, m.GenerationID == gen)
			}
		})
	}
}

func TestHotCommitEvidence(t *testing.T) {
	for _, when := range []string{"stage", "input", "rollback-copy", "rollback-marker", "after-publish"} {
		t.Run(when, func(t *testing.T) {
			b, gen, run := hotBox(t)
			c := &ctlRec{putOK: true, revOK: true, ver: "200"}
			e, log := hotEngine(b, run, c)
			defer e.Close()
			e.GenerationID = gen
			initial := shaFile(t, run)
			source := shaFile(t, b.v4Target())
			last := markerRef(e.backup("last"))
			prev, err := compiler.Applied(e.v4Staging())
			if err != nil {
				t.Fatal(err)
			}
			modified, undo := false, false
			alter := func(path string) {
				data := shaFile(t, path)
				after := strings.ReplaceAll(data, "hot.example", "mix.example")
				if after == data {
					t.Fatal("missing hot rule")
				}
				if err := os.WriteFile(path, []byte(after), 0600); err != nil {
					t.Fatal(err)
				}
				modified = true
			}
			e.networkProbe = func(context.Context, string, string) bool {
				if c.puts == 1 && !modified && when != "after-publish" {
					if when == "input" {
						alter(run + ".homenet-new")
					} else {
						alter(e.v4.staged.Config)
					}
				}
				if c.puts == 2 && !undo {
					undo = true
					switch when {
					case "rollback-copy":
						if err := os.WriteFile(run, []byte("changed"), 0600); err != nil {
							t.Fatal(err)
						}
					case "rollback-marker":
						if err := os.Remove(filepath.Join(e.v4Staging(), "applied.json")); err != nil {
							t.Fatal(err)
						}
					}
				}
				return true
			}
			if when == "after-publish" {
				e.commitHook = func() { alter(b.v4Target()) }
			}
			rc := e.Apply(context.Background())
			fail := strings.HasPrefix(when, "rollback-") || when == "after-publish"
			if !modified || markerRef(e.backup("last")) != last || e.hasMarker("pending") != fail || strings.Contains(log.text(), "热重载完成") {
				t.Fatalf("recovery state %d %d", rc, c.puts)
			}
			if fail {
				if rc != ExitRestoreF || !e.verifyArchive(e.backup(markerRef(e.backup("pending")))) {
					t.Fatalf("unsafe restore %d", rc)
				}
				return
			}
			now, err := compiler.Applied(e.v4Staging())
			if rc != ExitRestored || c.puts != 2 || err != nil || now.GenerationID != prev.GenerationID || shaFile(t, run) != initial || shaFile(t, b.v4Target()) != source {
				t.Fatalf("not restored %d %d", rc, c.puts)
			}
		})
	}
}

func TestCommitMarkerRetry(t *testing.T) {
	b, gen, _ := hotBox(t)
	e, s := b.engine(true)
	e.Env.HotReloadOff = true
	e.GenerationID = gen
	last := markerRef(e.backup("last"))
	file := filepath.Join(e.v4Staging(), "applied.json")
	old, err := compiler.Applied(e.v4Staging())
	if err != nil {
		t.Fatal(err)
	}
	e.commitHook = func() {
		if os.Rename(file, file+".old") != nil || os.Mkdir(file, 0700) != nil {
			t.Fatal("inject")
		}
	}
	rc := e.Apply(context.Background())
	e.Close()
	pending := markerRef(e.backup("pending"))
	if rc != ExitRestoreF || e.PersistenceIssue != "marker" || pending == "" || !e.verifyArchive(e.backup(pending)) || markerRef(e.backup("last")) != last || strings.Contains(s.text(), "APPLIED:") {
		t.Fatalf("commit rc=%d issue=%s", rc, e.PersistenceIssue)
	}
	if m, err := compiler.Active(e.v4Staging()); err != nil || m.GenerationID != gen {
		t.Fatal("stage lost")
	}
	// A healthy restore cannot retire pending while its record is unwritable.
	for _, retry := range []bool{false, true} {
		if retry {
			if err := os.Remove(file); err != nil {
				t.Fatal(err)
			}
		}
		r, _ := b.engine(true)
		code := r.Rollback(context.Background(), "")
		r.Close()
		if !retry {
			if code != ExitRestoreF || markerRef(e.backup("pending")) != pending {
				t.Fatalf("lost retry rc=%d", code)
			}
		} else if m, err := compiler.Applied(e.v4Staging()); code != ExitOK || err != nil || m.GenerationID != old.GenerationID || r.hasMarker("pending") {
			t.Fatalf("retry rc=%d", code)
		}
	}
}

func TestCommitRollbackIdentity(t *testing.T) {
	for _, kind := range []string{"unmanaged", "missing", "automatic", "corrupt", "unwritable"} {
		t.Run(kind, func(t *testing.T) {
			b, gen, run := hotBox(t)
			if kind == "automatic" {
				e, _ := b.engine(true)
				defer e.Close()
				e.GenerationID = gen
				e.Env.HotReloadOff = true
				e.commitHook = func() {
					if os.Remove(e.tx.snap+".applied.json") != nil || os.WriteFile(b.v4Target(), []byte("drift"), 0600) != nil {
						t.Fatal("inject")
					}
				}
				if rc := e.Apply(context.Background()); rc != ExitRestored || e.hasMarker("pending") {
					t.Fatal(rc)
				}
				if _, err := compiler.Applied(e.v4Staging()); err == nil {
					t.Fatal("stale identity")
				}
				return
			}
			if kind != "unmanaged" {
				e, _ := hotEngine(b, run, &ctlRec{putOK: true, revOK: true, ver: "200"})
				e.GenerationID = gen
				if e.Apply(context.Background()) != ExitOK {
					t.Fatal("apply")
				}
				e.Close()
			}
			r, s := b.engine(true)
			defer r.Close()
			snap := markerRef(r.backup("last"))
			record := r.backup(snap) + ".applied.json"
			switch kind {
			case "missing":
				if os.Remove(record) != nil {
					t.Fatal("fixture")
				}
			case "corrupt":
				f, err := os.OpenFile(record, os.O_APPEND|os.O_WRONLY, 0600)
				if err != nil {
					t.Fatal(err)
				}
				if _, err = f.WriteString("junk"); err != nil {
					t.Fatal(err)
				}
				f.Close()
			case "unwritable":
				path := filepath.Join(r.v4Staging(), "applied.json")
				if os.Remove(record) != nil || os.Remove(path) != nil || os.Mkdir(path, 0700) != nil {
					t.Fatal("fixture")
				}
			}
			before, logs := b.liveOnly(), b.stateFiles()
			rc := r.Rollback(context.Background(), "")
			if kind == "corrupt" || kind == "unwritable" {
				if rc != ExitErr || before != b.liveOnly() || !sameMap(logs, b.stateFiles()) || strings.Contains(s.text(), "RESTORED:") {
					t.Fatal("known metadata failure must stop before the journal or service", rc)
				}
				if writeMarker(r.backup("pending"), snap) != nil {
					t.Fatal("pin retry")
				}
				logs = b.stateFiles()
				if rc := r.Rollback(context.Background(), ""); rc != ExitRestoreF || before != b.liveOnly() || !sameMap(logs, b.stateFiles()) {
					t.Fatal("unverified pending restore changed state", rc)
				}
				return
			}
			if _, err := compiler.Applied(r.v4Staging()); err == nil || rc != ExitOK || !strings.Contains(s.text(), "生效版本未知") || r.hasMarker("pending") {
				t.Fatalf("incorrect identity after rollback rc=%d", rc)
			}
		})
	}
}
