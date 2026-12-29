// SPDX-License-Identifier: GPL-3.0-or-later
package runtime

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/nbsean/HomeNet/internal/compiler"
	"github.com/nbsean/HomeNet/internal/vault"
)

func TestNaiveProfileProbe(t *testing.T) {
	md := compiler.Mode{Kind: compiler.ModeV4, Vault: vault.New()}
	md.Intent.Doc = map[string]any{"self_nodes": []any{map[string]any{"node_ref": "n1"}}}
	if err := md.Vault.Put("n1", vault.Cred{Type: vault.TypeNode, Fields: map[string]string{"protocol": "naive", "transport": "quic", "uot_version": "2", "server": "sentinel.invalid", "port": "443", "username": "sentinel", "password": "sentinel"}}, ""); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		v            string
		reject, fail int
		state        string
	}{
		{"v1.19.36", 2, -1, "yes"}, {"alpha-smart-test", 2, -1, "yes"}, {"v1.19.35", 2, -1, "no"}, {"v1.19.36", 1, -1, "no"}, {"v1.19.36", -1, -1, "unknown"}, {"v1.19.36", 2, 1, "failed"}, {"v1.19.36", 2, 2, "failed"}, {"v1.19.36", 0, -1, "failed"},
	} {
		f := &fakeRun{out: map[string]string{"core": "Mihomo Meta " + tc.v}}
		p := &fakeProbe{code: map[int]int{tc.reject: 1, 3: 1}, fail: map[int]bool{tc.fail: true}}
		env, err := CompileEnvProbe(context.Background(), f, p, md, "core", true, nil)
		if err != nil || env.Naive["quic/2"] != tc.state {
			t.Errorf("state %v %v", tc, env.Naive)
		}
		if strings.Contains(strings.Join(p.calls, ""), "sentinel") {
			t.Fatal("real input reached probe")
		}
	}
}

func TestNaiveControlsCache(t *testing.T) {
	dir := t.TempDir()
	bin := filepath.Join(dir, "core")
	if os.WriteFile(bin, []byte("one"), 0700) != nil {
		t.Fatal("fixture")
	}
	f := &fakeProbe{code: map[int]int{2: 1, 5: 1}}
	p := &featureProbe{bin: bin, dir: dir, test: f, memory: func() bool { return true }}
	check := func(n int) {
		if probeNaive(context.Background(), p, "v1.19.36", "meta", []string{"https/off"})["https/off"] != "yes" || len(f.calls) != n {
			t.Fatalf("incorrect control/cache %d", len(f.calls))
		}
	}
	check(3)
	check(3)
	report := []string{"unknown", "unknown", "unknown", "unknown"}
	p.test = nil
	cachedNaiveReport(context.Background(), p, "v1.19.36", "meta", []string{"https/off"}, report)
	if strings.Join(report, "/") != "yes/yes/unknown/unknown" {
		t.Fatal(report)
	}
	cachedNaiveReport(context.Background(), p, "v1.19.36", "meta", []string{"quic/2"}, report)
	if len(f.calls) != 3 || strings.Join(report, "/") != "yes/yes/unknown/unknown" {
		t.Fatal("cache miss must not launch the core or claim support")
	}
	p.test = f
	if os.WriteFile(bin, []byte("two"), 0700) != nil {
		t.Fatal("fixture")
	}
	check(6)
	p.memory = func() bool { return false }
	if res := probeNaive(context.Background(), p, "v1.19.36", "meta", []string{"quic/off"}); res["quic/off"] != "memory" {
		t.Fatal("low memory")
	}
}
