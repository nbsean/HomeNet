// SPDX-License-Identifier: GPL-3.0-or-later

package txn

import (
	"context"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/nbsean/HomeNet/internal/compiler"
	"github.com/nbsean/HomeNet/internal/intent"
	"github.com/nbsean/HomeNet/internal/platform"
	"github.com/nbsean/HomeNet/internal/runtime"
	"github.com/nbsean/HomeNet/internal/vault"
)

type failImport struct {
	*uciRec
	pkg string
}

func (f failImport) Run(ctx context.Context, name string, args []string, input []byte) ([]byte, []byte, int, error) {
	out, stderr, code, err := f.uciRec.Run(ctx, name, args, input)
	if name == "uci" && len(args) == 2 && args[0] == "import" && args[1] == f.pkg {
		code = 1
	}
	if name == "uci" && len(args) == 2 && args[0] == "export" && "readback-"+args[1] == f.pkg {
		out = append(out, 'x')
	}
	return out, stderr, code, err
}

func TestAdoptWindowGate(t *testing.T) {
	for _, reason := range []string{"window_failed", ReasonWindowRequired} {
		t.Run(reason, func(t *testing.T) {
			e, rec, req := adoptEngine(t)
			defer e.Close()
			if reason == "window_failed" {
				if err := os.MkdirAll(filepath.Join(e.EtcDir, "require-window"), 0700); err != nil {
					t.Fatal(err)
				}
			} else {
				e.Env.RequireWindow = true
			}
			if rc := e.Adopt(context.Background(), req); rc != ExitErr || e.AdoptReason() != reason || len(rec.writes()) != 0 ||
				e.hasMarker("pending") || isFile(intent.Path(e.EtcDir)) || isFile(vault.Path(e.EtcDir)) || !isFile(req.Overwrite) {
				t.Fatalf("rc=%d reason=%s", rc, e.AdoptReason())
			}
		})
	}
}

func TestAdoptCutoverOutcome(t *testing.T) {
	for _, tc := range []struct {
		name string
		code int
		keep bool
	}{{"success", ExitOK, true}, {"restored", ExitRestored, false}, {"unhealthy", ExitRestoreF, true}, {"signal", ExitSIGTERM, true}} {
		t.Run(tc.name, func(t *testing.T) {
			b := newBareBox(t)
			_, rec, req := adoptEngine(t)
			rec.vals["openclash.config.enable_custom_dns"] = "1"
			e, log := b.engine(tc.code == ExitOK || tc.code == ExitSIGTERM)
			defer e.Close()
			e.Run = rec
			switch tc.code {
			case ExitRestoreF:
				e.Env.ProbeServiceCmd = "false"
			case ExitSIGTERM:
				e.commitHook = func() { e.tx.commitSig = "TERM" }
			}
			if rc := e.Adopt(context.Background(), req); rc != tc.code {
				t.Fatalf("rc=%d reason=%s %s", rc, e.AdoptReason(), log.text())
			}
			if strings.Contains(log.text(), "接管完成，已由 HomeNet 管理") != (tc.code == ExitOK) {
				t.Fatal(log.text())
			}
			if isFile(intent.Path(b.etc)) != tc.keep || isFile(vault.Path(b.etc)) != tc.keep ||
				isFile(req.Overwrite+".homenet-disabled") != tc.keep || e.windowRequired() != tc.keep ||
				e.hasMarker("pending") != (tc.code == ExitRestoreF) || e.WindowConfirmed {
				t.Fatalf("unexpected post-cutover state %s", log.text())
			}
		})
	}
}

