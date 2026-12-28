// SPDX-License-Identifier: GPL-3.0-or-later
//go:build linux

package txn

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/nbsean/HomeNet/internal/compiler"
)

// A new schema 5 document may have been saved after the old project
// directory was removed. Neither its existence nor g4 IDs prove ownership.
func TestGenerationBoundary(t *testing.T) {
	for _, fault := range []string{"active-old", "active-broken", "applied-old", "applied-link", "applied-broken", "applied-incomplete", "no-source", "wrong-source", "source-only", "run-only"} {
		t.Run(fault, func(t *testing.T) {
			b := &v4box{newBox(t)}
			dir := compiler.StagingDir(b.staging)
			m, err := compiler.Active(dir)
			if err != nil {
				t.Fatal(err)
			}
			file := filepath.Join(dir, "generations", m.GenerationID, compiler.ConfigName)
			source := shaFile(t, file)
			active := filepath.Join(dir, "active.json")
			applied := filepath.Join(dir, "applied.json")
			write := func(p, body string) {
				t.Helper()
				if err := os.WriteFile(p, []byte(body), 0600); err != nil {
					t.Fatal(err)
				}
			}
			switch fault {
			case "active-old", "applied-old":
				m.SchemaVersion, m.CompilerVersion = 1, "v4.0.0"
				body, err := json.Marshal(m)
				if err != nil {
					t.Fatal(err)
				}
				if fault == "active-old" {
					write(active, string(body)+"\n")
				} else {
					write(applied, string(body)+"\n")
					write(b.liveCfg, source)
				}
			case "active-broken":
				write(active, "{")
			case "applied-link":
				if err := os.Symlink(active, applied); err != nil {
					t.Fatal(err)
				}
			case "applied-broken":
				write(applied, "{")
			case "applied-incomplete":
				write(applied, `{"schema_version":2,"compiler_version":"v5.0.0","generation_id":"`+m.GenerationID+`"}`)
			case "no-source", "wrong-source":
				write(applied, shaFile(t, active))
				if fault == "wrong-source" {
					write(b.liveCfg, source+"# drift\n")
				}
			case "source-only":
				write(b.liveCfg, source)
			case "run-only":
				write(filepath.Join(b.oc, compiler.ConfigName), source)
			}
			paths := compiler.Paths{Etc: b.etc, Staging: dir, ConfigDir: filepath.Dir(b.liveCfg), OpenClashDir: b.oc}
			if compiler.Report(paths, "")["can_apply"] == true {
				t.Fatal("report allowed unsafe replacement")
			}
			live, state := b.liveOnly(), b.stateFiles()
			old, marker := shaOf(t, active), shaOf(t, applied)
			for _, op := range []string{"sync", "apply"} {
				e, _ := b.engine(true)
				run := e.Sync
				if op == "apply" {
					run = e.Apply
				}
				rc := run(context.Background())
				e.Close()
				if rc != ExitErr || b.liveOnly() != live || !sameMap(state, b.stateFiles()) || shaOf(t, active) != old || shaOf(t, applied) != marker || shaFile(t, file) != source {
					t.Fatalf("%s accepted or changed a foreign generation, rc=%d", op, rc)
				}
			}
		})
	}
}

func TestGenerationReinstall(t *testing.T) {
	b := newV4Box(t)
	other := filepath.Join(filepath.Dir(b.liveCfg), "unmanaged.yaml")
	if err := os.WriteFile(other, []byte("mixed-port: 7890\n"), 0600); err != nil {
		t.Fatal(err)
	}
	sum := shaOf(t, other)
	for rev := 1; rev <= 2; rev++ {
		writeV4(t, b.etc, v4Doc(rev == 1), rev)
		b.gen = b.sync(t)
		e, log := b.engine(true)
		rc := e.Apply(context.Background())
		e.Close()
		m, err := compiler.Applied(e.v4Staging())
		if rc != ExitOK || err != nil || m.GenerationID != b.gen || m.ConfigSHA256 != shaOf(t, b.liveCfg) || shaOf(t, other) != sum {
			t.Fatal("failed empty or same-generation publish", log.text())
		}
	}
}
