package runtime

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/nbsean/HomeNet/internal/compiler"
	"github.com/nbsean/HomeNet/internal/policy"
)

type call struct {
	name  string
	args  []string
	stdin string
}

// fakeRunner is the platform.Runner test stub: a handler per base command.
type fakeRunner struct {
	calls []call
	h     map[string]func(args []string, stdin string) (string, int)
}

func (f *fakeRunner) Run(ctx context.Context, name string, args []string, stdin []byte) ([]byte, []byte, int, error) {
	f.calls = append(f.calls, call{name, append([]string(nil), args...), string(stdin)})
	base := filepath.Base(name)
	if h, ok := f.h[base]; ok {
		out, code := h(args, string(stdin))
		if base == "curl" && strings.Contains(strings.Join(args, " "), "%{size_download}") {
			if i := strings.LastIndexByte(out, '\n'); i >= 0 {
				out += ":" + strconv.Itoa(i) + "\x1e"
			}
		}
		return []byte(out), nil, code, nil
	}
	return nil, nil, 127, nil
}

type logSink struct{ lines []string }

func (l *logSink) log(s string)  { l.lines = append(l.lines, "[homenet] "+s) }
func (l *logSink) warn(s string) { l.lines = append(l.lines, "[homenet][WARN] "+s) }
func (l *logSink) has(s string) bool {
	for _, x := range l.lines {
		if x == s {
			return true
		}
	}
	return false
}

const probeSecret = "Zq9-canary-secret-77x"

type probeFixture struct {
	env  ProbeEnv
	run  *fakeRunner
	sink *logSink
	oc   string
}

func newProbeFixture(t *testing.T, cfgYAML string) *probeFixture {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("posix exec bits and paths")
	}
	oc := t.TempDir()
	os.MkdirAll(filepath.Join(oc, "config"), 0o755)
	os.WriteFile(filepath.Join(oc, "config", "a.yaml"), []byte(cfgYAML), 0o600)
	curl := filepath.Join(t.TempDir(), "curl")
	os.WriteFile(curl, []byte("#!/bin/sh\nexit 1\n"), 0o755)
	fr := &fakeRunner{h: map[string]func([]string, string) (string, int){}}
	sink := &logSink{}
	env := ProbeEnv{
		Locate:       LocateEnv{OpenClashDir: oc, RuntimeActiveCfg: "config/a.yaml"},
		Run:          fr,
		ProbeURL:     "https://www.gstatic.com/generate_204",
		ProbeCurlBin: curl,
		Attempts:     1,
		Log:          sink.log,
		Warn:         sink.warn,
		Sleep:        func(int) {},
		Look: func(n string) string {
			if n == "nslookup" {
				return "/bin/nslookup"
			}
			return ""
		},
	}
	fr.h["nslookup"] = func([]string, string) (string, int) { return "ok", 0 }
	// mock pid is non-numeric, so bash (and Go) fall through to pgrep.
	fr.h["pgrep"] = func([]string, string) (string, int) { return "1 clash_meta\n", 0 }
	fr.h["curl"] = healthyCurl
	return &probeFixture{env, fr, sink, oc}
}

const loopbackCfg = "external-controller: 127.0.0.1:9090\nmixed-port: 7890\nsecret: " + probeSecret + "\n" +
	"proxies:\n  - name: \"US-Self-Direct-Example-A\"\n  - name: \"US-Self-Relay-Example-A\"\n    dialer-proxy: x\n"

func lastURL(args []string) string { return args[len(args)-1] }

func healthyCurl(args []string, stdin string) (string, int) {
	u := lastURL(args)
	switch {
	case strings.HasSuffix(u, "/version"):
		return "{}\n200", 0
	case strings.HasPrefix(u, "https://"):
		return "\n204", 0
	case strings.HasSuffix(u, "/providers/proxies"):
		return `{"providers":{"sub_a":{"proxies":[1,2]}}}` + "\n200", 0
	case strings.Contains(u, "/healthcheck") || strings.Contains(u, "/delay"):
		return `{"delay":42}` + "\n200", 0
	}
	return "\n000", 0
}

