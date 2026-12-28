// SPDX-License-Identifier: GPL-3.0-or-later

package surface

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSchema5CLIRPCStoredVersionRefusal(t *testing.T) {
	b := newCfgBox(t)
	b.seed()
	c := newCLICfg(t)
	c.env = []string{"HOMENET_ETC=" + b.etc, "SECRETS_FILE=" + c.sec}
	path := filepath.Join(b.etc, "intent.json")
	set := js(t, map[string]any{"base_revision": 0, "intent": minimalIntent()})
	batch := js(t, map[string]any{
		"initial": minimalIntent(),
		"items":   []any{map[string]any{"ref": "extra", "type": "url", "value": cfgCanaryURL}},
	})
	for name, raw := range map[string]string{
		"old": `{"schema_version":1}`, "future": `{"schema_version":6}`,
		"missing": `{}`, "null": `{"schema_version":null}`, "float": `{"schema_version":5.0}`,
		"duplicate": `{"schema_version":1,"schema\u005fversion":5}`,
	} {
		t.Run(name, func(t *testing.T) {
			if err := os.WriteFile(path, []byte(raw), 0600); err != nil {
				t.Fatal(err)
			}
			before := dirDigest(t, b.etc)
			b.fail("intent_get", `{}`, codeSchemaUnsupported)
			b.fail("intent_set", set, codeSchemaUnsupported)
			b.fail("secret_batch", batch, codeSchemaUnsupported)
			b.fail("secret_delete", `{"ref":"sub_a"}`, codeSchemaUnsupported)
			for _, args := range [][]string{{"show"}, {"validate"}, {"validate", "--file", path}} {
				out, all, rc := c.run(append([]string{"intent"}, args...)...)
				if rc != 1 || out["code"] != codeSchemaUnsupported {
					t.Fatalf("intent %v: rc=%d code=%v", args, rc, out["code"])
				}
				assertCLINoCanary(t, "intent", all)
			}
			if before != dirDigest(t, b.etc) {
				t.Fatal("a rejected request modified configuration or credentials")
			}
		})
	}
}

func TestSchema5RPCRejectsIncomingBeforeFirstCommit(t *testing.T) {
	b := newCfgBox(t)
	b.fail("service_rules", `{"plan":{"inspect":true,"rules":[]}}`, codeInvalidParam)
	doc := js(t, map[string]any{"schema_version": 5, "airports": minimalIntent()["airports"]})
	prefix := `{"items":[{"ref":"sub_a","type":"url","value":"` + cfgCanaryURL + `"}],"initial":`
	for _, field := range []string{"", `"schema_version":1`, `"schema_version":6`, `"schema_version":"5"`, `"schema_version":5e0`, `"schema_version":1,"schema_version":5`} {
		bad := strings.Replace(doc, `"schema_version":5`, field, 1)
		bad = strings.Replace(bad, ",}", "}", 1)
		code := codeSchemaUnsupported
		if strings.Count(field, "schema_version") == 2 {
			code = codeInvalidParam
		}
		b.fail("secret_batch", prefix+bad+"}", code)
		b.fail("intent_set", `{"base_revision":0,"intent":`+bad+"}", code)
		for _, leaf := range []string{"intent.json", "secrets.yaml"} {
			if _, err := os.Lstat(filepath.Join(b.etc, leaf)); !os.IsNotExist(err) {
				t.Fatalf("rejected first commit left %s", leaf)
			}
		}
	}
	ok, _, rc := b.call("secret_batch", prefix+doc+"}")
	if rc != 0 || ok["ok"] != true || ok["revision"] != float64(1) {
		t.Fatalf("blank-dir initialization failed: %v", ok["code"])
	}
	read := b.ok("intent_get", map[string]any{})
	if read["intent"].(map[string]any)["schema_version"] != float64(5) || read["capabilities"].(map[string]any)["schema_version"] != float64(1) {
		t.Fatal("intent and envelope versions were conflated")
	}
	before := dirDigest(t, b.etc)
	draft := strings.Replace(doc, `"schema_version":5`, `"schema_version":1`, 1)
	b.fail("network_review", `{"query":"review.example.org","draft":`+draft+"}", codeInvalidParam)
	if before != dirDigest(t, b.etc) {
		t.Fatal("incompatible draft changed the current configuration")
	}
}

func TestSchema5SameRevisionReplacement(t *testing.T) {
	b := newCfgBox(t)
	b.seed()
	written := b.ok("intent_set", map[string]any{"base_revision": 0, "intent": minimalIntent()})
	view := b.ok("intent_get", map[string]any{})
	first, _ := written["sha256_prefix"].(string)
	if len(first) != 12 || view["sha256_prefix"] != first {
		t.Fatal("save/read change tokens differ")
	}
	path := filepath.Join(b.etc, "intent.json")
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(path, append(raw, '\n'), 0600); err != nil {
		t.Fatal(err)
	}
	state := dirDigest(t, b.etc)
	p := map[string]any{"base_revision": 1, "intent": minimalIntent(), "base_sha256_prefix": first}
	b.fail("intent_set", js(t, p), codeConflict)
	if state != dirDigest(t, b.etc) {
		t.Fatal("stale save mutated replacement")
	}
	p["base_sha256_prefix"] = b.ok("intent_get", map[string]any{})["sha256_prefix"]
	b.ok("intent_set", p)
}
