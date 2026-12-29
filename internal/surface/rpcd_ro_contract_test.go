// SPDX-License-Identifier: GPL-3.0-or-later

package surface

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/nbsean/HomeNet/internal/intent"
	"github.com/nbsean/HomeNet/internal/nezha"
	"github.com/nbsean/HomeNet/internal/vault"
)

func TestContractScalarAndCapabilities(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join("..", "..", "contracts", "capabilities.schema.json"))
	if err != nil {
		t.Fatal(err)
	}
	var schema struct {
		Properties map[string]struct{ Type string }
	}
	if err := json.Unmarshal(raw, &schema); err != nil {
		t.Fatal(err)
	}
	want := map[string]any{}
	for name, field := range schema.Properties {
		if field.Type == "boolean" {
			want[name] = true
		}
	}
	for name, protocols := range map[string][]string{
		"ca_fingerprint_protocols": vault.CAPinProtocols(),
		"vps_protocols":            nezha.DeployProtocols(),
	} {
		if schema.Properties[name].Type != "array" || len(protocols) == 0 {
			t.Fatalf("invalid protocol capability %s", name)
		}
		values := make([]any, len(protocols))
		for i, protocol := range protocols {
			values[i] = protocol
		}
		want[name] = values
	}
	// Keep an independent wire check for removed features, protocol order and spelling.
	if got := fmt.Sprintf("%x", sha256.Sum256(statusCapabilities())); got != "a55b36fd8ce010f758ce18cdea34778fc6328091b8313226c9a46260b019a6c1" {
		t.Fatalf("review status capabilities change: %s", got)
	}
	var st map[string]any
	if err := json.Unmarshal(statusCapabilities(), &st); err != nil || !reflect.DeepEqual(st, want) {
		t.Fatalf("status.capabilities %s", statusCapabilities())
	}
	var ig, base map[string]any
	if err := json.Unmarshal(intentCapabilities(), &ig); err != nil {
		t.Fatalf("intent_get.capabilities not JSON: %v", err)
	}
	json.Unmarshal(intent.Capabilities(), &base)
	for k, v := range want {
		if !reflect.DeepEqual(ig[k], v) {
			t.Fatalf("intent_get.capabilities.%s = %v", k, ig[k])
		}
		delete(ig, k)
	}
	if !reflect.DeepEqual(ig, base) {
		t.Fatal("intent_get.capabilities lost or changed a v2 key")
	}
	out := map[string]any{}
	addContract(out, statusCapabilities())
	if out["contract"] != 4 || out["contract_max"] != 4 || len(out) != 3 {
		t.Fatalf("contract keys %v", out)
	}
	cfgEnv(t)
	g := runIntentGet(nil)
	if g["contract"] != 4 || g["contract_max"] != 4 {
		t.Fatalf("intent_get contract %v / %v", g["contract"], g["contract_max"])
	}
}
