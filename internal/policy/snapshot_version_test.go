// SPDX-License-Identifier: GPL-3.0-or-later

package policy

import (
	"archive/tar"
	"os"
	"strings"
	"testing"
)

func TestManagedSnapshotProvenance(t *testing.T) {
	base := withTestManifest(t, []tarSpec{{name: "etc/config/openclash", typ: tar.TypeReg, body: "fixture", mode: 0600}})
	dir, archive, root := newRestoreFixture(t, base)
	if !CurrentSnapshot(dir, archive) || SnapshotReview(dir, archive, root) == nil {
		t.Fatal("current manifest rejected")
	}
	const intentKey = `"intent_schema_version": 5`
	const schemaKey = `"schema_version": 2`
	for name, pair := range map[string][2]string{
		"old-format":       {"homenet-managed-snapshot-v2", "homenet-managed-snapshot-v1"},
		"future-format":    {"homenet-managed-snapshot-v2", "homenet-managed-snapshot-v3"},
		"old-schema":       {schemaKey, `"schema_version":1`},
		"future-schema":    {schemaKey, `"schema_version":3`},
		"null-schema":      {schemaKey, `"schema_version":null`},
		"bool-schema":      {schemaKey, `"schema_version":true`},
		"decimal-schema":   {schemaKey, `"schema_version":2.0`},
		"duplicate-schema": {schemaKey, `"schema_version":1,"schema_version":2`},
		"missing-intent":   {intentKey + ",", ""},
		"old-intent":       {intentKey, `"intent_schema_version":1`},
		"future-intent":    {intentKey, `"intent_schema_version":6`},
		"string-intent":    {intentKey, `"intent_schema_version":"5"`},
		"exponent-intent":  {intentKey, `"intent_schema_version":5e0`},
		"duplicate-intent": {intentKey, `"intent_schema_version":4,"intent_schema\u005fversion":5`},
		"case-duplicate":   {intentKey, `"Intent_schema_version":1,"intent_schema_version":5`},
	} {
		t.Run(name, func(t *testing.T) {
			specs := append([]tarSpec(nil), base...)
			mf := &specs[len(specs)-1]
			if !strings.Contains(mf.body, pair[0]) {
				t.Fatal("manifest test fixture drift")
			}
			mf.body = strings.Replace(mf.body, pair[0], pair[1], 1)
			dir, archive, root := newRestoreFixture(t, specs)
			before, _ := SHA256File(archive)
			if CurrentSnapshot(dir, archive) || SnapshotReview(dir, archive, root) != nil {
				t.Fatal("uncertain provenance accepted by review or rotation")
			}
			for _, dry := range []bool{true, false} {
				if result := SafeRestore(dir, archive, root, dry); result.Code == 0 || !strings.Contains(result.ErrText, "受管清单") {
					t.Fatalf("dry=%v result=%v", dry, result)
				}
			}
			files, err := os.ReadDir(root)
			after, _ := SHA256File(archive)
			kept, _ := os.ReadDir(dir)
			if err != nil || len(files) != 0 || len(kept) != 2 || before != after {
				t.Fatal("refusal touched the restore root or the archive")
			}
		})
	}
}