func TestProbeOnceHappyPathAndCredentialsOnStdin(t *testing.T) {
	f := newProbeFixture(t, loopbackCfg)
	id, ok := f.env.ProbeOnce(context.Background(), "")
	if !ok || id.PID != "mock" {
		t.Fatalf("probe failed: %v\n%s", id, strings.Join(f.sink.lines, "\n"))
	}
	for _, want := range []string{
		"[homenet] PASS controller", "[homenet] PASS mixed-port/egress", "[homenet] PASS DNS",
		"[homenet] PASS subscription-providers (providers=1, total=2)",
		"[homenet] PASS direct (US-Self-Direct-Example-A)", "[homenet] PASS relay (US-Self-Relay-Example-A)",
	} {
		if !f.sink.has(want) {
			t.Errorf("missing line %q in\n%s", want, strings.Join(f.sink.lines, "\n"))
		}
	}
	sawHeader := false
	for _, c := range f.run.calls {
		if strings.Contains(strings.Join(c.args, " "), probeSecret) {
			t.Fatalf("secret leaked into argv: %v", c.args)
		}
		if strings.Contains(c.stdin, "Authorization: Bearer "+probeSecret) {
			sawHeader = true
		}
	}
	if !sawHeader {
		t.Fatal("bearer header must be passed via stdin (--header @-)")
	}
	for _, l := range f.sink.lines {
		if strings.Contains(l, probeSecret) {
			t.Fatalf("secret leaked into log: %q", l)
		}
	}
}

func TestProbeProxyAuthViaCurlConfigStdin(t *testing.T) {
	f := newProbeFixture(t, loopbackCfg+"authentication:\n  - \"user:"+probeSecret+"\"\n")
	if _, ok := f.env.ProbeOnce(context.Background(), ""); !ok {
		t.Fatalf("probe failed:\n%s", strings.Join(f.sink.lines, "\n"))
	}
	found := false
	for _, c := range f.run.calls {
		if strings.Contains(strings.Join(c.args, " "), probeSecret) {
			t.Fatalf("proxy credential leaked into argv: %v", c.args)
		}
		if c.stdin == `proxy-user = "user:`+probeSecret+`"`+"\n" {
			found = strings.Contains(strings.Join(c.args, " "), "-K -")
		}
	}
	if !found {
		t.Fatal("proxy-user must be passed via -K - stdin")
	}
}

func TestProbeNodeDelayRetries(t *testing.T) {
	f := newProbeFixture(t, loopbackCfg)
	delayCalls := 0
	f.run.h["curl"] = func(args []string, stdin string) (string, int) {
		u := lastURL(args)
		if strings.Contains(u, "/healthcheck") {
			return "nf\n404", 0
		}
		if strings.Contains(u, "/delay") {
			delayCalls++
			return `{"delay":0}` + "\n200", 0
		}
		return healthyCurl(args, stdin)
	}
	f.env.NodeRetries = "3"
	if _, ok := f.env.ProbeOnce(context.Background(), ""); ok {
		t.Fatal("delay 0 must fail")
	}
	if delayCalls != 6 {
		t.Fatalf("NODE_PROBE_RETRIES=3 x 2 roles => 6 delay calls, got %d", delayCalls)
	}
	if !f.sink.has("[homenet][WARN] FAIL relay (US-Self-Relay-Example-A): HTTP=200 delay_valid=0") {
		t.Fatalf("missing relay FAIL line:\n%s", strings.Join(f.sink.lines, "\n"))
	}
	if nodeRetries("abc") != 1 || nodeRetries("0") != 1 || nodeRetries("") != 2 {
		t.Fatal("nodeRetries guard")
	}
}

func TestProbeCurlMissingNotRun(t *testing.T) {
	f := newProbeFixture(t, loopbackCfg)
	f.env.ProbeCurlBin = filepath.Join(t.TempDir(), "absent")
	if _, ok := f.env.ProbeOnce(context.Background(), ""); ok {
		t.Fatal("must fail")
	}
	for _, s := range []string{"controller", "mixed-port/egress", "direct", "relay"} {
		if !f.sink.has("[homenet][WARN] NOT_RUN " + s + ": curl missing") {
			t.Errorf("missing NOT_RUN %s", s)
		}
	}
}

func TestProbeControllerDownNotRun(t *testing.T) {
	f := newProbeFixture(t, loopbackCfg)
	f.run.h["curl"] = func(args []string, stdin string) (string, int) {
		if strings.HasSuffix(lastURL(args), "/version") {
			return "", 7
		}
		return healthyCurl(args, stdin)
	}
	if _, ok := f.env.ProbeOnce(context.Background(), ""); ok {
		t.Fatal("must fail")
	}
	for _, s := range []string{"FAIL controller: HTTP=000", "NOT_RUN airport-providers: controller unavailable", "NOT_RUN relay: controller unavailable"} {
		if !f.sink.has("[homenet][WARN] " + s) {
			t.Errorf("missing %q", s)
		}
	}
}

