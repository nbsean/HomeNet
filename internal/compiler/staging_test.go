package compiler

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/nbsean/HomeNet/internal/intent"
)

func TestModeDetectionTriState(t *testing.T) {
	if md := DetectMode(t.TempDir()); md.Kind != ModeUnmanaged {
		t.Fatalf("absent intent must be v3, got %s", md.Kind)
	}
	if md := mustV4(t, fixtureDoc()); md.IntentSHA256 == "" || md.SecretsSHA256 == "" {
		t.Fatal("v4 mode must carry both digests")
	}
	for name, body := range map[string]string{
		"corrupt": "{not json",
		"schema":  `{"schema_version": 2, "airports": []}`,
		"invalid": `{"schema_version": 5, "airports": []}`,
	} {
		dir := t.TempDir()
		if err := os.WriteFile(intent.Path(dir), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
		before := listDir(t, dir)
		md := DetectMode(dir)
		if md.Kind != ModeInvalid || len(md.Errors) == 0 {
			t.Fatalf("%s: want invalid mode with errors, got %s", name, md.Kind)
		}
		if listDir(t, dir) != before {
			t.Fatalf("%s: mode detection must not write", name)
		}
	}
}

func listDir(t *testing.T, dir string) string {
	var out []string
	filepath.Walk(dir, func(p string, info os.FileInfo, err error) error {
		if err == nil {
			out = append(out, p+":"+info.ModTime().String())
		}
		return nil
	})
	return strings.Join(out, "\n")
}

func TestStageRejectsZeroValidated(t *testing.T) {
	dir := t.TempDir()
	if _, err := Stage(dir, Validated{}); err != ErrNotValidated {
		t.Fatalf("zero Validated must be refused, got %v", err)
	}
	if entries, _ := os.ReadDir(dir); len(entries) != 0 {
		t.Fatal("refused stage must write nothing")
	}
}

func TestStageVerifyPromoteAndStale(t *testing.T) {
	etc := writeFixture(t, fixtureDoc())
	md := DetectMode(etc)
	v := mustCompile(t, md)
	sdir := filepath.Join(t.TempDir(), "v4")
	man, err := Stage(sdir, v)
	if err != nil || !ValidGenerationID(man.GenerationID) {
		t.Fatalf("stage: %v %+v", err, man)
	}
	if err := CheckGeneration(sdir, man.GenerationID); err != nil {
		t.Fatal(err)
	}
	if err := CheckGeneration(sdir, "g4-20000101T000000Z-00000000"); err != ErrStale {
		t.Fatalf("entry check must be stale, got %v", err)
	}
	if _, err := VerifyStaged(sdir, "", md); err != ErrStale {
		t.Fatalf("missing generation must be refused, got %v", err)
	}
	if _, err := VerifyStaged(sdir, "g4-20000101T000000Z-00000000", md); err != ErrStale {
		t.Fatalf("locked check with wrong id must be stale, got %v", err)
	}
	// intent changed after sync -> stale even with the right id.
	doc := fixtureDoc()
	doc["general"].(map[string]any)["ipv6"] = false
	md2 := md
	md2.IntentSHA256 = strings.Repeat("0", 64)
	if _, err := VerifyStaged(sdir, man.GenerationID, md2); err != ErrStale {
		t.Fatalf("intent drift must be stale, got %v", err)
	}
	md3 := md
	md3.SecretsSHA256 = strings.Repeat("1", 64)
	if _, err := VerifyStaged(sdir, man.GenerationID, md3); err != ErrStale {
		t.Fatalf("secrets drift must be stale, got %v", err)
	}
	s, err := VerifyStaged(sdir, man.GenerationID, md)
	if err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(t.TempDir(), ConfigName)
	if err := Promote(s, target); err != nil {
		t.Fatal(err)
	}
	if err := MarkApplied(sdir, s); err != nil {
		t.Fatal(err)
	}
	if a, err := Applied(sdir); err != nil || a.GenerationID != man.GenerationID {
		t.Fatalf("applied: %v", err)
	}
	if _, err := Active(sdir); err != ErrNoStaging {
		t.Fatal("applied generation must leave no active staging")
	}
}

func TestVerifyStagedRejectsTamperedConfig(t *testing.T) {
	md := mustV4(t, fixtureDoc())
	sdir := filepath.Join(t.TempDir(), "v4")
	man, err := Stage(sdir, mustCompile(t, md))
	if err != nil {
		t.Fatal(err)
	}
	cfg := filepath.Join(sdir, "generations", man.GenerationID, ConfigName)
	if err := os.WriteFile(cfg, []byte("mode: rule\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := VerifyStaged(sdir, man.GenerationID, md); err != ErrStale {
		t.Fatalf("tampered staged config must be refused, got %v", err)
	}
}

func TestUCIIPv6Derivation(t *testing.T) {
	if UCIIPv6(mustV4(t, fixtureDoc())) != "1" {
		t.Fatal("ipv6 default true -> 1")
	}
	doc := fixtureDoc()
	doc["general"].(map[string]any)["ipv6"] = false
	if UCIIPv6(mustV4(t, doc)) != "0" {
		t.Fatal("ipv6 false -> 0")
	}
}

func TestGenerationState(t *testing.T) {
	md := mustV4(t, fixtureDoc())
	p := Paths{Staging: filepath.Join(t.TempDir(), "v4"), ConfigDir: t.TempDir()}
	check := func(state, stage string) {
		t.Helper()
		if a, b, _ := GenerationState(p, md); a != state || b != stage {
			t.Fatalf("got %s %s, want %s %s", a, b, state, stage)
		}
	}
	check("unknown", "none")
	stage := func() Staged {
		m, err := Stage(p.Staging, mustCompile(t, md))
		if err != nil {
			t.Fatal(err)
		}
		st, err := VerifyStaged(p.Staging, m.GenerationID, md)
		if err != nil {
			t.Fatal(err)
		}
		return st
	}
	st := stage()
	check("unknown", "ready")
	if err := Promote(st, ConfigPath(p.ConfigDir)); err != nil {
		t.Fatal(err)
	}
	if err := MarkApplied(p.Staging, st); err != nil {
		t.Fatal(err)
	}
	check("applied", "none")
	st = stage()
	check("applied", "ready")
	old := md.SecretsSHA256
	md.SecretsSHA256 = "changed"
	check("pending", "stale")
	md.SecretsSHA256 = old
	for _, f := range []string{st.Config, ConfigPath(p.ConfigDir)} {
		if err := os.WriteFile(f, []byte("changed"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	check("drift", "stale")
}

func TestManifestRecordBoundary(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, appliedName)
	sum := strings.Repeat("a", 64)
	m := Manifest{SchemaVersion: GenerationSchema, CompilerVersion: Version, GenerationID: "g4-20261201T100000Z-00000002", ConfigSHA256: sum, IntentSHA256: sum}
	for _, sealed := range []bool{false, true} {
		if sealed {
			m.PublicIndex, m.EditBinding = sum, sum
		}
		if err := writeManifest(path, m); err != nil {
			t.Fatal(err)
		}
		b, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		check := func(body string, applied, snapshot bool) {
			t.Helper()
			if err := os.WriteFile(path, []byte(body), 0600); err != nil {
				t.Fatal(err)
			}
			if _, err := Applied(dir); (err == nil) != applied {
				t.Fatal("unexpected applied result", err)
			}
			if _, err := SnapshotRecord(path); (err == nil) != snapshot {
				t.Fatal("unexpected companion result", err)
			}
		}
		check(string(b), true, true)
		check(string(b)+" \n", !sealed, false)
		for _, tail := range []string{"{}", "null", "false", "[", "x"} {
			check(string(b)+tail, false, false)
		}
		if sealed {
			check(`{"edit_binding":"changed",`+string(b[1:]), false, false)
		}
	}
}

func TestStageRetiresOnlyOwnFile(t *testing.T) {
	md := mustV4(t, fixtureDoc())
	v := mustCompile(t, md)
	for _, action := range []string{"supersede", "apply", "discard", "replace"} {
		t.Run(action, func(t *testing.T) {
			dir := t.TempDir()
			m, err := Stage(dir, v)
			if err != nil {
				t.Fatal(err)
			}
			stage, err := VerifyStaged(dir, m.GenerationID, md)
			if err != nil {
				t.Fatal(err)
			}
			keep := filepath.Join(filepath.Dir(stage.Config), "manual.txt")
			if action == "replace" {
				keep = stage.Config
			}
			if err := os.WriteFile(keep, []byte("independent"), 0600); err != nil {
				t.Fatal(err)
			}
			switch action {
			case "supersede":
				if _, err := Stage(dir, v); err != nil {
					t.Fatal(err)
				}
			case "apply":
				if MarkApplied(dir, stage) != ErrAppliedCleanup {
					t.Fatal("committed generation should report incomplete cleanup")
				}
				if got, err := Applied(dir); err != nil || got.GenerationID != m.GenerationID {
					t.Fatal("lost durable registration")
				}
			default:
				Discard(dir, &m)
			}
			if cur, err := Active(dir); err == nil && cur.GenerationID == m.GenerationID {
				t.Fatal("old staging slot still active")
			}
			if got, err := os.ReadFile(keep); err != nil || string(got) != "independent" {
				t.Fatal("unowned entry removed")
			}
			if _, err := os.Lstat(stage.Config); action != "replace" && !os.IsNotExist(err) {
				t.Fatal("owned generation was not cleaned up")
			}
		})
	}
}

func TestDiscardRefusesRedirectedPendingDirectory(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "staging")
	m, err := Stage(dir, mustCompile(t, mustV4(t, fixtureDoc())))
	if err != nil {
		t.Fatal(err)
	}
	foreign := dir + "-elsewhere"
	if os.Rename(dir, foreign) != nil || os.Symlink(foreign, dir) != nil {
		t.Fatal("fixture")
	}
	files := listDir(t, foreign)
	if Discard(dir, &m) || listDir(t, foreign) != files {
		t.Fatal("followed redirected staging directory")
	}
}
