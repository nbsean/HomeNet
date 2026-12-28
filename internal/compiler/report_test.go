package compiler

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/nbsean/HomeNet/internal/redact"
)

func reportPaths(t *testing.T) (Paths, Mode) {
	etc := writeFixture(t, fixtureDoc())
	root := t.TempDir()
	p := Paths{Etc: etc, Staging: filepath.Join(root, "staging", "v4"), ConfigDir: filepath.Join(root, "config"),
		Share: repoRoot(t), RunDir: filepath.Join(root, "run")}
	return p, DetectMode(etc)
}

// assertNoCredential: no canary and nothing the redactor would change.
func assertNoCredential(t *testing.T, body map[string]any) {
	t.Helper()
	b, _ := json.Marshal(body)
	s := string(b)
	for _, c := range []string{canaryURLHost, canaryPass, canaryUUID(), "203.0.113.", "https:"} {
		if strings.Contains(s, c) {
			t.Fatalf("report carries credential content")
		}
	}
	if redact.Redact(s) != s {
		t.Fatal("report is not redact-identical")
	}
}

func TestAuditAndReportCarryNoCredentials(t *testing.T) {
	p, md := reportPaths(t)
	a := Audit(p)
	if a["mode"] != "v4" || a["pass"] != true {
		t.Fatalf("audit: %v", a)
	}
	assertNoCredential(t, a)
	man, err := Stage(p.Staging, mustCompile(t, md))
	if err != nil {
		t.Fatal(err)
	}
	r := Report(p, "")
	if r["generation_id"] != man.GenerationID || r["can_apply"] != true || r["compiler_version"] != Version {
		t.Fatalf("report: %v", r)
	}
	for _, k := range []string{"mode", "intent_sha256", "secrets_sha256", "report_sha256", "diff", "findings"} {
		if _, ok := r[k]; !ok {
			t.Fatalf("report missing %s", k)
		}
	}
	added := r["diff"].(map[string]any)["groups"].(map[string]any)["added"].([]string)
	if len(added) == 0 {
		t.Fatal("first generation must list added groups")
	}
	assertNoCredential(t, r)
	// staged config itself carries the credentials (only there).
	b, _ := os.ReadFile(filepath.Join(p.Staging, "generations", man.GenerationID, ConfigName))
	if !strings.Contains(string(b), canaryPass) {
		t.Fatal("staged config must carry the node credential")
	}
}

func TestReportStaleWhenIntentChanged(t *testing.T) {
	p, md := reportPaths(t)
	if _, err := Stage(p.Staging, mustCompile(t, md)); err != nil {
		t.Fatal(err)
	}
	doc := fixtureDoc()
	doc["general"].(map[string]any)["ipv6"] = false
	p.Etc = writeFixture(t, doc)
	r := Report(p, "")
	if r["can_apply"] != false || !codesOf(r["findings"].([]Finding))["stale_generation"] {
		t.Fatalf("stale report: %v", r)
	}
}

func TestAuditDetectsLiveDriftAndInvariantBreak(t *testing.T) {
	p, md := reportPaths(t)
	man, _ := Stage(p.Staging, mustCompile(t, md))
	s, err := VerifyStaged(p.Staging, man.GenerationID, md)
	if err != nil {
		t.Fatal(err)
	}
	target := ConfigPath(p.ConfigDir)
	if err := Promote(s, target); err != nil || MarkApplied(p.Staging, s) != nil {
		t.Fatal(err)
	}
	if a := Audit(p); a["pass"] != true || a["generation_id"] != man.GenerationID {
		t.Fatalf("clean audit: %v", a)
	}
	b, _ := os.ReadFile(target)
	bad := strings.Replace(string(b), `dialer-proxy: "🚀 标准前置"`, `dialer-proxy: "🛡️ 自建中转"`, 1)
	os.WriteFile(target, []byte(bad), 0o600)
	a := Audit(p)
	cs := codesOf(a["findings"].([]Finding))
	if a["pass"] != false || !cs["config_drift"] || !cs["i3_relay_dialer"] {
		t.Fatalf("drift audit: %v", a["findings"])
	}
	assertNoCredential(t, a)
}

