// SPDX-License-Identifier: GPL-3.0-or-later
//go:build linux

package txn

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/nbsean/HomeNet/internal/compiler"
)

// Model the OC running copy, which stays on disk when the old external
// profile starts. No init script removes it on our behalf.
func (b *box) keepRunCopy() string {
	run := compiler.ConfigPath(b.oc)
	b.setInit("if [ \"$1\" = start ] && [ -s '" + b.liveCfg + "' ]; then cp '" + b.liveCfg + "' '" + run + "'; fi")
	return run
}

func TestAdoptAgain(t *testing.T) {
	for _, scenario := range []string{"restore", "rewritten", "preflight", "probe", "replaced"} {
		t.Run(scenario, func(t *testing.T) {
			b := newBareBox(t)
			run := b.keepRunCopy()
			if scenario == "rewritten" {
				b.setInit("if [ \"$1\" = start ]; then { echo 'x-oc: true'; cat '" + b.liveCfg + "'; } > '" + run + "'; fi")
			}
			_, rec, req := adoptEngine(t)
			rec.vals["openclash.config.enable_custom_dns"] = "1"
			e, log := b.engine(scenario != "probe")
			e.Run = rec
			want := ExitOK
			switch scenario {
			case "preflight":
				e.Env.OpenClashInit += "-missing"
				want = ExitErr
			case "probe":
				want = ExitRestored
			}
			rc := e.Adopt(t.Context(), req)
			e.Close()
			if rc != want || want != ExitOK && e.AdoptReason() != "apply_failed" {
				t.Fatalf("adopt %d %s %s", rc, e.AdoptReason(), log.text())
			}
			if want == ExitOK {
				if !isFile(run) {
					t.Fatal("no run copy")
				}
				if scenario == "rewritten" {
					if err := compiler.FailCodes(compiler.VerifyRuntime(b.liveCfg, run, compiler.DetectMode(b.etc), false, b.oc)); err != "" {
						t.Fatal(err)
					}
				}
				// The original profile has a different filename. Only the
				// replacement case rewrites our copy during its restart.
				if scenario != "replaced" {
					b.setInit("exit 0")
				}
				r, log := b.engine(true)
				r.Run = rec
				rc := r.AdoptRestore(t.Context())
				r.Close()
				if rc != ExitOK {
					t.Fatal(log.text())
				}
			}
			retry, log := b.engine(true)
			defer retry.Close()
			retry.Run = rec
			if scenario == "replaced" {
				if !isFile(run) || retry.Adopt(t.Context(), req) != ExitErr || retry.AdoptReason() != "already_v4" {
					t.Fatal("an intervening rewrite was removed or took effect")
				}
				return
			}
			if retry.Adopt(t.Context(), req) != ExitOK {
				dir := retry.v4Staging()
				t.Fatalf("second adoption blocked, files source=%t run=%t applied=%t active=%t: %s", isFile(b.liveCfg), isFile(run), isFile(filepath.Join(dir, "applied.json")), isFile(filepath.Join(dir, "active.json")), log.text())
			}
		})
	}
}

func TestOrdinaryGenerationRetry(t *testing.T) {
	for _, scenario := range []string{"rollback-first", "failure-second"} {
		t.Run(scenario, func(t *testing.T) {
			b := newV4Box(t)
			run := b.keepRunCopy()
			writeV4(t, b.etc, v4Doc(true), 1)
			b.publish()
			e, log := b.engine(true)
			rc := e.Apply(t.Context())
			e.Close()
			if rc != ExitOK || !isFile(run) {
				t.Fatal(log.text())
			}
			first := b.gen
			if scenario == "rollback-first" {
				r, log := b.engine(true)
				rc := r.Rollback(t.Context(), "")
				r.Close()
				if rc != ExitOK || isFile(b.liveCfg) {
					t.Fatal(log.text())
				}
			} else {
				writeV4(t, b.etc, v4Doc(false), 2)
				b.publish()
				r, log := b.engine(false)
				rc := r.Apply(t.Context())
				r.Close()
				m, err := compiler.Applied(r.v4Staging())
				if rc != ExitRestored || err != nil || m.GenerationID != first || shaOf(t, b.liveCfg) != m.ConfigSHA256 || shaOf(t, run) != m.ConfigSHA256 {
					t.Fatalf("lost first publish: code=%d err=%v %s", rc, err, log.text())
				}
			}
			b.publish()
		})
	}
}

func TestAdoptRefusesArtifacts(t *testing.T) {
	for _, target := range []string{"source", "run", "record", "link"} {
		t.Run(target, func(t *testing.T) {
			b := newBareBox(t)
			_, rec, req := adoptEngine(t)
			e, log := b.engine(true)
			defer e.Close()
			e.Run = rec
			path := b.liveCfg
			switch target {
			case "run":
				path = compiler.ConfigPath(b.oc)
			case "record":
				path = filepath.Join(e.v4Staging(), "applied.json")
				if err := os.MkdirAll(e.v4Staging(), 0700); err != nil {
					t.Fatal(err)
				}
			}
			if target == "link" {
				if err := os.Symlink(path+".missing", path); err != nil {
					t.Fatal(err)
				}
			} else if err := os.WriteFile(path, req.Input.Config, 0600); err != nil {
				t.Fatal(err)
			}
			pin := pinFile(path)
			if e.Adopt(t.Context(), req) != ExitErr || e.AdoptReason() != "already_v4" ||
				e.hasMarker("adopt-last") || len(rec.writes()) != 0 || !isFile(req.Overwrite) {
				t.Fatal(log.text())
			}
			if current, err := os.Lstat(path); err != nil || !os.SameFile(pin.info, current) {
				t.Fatal("old files replaced")
			}
		})
	}
}