func TestProbeServiceMissingFails(t *testing.T) {
	f := newProbeFixture(t, loopbackCfg)
	delete(f.run.h, "pgrep")
	if _, ok := f.env.ProbeOnce(context.Background(), ""); ok {
		t.Fatal("must fail")
	}
	if !f.sink.has("[homenet][WARN] FAIL service: 未检测到运行中的 clash_meta/mihomo 进程") {
		t.Fatalf("got %v", f.sink.lines)
	}
}

func TestProbeConnectivityAttempts(t *testing.T) {
	f := newProbeFixture(t, loopbackCfg)
	f.env.Attempts = 3
	f.env.ProbeCurlBin = "/nonexistent"
	if _, ok := f.env.ProbeConnectivity(context.Background(), ""); ok {
		t.Fatal("must fail")
	}
	if !f.sink.has("[homenet] [probe 3/3] 执行真实数据面双路探活...") {
		t.Fatal("attempt banner")
	}
}

// --- DNS (design decision: IP literal / busybox nslookup / fail-closed) ---

func dnsRun(t *testing.T, f *probeFixture, url string) {
	t.Helper()
	f.env.ProbeURL = url
	r := &probeRun{p: f.env, ctx: context.Background(), allOK: true}
	r.dns()
}

func TestDNSIPLiteralPassesWithoutLookup(t *testing.T) {
	f := newProbeFixture(t, loopbackCfg)
	for _, u := range []string{"http://203.0.113.9/generate_204", "http://[2001:db8::1]:80/x"} {
		f.run.calls = nil
		dnsRun(t, f, u)
		if len(f.run.calls) != 0 {
			t.Fatalf("%s: nslookup must not run for literals", u)
		}
	}
	if !f.sink.has("[homenet] PASS DNS") {
		t.Fatal("literal must PASS DNS")
	}
}

func TestDNSNslookupStubZeroAndNonZero(t *testing.T) {
	f := newProbeFixture(t, loopbackCfg)
	dnsRun(t, f, "https://www.gstatic.com/generate_204")
	if !f.sink.has("[homenet] PASS DNS") || len(f.run.calls) != 1 || f.run.calls[0].args[0] != "www.gstatic.com" {
		t.Fatalf("rc 0 must PASS: %v %v", f.sink.lines, f.run.calls)
	}
	f.run.h["nslookup"] = func([]string, string) (string, int) { return "", 1 }
	dnsRun(t, f, "https://www.gstatic.com/generate_204")
	if !f.sink.has("[homenet][WARN] FAIL DNS: 无法解析 www.gstatic.com") {
		t.Fatalf("rc 1 must FAIL: %v", f.sink.lines)
	}
}

func TestDNSNslookupMissingFailsClosed(t *testing.T) {
	f := newProbeFixture(t, loopbackCfg)
	f.env.Look = func(string) string { return "" }
	dnsRun(t, f, "https://example.com/x")
	if !f.sink.has("[homenet][WARN] FAIL DNS: 无法解析 example.com") || len(f.run.calls) != 0 {
		t.Fatalf("missing nslookup must fail closed: %v", f.sink.lines)
	}
}

func TestDNSIllegalHostRejectedWithoutExec(t *testing.T) {
	f := newProbeFixture(t, loopbackCfg)
	for _, u := range []string{"http://-oops.example/x", "http://a%20b/x", "http://ex;ample/x"} {
		f.run.calls = nil
		dnsRun(t, f, u)
		if len(f.run.calls) != 0 {
			t.Fatalf("%s: nslookup executed for illegal host", u)
		}
	}
	if f.sink.has("[homenet] PASS DNS") {
		t.Fatal("illegal host must never PASS")
	}
	if validLookupHost("-x") || validLookupHost("") || !validLookupHost("www.gstatic.com") {
		t.Fatal("validLookupHost")
	}
}

func TestProbeFailedHandshake(t *testing.T) {
	f := newProbeFixture(t, loopbackCfg)
	for _, rc := range []int{35, 60, 28, 6, 7} {
		f.run.h["curl"] = func([]string, string) (string, int) { return "body-private\n000", rc }
		r := probeRun{ctx: context.Background(), p: f.env, curl: "curl", allOK: true}
		r.egress()
		if r.allOK || !f.sink.has("[homenet][WARN] FAIL mixed-port/egress: HTTP=000 stage="+ServiceError(rc)) || strings.Contains(strings.Join(f.sink.lines, " "), "body-private") {
			t.Fatal("transport failure lost or exposed")
		}
	}
}

