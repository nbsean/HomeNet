// SPDX-License-Identifier: GPL-3.0-or-later

package txn

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/nbsean/HomeNet/internal/compiler"
	"github.com/nbsean/HomeNet/internal/intent"
	"github.com/nbsean/HomeNet/internal/vault"
)

// The original source and its hooks must remain intact if there is no
// executable to establish evidence for an otherwise adoptable node.
func TestNaiveAdoptWithoutCore(t *testing.T) {
	e, rec, req := adoptEngine(t)
	e.Env.CoreBin = filepath.Join(t.TempDir(), "missing")
	req.Input.Config = []byte(`proxies:
  - {name: HK-1, type: naive, username: user, password: pass, server: dial.invalid, port: 443}
proxy-groups:
  - {name: daily, type: fallback, proxies: [HK-1]}
  - {name: 🤖 AI专用, type: fallback, proxies: [REJECT, daily]}
  - {name: 💎 高质量IP专用, type: fallback, proxies: [REJECT, daily]}
  - {name: Proxies, type: fallback, proxies: [daily]}
  - {name: 成本优化, type: fallback, proxies: [daily, Proxies]}
rules:
  - MATCH,Proxies
`)
	req.Confirm = compiler.Adopt(req.Input).Report["confirm"].(string)
	if e.Adopt(context.Background(), req) == ExitOK || e.AdoptReason() != "naive_preflight" {
		t.Fatal(e.AdoptReason())
	}
	if len(rec.writes()) != 0 || isFile(intent.Path(e.EtcDir)) || isFile(vault.Path(e.EtcDir)) ||
		isFile(filepath.Join(e.Env.BackupDir, "adopt-last")) || !isFile(req.Overwrite) {
		t.Fatal("preflight failure has side effects")
	}
}
