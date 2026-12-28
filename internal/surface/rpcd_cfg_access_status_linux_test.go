//go:build linux

// SPDX-License-Identifier: GPL-3.0-or-later
package surface

import (
	"maps"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// The subprocess sees only this synthetic CLI. Even the missing-command
// case cannot consult an installed Tailscale or a real daemon.
func TestAccessStatusReadOnly(t *testing.T) {
	b := newCfgBox(t)
	for _, dir := range []string{b.etc, b.run} {
		if err := os.MkdirAll(dir, 0700); err != nil {
			t.Fatal(err)
		}
	}
	h := accessHost{etc: b.etc, tmp: b.run}
	for file, body := range map[string]string{
		h.pending(): strings.Repeat("a", 64),
		h.path():    "CANARY-pending-package",
		h.handle():  "t-20261128T010203Z-aaaaaaaa",
	} {
		if err := os.WriteFile(file, []byte(body), 0600); err != nil {
			t.Fatal(err)
		}
	}
	before := snapshotTree(t, b.root)
	bin := t.TempDir()
	trace := filepath.Join(bin, "trace")
	b.env = append(b.env, "PATH="+bin, "TRACE="+trace)
	const method = "access_status"
	if got := b.ok(method, map[string]any{}); got["state"] != "missing" {
		t.Fatal("absent local tool should not trigger an install")
	}
	const stub = `#!/bin/sh
printf '%s\n' "$*" >> "$TRACE"
printf 'CANARY stderr\n' >&2
case "$*" in
  'status --json --peers=false') printf '%s\n' "$STATUS_JSON"; exit "$STATUS_RC" ;;
  'debug prefs') printf '%s\n' "$PREFS_JSON"; exit "$PREFS_RC" ;;
  *) exit 99 ;;
esac
`
	if err := os.WriteFile(filepath.Join(bin, "tailscale"), []byte(stub), 0700); err != nil {
		t.Fatal(err)
	}
	for _, in := range []string{`{"request":{"action":"install"}}`, `{"action":"status"}`, `{"ubus_rpc_session":1}`} {
		b.fail(method, in, codeInvalidParam)
	}
	if _, err := os.Stat(trace); !os.IsNotExist(err) {
		t.Fatal("invalid request executed a command")
	}
	const (
		approved = `{"BackendState":"Running","Self":{"Online":true,"ExitNodeOption":true,"ID":"CANARY"},"Peer":{"CANARY":{}}}`
		waiting  = `{"BackendState":"Running","Self":{"Online":true,"ExitNodeOption":false}}`
		partial  = `{"BackendState":"Running","Self":{"Online":true}}`
		both     = `{"AdvertiseRoutes":["0.0.0.0/0","::/0","198.51.100.0/24"],"ExitNodeID":"CANARY"}`
		neither  = `{"AdvertiseRoutes":[]}`
	)
	schemas := loadContracts(t)
	for _, tc := range []struct {
		name, status, prefs, state string
		advertised, approved       any
	}{
		{"approved", approved, both, "running", true, true},
		{"pending", waiting, both, "running", true, false},
		{"no flag", partial, both, "running", true, nil},
		{"unpublished", waiting, neither, "running", false, nil},
		{"inconsistent", approved, neither, "running", nil, nil},
		{"single stack", approved, `{"AdvertiseRoutes":["::/0"]}`, "running", nil, nil},
		{"missing routes", approved, `{}`, "running", nil, nil},
		{"null routes", approved, `{"AdvertiseRoutes":null}`, "running", nil, nil},
		{"invalid route", approved, `{"AdvertiseRoutes":["0.0.0.0/0","::/0","CANARY"]}`, "running", nil, nil},
		{"failed prefs", approved, both, "unknown", nil, nil},
		{"failed status", approved, "", "unknown", nil, nil},
		{"no online flag", `{"BackendState":"Running","Self":{"ExitNodeOption":true}}`, "", "unknown", nil, nil},
		{"offline", `{"BackendState":"Running","Self":{"Online":false,"ExitNodeOption":true}}`, "", "offline", nil, nil},
		{"login", `{"BackendState":"NeedsLogin"}`, "", "login", nil, nil},
		{"stopped", `{"BackendState":"Stopped"}`, "", "stopped", nil, nil},
		{"malformed", "CANARY", "", "unknown", nil, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if err := os.WriteFile(trace, nil, 0600); err != nil {
				t.Fatal(err)
			}
			statusRC, prefsRC := "0", "0"
			if tc.name == "failed status" {
				statusRC = "1"
			}
			if tc.name == "failed prefs" {
				prefsRC = "1"
			}
			rpc := *b.rpcBox
			rpc.t = t
			rpc.env = append(rpc.env, "STATUS_JSON="+tc.status, "PREFS_JSON="+tc.prefs, "STATUS_RC="+statusRC, "PREFS_RC="+prefsRC)
			box := cfgBox{rpcBox: &rpc, etc: b.etc}
			m := box.ok(method, map[string]any{"ubus_rpc_session": "CANARY"})
			checkEnvelope(t, schemas, method, m)
			at, _ := m["observed_at"].(string)
			if _, err := time.Parse("2006-01-02T15:04:05Z", at); err != nil {
				t.Fatal("missing UTC observation time")
			}
			delete(m, "envelope")
			want := map[string]any{"ok": true, "method": method, "source": "tailscale_local", "observed_at": at, "state": tc.state}
			if tc.advertised != nil {
				want["advertised"] = tc.advertised
			}
			if tc.approved != nil {
				want["approved"] = tc.approved
			}
			if !maps.Equal(m, want) {
				t.Fatal("status fields, redaction or evidence differ")
			}
			calls := "status --json --peers=false\n"
			if tc.prefs != "" {
				calls += "debug prefs\n"
			}
			if readFileStr(trace) != calls {
				t.Fatal("unexpected local call sequence")
			}
		})
	}
	if !maps.Equal(before, snapshotTree(t, b.root)) {
		t.Fatal("status read modified the install markers, package, configuration or task files")
	}
}