func TestFinalProbeCategories(t *testing.T) {
	for _, tc := range []struct {
		last string
		want string
	}{
		{"ok", ""},
		{"dns", "DNS"},
		{"providers", "subscription-providers"},
		{"empty", "subscription-nodes"},
		{"many", "mixed-port/egress, DNS, direct, relay"},
	} {
		t.Run(tc.last, func(t *testing.T) {
			f := newProbeFixture(t, loopbackCfg)
			var outcome string
			f.env.Attempts, f.env.FinalFailures = 2, &outcome
			pass := 0
			f.run.h["curl"] = func(args []string, input string) (string, int) {
				url := lastURL(args)
				if strings.HasSuffix(url, "/version") {
					pass++
					if pass == 1 {
						return "\n503", 0
					}
				}
				if tc.last == "many" && (strings.Contains(url, "/delay") || url == f.env.ProbeURL) {
					return "\n500", 0
				}
				if strings.HasSuffix(url, "/providers/proxies") {
					switch tc.last {
					case "empty":
						return `{"providers":{"sub_a":{"proxies":[]}}}` + "\n200", 0
					case "providers":
						return "\n403", 0
					}
				}
				return healthyCurl(args, input)
			}
			if tc.last == "many" || tc.last == "dns" {
				delete(f.run.h, "nslookup")
			}
			_, ok := f.env.ProbeConnectivity(context.Background(), "")
			if pass != 2 || ok != (tc.want == "") || outcome != tc.want {
				t.Fatalf("pass=%d ok=%t checks=%q", pass, ok, outcome)
			}
		})
	}
}