func TestAuditSmartRenderingMustMatchPublishedBytes(t *testing.T) {
	p, _ := reportPaths(t)
	doc := fixtureDoc()
	if doc["general"] == nil {
		doc["general"] = map[string]any{}
	}
	asMap(doc["general"])["smart_lightgbm"] = true
	p.Etc = writeFixture(t, doc)
	md := DetectMode(p.Etc)
	plain := mustCompile(t, md)
	smart, err := CompileEnv(md, skeleton(t), Env{CoreSmart: "yes"})
	if err != nil || bytes.Equal(plain.text, smart.text) {
		t.Fatal("missing Smart variant", err)
	}
	for _, hint := range []string{"", sha256Hex(plain.text), sha256Hex(smart.text), sha256Hex([]byte("unrelated"))} {
		want := plain.text
		if hint == sha256Hex(smart.text) {
			want = smart.text
		}
		a := auditParse{published: hint}
		if _, err := compileEnv(md, skeleton(t), auditEnv, &a); err != nil || a.view == nil || !bytes.Equal(a.text, want) {
			t.Fatal("wrong audit rendering", err)
		}
	}
	man, err := Stage(p.Staging, smart)
	if err != nil {
		t.Fatal(err)
	}
	s, err := VerifyStaged(p.Staging, man.GenerationID, md)
	path := ConfigPath(p.ConfigDir)
	if err != nil || Promote(s, path) != nil || MarkApplied(p.Staging, s) != nil {
		t.Fatal("could not apply Smart fixture", err)
	}
	for _, live := range [][]byte{smart.text, plain.text, []byte("bad: ["), smart.text} {
		if err := os.WriteFile(path, live, 0600); err != nil {
			t.Fatal(err)
		}
		result := Audit(p)
		assertNoCredential(t, result)
		if result["pass"] != bytes.Equal(live, smart.text) {
			t.Fatal("manifest hint masked a live change")
		}
	}
}

func TestAuditReusesOnlyIdenticalReparsedBytes(t *testing.T) {
	p, md := reportPaths(t)
	var parsed auditParse
	v, err := compileEnv(md, skeleton(t), auditEnv, &parsed)
	if err != nil || parsed.view == nil || len(parsed.text) == 0 {
		t.Fatal("missing validated parse", err)
	}
	path := filepath.Join(t.TempDir(), "live.yaml")
	man := Manifest{ConfigSHA256: sha256Hex(v.text)}
	mismatch := bytes.Clone(v.text)
	mismatch[len(mismatch)-1] = 0 // identical length, invalid YAML
	for _, b := range [][]byte{v.text, mismatch, append(append([]byte{}, v.text...), '#'), []byte("bad: ["), []byte("k: &a b\nv: *a"), []byte("k: x\nk: x"), []byte("{}")} {
		if err := os.WriteFile(path, b, 0600); err != nil {
			t.Fatal(err)
		}
		for _, has := range []bool{false, true} {
			old := liveFindings(path, man, has, md, auditParse{})
			got := liveFindings(path, man, has, md, parsed)
			if bytes.Equal(b, mismatch) && !hasFail(got) {
				t.Fatal("same-length change bypassed YAML validation")
			}
			// Broken configurations can produce findings from several
			// map keys. Compare every code, severity, path and multiplicity.
			counts := map[Finding]int{}
			for _, x := range old {
				counts[x]++
			}
			for _, x := range got {
				counts[x]--
			}
			for x, n := range counts {
				if n != 0 {
					t.Fatal("changed audit finding", x.Code, n, len(b), has)
				}
			}
		}
	}
	// An unregistered same-name file must not produce a passing audit,
	// even if it happens to be byte-for-byte identical to a new render.
	m, err := Stage(p.Staging, v)
	if err != nil {
		t.Fatal(err)
	}
	st, err := VerifyStaged(p.Staging, m.GenerationID, md)
	if err != nil || Promote(st, ConfigPath(p.ConfigDir)) != nil {
		t.Fatal("audit fixture", err)
	}
	if a := Audit(p); a["pass"] != false || !codesOf(a["findings"].([]Finding))["stale_generation"] {
		t.Fatal("unregistered live source was trusted")
	}
	if err := MarkApplied(p.Staging, st); err != nil {
		t.Fatal(err)
	}
	for _, b := range [][]byte{v.text, []byte("broken: ["), v.text} {
		if err := os.WriteFile(ConfigPath(p.ConfigDir), b, 0600); err != nil {
			t.Fatal(err)
		}
		result := Audit(p)
		assertNoCredential(t, result)
		if result["pass"] != bytes.Equal(b, v.text) {
			t.Fatal("stale result after rewriting live file")
		}
	}
}

