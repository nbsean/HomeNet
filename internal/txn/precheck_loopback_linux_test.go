// SPDX-License-Identifier: GPL-3.0-or-later
package txn

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/nbsean/HomeNet/internal/compiler"
	"github.com/nbsean/HomeNet/internal/platform"
	"github.com/nbsean/HomeNet/internal/policy"
)

// Optional device check. Only the executable comes from outside t.TempDir.
// Never call sync's system feature probes, init, UCI or a running controller.
func TestPrecheckDualLoopbackCore(t *testing.T) {
	core := os.Getenv("HOMENET_TEST_CORE")
	if core == "" {
		t.Skip("set HOMENET_TEST_CORE to a local Mihomo executable")
	}
	if info, err := os.Lstat(core); !filepath.IsAbs(core) || err != nil || !info.Mode().IsRegular() || !isExecutable(core) {
		t.Fatal("need an absolute, regular executable")
	}
	e := cacheFixture(t)
	defer e.CleanupTemps()
	e.Env.CoreBin, e.EtcDir = core, e.Env.OpenClashDir
	t.Setenv("TMPDIR", e.EtcDir)
	t.Setenv("HOME", e.EtcDir)
	t.Setenv("HOMENET_FORCE_PRECHECK", "")
	t.Chdir(e.EtcDir)
	pending := compiler.PendingDir(e.v4Staging())
	cfg := filepath.Join(pending, compiler.ConfigName)
	const provider = `  sub_%s:
    type: http
    url: "%s"
    path: "./proxy_provider/sub_%s.yaml"
    interval: 86400
`
	raw := "mode: rule\nproxy-providers:\n"
	for _, id := range []string{"a", "b"} {
		body := "proxies:\n  - {name: local_" + id + ", type: http, server: 127.0.0.1, port: 1}\n"
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_, _ = io.WriteString(w, body)
		}))
		defer srv.Close()
		client := srv.Client()
		client.Timeout = 5 * time.Second
		resp, err := client.Get(srv.URL)
		if err != nil {
			t.Fatal("loopback fetch failed")
		}
		data, err := io.ReadAll(io.LimitReader(resp.Body, 4096))
		resp.Body.Close()
		if err != nil || resp.StatusCode != 200 || string(data) != body ||
			platform.WritePrivateFile(filepath.Join(e.providerDir(), providerFile(id)), data) != nil {
			t.Fatal("incomplete loopback subscription")
		}
		raw += fmt.Sprintf(provider, id, srv.URL, id)
	}
	raw += `proxy-groups:
  - {name: local_select, type: select, use: [sub_a, sub_b]}
rule-providers:
  sk_local:
    type: file
    behavior: domain
    format: text
    path: "./rule_provider/sk_local.txt"
rules:
  - RULE-SET,sk_local,local_select
  - MATCH,DIRECT
`
	if platform.WritePrivateFile(filepath.Join(e.Env.RuleDir, "sk_local.txt"), []byte("test.invalid\n")) != nil ||
		platform.WritePrivateFile(cfg, []byte(raw)) != nil || platform.WritePrivateFile(e.v4Target(), []byte(raw)) != nil {
		t.Fatal("temporary fixture write failed")
	}
	sum := policy.SHA256Bytes([]byte(raw))
	m := compiler.Manifest{SchemaVersion: compiler.GenerationSchema, CompilerVersion: compiler.Version,
		GenerationID: "g4-20261212T010101Z-abcdef01", ConfigSHA256: sum, IntentSHA256: sum}
	if compiler.MarkApplied(e.v4Staging(), compiler.Staged{Manifest: m}) != nil {
		t.Fatal("temporary applied manifest failed")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	calls, hits := 0, 0
	e.Warn = func(string) {}
	e.Log = func(s string) {
		switch {
		case strings.HasPrefix(s, "[precheck:core]"):
			calls++
		case strings.Contains(s, "复用近期成功"):
			hits++
		case strings.HasPrefix(s, "precheck_"):
			t.Log(s)
		}
	}
	for pass := 0; pass < 2; pass++ {
		if !e.corePrecheck(ctx, cfg) || calls != 1 || hits != pass {
			t.Fatalf("pass=%d full=%d hits=%d", pass+1, calls, hits)
		}
	}
	t.Logf("loopback providers=2 full=%d hits=%d", calls, hits)
}
