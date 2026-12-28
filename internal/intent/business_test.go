// SPDX-License-Identifier: GPL-3.0-or-later

package intent

import (
	"bytes"
	"encoding/json"
	"os"
	"strings"
	"testing"

	"github.com/nbsean/HomeNet/internal/vault"
)

// All domains and references are synthetic. The first binding remains a
// declaration even when the dedicated or empty preset is selected.
const businessSample = `{
 "preset":"balanced",
 "rules":[
  {"id":"home","owner":"chat","kind":"builtin","domain":"Chat.Example.","match":"suffix","enabled":true,"exit":"PROXY","dedicated_exit":"pool:p1","dns":"follow"},
  {"id":"pay","owner":"shop","name":"支付（试点）","kind":"personal","template":"payment","confirmed":true,"domain":"Pay.Example.","match":"exact","enabled":true,"strict":true,"exit":"pool:p2","dns":"pool:p2"},
  {"id":"voice","owner":"chat","kind":"personal","template":"call","domain":"","match":"exact","enabled":false,"exit":"","dns":""}
 ],
 "standalone":[{"domain":"PAY.example.","exit":"DIRECT"}]
}`

func businessDocument(t *testing.T) map[string]any {
	t.Helper()
	doc := decode(t, fullDoc()).(map[string]any)
	doc["business"] = decode(t, businessSample)
	return doc
}

func TestBusinessDefaultOnlyWhenAbsent(t *testing.T) {
	doc := decode(t, fullDoc()).(map[string]any)
	got := Validate(doc, refs)
	if len(got.Errors) != 0 {
		t.Fatal(got.Errors)
	}
	b := sec(got.Doc, "business")
	rules, ok := b["rules"].([]any)
	if !ok || rules == nil || len(rules) != 0 || b["preset"] != "balanced" || len(b) != 2 {
		t.Fatalf("unexpected default %v", b)
	}
	b["preset"] = "blank"
	wire, err := Encode(doc, 7)
	if err != nil {
		t.Fatal(err)
	}
	stored := decode(t, string(wire)).(map[string]any)
	if _, changed := doc["business"]; changed || sec(stored, "business")["preset"] != "balanced" {
		t.Fatal("default shared or caller mutated")
	}
	for _, raw := range []string{
		`null`, `[]`, `{}`, `{"preset":"balanced"}`, `{"preset":"unknown","rules":[]}`,
		`{"preset":"blank","rules":null}`, `{"preset":"balanced","Rules":[]}`,
		`{"preset":"balanced","rules":[],"approved":true}`,
	} {
		doc["business"] = decode(t, raw)
		if r := Validate(doc, refs); r.Doc != nil || len(r.Errors) == 0 {
			t.Errorf("invalid business accepted %s", raw)
		}
	}
}

func TestBusinessDeclarationsRoundTrip(t *testing.T) {
	for _, preset := range []string{"balanced", "dedicated", "blank"} {
		t.Run(preset, func(t *testing.T) {
			doc := businessDocument(t)
			b := sec(doc, "business")
			b["preset"] = preset
			res := Validate(doc, refs)
			if len(res.Errors) != 0 {
				t.Fatal(res.Errors)
			}
			item(b, "rules", 0)["exit"] = "REJECT"
			dir := t.TempDir()
			if err := Save(dir, res.Doc, 2); err != nil {
				t.Fatal(err)
			}
			cur, err := Load(dir, refs)
			if err != nil || !cur.Valid || cur.Revision != 2 {
				t.Fatalf("load: %v %v", err, cur.Errors)
			}
			stored := sec(cur.Doc, "business")
			home, pay, call := item(stored, "rules", 0), item(stored, "rules", 1), item(stored, "rules", 2)
			if stored["preset"] != preset || home["domain"] != "chat.example" || home["exit"] != "PROXY" ||
				home["dedicated_exit"] != "pool:p1" || pay["name"] != "支付（试点）" || pay["strict"] != true ||
				pay["dns"] != "pool:p2" || pay["fallback"] != "REJECT" || call["enabled"] != false ||
				item(stored, "standalone", 0)["domain"] != "pay.example" || item(stored, "standalone", 0)["exit"] != "DIRECT" {
				t.Fatalf("declarations lost or projected %v", stored)
			}
			raw, err := os.ReadFile(Path(dir))
			next, encErr := Encode(cur.Doc, 2)
			if err != nil || encErr != nil || !bytes.Equal(raw, next) {
				t.Fatalf("unstable encoding: %v %v", err, encErr)
			}
		})
	}
}

