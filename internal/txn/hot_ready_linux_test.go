//go:build linux

// SPDX-License-Identifier: GPL-3.0-or-later

package txn

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/nbsean/HomeNet/internal/compiler"
	"github.com/nbsean/HomeNet/internal/platform"
	"github.com/nbsean/HomeNet/internal/runtime"
	"github.com/nbsean/HomeNet/internal/vault"
)

func TestHotDedicatedReadiness(t *testing.T) {
	const pool = "🛡️ 自建-main"
	raw := []byte("proxy-groups:\n  - name: Exit-hard\n    type: fallback\n    proxies: [REJECT, \"" + pool + "\"]\n")
	bindings := make(map[string][]string)
	_, groups, _ := (*compiler.FrozenProjections)(nil).RecoveryBindings(raw, bindings)
	if len(groups) != 1 || groups[0] != "Exit-hard" {
		t.Fatal(groups)
	}
	now := time.Now().UTC()
	proof := runtime.MeasuredDelay(`{"delay":7}`, now.Add(-time.Second), now)
	proofs := map[string]runtime.DelayProof{pool: proof, "other": proof}
	good := `{"proxies":{"Exit-hard":{"now":"` + pool + `","type":"Fallback","all":["REJECT","other","` + pool + `"]},"` + pool + `":{"extra":{"` + compiler.RecoveryProbeURL + `":{"alive":true,"history":[{"delay":7,"time":"` + now.Format(time.RFC3339Nano) + `"}]}}}}}` + "\n200"
	for _, tc := range []struct{ from, to string }{
		{"", ""}, {"200", "503"}, {"true", "false"}, {"delay\":7", "delay\":8"}, {now.Format(time.RFC3339Nano), now.Add(-time.Minute).Format(time.RFC3339Nano)},
		{"Fallback", "Selector"}, {"\"now\":\"" + pool + "\"", "\"now\":\"REJECT\""}, {"\"now\":\"" + pool + "\"", "\"now\":\"DIRECT\""}, {pool, "other"},
		{compiler.RecoveryProbeURL, "https://unrelated.invalid"},
	} {
		e := Engine{Ctl: func(method, path, data string) string {
			if method != "GET" || path != "/proxies" || data != "" {
				t.Fatal("unexpected call")
			}
			return strings.ReplaceAll(good, tc.from, tc.to)
		}}
		if e.hotGroups(t.Context(), "", groups, bindings, proofs) != (tc.from == "") {
			t.Fatal(tc)
		}
	}
}

// A definitive reload error may be reverted once. An ambiguous response
// or a new process at the same PID may not receive a second command.
func TestHotUnresolvedKeepsPending(t *testing.T) {
	for _, when := range []string{"no-reply", "pid-reuse", "path", "before-commit"} {
		t.Run(when, func(t *testing.T) {
			b, gen, run := hotBox(t)
			old := initCalls(b)
			c := &ctlRec{putOK: true, revOK: true, ver: "200"}
			e, log := hotEngine(b, run, c)
			defer e.Close()
			e.GenerationID = gen
			changed := false
			e.Ctl = func(method, path, data string) string {
				result := c.call(method, path, data)
				if when == "no-reply" && method == "PUT" {
					return ""
				}
				if when == "before-commit" && path == "/providers/proxies" {
					changed = true
				}
				return result
			}
			sample := e.SettleSample
			e.SettleSample = func(ctx context.Context) (runtime.CoreIdentity, string) {
				id, tok := sample(ctx)
				if c.puts > 0 {
					if when == "pid-reuse" || changed {
						id.Ticks = "2"
					}
					if when == "path" {
						id.Cfg = run + ".replaced"
					}
				}
				return id, tok
			}
			if code := e.Apply(t.Context()); code != ExitRestoreF || c.puts != 1 || e.RecoveryReason != ReasonHotRevertFailed || !e.hasMarker("pending") || initCalls(b) != old {
				t.Fatal(code, c.puts, log.text())
			}
			m, err := compiler.Applied(e.v4Staging())
			if err != nil || m.GenerationID == gen {
				t.Fatal("published unresolved reload")
			}
		})
	}
}

func TestHotReadinessCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	e := Engine{Ctl: func(string, string, string) string { t.Fatal("controller called"); return "" }}
	if e.hotSettled(ctx, &hotState{ticks: "1"}, true) {
		t.Fatal("settled after cancellation")
	}
}

func TestIdenticalHotCheckpoints(t *testing.T) {
	b, _, run := hotBox(t)
	for _, lost := range []bool{false, true} {
		writeV4(t, b.etc, v4Doc(true), 3)
		gen := b.sync(t)
		c := &ctlRec{putOK: true, revOK: true, ver: "200"}
		e, log := hotEngine(b, run, c)
		e.GenerationID = gen
		before := e.snapshotsNewestFirst()
		last := markerRef(e.backup("last"))
		e.Ctl = func(m, p, d string) string {
			r := c.call(m, p, d)
			if m == "PUT" {
				if strings.Contains(d, ".homenet-new") || !e.hasMarker("pending") {
					t.Fatal("unprotected identical reload")
				}
				if lost {
					return ""
				}
			}
			return r
		}
		code := e.Apply(t.Context())
		e.Close()
		if c.puts != 1 || markerRef(e.backup("last")) != last {
			t.Fatal("changed previous rollback target")
		}
		if !lost {
			if code != ExitOK || e.hasMarker("pending") || len(e.snapshotsNewestFirst()) != len(before) {
				t.Fatal("consumed a snapshot slot", code, log.text())
			}
		} else {
			ref := markerRef(e.backup("pending"))
			if code != ExitRestoreF || ref == last || !e.verifyArchive(e.backup(ref)) {
				t.Fatal("missing current recovery target", code, log.text())
			}
		}
	}
}

func TestHotLostReplyProtectsCaches(t *testing.T) {
	b, _, run := hotBox(t)
	old := initCalls(b)
	st, err := vault.Load(b.etc)
	if err != nil || st.Put("sub_url", vault.Cred{Type: vault.TypeURL, Value: "https://sub.example.net/new"}, "2026-01-02T00:00:00Z") != nil || vault.Save(b.etc, st) != nil {
		t.Fatal("source fixture")
	}
	gen := b.sync(t)
	c := &ctlRec{putOK: true, revOK: true, ver: "200"}
	e, log := hotEngine(b, run, c)
	e.GenerationID = gen
	live := pp(b.box, "sub_a.yaml")
	var rule string
	source, _ := os.ReadFile(b.v4Target())
	for _, match := range providerPath().FindAllSubmatch(source, -1) {
		name := filepath.Base(string(match[1]))
		if compiler.ManagedRuleURL(name) != "" {
			rule = filepath.Join(e.Env.RuleDir, name)
			break
		}
	}
	if rule == "" {
		t.Fatal("no managed file in fixture")
	}
	for _, path := range []string{live, rule} {
		if os.MkdirAll(filepath.Dir(path), 0700) != nil || platform.WritePrivateFile(path, []byte("old")) != nil {
			t.Fatal("cache fixture")
		}
	}
	e.Ctl = func(m, p, d string) string {
		r := c.call(m, p, d)
		if m == "PUT" {
			if os.Remove(rule) != nil || platform.WritePrivateFile(live, []byte("candidate")) != nil {
				t.Fatal("reload fixture")
			}
			return ""
		}
		return r
	}
	code := e.Apply(t.Context())
	e.Close()
	park := e.lkgFile("sub_a", e.oldSubs["sub_a"]) + ".park"
	if code != ExitRestoreF || c.puts != 1 || initCalls(b) != old || !e.hasMarker("pending") ||
		!platform.MatchesPrivateFile(rule, []byte("old")) || !platform.MatchesPrivateFile(park, []byte("old")) ||
		!platform.MatchesPrivateFile(live, []byte("candidate")) {
		t.Fatal("lost rollback evidence", code, c.puts, nonEmptyFile(rule), nonEmptyFile(park), nonEmptyFile(live), log.text())
	}
	r, out := b.engine(true)
	defer r.Close()
	if r.Rollback(t.Context(), "") != ExitOK || !platform.MatchesPrivateFile(live, []byte("old")) || r.hasMarker("pending") {
		t.Fatal("explicit recovery failed", out.text())
	}
}
