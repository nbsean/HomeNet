// SPDX-License-Identifier: GPL-3.0-or-later
package runtime

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/nbsean/HomeNet/internal/compiler"
)

type controlRunner struct {
	out        string
	rc         int
	err        error
	args       []string
	stdin      string
	ip         string
	calls, uci int
	after      func()
}

func (r *controlRunner) Run(_ context.Context, name string, _ []string, _ []byte) ([]byte, []byte, int, error) {
	switch name {
	case "uci":
		r.uci++
		return []byte("1"), nil, 0, nil
	case "ip":
		return []byte(r.ip), nil, 0, nil
	case "ifconfig":
		return nil, nil, 1, nil
	default:
		panic("curl bypassed bounded writer")
	}
}
func (r *controlRunner) RunTo(_ context.Context, name string, args []string, in []byte, w io.Writer) (int, error) {
	if name != "curl" {
		panic("unexpected command")
	}
	r.calls++
	r.args, r.stdin = args, string(in)
	for b := r.out; len(b) > 0; {
		n := min(8173, len(b))
		if _, err := w.Write([]byte(b[:n])); err != nil {
			return -1, err
		}
		b = b[n:]
	}
	if r.after != nil {
		r.after()
	}
	return r.rc, r.err
}
func ctlFrame(b, status string) string {
	return b + "\n" + status + ":" + strconv.Itoa(len(b)) + "\x1e"
}
func ctlRead(path string) ControllerRequest {
	return ControllerRequest{Method: "GET", Path: path, Connect: 2, Timeout: 4}
}

