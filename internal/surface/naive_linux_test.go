// SPDX-License-Identifier: GPL-3.0-or-later

package surface

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestNaiveRPCNeverEchoesCredentials(t *testing.T) {
	b := nzBox(t)
	fields := map[string]any{"protocol": "naive", "server": "CANARY.invalid", "port": "443", "username": "CANARY_USER", "password": "CANARY_PASS", "sni": "CANARY-SNI.invalid", "transport": "quic", "uot_version": "2", "backend": "sing-box"}
	b.ok("secret_set", map[string]any{"ref": "manual", "type": "node", "fields": fields})
	b.ok("secret_list", map[string]any{})
	fields["region"], fields["name"] = "JP", "n1"
	writeCachedExport(t, b.etc, 7, nzExport(t, 7, fields))
	got := b.ok("nezha_import", map[string]any{"vps_id": 7, "nodes": []any{"n1"}})
	if got["revision"] != float64(2) {
		t.Fatal("no import")
	}
	b.ok("intent_get", map[string]any{})
	b.ok("secret_list", map[string]any{})
	doc, err := os.ReadFile(filepath.Join(b.etc, "intent.json"))
	if err != nil || strings.Contains(string(doc), "CANARY") {
		t.Fatal("node parameters in intent")
	}
}