func TestBusinessInvalidEditsNeverReachDisk(t *testing.T) {
	dir := t.TempDir()
	if err := Save(dir, businessDocument(t), 1); err != nil {
		t.Fatal(err)
	}
	original, err := os.ReadFile(Path(dir))
	if err != nil {
		t.Fatal(err)
	}
	for name, change := range map[string]func(map[string]any){
		"unrecognized authorization":  func(b map[string]any) { item(b, "rules", 1)["approved"] = true },
		"unrecognized field":          func(b map[string]any) { item(b, "standalone", 0)["CANARY-unknown"] = true },
		"unconfirmed template":        func(b map[string]any) { item(b, "rules", 1)["confirmed"] = false },
		"enabled empty call":          func(b map[string]any) { item(b, "rules", 2)["enabled"] = true },
		"independent reject":          func(b map[string]any) { item(b, "rules", 0)["dns"] = "REJECT" },
		"standalone reject":           func(b map[string]any) { item(b, "standalone", 0)["exit"] = "REJECT" },
		"standalone unknown":          func(b map[string]any) { item(b, "standalone", 0)["domain"] = "unknown.example" },
		"missing inactive preset":     func(b map[string]any) { item(b, "rules", 0)["dedicated_exit"] = "pool:gone" },
		"strict widened":              func(b map[string]any) { item(b, "rules", 1)["exit"] = "pool:p1" },
		"all excluded":                func(b map[string]any) { item(b, "rules", 0)["exclude"] = []any{"CHAT.example"} },
		"unrepresentable hole":        func(b map[string]any) { item(b, "rules", 0)["exclude"] = []any{"child.chat.example"} },
		"credential in inactive name": func(b map[string]any) { item(b, "rules", 2)["name"] = "https://CANARY.example" },
	} {
		t.Run(name, func(t *testing.T) {
			doc := businessDocument(t)
			change(sec(doc, "business"))
			result := Validate(doc, refs)
			if name == "unrepresentable hole" {
				wantErr(t, result, "business.rules.exclude", vault.CodeConflict)
			}
			if result.Doc != nil || len(result.Errors) == 0 || !strings.HasPrefix(result.Errors[0].Path, "business") {
				t.Fatalf("invalid declaration accepted: %v", result.Errors)
			}
			if buf, _ := json.Marshal(result.Errors); bytes.Contains(buf, []byte("CANARY")) {
				t.Fatal("unsafe error material")
			}
			if err := Save(dir, doc, 2); err == nil {
				t.Fatal("invalid direct write")
			}
			after, err := os.ReadFile(Path(dir))
			if err != nil || !bytes.Equal(after, original) {
				t.Fatal("failed edit changed file")
			}
		})
	}
}

func TestBusinessExceptionOwnerAndSource(t *testing.T) {
	doc := businessDocument(t)
	b := sec(doc, "business")
	b["rules"] = append(b["rules"].([]any), decode(t, `{"id":"ads","owner":"main","kind":"ad","domain":"ad.chat.example","match":"exact","enabled":true,"exit":"REJECT","dns":"follow"}`))
	b["exceptions"] = decode(t, `[{"source":"ads","owner":"home","kind":"ads","domain":"Ad.Chat.Example."}]`)
	r := Validate(doc, refs)
	if len(r.Errors) != 0 || item(sec(r.Doc, "business"), "exceptions", 0)["domain"] != "ad.chat.example" {
		t.Fatalf("scoped exception lost: %v", r.Errors)
	}
	item(b, "exceptions", 0)["owner"] = "pay"
	wantErr(t, Validate(doc, refs), "business.exceptions", vault.CodeConflict)
}