func TestAdoptRestoreRetainsPairUntilVerified(t *testing.T) {
	ctx := context.Background()
	b := newBareBox(t)
	_, rec, req := adoptEngine(t)
	e, log := b.engine(true)
	e.Run = rec
	if rc := e.Adopt(ctx, req); rc != ExitOK {
		t.Fatalf("initial adoption: rc=%d %s", rc, log.text())
	}
	e.Close()
	pair := func() [2]string { return [2]string{shaOf(t, intent.Path(b.etc)), shaOf(t, vault.Path(b.etc))} }
	want := pair()
	ref := markerRef(e.backup("adopt-last"))
	last := markerRef(e.backup("last"))
	t.Run("stale retry cannot start a fresh undo", func(t *testing.T) {
		r, _ := b.engine(true)
		defer r.Close()
		r.Run = rec
		p := r.backup("pending")
		if err := writeMarker(p, ref); err != nil {
			t.Fatal(err)
		}
		retry := ""
		r.Retry = &retry
		rec.calls = nil
		os.WriteFile(b.initLog, nil, 0600)
		if r.AdoptRestore(ctx) != ExitRestoreF || !r.Stale || markerRef(p) != ref || pair() != want || len(rec.writes()) != 0 || shaFile(t, b.initLog) != "" {
			t.Fatal("an idle request became a retry")
		}
		r.Stale = false
		retry = platform.RecoveryRetry(p, nil)
		if retry == "" || !removeMarker(p) {
			t.Fatal("setup")
		}
		rec.calls = nil
		os.WriteFile(b.initLog, nil, 0600)
		if r.AdoptRestore(ctx) != ExitRestoreF || !r.Stale || r.hasMarker("pending") || pair() != want || len(rec.writes()) != 0 || shaFile(t, b.initLog) != "" {
			t.Fatal("stale retry caused writes")
		}
	})
	t.Run("unversioned adoption backup", func(t *testing.T) {
		file := filepath.Join(b.bdir, ref, "MANIFEST.sha256")
		saved, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		defer os.WriteFile(file, saved, 0600)
		var legacy []string
		for _, line := range strings.Split(string(saved), "\n") {
			if !strings.HasSuffix(line, "  intent-schema") {
				legacy = append(legacy, line)
			}
		}
		if err := os.WriteFile(file, []byte(strings.Join(legacy, "\n")), 0600); err != nil {
			t.Fatal(err)
		}
		init := shaOf(t, b.initLog)
		r, log := b.engine(true)
		defer r.Close()
		rec.calls = nil
		r.Run = rec
		if r.AdoptRestore(ctx) != ExitErr || r.AdoptReason() != "backup_corrupt" ||
			pair() != want || len(rec.writes()) != 0 || init != shaOf(t, b.initLog) || r.hasMarker("pending") {
			t.Fatalf("unversioned adoption backup used: %s", log.text())
		}
	})
	t.Run("schema mismatch", func(t *testing.T) {
		path := intent.Path(b.etc)
		saved, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		defer os.WriteFile(path, saved, 0600)
		if err := os.WriteFile(path, []byte(`{"schema_version":1}`), 0600); err != nil {
			t.Fatal(err)
		}
		before, init := pair(), shaOf(t, b.initLog)
		r, log := b.engine(true)
		defer r.Close()
		rec.calls = nil
		r.Run = rec
		if r.AdoptRestore(ctx) != ExitErr || r.AdoptReason() != "intent_invalid" ||
			pair() != before || len(rec.writes()) != 0 || init != shaOf(t, b.initLog) || r.hasMarker("pending") {
			t.Fatalf("adoption undo crossed a schema boundary: %s", log.text())
		}
	})
	for _, tc := range []struct {
		name, reason string
		code         int
	}{{"space", "space_failed", ExitErr}, {"corrupt", "backup_corrupt", ExitErr}, {"openclash", "restore_failed", ExitRestoreF},
		{"dhcp", "restore_failed", ExitRestoreF}, {"readback-openclash", "restore_failed", ExitRestoreF},
		{"readback-dhcp", "restore_failed", ExitRestoreF}, {"start", "restore_failed", ExitRestoreF}, {"health", "restore_unhealthy", ExitRestoreF},
		{"retry", "", ExitOK}} {
		t.Run(tc.name, func(t *testing.T) {
			r, log := b.engine(true)
			defer r.Close()
			r.Run = failImport{rec, tc.name}
			os.WriteFile(b.initLog, nil, 0600)
			rec.calls = nil
			switch tc.name {
			case "space":
				r.Env.MinFreeMiB = 1 << 30
			case "corrupt":
				man := filepath.Join(b.bdir, ref, "MANIFEST.sha256")
				saved := shaFile(t, man)
				defer os.WriteFile(man, []byte(saved), 0600)
				os.WriteFile(man, []byte(strings.Split(saved, "\n")[0]+"\n"), 0600)
			case "start":
				b.setInit("[ \"$1\" != start ]")
				defer b.setInit("exit 0")
			case "health":
				r.Env.ProbeServiceCmd = "false"
			}
			if rc := r.AdoptRestore(ctx); rc != tc.code || r.AdoptReason() != tc.reason {
				t.Fatalf("rc=%d reason=%s %s", rc, r.AdoptReason(), log.text())
			}
			if tc.code == ExitErr && (len(rec.writes()) > 0 || shaFile(t, b.initLog) != "") {
				t.Fatal("failed preflight stopped service or touched UCI")
			}
			if tc.name == "openclash" && strings.Contains(strings.Join(rec.calls, "\n"), "uci import dhcp") {
				t.Fatal("did not stop imports on failure")
			}
			if tc.code != ExitOK && (pair() != want || !isFile(req.Overwrite+".homenet-disabled") || !r.windowRequired()) {
				t.Fatal("original credentials, hook or window lost")
			}
			if tc.code == ExitRestoreF {
				if markerRef(r.backup("pending")) != ref || r.Rollback(ctx, last) != ExitRestoreF || r.Rollback(ctx, "") != ExitRestoreF {
					t.Fatal("a failed restore must retain its own target")
				}
			} else if r.hasMarker("pending") {
				t.Fatal("unexpected pending")
			}
			if tc.code == ExitOK && (isFile(intent.Path(b.etc)) || isFile(vault.Path(b.etc)) || r.windowRequired() || !isFile(req.Overwrite) || isFile(req.Overwrite+".homenet-disabled")) {
				t.Fatal("restore cleanup incomplete")
			}
		})
	}
}

