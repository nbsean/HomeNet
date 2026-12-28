// SPDX-License-Identifier: GPL-3.0-or-later
//go:build linux

package surface

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/nbsean/HomeNet/internal/compiler"
)

func TestRPCGenerationBoundary(t *testing.T) {
	for _, name := range []string{"adopt-active", "active.json", "applied.json", "config/" + compiler.ConfigName, compiler.ConfigName} {
		t.Run(name, func(t *testing.T) {
			b := newCfgBox(t)
			b.seed()
			path := filepath.Join(b.root, "oc", name)
			generation := filepath.Ext(name) == ".json"
			if name == "adopt-active" {
				path = filepath.Join(b.bdir, name)
			}
			if generation {
				path = filepath.Join(b.root, "oc", "sec_providers", ".staging", "v4", name)
			}
			if os.MkdirAll(filepath.Dir(path), 0700) != nil {
				t.Fatal("fixture")
			}
			prior := compiler.Manifest{SchemaVersion: 1, CompilerVersion: "v4.0.0", GenerationID: "g4-20261221T121212Z-12345678",
				IntentSHA256: strings.Repeat("a", 64), ConfigSHA256: strings.Repeat("b", 64),
				Stats: compiler.Stats{Groups: map[string]string{"OldGroup": "a"}}}
			if os.WriteFile(path, []byte(js(t, prior)+"\n"), 0600) != nil {
				t.Fatal("generation fixture")
			}
			old := dirDigest(t, b.etc)
			b.fail("intent_set", js(t, policyMap{"base_revision": 0, "intent": minimalIntent()}), codeConflict)
			item := policyMap{"ref": "fresh", "type": "url", "value": cfgCanaryURL}
			batch := policyMap{"items": []any{item}, "initial": minimalIntent()}
			b.fail("secret_batch", js(t, batch), codeConflict)
			batch["business_review"] = policyMap{"mode": "preview"}
			b.fail("secret_batch", js(t, batch), codeConflict)
			if dirDigest(t, b.etc) != old {
				t.Fatal("initialization changed existing files")
			}
			if !generation {
				return
			}
			// Even if group validation regresses, the pending guard prevents
			// this test from starting a real probe.
			if os.WriteFile(filepath.Join(b.bdir, "pending"), []byte("test\n"), 0600) != nil {
				t.Fatal("pending fixture")
			}
			for _, id := range []string{"OldGroup", "Unknown"} {
				b.wantErr("task_start_probe", js(t, policyMap{"groups": id}), "E_VALIDATION")
			}
		})
	}
}