func TestBusinessSelfHostedAndDisabledReferences(t *testing.T) {
	doc := decode(t, selfHostedDoc).(map[string]any)
	doc["business"] = decode(t, `{"preset":"blank","rules":[
		{"id":"home","owner":"main","kind":"personal","domain":"home.example","match":"exact","enabled":true,"exit":"pool:p1","strict":true,"dns":"follow"},
		{"id":"files","owner":"main","kind":"download","domain":"files.example","match":"suffix","enabled":false,"exit":"pool:gone","dns":"follow"}
	]}`)
	r := Validate(doc, refs)
	if len(r.Errors) != 0 {
		t.Fatalf("valid local landing or inactive binding refused: %v", r.Errors)
	}
	files := item(sec(r.Doc, "business"), "rules", 1)
	files["enabled"] = true
	wantErr(t, Validate(r.Doc, refs), "business.rules", vault.CodeRefMissing)
	files["exit"] = "pool:p1"
	if checked := Validate(r.Doc, refs); len(checked.Errors) != 0 {
		t.Fatalf("rebound download refused: %v", checked.Errors)
	}
}

func TestBusinessAfterResourceValidation(t *testing.T) {
	doc := businessDocument(t)
	sec(sec(doc, "sensitive"), "ai")["pools"] = []any{}
	pay := item(sec(doc, "business"), "rules", 1)
	pay["exit"], pay["dns"] = "AI", "follow"
	delete(sec(doc, "business"), "standalone")
	if r := Validate(doc, refs); len(r.Errors) != 0 {
		t.Fatalf("empty sensitive pool must be able to reject: %v", r.Errors)
	}
	pay["dns"] = "AI"
	wantErr(t, Validate(doc, refs), "business", vault.CodeConflict)
	item(doc, "self_pools", 0)["members"] = []any{"gone"}
	r := Validate(doc, refs)
	if len(r.Errors) == 0 || r.Doc != nil {
		t.Fatal("invalid resource graph accepted")
	}
	for _, e := range r.Errors {
		if strings.HasPrefix(e.Path, "business") {
			t.Fatalf("derived diagnostics against a partial graph %v", r.Errors)
		}
	}
}

func TestPersonalGroupRegistration(t *testing.T) {
	doc := businessDocument(t)
	cfg := sec(doc, "business")
	group := map[string]any{"id": "shop", "name": "支付 (Gift)", "icon": "wallet", "exit": "pool:p2"}
	cfg["groups"] = []any{group}
	pay := item(cfg, "rules", 1)
	pay["inherit"] = true
	dir := t.TempDir()
	if err := Save(dir, doc, 1); err != nil {
		t.Fatal(err)
	}
	saved, err := Load(dir, refs)
	if err != nil || !saved.Valid {
		t.Fatal(err, saved.Errors)
	}
	stored := sec(saved.Doc, "business")
	if item(stored, "rules", 1)["inherit"] != true || item(stored, "standalone", 0)["exit"] != "DIRECT" {
		t.Fatal("lost inheritance or exact DNS")
	}
	for k, v := range group {
		if item(stored, "groups", 0)[k] != v {
			t.Fatal("lost group field", k)
		}
	}
	for _, tc := range []struct {
		obj   map[string]any
		key   string
		value any
	}{
		{group, "name", nil}, {group, "name", "https://CANARY.example"},
		{group, "id", ""}, {group, "exit", "DIRECT"}, {group, "icon", "other"},
		{group, "Icon", "game"}, {group, "inherit", true}, {group, "approved", true},
		{pay, "inherit", 1}, {pay, "inherit", nil}, {pay, "owner", "missing"},
		{item(cfg, "rules", 0), "inherit", true}, {item(cfg, "rules", 0), "inherit", false},
		{cfg, "groups", nil}, {cfg, "groups", []any{}}, {cfg, "groups", []any{group, group}},
	} {
		old, had := tc.obj[tc.key]
		tc.obj[tc.key] = tc.value
		if err := Save(dir, doc, 2); err == nil {
			t.Fatal("unexpected write", tc.key)
		}
		if had {
			tc.obj[tc.key] = old
		} else {
			delete(tc.obj, tc.key)
		}
	}
	pay["enabled"] = false
	if err := Save(dir, doc, 2); err == nil {
		t.Fatal("disabled last owner left an orphan DNS rule")
	}
	if cur, err := Load(dir, refs); err != nil || !cur.Valid || cur.SHA256 != saved.SHA256 {
		t.Fatal("failed edit changed saved settings")
	}
	delete(cfg, "standalone")
	if err := Save(dir, doc, 2); err != nil {
		t.Fatal("resolved edit rejected", err)
	}
}