func TestManualRollbackPinsChosenSnapshotBeforeStop(t *testing.T) {
	ctx := context.Background()
	b := newBox(t)
	old := b.liveSHAs()
	e, log := b.engine(true)
	if e.Apply(ctx) != ExitOK {
		t.Fatal(log.text())
	}
	ref := e.tx.snapBase
	other := filepath.Base(e.createSnapshot())
	if other == "." || other == ref || writeMarker(e.backup("last"), other) != nil {
		t.Fatal("second restore point not created")
	}
	e.Close()
	r, log := b.engine(true)
	r.Env.ProbeServiceCmd = "false"
	os.WriteFile(b.initLog, nil, 0600)
	b.setInit("cat '" + r.backup("pending") + "' >> '" + b.initLog + "'")
	if rc := r.Rollback(ctx, ref); rc != ExitRestoreF || markerRef(r.backup("pending")) != ref || !strings.HasPrefix(shaFile(t, b.initLog), "stop\n"+ref+"\n") {
		t.Fatal(log.text())
	}
	r.Close()
	a, log := b.engine(true)
	defer a.Close()
	os.WriteFile(b.initLog, nil, 0600)
	if a.Rollback(ctx, other) != ExitRestoreF || shaFile(t, b.initLog) != "" || markerRef(a.backup("pending")) != ref {
		t.Fatal("explicit rollback replaced an unfinished target")
	}
	if a.Rollback(ctx, "") != ExitOK || a.hasMarker("pending") || b.liveSHAs() != old {
		t.Fatal(log.text())
	}
}

func TestAdoptInvariantBeforeCommit(t *testing.T) {
	b := newBareBox(t)
	_, rec, req := adoptEngine(t)
	rec.vals["openclash.config.router_self_proxy"] = "1"
	rec.vals["openclash.config.enable_custom_dns"] = "1"
	e, log := b.engine(true)
	defer e.Close()
	e.Run = rec
	rc := e.Adopt(context.Background(), req)
	if rc != ExitRestored || isFile(intent.Path(b.etc)) || !isFile(req.Overwrite) || e.hasMarker("pending") {
		t.Fatalf("unverified adoption committed, exit %d: %s", rc, log.text())
	}
}

func TestAdoptPreexistingWindow(t *testing.T) {
	b := newBareBox(t)
	_, rec, req := adoptEngine(t)
	gate := filepath.Join(b.etc, "require-window")
	if os.MkdirAll(b.etc, 0700) != nil || os.WriteFile(gate, []byte("retained"), 0600) != nil {
		t.Fatal("gate")
	}
	e, _ := b.engine(true)
	e.Run, e.WindowConfirmed = rec, true
	if rc := e.Adopt(context.Background(), req); rc != ExitOK {
		t.Fatalf("confirmed window: %d", rc)
	}
	e.Close()
	r, _ := b.engine(true)
	defer r.Close()
	r.Run = rec
	if r.AdoptRestore(context.Background()) != ExitOK {
		t.Fatal("restore")
	}
	if data, err := os.ReadFile(gate); err != nil || string(data) != "retained" {
		t.Fatal("pre-existing gate lost")
	}
}