func TestFinalProbeAdoptBackup(t *testing.T) {
	const global, a, b = "🌐 全局FALLBACK", "✈️ S-sub_a", "✈️ S-sub_b"
	const providers = `{"providers":{"sub_sub_a":{"proxies":[]},"sub_sub_b":{"proxies":[{"name":"Node"}]}}}`
	const group = `{"type":"URLTest","emptyFallback":"REJECT","expectedStatus":"*","alive":false,`
	for _, tc := range []struct {
		name    string
		refresh int
		pass    bool
	}{
		{"stale", 1, true}, {"no-connectivity", 1, false}, {"retry-dns-fails", 1, false},
		{"already-working", 0, true}, {"ordinary", 0, false}, {"last-only", 0, false},
		{"not-empty", 0, false}, {"empty-backup", 0, false}, {"missing", 0, false},
		{"not-authorized", 0, false}, {"pin", 0, false}, {"order", 0, false},
		{"explicit-reject", 0, false}, {"unknown", 0, false}, {"pool", 0, false},
		{"provider-http", 0, false}, {"other-url", 0, false},
		{"smart", 1, true}, {"smart-down", 1, false}, {"smart-missing", 0, false},
		{"smart-pin", 0, false}, {"smart-direct", 0, false}, {"smart-reject", 0, false},
		{"smart-mark", 0, false}, {"smart-mixed", 0, false}, {"smart-node", 0, false},
		{"smart-primary", 0, false}, {"smart-incomplete", 0, false}, {"smart-url", 0, false},
		{"smart-full-probe", 1, true}, {"smart-relay-adopt", 1, true}, {"smart-relay-cold", 1, true},
		{"smart-relay-global", 1, true}, {"smart-relay-still-down", 1, false},
		{"smart-relay-pin", 0, false}, {"smart-relay-front-pin", 0, false},
		{"smart-relay-front-reject", 0, false}, {"smart-relay-landing", 0, false},
		{"smart-relay-wrong-url", 0, false}, {"smart-relay-no-front", 0, false},
		{"smart-relay-wrong-order", 0, false}, {"smart-relay-root-pin", 0, false},
		{"smart-relay-no-need", 0, false},
		{"smart-relay-controller-late", 1, true}, {"smart-relay-delay-fails", 1, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cold := strings.HasPrefix(tc.name, "smart-relay-")
			cfg := strings.Split(loopbackCfg, "proxies:")[0]
			if cold {
				cfg += "proxies:\n  - name: HK-Self-Relay-x\n    dialer-proxy: 🚀 标准前置\n"
			}
			f := newProbeFixture(t, cfg)
			f.env.Attempts, f.env.InApply = 3, true
			if tc.name == "last-only" {
				f.env.Attempts = 1
			}
			doc := map[string]any{"airports": []any{map[string]any{"id": "sub_a"}, map[string]any{"id": "sub_b"}}}
			if tc.name == "pool" {
				doc["general"] = map[string]any{"default_landing_pool": "fixed"}
			}
			if tc.name != "ordinary" {
				f.env.AdoptFallback = func(_ context.Context, id CoreIdentity, nodes map[string]int, check func(*compiler.FallbackProbe)) {
					if id.PID != "mock" || tc.name == "not-authorized" {
						return
					}
					check(compiler.AdoptFallback(doc, nodes))
				}
			}
			groups := map[string]string{
				"Proxies": `{"type":"Fallback","all":["🌐 全局FALLBACK"],"now":"🌐 全局FALLBACK"}`,
				global:    `{"type":"Fallback","all":["✈️ S-sub_a","✈️ S-sub_b"],"now":"✈️ S-sub_a"}`,
				a:         group + `"all":["REJECT"],"now":"REJECT"}`,
				b:         group + `"all":["Node"],"now":"Node"}`,
			}
			body := providers + "\n200"
			if strings.HasPrefix(tc.name, "smart") {
				for _, key := range []string{a, b} {
					g := strings.Replace(groups[key], "URLTest", "Smart", 1)
					groups[key] = g[:strings.Index(g, `"now":`)] + `"now":"Smart - Select"}`
				}
			}
			if tc.name == "smart-full-probe" {
				f.env.InApply = false
			}
			if cold {
				f.env.InApply = tc.name == "smart-relay-adopt"
				doc["airports"] = []any{map[string]any{"id": "sub_a", "role": "standard"}, map[string]any{"id": "sub_b", "role": "low_cost"}}
				doc["general"] = map[string]any{"default_landing_pool": "daily"}
				doc["self_pools"] = []any{map[string]any{"id": "daily", "members": []any{"x", "y"}, "strategy": "url-test"}}
				via := map[string]any{"role": "standard"}
				doc["self_nodes"] = []any{
					map[string]any{"id": "x", "mode": "relay", "region": "HK", "via": via},
					map[string]any{"id": "y", "mode": "relay", "region": "HK", "via": map[string]any{"role": "standard"}},
				}
				const pool, front = "🛡️ 自建-daily", "🚀 标准前置"
				groups["Proxies"] = `{"type":"Fallback","all":["🛡️ 自建-daily","🌐 全局FALLBACK"],"now":"🛡️ 自建-daily"}`
				groups[front] = `{"type":"Fallback","all":["✈️ S-sub_a","🌐 全局FALLBACK"],"now":"✈️ S-sub_a"}`
				groups[pool] = `{"type":"Smart","all":["HK-Self-Relay-x","HK-Self-Relay-y"],"now":"Smart - Select"}`
				switch tc.name {
				case "smart-relay-global":
					groups["Proxies"] = strings.Replace(groups["Proxies"], `"now":"`+pool, `"now":"`+global, 1)
					groups[front] = strings.Replace(groups[front], `"now":"`+a, `"now":"`+global, 1)
				case "smart-relay-pin":
					groups[pool] = strings.Replace(groups[pool], "{", `{"fixed":"HK-Self-Relay-x",`, 1)
				case "smart-relay-front-pin":
					groups[front] = strings.Replace(groups[front], "{", `{"fixed":"✈️ S-sub_a",`, 1)
				case "smart-relay-front-reject":
					groups[front] = strings.ReplaceAll(groups[front], a, "REJECT")
				case "smart-relay-landing":
					via["role"] = "low_cost"
				case "smart-relay-wrong-url":
					groups[front] = strings.Replace(groups[front], "{", `{"testUrl":"https://wrong.example/",`, 1)
				case "smart-relay-no-front":
					delete(groups, front)
				case "smart-relay-wrong-order":
					groups[pool] = strings.Replace(groups[pool], `-x","HK-Self-Relay-y`, `-y","HK-Self-Relay-x`, 1)
				case "smart-relay-root-pin":
					groups["Proxies"] = strings.Replace(groups["Proxies"], "{", `{"fixed":"🛡️ 自建-daily",`, 1)
				case "smart-relay-no-need":
					groups[global] = strings.Replace(groups[global], `"now":"`+a, `"now":"`+b, 1)
				}
			}
			switch tc.name {
			case "smart-missing":
				groups[a] = strings.Replace(groups[a], "REJECT", "COMPATIBLE", 1)
			case "smart-pin":
				groups[b] = strings.Replace(groups[b], "{", `{"fixed":"Node",`, 1)
			case "smart-direct":
				groups[b] = strings.Replace(groups[b], "Node", "DIRECT", 1)
			case "smart-reject":
				groups[b] = groups[a]
			case "smart-mark":
				groups[a] = strings.Replace(groups[a], "Select", "Unknown", 1)
			case "smart-mixed":
				groups[b] = group + `"all":["Node"],"now":"Node"}`
			case "smart-node":
				groups[b] = strings.Replace(groups[b], "Node", "Smart - Select", 1)
			case "smart-primary":
				groups[a] = groups[b]
			case "smart-incomplete":
				body = strings.Replace(body, "[]", "null", 1)
			case "smart-url":
				groups[a] = strings.Replace(groups[a], "{", `{"testUrl":"https://other.example/",`, 1)
			case "not-empty":
				body = strings.Replace(body, "[]", `[{"name":"Primary"}]`, 1)
			case "empty-backup":
				body = strings.Replace(body, `[{"name":"Node"}]`, "[]", 1)
			case "missing":
				body = strings.Replace(body, "[]", "null", 1)
			case "pin":
				groups[global] = strings.Replace(groups[global], "{", `{"fixed":"✈️ S-sub_a",`, 1)
			case "order":
				groups[global] = strings.Replace(groups[global], b, "other", 1)
			case "explicit-reject":
				groups[b] = groups[a]
			case "unknown":
				groups[a] = "{}"
			case "provider-http":
				body = providers + "\n503"
			case "other-url":
				groups[b] = strings.Replace(groups[b], "{", `{"testUrl":"https://other.example/",`, 1)
			}
			refresh, attempts, gaps, skipped := 0, 0, 0, 0
			f.env.Sleep = func(seconds int) {
				if seconds != 2 {
					t.Fatalf("unexpected delay %d", seconds)
				}
				gaps++
			}
			f.run.h["curl"] = func(args []string, input string) (string, int) {
				url := lastURL(args)
				switch {
				case strings.HasSuffix(url, "/version") && tc.name == "smart-relay-controller-late" && skipped == 0:
					skipped++
					return "\n503", 0
				case url == f.env.ProbeURL:
					attempts++
					if cold && tc.pass && (attempts != 1 || refresh != 1 || gaps != skipped+1) {
						t.Fatalf("cold data path attempted before convergence: attempts=%d refresh=%d gaps=%d", attempts, refresh, gaps)
					}
					if tc.name == "already-working" || refresh > 0 && (tc.pass || tc.name == "retry-dns-fails") {
						return "\n204", 0
					}
					return "\n502", 0
				case strings.HasSuffix(url, "/providers/proxies"):
					return body, 0
				case cold && strings.Contains(url, "/proxies/HK-Self-Relay-x/delay"):
					return healthyCurl(args, input)
				case strings.Contains(url, "/delay"):
					if cold && attempts != 0 || !cold && attempts != 1 || !strings.HasSuffix(url, compiler.RecoveryDelayPath(b)) {
						t.Fatal("unexpected target or attempt")
					}
					refresh++
					if tc.name == "smart-relay-delay-fails" {
						return "\n503", 0
					}
					if tc.name == "retry-dns-fails" {
						delete(f.run.h, "nslookup")
					}
					return `{"delay":4}` + "\n200", 0
				}
				for k, g := range groups {
					if strings.HasSuffix(url, "/proxies/"+policy.URLQuote(k)) {
						return g + "\n200", 0
					}
				}
				return healthyCurl(args, input)
			}
			if cold && tc.name != "smart-relay-controller-late" {
				id, why := Locate(t.Context(), f.env.Locate, true, "")
				f.env.WarmReload(t.Context(), id.Cfg, id.PID, "stale")
				if why != "" || refresh != 0 {
					t.Fatal("identity", why, refresh)
				}
				snapshot := body
				body = "{}\n200"
				if f.env.WarmReload(t.Context(), id.Cfg, id.PID, id.Ticks) || refresh != 0 {
					t.Fatal("premature backup check")
				}
				body = snapshot
				if f.env.WarmReload(t.Context(), id.Cfg, id.PID, id.Ticks) != (tc.refresh != 0) {
					t.Fatal("wrong hot backup budget")
				}
				if refresh != tc.refresh || attempts != 0 {
					t.Fatal("hot backup", refresh, attempts)
				}
				refresh = 0
			}
			_, ok := f.env.ProbeConnectivity(t.Context(), "")
			intervals := attempts + skipped - 1
			if cold {
				intervals += refresh
			}
			if ok != tc.pass || refresh != tc.refresh || tc.name == "stale" && attempts != 2 ||
				!ok && attempts != f.env.Attempts || gaps != intervals {
				t.Fatalf("success=%t delay=%d attempts=%d: %v", ok, refresh, attempts, f.sink.lines)
			}
		})
	}
}