func TestReportsNeverRecoverPendingPair(t *testing.T) {
	p, _ := reportPaths(t)
	for _, journal := range []string{".cfg-stage", ".cfg-txn", ".cfg-done"} {
		t.Run(journal, func(t *testing.T) {
			path := filepath.Join(p.Etc, journal)
			if err := os.Mkdir(path, 0700); err != nil {
				t.Fatal(err)
			}
			defer os.Remove(path)
			if a := Audit(p); a["pass"] != false || a["mode"] != ModeInvalid || !hasFail(a["findings"].([]Finding)) {
				t.Errorf("accepted or recovered during audit: %v", a)
			}
			if r := Report(p, ""); r["code"] != "E_VALIDATION" {
				t.Errorf("accepted or recovered during report: %v", r)
			}
			if _, err := os.Stat(path); err != nil {
				t.Error("journal changed", err)
			}
			if _, err := os.Stat(filepath.Join(p.Etc, ".cfg.lock")); !os.IsNotExist(err) {
				t.Error("read created a writer lock")
			}
		})
	}
}

func TestAuditUnregisteredFile(t *testing.T) {
	p, md := reportPaths(t)
	path := ConfigPath(p.ConfigDir)
	if err := os.MkdirAll(p.ConfigDir, 0700); err != nil {
		t.Fatal(err)
	}
	for _, def := range []string{"", ", behavior: domain", ", path: ./r.txt", ", behavior: domain, path: ./r.txt"} {
		body := []byte("rule-providers:\n  sk_download: { type: file, format: text" + def + " }\n")
		if err := os.WriteFile(path, body, 0600); err != nil {
			t.Fatal(err)
		}
		for _, applied := range []bool{false, true} {
			fs := liveFindings(path, Manifest{}, applied, md, auditParse{})
			if len(fs) == 0 || fs[len(fs)-1].Code != "config_unparsable" || applied && fs[0].Code != "config_drift" {
				t.Fatal(fs)
			}
		}
	}
}

func TestStagedFindingsGate(t *testing.T) {
	p, md := reportPaths(t)
	m, err := Stage(p.Staging, mustCompile(t, md))
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(PendingDir(p.Staging), activeName)
	for _, tc := range []struct {
		name, findings string
		allow          bool
	}{
		{"clean", `[]`, true},
		{"null_list", `null`, false},
		{"missing_list", "", false},
		{"known", `[{"code":"first","severity":"warn","path":""},{"code":"second","severity":"info","path":"general"}]`, true},
		{"fail", `[{"code":"blocked","severity":"fail","path":"rules"}]`, false},
		{"unknown", `[{"code":"first","severity":"info","path":""},{"code":"second","severity":"fatal","path":""}]`, false},
		{"empty", `[{"code":"blocked","severity":"","path":""}]`, false},
		{"missing", `[{"code":"blocked","path":""}]`, false},
		{"null", `[{"code":"blocked","severity":null,"path":""}]`, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			raw, err := json.Marshal(struct {
				Manifest
				Findings json.RawMessage `json:"findings,omitempty"`
			}{m, json.RawMessage(tc.findings)})
			if err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(path, raw, 0o600); err != nil {
				t.Fatal(err)
			}
			r := Report(p, "")
			if r["can_apply"] != tc.allow {
				t.Errorf("report can_apply=%v", r["can_apply"])
			}
			for _, f := range r["findings"].([]Finding) {
				if f.Severity != sevFail && f.Severity != sevInfo && f.Severity != sevWarn {
					t.Errorf("invalid report severity %q", f.Severity)
				}
			}
			if tc.name == "fail" && r["findings"].([]Finding)[0] != (Finding{"blocked", sevFail, "rules"}) {
				t.Error("lost original failure")
			}
			var want error
			stage := "ready"
			if !tc.allow {
				want, stage = ErrStale, "stale"
			}
			entry := CheckGeneration(p.Staging, m.GenerationID)
			_, locked := VerifyStaged(p.Staging, m.GenerationID, md)
			_, state, _ := GenerationState(p, md)
			if entry != want || locked != want || state != stage {
				t.Errorf("entry=%v locked=%v stage=%q", entry, locked, state)
			}
			got, err := os.ReadFile(path)
			if err != nil || !bytes.Equal(got, raw) {
				t.Fatal("readers modified the staged record")
			}
		})
	}
}