func TestAdoptSameNameRetry(t *testing.T) {
	b := newBareBox(t)
	_, rec, req := adoptEngine(t)
	src := strings.Replace(adoptSrc, "    type: http", "    path: ./proxy_provider/current.yaml\n    type: http", 1)
	req.Input.Config = []byte(strings.Replace(src, ".invalid/s", ".invalid/other", 1))
	if len(compiler.ProviderPaths(req.Input.Config, []byte(src), false)) != 0 {
		t.Fatal("a different running URL was trusted")
	}
	req.CachePaths = compiler.ProviderPaths(req.Input.Config, req.Input.Config, false)
	a := compiler.Adopt(req.Input)
	req.Confirm = a.Report["confirm"].(string)
	var id string
	for k := range a.Seeds {
		id = k
	}
	if id == "" || os.WriteFile(req.SourcePath, req.Input.Config, 0600) != nil {
		t.Fatal("provider fixture")
	}
	e, log := b.engine(true)
	e.Run = rec
	defer e.Close()
	live := filepath.Join(e.providerDir(), providerFile(id))
	old := "proxies:\n  - {name: old}\n"
	fresh := "proxies:\n  - {name: new}\n"
	if os.MkdirAll(e.providerDir(), 0700) != nil ||
		os.WriteFile(live, []byte(old), 0600) != nil ||
		os.WriteFile(filepath.Join(e.providerDir(), "current.yaml"), []byte(fresh), 0600) != nil {
		t.Fatal("seed")
	}
	if rc := e.Adopt(context.Background(), req); rc != ExitOK {
		t.Fatalf("retry %d %s", rc, log.text())
	}
	for path, want := range map[string]string{live: fresh, e.lkgFile("sub_"+id, "unbound"): old} {
		if data, err := os.ReadFile(path); err != nil || string(data) != want {
			t.Fatal("same-name retry did not isolate the previous cache")
		}
	}
}

func TestAdoptDryRunRefusesWrites(t *testing.T) {
	b := newBareBox(t)
	_, rec, req := adoptEngine(t)
	e, log := b.engine(true)
	defer e.Close()
	e.Run, e.DryRun = rec, true
	if e.Adopt(t.Context(), req) != ExitErr || e.AdoptRestore(t.Context()) != ExitErr ||
		strings.Count(log.text(), "homenet adopt preview") != 2 {
		t.Fatalf("expected read-only guidance: %s", log.text())
	}
	if isFile(intent.Path(b.etc)) || isFile(vault.Path(b.etc)) || isFile(req.Overwrite+".homenet-disabled") ||
		e.windowRequired() || e.hasMarker("pending") || e.hasMarker("adopt-last") || len(rec.writes()) != 0 {
		t.Fatal("adoption dry-run wrote state")
	}
}

// Use the real adoption, probe loop and snapshot undo, with local command
// results only. A partially empty subscription set is not itself a failure.
type adoptProbeRunner struct{ *uciRec }

func (r adoptProbeRunner) Run(ctx context.Context, name string, args []string, input []byte) ([]byte, []byte, int, error) {
	if filepath.Base(name) == "curl" {
		url := args[len(args)-1]
		var body string
		switch {
		case strings.HasSuffix(url, "/version"):
			body = "{}"
		case strings.HasSuffix(url, "/providers/proxies"):
			body = `{"providers":{"sub_empty":{"proxies":[]},"sub_private":{"proxies":[1]}}}`
		case strings.Contains(url, "/proxies/"):
			body = `{"now":"private-name"}`
		default:
			return []byte("\n000"), nil, 28, nil
		}
		return []byte(body + "\n200:" + strconv.Itoa(len(body)) + "\x1e"), nil, 0, nil
	}
	return r.uciRec.Run(ctx, name, args, input)
}

func TestAdoptFinalProbeSurvivesRollback(t *testing.T) {
	for _, restored := range []bool{true, false} {
		b := newBareBox(t)
		_, rec, req := adoptEngine(t)
		rec.vals["openclash.config.enable_custom_dns"] = "1"
		e, log := b.engine(false)
		e.Run, e.Probe = adoptProbeRunner{rec}, nil
		e.Env.ProbeAttempts = 3
		e.Env.ProbeCurlBin = filepath.Join(b.bin, "curl")
		writeExec(t, e.Env.ProbeCurlBin, "#!/bin/sh\nexit 42\n")
		want := ExitRestored
		if !restored {
			want = ExitRestoreF
		}
		warn := e.Warn
		e.Warn = func(s string) {
			warn(s)
			if strings.Contains(s, "双路探活未通过") {
				if !restored {
					e.Env.ProbeServiceCmd = "false"
				}
				for i := 0; i < 25; i++ {
					e.Log("recovery progress")
				}
			}
		}
		code := e.Adopt(context.Background(), req)
		e.Close()
		lines := strings.Split(strings.TrimSpace(log.text()), "\n")
		if code != want || e.hasMarker("pending") == restored || !strings.Contains(log.text(), "FAIL mixed-port/egress") || len(lines) <= 20 {
			t.Fatalf("unexpected probe/restore: %d %s", code, log.text())
		}
		tail := strings.Join(lines[len(lines)-20:], "\n")
		if strings.Contains(tail, "FAIL mixed-port/egress") || lines[len(lines)-1] != "[homenet][WARN] 接管候选末轮探活失败项: mixed-port/egress" {
			t.Fatalf("candidate failure missing: %s", tail)
		}
	}
}

