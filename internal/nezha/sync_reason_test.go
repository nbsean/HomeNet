// SPDX-License-Identifier: GPL-3.0-or-later
package nezha

import (
	"bytes"
	"context"
	"encoding/json"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/nbsean/HomeNet/internal/platform"
)

func TestDailyScopes(t *testing.T) {
	minimal := []string{scopeRead, scopeInventory, scopeWrite}
	for _, s := range []string{"", "nezha:server:exec", "nezha:server:delete", "nezha:*:read", "*:read", "nezha:other:write", "nezha:server:*", "other", "admin"} {
		w := whoami{Scopes: append(slices.Clone(minimal), s), ServerIDs: []int{7}}
		if s == "admin" {
			w.Scopes = minimal
			w.IsAdmin = true
		}
		if !slices.Equal(scopeWarnings(w, []int{7}, true), []Warning{{Code: WarnScopeExcessive}}) {
			t.Errorf("not excessive for %q", s)
		}
	}
	for _, tc := range []struct {
		scopes []string
		files  bool
		code   string
	}{
		{minimal, true, WarnFileWrite}, {minimal, false, WarnScopeExcessive}, {nil, true, WarnScopeUnknown},
		{[]string{scopeWrite}, true, WarnScopeExcessive}, {minimal[:2], true, ""},
	} {
		got := scopeWarnings(whoami{Scopes: tc.scopes, ServerIDs: []int{7}}, []int{7}, tc.files)
		if tc.code == "" && len(got) != 0 || tc.code != "" && !slices.Equal(got, []Warning{{Code: tc.code}}) {
			t.Errorf("want %s, got %v", tc.code, got)
		}
	}
}

func TestSyncPairReasons(t *testing.T) {
	const denied = "missing required scope: "
	for _, tc := range []struct{ export, status, stage, reason string }{
		{"", "", "", ""},
		{denied + scopeWrite, "", "export", "missing_write"},
		{denied + scopeRead, "", "export", "missing_read"},
		{"", denied + scopeWrite, "status", "missing_write"},
		{denied + scopeWrite, "agent disabled file operations", "export", "missing_write"},
		{"other", denied + scopeRead, "status", "missing_read"},
		{agentNotFound, denied + scopeWrite, "status", "missing_write"},
		{"", agentNotFound, "status", "file_missing"},
		{"", "agent disabled file operations", "status", "agent_disabled"},
		{denied + scopeWrite + " synthetic-private-value", "", "export", "tool_error"},
		{"invalid", "", "export", "invalid_data"},
		{"", "invalid", "status", "invalid_data"},
		{"", "budget", "pull", "pull_budget"},
	} {
		dir := seedLKG(t)
		p := goodPanel(t)
		var mu sync.Mutex
		calls := 0
		call := func(ctx context.Context, url, tok string, body []byte) (platform.RPCReply, error) {
			mu.Lock()
			defer mu.Unlock()
			calls++
			var q pairTestRequest
			if e := json.Unmarshal(body, &q); e != nil {
				return platform.RPCReply{}, e
			}
			if q.Params.Name == "fs.read" {
				msg := tc.export
				if q.Params.Args.Path == StatusPath {
					msg = tc.status
					if msg == "" {
						return pairTestFile(q.ID, goodStatus, ""), nil
					}
				}
				if msg == "invalid" {
					return pairTestFile(q.ID, "{}", ""), nil
				}
				if msg != "" {
					r := toolErr(q.ID)
					r.Body = bytes.ReplaceAll(r.Body, []byte("agent disabled file operations"), []byte(msg))
					return r, nil
				}
			}
			return p.call(ctx, url, tok, body)
		}
		s := DeploySpec{Req: DeployRequest{NodeAction: "list", VPSID: 7}, Pull: PullSpec{URL: testURL, Token: testTok, Etc: dir, Whitelist: []int{7}, Call: call}}
		ctx, cancel := context.WithTimeout(context.Background(), PullBudget)
		wantCalls := 4
		if tc.status == "budget" {
			cancel()
			ctx, cancel = context.WithTimeout(context.Background(), time.Second)
			wantCalls = 0
		}
		out := s.nodesFinish(ctx, &deployer{})
		cancel()
		data, _ := json.Marshal(out.Data)
		if calls != wantCalls || out.Data["router_synced"] != (tc.reason == "") || bytes.Contains(data, []byte("synthetic-private-value")) {
			t.Errorf("calls or response mismatch for %q", tc.reason)
		}
		reason, _ := out.Data["router_sync_reason"].(string)
		stage, _ := out.Data["router_sync_stage"].(string)
		if reason != tc.reason || stage != tc.stage {
			t.Errorf("got %s/%s, want %s/%s", stage, reason, tc.stage, tc.reason)
		}
		if _, r, e := ReadExport(dir, 7); e != nil || r != "" {
			t.Error("lost last valid export")
		}
	}
	for _, tc := range []struct {
		global      string
		v           VPS
		stage, want string
	}{
		{"cache_write", VPS{Reason: "fs_read_missing_write"}, "cache", "cache_write"},
		{"cache_read", VPS{}, "cache", "cache_read"},
		{"", VPS{Reason: "cache_mismatch"}, "cache", "cache_mismatch"},
		{"", VPS{Status: StatusOffline}, "inventory", "offline"},
		{"", VPS{Reason: "not_listed"}, "inventory", "not_listed"},
		{"", VPS{Reason: "server_list_missing_inventory"}, "inventory", "missing_inventory"},
		{"whoami_auth", VPS{}, "pull", "auth"},
		{"", VPS{Reason: "fs_read_disabled"}, "export", "tool_disabled"},
		{"", VPS{Reason: "fs_read_transport"}, "export", "transport"},
		{"synthetic-private-value", VPS{}, "pull", "unknown"},
	} {
		if a, b := syncFailure(tc.global, tc.v); a != tc.stage || b != tc.want {
			t.Errorf("got %s/%s, want %s/%s", a, b, tc.stage, tc.want)
		}
	}
}

func TestAmbiguousToolError(t *testing.T) {
	r := notFound(1)
	r.Body = append(r.Body, '}')
	if _, err := parseResult(r, 1); FailClass(err) != FailParse {
		t.Fatal("trailing data accepted")
	}
	for _, extra := range []string{`"isError":false,`, `"Content":[],`, `"structuredContent":{},`} {
		raw := []byte(`{` + extra + `"isError":true,"content":[{"type":"text","text":"` + agentNotFound + `"}]}`)
		if _, err := toolResult(raw, "fs.read"); FailClass(err) != FailTool {
			t.Error("ambiguous error accepted")
		}
	}
}