func TestControllerWire(t *testing.T) {
	cfg := writeCfg(t, "mixed-port: 7890\nexternal-controller: 0.0.0.0:9966\nsecret: synthetic-ctrl\n")
	good := ctlFrame("{}", "200")
	done := ctlFrame("", "204")
	for _, tt := range []struct {
		name, out string
		rc        int
		err       error
		cancel    bool
	}{
		{"huge", strings.Repeat("x", 2<<20) + good, 0, nil, false},
		{"missing", "{}\n200", 0, nil, false}, {"truncated", good[:len(good)-1], 0, nil, false},
		{"false length", "{}\n200:4\x1e", 0, nil, false}, {"extra reply", good + good, 0, nil, false},
		{"invalid JSON", ctlFrame("{", "200"), 0, nil, false},
		{"redirect", ctlFrame("{}", "302"), 0, nil, false}, {"signal", good, -1, nil, false},
		{"start failure", good, 0, errors.New("start"), false}, {"cancel", good, 0, nil, true},
		{"timeout", good, 28, nil, false}, {"partial", good, 18, nil, false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			r := &controlRunner{out: tt.out, rc: tt.rc, err: tt.err}
			if tt.cancel {
				r.after = cancel
			}
			if out, rc := (ProbeEnv{Run: r}).Controller(ctx, cfg, ctlRead("/version")); rc == 0 || out != nil {
				t.Fatalf("accepted rc=%d bytes=%d", rc, len(out))
			}
		})
	}
	for _, bad := range []string{done + "x", "\n204", ctlFrame("{}", "204"), done + done} {
		r := &controlRunner{out: bad}
		if out, rc := (ProbeEnv{Run: r}).Controller(context.Background(), cfg, ControllerRequest{Method: "PUT", Path: "/providers/proxies/sub_s1", Connect: 2, Timeout: 5}); rc == 0 || out != nil || r.calls != 1 {
			t.Fatal("false success or retried write")
		}
	}
	r := &controlRunner{out: good}
	p := ProbeEnv{Run: r, Look: func(s string) string { return s }}
	if out, rc := p.Controller(context.Background(), cfg, ctlRead("/version")); rc != 0 || string(out) != "{}\n200" || r.uci != 0 {
		t.Fatal("valid frame rejected or mixed auth queried")
	}
	args := strings.Join(r.args, " ")
	if strings.Contains(args, "synthetic-ctrl") || !strings.Contains(r.stdin, "Bearer synthetic-ctrl") || !strings.HasPrefix(args, "-q ") || !strings.Contains(args, "--max-redirs 0 --noproxy *") || lastURL(r.args) != "http://127.0.0.1:9966/version" {
		t.Fatal("curl policy")
	}
	if ep, tok := p.ResolveEndpoints(context.Background(), cfg); tok != "" || ep.ProxyAuth != "1:1" || r.uci != 3 {
		t.Fatal("mixed auth bypassed")
	}
	for _, x := range []ControllerRequest{ctlRead("/restart"), ctlRead("/proxies/../configs"), ctlRead("/proxies/x\x1e/rules"), ctlRead("/proxies/a/delay?foo=1"), ctlRead("/dns/query?name=a&x=b&type=A"), {Method: "PUT", Path: "/providers/proxies/sub_../x", Connect: 2, Timeout: 4}, {Method: "POST", Path: "/proxies", Connect: 2, Timeout: 4}} {
		if out, rc := p.Controller(context.Background(), cfg, x); rc == 0 || out != nil || r.calls != 1 {
			t.Fatalf("unapproved endpoint: %s", x.Path)
		}
	}
}
func TestControllerFramesAndSampler(t *testing.T) {
	cfg := writeCfg(t, "mixed-port: 7890\nexternal-controller: '[::]:8888'\nsecret: synthetic-ctrl\n")
	good := ctlFrame("{}", "200")
	r := &controlRunner{out: good + good}
	p := ProbeEnv{Run: r}
	call := func(req ControllerRequest) string {
		out, _ := p.Controller(context.Background(), cfg, req)
		return string(out)
	}
	if call(ctlRead("pair")) != "{}\n200\x1e{}\n200\x1e" || lastURL(r.args) != "http://[::1]:8888/rules" || !strings.Contains(strings.Join(r.args, " "), "--fail-early") {
		t.Fatal("pair")
	}
	for _, bad := range []string{good, good + good + good, good + ctlFrame("{}", "301"), "{}\n200:9\x1e" + good, good + ctlFrame("{}"+strings.Repeat(" ", 1<<20), "200")} {
		r.out = bad
		if call(ctlRead("pair")) != "" {
			t.Fatal("accepted partial pair")
		}
	}
	r.out = good + good
	if call(ctlRead("/proxies/a\x1e/proxies/b")) != "{}\n200\x1e{}\n200\x1e" {
		t.Fatal("batch")
	}
	r.out = good
	if call(ctlRead("/dns/query?name=example.test&type=AAAA")) == "" || strings.Contains(strings.Join(r.args, " "), "example.test") || !strings.Contains(r.stdin, "name=example.test") {
		t.Fatal("DNS request privacy")
	}
	for _, path := range []string{"front-burst-end", "service-sample", "/connections", "/proxies"} {
		req := ctlRead(path)
		body := `{"connections":[{"metadata":{"host":"example.test"}}]}`
		if path == "/proxies" {
			req.Index = &compiler.ReviewIndex{}
			body = `{"proxies":{"leaf":{"x":1}}}`
		}
		r.out = ctlFrame(body, "200")
		if response := call(req); response == "" || strings.Contains(response, "example.test") || strings.Contains(response, "leaf") {
			t.Fatal("stream filter", path)
		}
		r.out = strings.Repeat(" ", (2<<20)+20) + good
		if call(req) != "" {
			t.Fatal("stream truncation", path)
		}
	}
	for _, n := range []int{1024, 1025, 32 << 10, 32<<10 + 1} {
		shell := `{"connections":[{"metadata":{"host":""}}]}`
		r.out = ctlFrame(strings.Replace(shell, `""`, `"`+strings.Repeat("x", n-len(shell))+`"`, 1), "200")
		got := len(call(ctlRead("/connections"))) - 4
		if got < 0 || (got > 1024) != (n > 1024) || (got > 32<<10) != (n > 32<<10) {
			t.Fatalf("connection wire budget %d reduced to wrong class %d", n, got)
		}
	}
}
func TestControllerOperation(t *testing.T) {
	cfg := writeCfg(t, "mixed-port: 7890\nexternal-controller: 10.221.81.151:8888\nsecret: synthetic-ctrl\n")
	id := CoreIdentity{Cfg: cfg, PID: "42", Ticks: "123"}
	root := t.TempDir()
	if err := os.Mkdir(filepath.Join(root, id.PID), 0700); err != nil {
		t.Fatal(err)
	}
	stat := func(ticks string) {
		if err := os.WriteFile(filepath.Join(root, id.PID, "stat"), []byte("42 (core) "+strings.Repeat("0 ", 19)+ticks), 0600); err != nil {
			t.Fatal(err)
		}
	}
	stat(id.Ticks)
	ctx := WithController(context.Background(), id)
	addr := "1: br-test inet 10.221.81.151/24 scope global br-test\n"
	r := &controlRunner{ip: addr, out: ctlFrame("{}", "200")}
	p := ProbeEnv{Locate: LocateEnv{ProcRoot: root}, Run: r}
	read := func() bool { b, rc := p.Controller(ctx, cfg, ctlRead("/version")); return rc == 0 && len(b) > 0 }
	if !read() {
		t.Fatal("first read")
	}
	s := controllerOf(ctx)
	first := s.info
	if first == nil || s.sum == "" || !read() || s.info != first || r.uci != 0 {
		t.Fatal("not reused")
	}
	r.ip = "1: br-test inet 10.221.81.152/24 scope global br-test\n"
	if read() || r.calls != 2 {
		t.Fatal("private address no longer local")
	}
	r.ip = addr
	r.after = func() { r.ip = "" }
	if read() {
		t.Fatal("address changed during request")
	}
	r.after = nil
	r.ip = addr
	r.out = ctlFrame("", "204")
	if out, rc := p.Controller(ctx, cfg, ControllerRequest{Method: "PUT", Path: "/providers/proxies/sub_s1", Connect: 2, Timeout: 3}); rc != 0 || string(out) != "\n204" || s.info != nil || s.ep.Secret != "" {
		t.Fatal("write did not discard cache")
	}
	r.out = ctlFrame("{}", "200")
	if !read() || s.info == first {
		t.Fatal("missing fresh proof")
	}
	r.after = func() { stat("124") }
	if read() {
		t.Fatal("pid reused during read")
	}
	count := r.calls
	if read() || count != r.calls {
		t.Fatal("reused changed process")
	}
	stat("123")
	r.after = nil
	first = s.info
	s.sum = "changed"
	if read() || r.calls != count {
		t.Fatal("digest mismatch")
	}
	ctx = WithController(context.Background(), id)
	if !read() || controllerOf(ctx).info == first {
		t.Fatal("cross-operation reuse")
	}
	if err := os.WriteFile(cfg, []byte("mixed-port: 7890\nexternal-controller: 127.0.0.1:7777\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if read() {
		t.Fatal("source changed")
	}
}

func TestControllerSampleBudgets(t *testing.T) {
	// Synthetic controller objects only. Keep room for per-provider metadata
	// and a full rolling history without increasing the sampler limits.
	row := `{"name":"synthetic-node","type":"VMess","alive":true,"history":[` + strings.Repeat(`{"time":"2020-01-01T00:00:00.000000000Z","delay":100},`, 9) + `{"time":"2020-01-01T00:00:01Z","delay":97}]}`
	providers := `{"providers":{"sub_test":{"proxies":[` + strings.Repeat(row+",", 4095) + row + `]}}}`
	rules := `{"providers":{`
	var b strings.Builder
	for i := range 2048 {
		if i != 0 {
			b.WriteByte(',')
		}
		b.WriteString(`"test` + strconv.Itoa(i) + `":{"ruleCount":100,"updatedAt":"2020-01-01T00:00:01Z","behavior":"domain","vehicleType":"HTTP"}`)
	}
	rules += b.String() + "}}"
	for path, body := range map[string]string{"/providers/proxies": providers, "/providers/rules": rules} {
		n := controllerLimit("GET", path)
		t.Logf("sample %s bytes=%d cap=%d", path, len(body), n)
		if controllerFrames([]byte(ctlFrame(body, "200")), []int{n}, "GET", 0) == nil {
			t.Fatal("sample rejected")
		}
		if controllerFrames([]byte(ctlFrame("{}"+strings.Repeat(" ", n-1), "200")), []int{n}, "GET", 0) != nil {
			t.Fatal("accepted cap+1")
		}
	}
}