func TestDailyDelayEvidence(t *testing.T) {
	end := time.Now()
	start := end.Add(-2 * time.Second)
	stamp := func(t time.Time) string { return t.UTC().Format(time.RFC3339Nano) }
	const positive = `{"delay":8}`
	ok := `{"alive":true,"extra":{"` + compiler.RecoveryProbeURL + `":{"alive":true,"history":[{"delay":8,"time":"` + stamp(start) + `"}]}}}`
	if !DailyDelay(positive, ok, start, end) || DailyDelay("{}", ok, start, end) {
		t.Fatal("positive timing and matching history required")
	}
	for _, row := range []string{
		`{"alive":true}`,
		strings.Replace(ok, compiler.RecoveryProbeURL, compiler.RecoveryProbeURL+"?other", 1),
		strings.Replace(ok, ":8", ":7", 1),
		strings.Replace(ok, stamp(start), stamp(start.Add(-time.Microsecond)), 1),
		strings.Replace(ok, stamp(start), stamp(end.Add(time.Microsecond)), 1),
		strings.Replace(ok, stamp(start), "invalid", 1),
		strings.Replace(ok, `"alive":true,"history"`, `"alive":false,"history"`, 1),
		strings.Replace(ok, `]`, `,{"time":"`+stamp(end)+`","delay":9}]`, 1),
	} {
		if DailyDelay(positive, row, start, end) {
			t.Fatal("accepted stale, unrelated or inconsistent evidence", row)
		}
	}
}

