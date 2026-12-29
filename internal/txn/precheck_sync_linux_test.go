// SPDX-License-Identifier: GPL-3.0-or-later
package txn

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/nbsean/HomeNet/internal/compiler"
	"github.com/nbsean/HomeNet/internal/platform"
	"github.com/nbsean/HomeNet/internal/vault"
)

// Use independent engines for each invocation. Count real candidate child
// processes separately from feature probes and never seed precheck.sha256.
func TestPrecheckDualSyncApplySync(t *testing.T) {
	b := newV4Box(t)
	ctx := context.Background()
	doc := v4Doc(true)
	writeV4(t, b.etc, doc, 1)
	setSource := func(suffix string) {
		t.Helper()
		st, err := vault.Load(b.etc)
		if err != nil || st.Put("other_sub", vault.Cred{Type: vault.TypeURL, Value: "https://second.invalid/" + suffix}, "2026-01-02T00:00:00Z") != nil ||
			vault.Save(b.etc, st) != nil {
			t.Fatal("second subscription setup failed")
		}
	}
	setSource("CANARY")
	doc["airports"] = append(doc["airports"].([]any), map[string]any{
		"id": "b", "role": "standard", "priority": 2, "subscription_ref": "other_sub",
	})
	writeV4(t, b.etc, doc, 2)
	t.Setenv("HOMENET_FORCE_PRECHECK", "")
	ledger := filepath.Join(b.root, "calls")
	t.Setenv("CHECK_LOG", ledger)
	t.Setenv("CHECK_MODE", "")
	writeExec(t, b.env().CoreBin, `#!/bin/sh
set -eu
case "$1" in
  -v) echo "Mihomo Meta v1.19.34 linux arm64"; exit 0 ;;
  -t) exit 0 ;;
esac
[ "$1" = -d ] && [ "$3" = -t ] && [ "$4" = -f ] && [ -s "$5" ] || exit 2
printf x >> "$CHECK_LOG"
case "$CHECK_MODE" in
  both) [ -s "$2/proxy_provider/sub_a.yaml" ] && [ -s "$2/proxy_provider/sub_b.yaml" ] || exit 3 ;;
  rotated) [ ! -e "$2/proxy_provider/sub_b.yaml" ] || exit 4 ;;
  mutate) printf changed > "$2/rule_provider/$CHECK_RULE" ;;
  fail) exit 5 ;;
esac
`)
	stage := compiler.StagingDir(b.staging)
	cache := filepath.Join(compiler.PendingDir(stage), "precheck.sha256")
	full := 0
	sync := func(mode, want string, record bool) {
		t.Helper()
		t.Setenv("CHECK_MODE", mode)
		e, s := b.engine(true)
		defer e.Close()
		code := e.Sync(ctx)
		hit := want == "hit"
		if !hit {
			full++
		}
		calls, _ := os.ReadFile(ledger)
		if (code == ExitOK) != (mode != "fail") || len(calls) != full || strings.Contains(s.text(), "复用近期成功") != hit ||
			(!hit && !strings.Contains(s.text(), want)) || strings.Contains(s.text(), "CANARY") || strings.Contains(s.text(), "sub_b") {
			t.Fatalf("want %s, code=%d full=%d expected=%d", want, code, len(calls), full)
		}
		info, err := os.Lstat(cache)
		if record && (err != nil || info.Mode() != 0600 || info.Size() != 64) || !record && !os.IsNotExist(err) {
			t.Fatalf("%s: incorrect precheck record state", want)
		}
		b.gen = e.GenerationOut
	}
	apply := func() {
		t.Helper()
		e, _ := b.engine(true)
		defer e.Close()
		if code := e.Apply(ctx); code != ExitOK {
			t.Fatalf("apply failed: %d", code)
		}
	}
	// Cold start, then the mock runtime fills every provider slot.
	sync("", "precheck_miss=", false)
	apply()
	raw, err := os.ReadFile(b.liveCfg)
	if err != nil || len(subscriptionSources(raw)) != 2 {
		t.Fatal("missing compiled subscriptions")
	}
	put := func(path, data string) {
		t.Helper()
		if os.MkdirAll(filepath.Dir(path), 0700) != nil || platform.WritePrivateFile(path, []byte(data)) != nil {
			t.Fatal("fixture write failed")
		}
	}
	var rule string
	for _, p := range providerPath().FindAllSubmatch(raw, -1) {
		name := string(p[1])
		if strings.HasPrefix(name, "rule_provider/") {
			rule = filepath.Base(name)
		}
		put(filepath.Join(b.oc, name), "content")
	}
	if rule == "" {
		t.Fatal("no compiled rules")
	}
	t.Setenv("CHECK_RULE", rule)
	sync("both", "precheck_miss=no_record", true)
	apply()
	before, _ := os.Stat(cache)
	sync("both", "hit", true)
	if after, err := os.Stat(cache); err != nil || !os.SameFile(before, after) || !after.ModTime().Equal(before.ModTime()) {
		t.Fatal("reuse renewed the record")
	}
	proxy := pp(b.box, "sub_a.yaml")
	put(proxy, "changed")
	sync("both", "precheck_miss=inputs_changed", true)
	sync("both", "hit", true)
	if os.Remove(proxy) != nil {
		t.Fatal("missing subscription setup")
	}
	sync("", "precheck_miss=proxy_missing", false)
	sync("", "precheck_miss=proxy_missing", false)
	put(proxy, "")
	sync("", "precheck_miss=proxy_empty", false)
	if os.Remove(proxy) != nil || os.Symlink(pp(b.box, "sub_b.yaml"), proxy) != nil {
		t.Fatal("link setup")
	}
	sync("", "precheck_miss=proxy_invalid", false)
	if os.Remove(proxy) != nil {
		t.Fatal("link cleanup")
	}
	put(proxy, "changed")
	sync("mutate", "precheck_skip=private_inputs", false)
	sync("both", "precheck_miss=no_record", true)
	setSource("ROTATED_CANARY")
	sync("rotated", "precheck_skip=private_inputs", false)
	sync("fail", "precheck_miss=no_record", false)
}