func TestAdoptColdProbeRegistration(t *testing.T) {
	b := newBareBox(t)
	_, rec, req := adoptEngine(t)
	req.Input.Config = []byte(strings.Replace(adoptSrc, "proxy-groups:", "  P2: {type: http, url: https://backup.example/sub}\nproxy-groups:", 1))
	req.Confirm = compiler.Adopt(req.Input).Report["confirm"].(string)
	if err := os.WriteFile(req.SourcePath, req.Input.Config, 0600); err != nil {
		t.Fatal(err)
	}
	e, log := b.engine(true)
	e.Run = rec
	rc := e.Adopt(t.Context(), req)
	e.Close()
	if rc != ExitOK {
		t.Fatalf("adopt rc=%d %s", rc, log.text())
	}
	e, _ = b.engine(true)
	defer e.Close()
	run := compiler.ConfigPath(b.oc)
	e.Env.RuntimeActiveCfg = run
	raw, err := os.ReadFile(b.liveCfg)
	if err != nil || os.WriteFile(run, raw, 0600) != nil {
		t.Fatal("runtime copy")
	}
	if e.ProbeEnv(true).AdoptFallback != nil {
		t.Fatal("ordinary apply or rollback can refresh a backup")
	}
	p := e.ProbeEnv(false)
	id, tok := runtime.Locate(t.Context(), p.Locate, true, "")
	if tok != "" || p.AdoptFallback == nil {
		t.Fatal("missing probe", tok)
	}
	check := func(name string, want bool) {
		t.Helper()
		eligible := false
		p.AdoptFallback(t.Context(), id, map[string]int{"sub_p1": 0, "sub_p2": 1}, func(plan *compiler.FallbackProbe) {
			eligible = plan != nil && plan.Backup == "✈️ S-p2"
		})
		if eligible != want {
			t.Fatalf("%s: eligible=%t", name, eligible)
		}
	}
	check("applied", true)
	lock, err := platform.TryExistingLock(e.backup(".homenet.lock"))
	if err != nil {
		t.Fatal(err)
	}
	check("writer active", false)
	lock.Close()
	for _, marker := range []string{"pending", "tx-state.json"} {
		if writeMarker(e.backup(marker), "interrupted") != nil {
			t.Fatal(marker)
		}
		check(marker, false)
		if !removeMarker(e.backup(marker)) {
			t.Fatal(marker)
		}
	}
	for _, path := range []string{run, b.liveCfg, e.backup("adopt-active"), intent.Path(b.etc), compiler.StagingDir(b.staging) + "/applied.json"} {
		old, err := os.ReadFile(path)
		if err != nil || os.WriteFile(path, []byte("invalid"), 0600) != nil {
			t.Fatal(path)
		}
		check(path, false)
		if os.WriteFile(path, old, 0600) != nil {
			t.Fatal(path)
		}
	}
	check("valid again", true)

	// A hot transaction already holds the lock and owns its pending snapshot.
	// Only the candidate uses the new document, never the reverted copy.
	if !e.AcquireLock() || writeMarker(e.backup("pending"), "own-snapshot") != nil {
		t.Fatal("could not enter hot transaction")
	}
	m, err := compiler.Applied(e.v4Staging())
	if err != nil {
		t.Fatal(err)
	}
	e.v4 = &v4State{mode: compiler.DetectMode(b.etc), stage: pinFile(b.liveCfg)}
	h := &hotState{candidate: true, input: pinFile(run), original: pinFile(b.liveCfg), running: run,
		source: m.ConfigSHA256, priorID: m.GenerationID, prev: raw}
	p.AdoptFallback = h.authorizeRelay(e)
	check("held lock", true)
	h.candidate = false
	check("never reuse candidate on restore", false)
	h.candidate = true
	h.priorID += "-other"
	check("wrong prior", false)
	h.priorID = m.GenerationID
	if err := os.WriteFile(run, []byte("changed"), 0600); err != nil {
		t.Fatal(err)
	}
	check("changed running file", false)
}
