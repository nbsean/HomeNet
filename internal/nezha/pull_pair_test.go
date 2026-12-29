// SPDX-License-Identifier: GPL-3.0-or-later
package nezha

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/nbsean/HomeNet/internal/platform"
)

func TestBulkPairVisibilityAndIdentity(t *testing.T) {
	for _, tc := range []string{"ok", "scope", "single", "unlisted", "offline", "denied", "first401", "second401", "swap", "short", "transport",
		"tool", "bad-status", "status-hash", "export-hash", "both-missing", "missing-export-bad-status", "legacy", "lost-status"} {
		t.Run(tc, func(t *testing.T) {
			p := goodPanel(t)
			p.whoami["server_ids"] = []int{7}
			if tc != "scope" {
				p.whoami["scopes"] = []string{scopeInventory, scopeRead, scopeWrite}
			}
			p.servers = p.servers[:1]
			switch tc {
			case "offline":
				p.servers[0]["online"] = false
			case "unlisted":
				p.servers = nil
			case "denied":
				p.fail = map[string]func(int) platform.RPCReply{"server.list": toolErr}
			}
			count := 0
			s := PullSpec{Etc: t.TempDir(), URL: testURL, Token: testTok, Whitelist: []int{7, 8}, Call: p.call}
			if tc == "single" {
				s.Whitelist = []int{7}
			}
			first := pull(t, s.Etc, goodPanel(t), 7)
			old, _ := first.State.Find(7)
			if tc == "lost-status" {
				first.State.VPS[0].Nodes = &NodesStatus{Version: 2, GeneratedAt: "old"}
				if err := saveState(s.Etc, first.State); err != nil {
					t.Fatal(err)
				}
			}
			p.files[7] = exportDoc(t, 7, nodeFields("changed"))
			s.ReadPair = func(ctx context.Context, url, tok string, bodies [2][]byte) (out [2]platform.RPCReply, err error) {
				count++
				if url != testURL+"/mcp" || tok != testTok || len(p.calls) != 2 || p.calls[0] != "meta.whoami:" || p.calls[1] != "server.list:" {
					t.Fatal("visibility, origin or credential")
				}
				for i, body := range bodies {
					var req pairTestRequest
					if json.Unmarshal(body, &req) != nil || req.ID != 3+i || req.Params.Name != "fs.read" || req.Params.Args.Path != [2]string{ExportPath, StatusPath}[i] ||
						req.Params.Args.Length != [2]int{MaxExportBytes + 1, maxStatusBytes + 1}[i] || !strings.Contains(string(body), `"server_id":7`) {
						t.Fatal("unexpected read")
					}
					out[i] = pairTestFile(req.ID, [2]string{string(p.files[7]), goodStatus}[i], "")
				}
				switch tc {
				case "first401":
					out[0].HTTPCode = 401
				case "second401":
					out[1].HTTPCode = 401
				case "swap":
					out[1], out[0] = out[0], out[1]
				case "short":
					out[1].Body = []byte("{")
				case "transport":
					err = platform.ErrCurlFailed
				case "tool":
					out[1] = toolErr(4)
				case "bad-status":
					out[1] = pairTestFile(4, "{}", "")
				case "status-hash":
					out[1] = pairTestFile(4, goodStatus, "invalid")
				case "export-hash":
					out[0] = pairTestFile(3, string(p.files[7]), "invalid")
				case "both-missing":
					out[0], out[1] = notFound(3), notFound(4)
				case "missing-export-bad-status":
					out[0], out[1] = notFound(3), pairTestFile(4, "{", "")
				case "legacy", "lost-status":
					out[1] = notFound(4)
				}
				return
			}
			v, _ := Pull(t.Context(), s).State.Find(7)
			switch tc {
			case "scope", "single", "unlisted", "offline", "denied":
				if count != 0 {
					t.Fatal("pair used before eligibility")
				}
			case "ok":
				if count != 1 || !v.ExportFresh || v.Nodes == nil {
					t.Fatal(count, v.Reason)
				}
			case "legacy":
				if count != 1 || !v.ExportFresh || v.Nodes != nil || v.Export.Digest == old.Export.Digest {
					t.Fatal("legacy export without status not handled")
				}
			default:
				if tc == "lost-status" && (v.Nodes == nil || v.Nodes.GeneratedAt != "old") {
					t.Fatal("existing status lost")
				}
				if count != 1 || v.ExportFresh || v.Export == nil || v.Export.Digest != old.Export.Digest || len(p.calls) != 2 {
					t.Fatal("partial pair accepted or retried")
				}
			}
		})
	}
}
