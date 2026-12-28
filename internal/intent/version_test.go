// SPDX-License-Identifier: GPL-3.0-or-later

package intent

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/nbsean/HomeNet/internal/platform"
	"github.com/nbsean/HomeNet/internal/vault"
)

func TestSchema5ValidationAndEncoding(t *testing.T) {
	for name, value := range map[string]any{
		"missing": nil, "null": nil, "old": 1, "previous": int64(4), "future": 6,
		"zero": 0, "negative": -1, "string": "5", "bool": true, "float": 5.0,
		"decimal": json.Number("5.0"), "exponent": json.Number("5e0"),
		"leading-zero": json.Number("05"), "overflow": json.Number("9223372036854775808"),
		"array": []any{5}, "object": map[string]any{}, "case-duplicate": 5,
	} {
		t.Run(name, func(t *testing.T) {
			doc := decode(t, fullDoc()).(map[string]any)
			doc["schema_version"] = value
			if name == "missing" {
				delete(doc, "schema_version")
			}
			if name == "case-duplicate" {
				doc["Schema_Version"] = 1
			}
			got := Validate(doc, refs)
			if !got.SchemaUnsupported || len(got.Errors) != 1 || got.Errors[0].Path != "schema_version" || got.Doc != nil || len(got.Uses) != 0 {
				t.Fatalf("unexpected validation result: %v", got.Errors)
			}
			if _, err := Encode(doc, 1); err != ErrSchemaUnsupported {
				t.Fatalf("encoder silently converted a foreign document: %v", err)
			}
			dir := t.TempDir()
			if err := Save(dir, doc, 1); err != ErrSchemaUnsupported {
				t.Fatalf("save: %v", err)
			}
			if _, err := os.Lstat(Path(dir)); !os.IsNotExist(err) {
				t.Fatal("unsupported input created a file")
			}
		})
	}
}

func TestSchema5StoredBytesGuardEveryWrite(t *testing.T) {
	valid := Validate(decode(t, fullDoc()), refs).Doc
	if valid["schema_version"] != 5 {
		t.Fatal("expected a schema 5 fixture")
	}
	next, err := Encode(valid, 2)
	if err != nil {
		t.Fatal(err)
	}
	for name, raw := range map[string]string{
		"old": `{"schema_version":1}`, "future": `{"schema_version":6}`,
		"missing": `{"revision":0}`, "null": `{"schema_version":null}`,
		"decimal": `{"schema_version":5.0}`, "string": `{"schema_version":"5"}`,
		"exponent": `{"schema_version":5e0}`, "array": `[{"schema_version":5}]`,
		"duplicate":         `{"schema_version":1,"schema_version":5}`,
		"duplicate-same":    `{"schema_version":5,"schema_version":5}`,
		"escaped-duplicate": `{"schema_version":6,"schema\u005fversion":5}`,
		"invalid":           "{", "empty": "", "oversize": strings.Repeat(" ", MaxFileBytes+1),
		"trailing": `{"schema_version":5}]`, "multiple": `{"schema_version":5}{}`,
	} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			if err := os.WriteFile(Path(dir), []byte(raw), 0600); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(vault.Path(dir), []byte("original"), 0600); err != nil {
				t.Fatal(err)
			}
			before, _ := os.Stat(Path(dir))
			if doc, err := Load(dir, refs); err == nil || doc.Valid || doc.Doc != nil {
				t.Fatalf("invalid file accepted: %v", err)
			}
			if _, err := ScanRefs(dir); err == nil {
				t.Fatal("a foreign document cannot authorize vault changes")
			}
			if CheckStoredVersion(dir) == nil || Save(dir, valid, 2) == nil ||
				platform.WritePrivatePair(vault.Path(dir), []byte("changed"), Path(dir), next, CheckVersion) == nil {
				t.Fatal("write accepted")
			}
			after, err := os.Stat(Path(dir))
			got, e := os.ReadFile(Path(dir))
			v, ve := os.ReadFile(vault.Path(dir))
			files, de := os.ReadDir(dir)
			if err != nil || !os.SameFile(before, after) || e != nil || string(got) != raw || ve != nil || string(v) != "original" || de != nil || len(files) != 2 {
				t.Fatal("intent or credential bytes changed, or a migration artifact appeared")
			}
		})
	}
	dir := t.TempDir()
	if CheckStoredVersion(dir) != nil || Save(dir, valid, 1) != nil || Save(dir, valid, 2) != nil {
		t.Fatal("first creation or update failed")
	}
	if err := platform.WritePrivatePair(vault.Path(dir), nil, Path(dir), []byte(`{"schema_version":1}`), CheckVersion); err != ErrSchemaUnsupported {
		t.Fatalf("incoming pair accepted or staged: %v", err)
	}
	if got, err := os.ReadFile(Path(dir)); err != nil || !bytes.Equal(got, next) || platform.PairPending(dir) {
		t.Fatal("failed update damaged the current file")
	}
	if _, err := os.Stat(filepath.Join(dir, vault.FileName)); !os.IsNotExist(err) {
		t.Fatal("failed update published the vault")
	}
}

func TestDecodeJSONRejectsAmbiguousObjects(t *testing.T) {
	for _, s := range []string{
		`{"intent":{"schema_version":1,"schema_version":5}}`,
		`{"intent":null,"intent":{"schema_version":5}}`,
		`{"items":[{"a":0,"\u0061":1}]}`, `[{},]`, `{"k":1,}`,
		`{"x":5}}`, `{"x":5}]`, `{"x":5}false`, string([]byte{'"', 255, '"'}),
		strings.Repeat("[", 140) + strings.Repeat("]", 140),
	} {
		if _, err := DecodeJSON([]byte(s)); err == nil {
			t.Errorf("ambiguous input accepted: %q", s)
		}
	}
}