// A healthy leaf is not a recovered pool. All probes below are mock
// controller calls. In particular no parent group is a delay target.
func TestFinalProbeRelayPools(t *testing.T) {
	const a, b = "✈️ S-a", "✈️ S-b"
	const front, global = "🚀 标准前置", "🌐 全局FALLBACK"
	const daily, cost, pair = "🛡️ 自建-d", "🛡️ 自建-c", "🛡️ 自建-s"
	const ai, hq = "🤖 AI专用", "💎 高质量IP专用"
	const x, y = "HK-Self-Relay-x", "HK-Self-Relay-y"
	doc := map[string]any{
		"airports": []any{map[string]any{"id": "a", "role": "standard"}, map[string]any{"id": "b", "role": "low_cost"}},
		"general":  map[string]any{"default_landing_pool": "d", "low_cost_pool": "c"},
		"self_nodes": []any{
			map[string]any{"id": "x", "region": "HK", "mode": "relay", "via": map[string]any{"role": "standard"}},
			map[string]any{"id": "y", "region": "HK", "mode": "relay", "via": map[string]any{"role": "standard"}},
		},
		"self_pools": []any{
			map[string]any{"id": "d", "strategy": "url-test", "members": []any{"x", "y"}},
			map[string]any{"id": "c", "strategy": "url-test", "members": []any{"x"}},
			map[string]any{"id": "s", "strategy": "fallback", "members": []any{"y", "x"}},
		},
		"sensitive": map[string]any{"ai": map[string]any{"pools": []any{"s"}}, "hq_ip": map[string]any{"pools": []any{"s"}}},
	}
	for _, tc := range []struct{ name, want string }{
		{"cold", "BDCS"}, {"upstream-ready", "DCS"}, {"pool-live", "DS"}, {"pool-unknown", "DC"},
		{"pinned-ai", "DC"}, {"pinned-hq", "DC"}, {"pinned-pool", "DC"}, {"pin-after-first", "DC"},
		{"parent-order", "DC"}, {"member-order", "DC"}, {"front-lag", ""}, {"front-pin", ""},
		{"root-pin", ""}, {"backup-down", ""}, {"upstream-changed", "D"}, {"sensitive-fails", "DCS"},
		{"front-settles", "DCS"},
		{"reload-front", "G"}, {"reload-cold", "BG"}, {"reload-ready", ""},
		{"reload-pin", ""}, {"reload-change", "B"}, {"reload-different-url", ""}, {"reload-down", ""},
		{"reload-live", ""}, {"reload-unknown", ""},
		{"boot-cold", "BDCS"}, {"boot-healthy", ""}, {"boot-pinned", ""}, {"boot-stale", ""}, {"boot-no-relay", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newProbeFixture(t, loopbackCfg)
			f.env.Attempts = 3
			f.env.AdoptFallback = func(_ context.Context, _ CoreIdentity, counts map[string]int, check func(*compiler.FallbackProbe)) {
				check(compiler.AdoptFallback(doc, counts))
			}
			group := func(now string, all ...string) map[string]any {
				return map[string]any{"type": "Fallback", "now": now, "all": all, "alive": false}
			}
			g := map[string]map[string]any{
				"Proxies": group(global, daily, global), "成本优化": group("Proxies", cost, "Proxies"),
				ai: group("REJECT", "REJECT", pair), hq: group("REJECT", "REJECT", pair),
				a: group("REJECT", "REJECT"), b: group("Node", "Node"),
				daily: group(x, x, y), cost: group(x, x), pair: group(y, y, x),
				front: group(global, a, global), global: group(b, a, b),
			}
			for _, name := range []string{daily, cost, a, b} {
				g[name]["type"], g[name]["now"] = "Smart", "Smart - Select"
			}
			g[a]["emptyFallback"], g[b]["emptyFallback"], g[b]["alive"] = "REJECT", "REJECT", true
			reload := strings.HasPrefix(tc.name, "reload-")
			if reload && tc.name != "reload-ready" {
				g[front]["now"] = a
			}
			switch tc.name {
			case "reload-live":
				g[global]["alive"] = true
			case "reload-unknown":
				delete(g[global], "alive")
			case "reload-pin":
				g[front]["fixed"] = a
			case "reload-down":
				g[b]["alive"] = false
			case "reload-different-url":
				g[global]["testUrl"] = "https://other.example/"
			case "boot-pinned", "boot-stale", "boot-no-relay", "boot-cold", "boot-healthy":
				f.env.BootRelay, f.env.Attempts = true, 1
				switch tc.name {
				case "boot-pinned":
					g[front]["fixed"] = a
				case "boot-stale":
					f.env.AdoptFallback = func(context.Context, CoreIdentity, map[string]int, func(*compiler.FallbackProbe)) {}
				case "boot-no-relay":
					f.env.AdoptFallback = nil
				}
				if tc.name == "boot-healthy" {
					break
				}
				fallthrough
			case "cold", "reload-cold", "reload-change":
				g[global]["now"], g[front]["now"], g[b]["alive"] = a, a, false
			case "pool-live":
				g[cost]["alive"] = true
			case "pool-unknown":
				delete(g[pair], "alive")
			case "pinned-ai":
				g[ai]["fixed"] = "REJECT"
			case "pinned-hq":
				g[hq]["fixed"] = "REJECT"
			case "pinned-pool":
				g[pair]["fixed"] = y
			case "parent-order":
				g[ai]["all"] = []string{pair, "REJECT"}
			case "member-order":
				g[pair]["all"] = []string{x, y}
			case "front-lag", "front-settles":
				g[front]["now"] = a
				if tc.name == "front-settles" {
					f.env.Sleep = func(seconds int) {
						if seconds != 2 || g[front]["now"] != a {
							t.Fatal("unexpected wait")
						}
						g[front]["now"] = global
					}
				}
			case "front-pin":
				g[front]["fixed"] = global
			case "root-pin":
				g["Proxies"]["fixed"] = global
			case "backup-down":
				g[b]["alive"] = false
			}
			skip := f.env.BootRelay && tc.want == ""
			trace := ""
			f.run.h["curl"] = func(args []string, input string) (string, int) {
				url := lastURL(args)
				if strings.HasSuffix(url, "/providers/proxies") {
					return `{"providers":{"sub_a":{"proxies":[]},"sub_b":{"proxies":[{"name":"Node"}]}}}` + "\n200", 0
				}
				for name, row := range g {
					if strings.HasSuffix(url, "/proxies/"+policy.URLQuote(name)) {
						raw, _ := json.Marshal(row)
						return string(raw) + "\n200", 0
					}
					if strings.HasSuffix(url, compiler.RecoveryDelayPath(name)) {
						symbol := map[string]string{b: "B", daily: "D", cost: "C", pair: "S", global: "G"}[name]
						if symbol == "" {
							t.Fatal("unexpected target", name)
						}
						trace += symbol
						switch {
						case name == b:
							g[global]["now"], g[front]["now"], g[b]["alive"] = b, global, true
							if reload {
								g[front]["now"] = a
								if tc.name == "reload-change" {
									g[global]["fixed"] = b
								}
							}
						case name == daily && tc.name == "pin-after-first":
							g[hq]["fixed"] = "REJECT"
						case name == daily && tc.name == "upstream-changed":
							g[global]["now"] = a
						case name == pair && tc.name == "sensitive-fails":
							return "\n503", 0
						}
					}
				}
				if skip && (strings.HasPrefix(url, "https://") || strings.Contains(url, "/delay")) {
					t.Fatal("unexpected boot traffic")
				}
				return healthyCurl(args, input)
			}
			if reload {
				id, why := Locate(t.Context(), f.env.Locate, true, "")
				if why != "" || f.env.WarmReload(t.Context(), id.Cfg, id.PID, id.Ticks) != (tc.want != "") || trace != tc.want {
					t.Fatal(why, trace, tc.want)
				}
				return
			}
			if _, ok := f.env.ProbeConnectivity(t.Context(), ""); ok == skip || trace != tc.want ||
				strings.Count(strings.Join(f.sink.lines, "\n"), "单次复核落地池健康") != len(strings.TrimPrefix(tc.want, "B")) {
				t.Fatalf("ok=%t trace=%q want=%q: %v", ok, trace, tc.want, f.sink.lines)
			}
		})
	}
}