func TestAdoptHistoryIsNotAuthority(t *testing.T) {
	for _, how := range []string{"failed-write", "failed-apply", "restored", "interrupted"} {
		t.Run(how, func(t *testing.T) {
			b := newBareBox(t)
			_, rec, req := adoptEngine(t)
			e, log := b.engine(true)
			e.Run = rec
			want := ExitOK
			switch how {
			case "failed-write":
				if err := os.MkdirAll(filepath.Join(b.etc, "require-window"), 0700); err != nil {
					t.Fatal(err)
				}
				want = ExitErr
			case "failed-apply":
				e.Env.OpenClashInit += "-missing"
				want = ExitErr
			}
			rc := e.Adopt(t.Context(), req)
			e.Close()
			if rc != want {
				t.Fatal(log.text())
			}
			ref := markerRef(e.backup("adopt-last"))
			if ref == "" || e.adoptFiles(ref) == nil {
				t.Fatal("missing verified backup")
			}
			if how == "failed-write" && os.Remove(filepath.Join(b.etc, "require-window")) != nil {
				t.Fatal("cleanup failed-write fixture")
			}
			if how == "interrupted" {
				name := e.backup("adopt-active")
				if markerRef(name) != ref || writeMarker(e.backup("pending"), ref) != nil || writeMarker(name, ref+"-other") != nil {
					t.Fatal("interrupt")
				}
				retry, log := b.engine(true)
				retry.Run = rec
				rec.calls = nil
				before := shaOf(t, b.initLog)
				rc := retry.AdoptRestore(t.Context())
				retry.Close()
				if rc != ExitErr || markerRef(name) != ref+"-other" || markerRef(e.backup("pending")) != ref ||
					shaOf(t, b.initLog) != before || len(rec.writes()) != 0 || !removeMarker(name) {
					t.Fatal("mismatched transaction touched state", log.text())
				}
			}
			if want == ExitOK {
				r, log := b.engine(true)
				r.Run = rec
				rc := r.AdoptRestore(t.Context())
				r.Close()
				if rc != ExitOK {
					t.Fatal(log.text())
				}
			}
			writeV4(t, b.etc, v4Doc(true), 1)
			b.publish()
			next, log := b.engine(true)
			rc = next.Apply(t.Context())
			next.Close()
			if rc != ExitOK {
				t.Fatal(log.text())
			}
			before := b.liveSHAs()
			doc := shaOf(t, filepath.Join(b.etc, "intent.json"))
			calls := shaOf(t, b.initLog)
			replay, log := b.engine(true)
			defer replay.Close()
			replay.Run = rec
			rec.calls = nil
			if replay.AdoptRestore(t.Context()) != ExitErr || replay.AdoptReason() != "no_backup" ||
				replay.hasMarker("pending") || b.liveSHAs() != before || len(rec.writes()) != 0 ||
				shaOf(t, filepath.Join(b.etc, "intent.json")) != doc || calls != shaOf(t, b.initLog) ||
				replay.adoptFiles(ref) == nil {
				t.Fatal("inactive backup was selected", log.text())
			}
		})
	}
}

func TestRestoreRegistrationReplacement(t *testing.T) {
	for _, change := range []string{"same", "different", "with-companion"} {
		t.Run(change, func(t *testing.T) {
			b := newBox(t)
			e, log := b.engine(true)
			rc := e.Apply(t.Context())
			e.Close()
			if rc != ExitOK {
				t.Fatal(log.text())
			}
			reg := filepath.Join(e.v4Staging(), "applied.json")
			replacement := filepath.Join(b.root, "replacement")
			data := shaFile(t, reg)
			if change != "same" {
				b.publish()
				if change == "with-companion" {
					r, log := b.engine(true)
					rc = r.Apply(t.Context())
					r.Close()
					if rc != ExitOK {
						t.Fatal(log.text())
					}
				} else {
					data = shaFile(t, filepath.Join(e.v4Staging(), "active.json"))
				}
			}
			if os.WriteFile(replacement, []byte(data), 0600) != nil {
				t.Fatal("replacement")
			}
			b.setInit("if [ \"$1\" = stop ]; then mv '" + replacement + "' '" + reg + "'; fi")
			r, log := b.engine(true)
			defer r.Close()
			rc = r.Rollback(t.Context(), "")
			got, err := os.ReadFile(reg)
			if rc != ExitRestoreF || !r.hasMarker("pending") || isFile(replacement) || err != nil || string(got) != data {
				t.Fatalf("rc=%d replaced registration present=%v, unchanged=%v %s", rc, err == nil, string(got) == data, log.text())
			}
		})
	}
}
