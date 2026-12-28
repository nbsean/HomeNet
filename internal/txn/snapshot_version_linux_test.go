// SPDX-License-Identifier: GPL-3.0-or-later

package txn

import (
	"archive/tar"
	"compress/gzip"
	"context"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/nbsean/HomeNet/internal/intent"
	"github.com/nbsean/HomeNet/internal/policy"
	"github.com/nbsean/HomeNet/internal/vault"
)

// Construct a real v1 managed archive with a valid checksum, so the only
// reason for rejection is provenance.
func archiveFromPreviousSchema(t *testing.T, path string) {
	t.Helper()
	if intent.SchemaVersion != policy.SnapshotIntentSchema {
		t.Fatal("snapshot provenance drift")
	}
	currentArchiveFixture(t, path)
	raw, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	z, err := gzip.NewReader(raw)
	if err != nil {
		t.Fatal(err)
	}
	reader := tar.NewReader(z)
	var members []member
	for {
		h, err := reader.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		body, err := io.ReadAll(reader)
		if err != nil {
			t.Fatal(err)
		}
		if h.Name == ".homenet-manifest.json" {
			var obj map[string]any
			if err := json.Unmarshal(body, &obj); err != nil {
				t.Fatal(err)
			}
			delete(obj, "intent_schema_version")
			obj["schema_version"], obj["format"] = 1, "homenet-managed-snapshot-v1"
			body, err = json.Marshal(obj)
			if err != nil {
				t.Fatal(err)
			}
		}
		members = append(members, member{name: h.Name, link: h.Linkname, typ: h.Typeflag, data: body})
	}
	z.Close()
	raw.Close()
	writeArchive(t, path, members)
	result := policy.SafeRestore(filepath.Dir(path), path, t.TempDir(), true)
	if result.Code == 0 || !strings.Contains(result.ErrText, "SNAPSHOT_SCHEMA_UNSUPPORTED") {
		t.Fatalf("old fixture not rejected for its actual version: %v", result)
	}
}

func TestSnapshotVersionRefusalBeforeJournalAndService(t *testing.T) {
	for _, source := range []string{"explicit", "dry-run", "newest", "last", "pending", "tx-state.json", "automatic", "automatic-pending", "verify"} {
		t.Run(source, func(t *testing.T) {
			b := newBareBox(t)
			writeV4(t, b.etc, v4Doc(true), 1)
			e, log := b.engine(true)
			defer e.Close()
			path := e.backup(snapName)
			archiveFromPreviousSchema(t, path)
			explicit := ""
			switch source {
			case "last", "pending":
				if err := writeMarker(e.backup(source), snapName); err != nil {
					t.Fatal(err)
				}
			case "tx-state.json", "automatic-pending":
				if err := writeMarker(e.backup("tx-state.json"), `{"snapshot":"`+snapName+`"}`); err != nil {
					t.Fatal(err)
				}
			case "explicit", "dry-run":
				explicit = snapName
				e.DryRun = source == "dry-run"
			}
			live, state := b.liveSHAs(), b.stateFiles()
			doc, secrets := shaOf(t, intent.Path(b.etc)), shaOf(t, vault.Path(b.etc))
			var code int
			switch source {
			case "automatic", "automatic-pending":
				e.tx.snap, e.tx.snapBase = path, snapName
				code = e.runRecovery("synthetic")
			case "verify":
				code = e.BackupVerify(path)
			default:
				code = e.Rollback(context.Background(), explicit)
			}
			if code == ExitOK || code == ExitRestored || !sameMap(state, b.stateFiles()) ||
				live != b.liveSHAs() || isFile(b.initLog) || isFile(b.uciLog) ||
				doc != shaOf(t, intent.Path(b.etc)) || secrets != shaOf(t, vault.Path(b.etc)) {
				t.Fatalf("rejection failed or modified state: rc=%d %s", code, log.text())
			}
		})
	}
}

func TestSnapshotRotationRetainsForeignAndUnknown(t *testing.T) {
	for _, manual := range []bool{true, false} {
		b := newBareBox(t)
		e, log := b.engine(true)
		old, current, newer := e.backup(snapName), e.backup("openclash-backup-cur.tar.gz"), e.backup("openclash-backup-next.tar.gz")
		unknown := e.backup("openclash-backup-unknown.tar.gz")
		currentArchiveFixture(t, current)
		currentArchiveFixture(t, newer)
		archiveFromPreviousSchema(t, old)
		writeArchive(t, unknown, []member{{name: "etc/config/openclash", data: []byte("unknown")}})
		for i, file := range []string{current, newer, old, unknown} {
			stamp := timeAt(int64(1700000000 + i))
			if err := os.Chtimes(file, stamp, stamp); err != nil {
				t.Fatal(err)
			}
		}
		before := b.stateFiles()
		if manual {
			if e.BackupPrune(1) != ExitOK {
				t.Fatal(log.text())
			}
		} else {
			e.prune(1)
		}
		e.Close()
		if isFile(current) || isFile(current+".sha256") || !isFile(newer) {
			t.Fatal("wrong current-generation retention")
		}
		for _, f := range []string{old, unknown, newer} {
			for _, leaf := range []string{f, f + ".sha256"} {
				if shaOf(t, leaf) != before[filepath.Base(leaf)] {
					t.Fatal("rotation changed other archives")
				}
			}
		}
	}
}
