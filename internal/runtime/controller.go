// SPDX-License-Identifier: GPL-3.0-or-later
package runtime

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"

	"github.com/nbsean/HomeNet/internal/compiler"
	"github.com/nbsean/HomeNet/internal/intent"
	"github.com/nbsean/HomeNet/internal/platform"
	"github.com/nbsean/HomeNet/internal/policy"
)

// Never persist decoded credentials or share them across operations.
// Review readers can run concurrently under the same short-lived context.
type controllerKey struct{}

type controllerSource struct {
	sync.Mutex
	id   CoreIdentity
	info os.FileInfo
	sum  string
	ep   policy.Endpoints
}

// WithController scopes endpoint reuse to one operation on a located core.
// Synthetic identities and single reads without a core are never cached.
func WithController(ctx context.Context, id CoreIdentity) context.Context {
	if !isDigitStr(id.PID) || !isDigitStr(id.Ticks) || id.Cfg == "" {
		return ctx
	}
	if s := controllerOf(ctx); s != nil && s.id == id {
		return ctx
	}
	return context.WithValue(ctx, controllerKey{}, &controllerSource{id: id})
}

func controllerOf(ctx context.Context) *controllerSource {
	s, _ := ctx.Value(controllerKey{}).(*controllerSource)
	return s
}

func (s *controllerSource) current(p *ProbeEnv, cfg string) bool {
	root := p.Locate.ProcRoot
	if root == "" {
		root = "/proc"
	}
	if s.id.Cfg != cfg || statTicks(filepath.Join(root, s.id.PID)) != s.id.Ticks {
		return false
	}
	st, err := os.Lstat(cfg)
	return err == nil && s.info != nil && platform.SameRevision(st, s.info)
}

func (p *ProbeEnv) controllerEndpoints(ctx context.Context, cfg string) (policy.Endpoints, string) {
	s := controllerOf(ctx)
	if s == nil {
		return policy.ResolveEndpoints(cfg)
	}
	s.Lock()
	defer s.Unlock()
	if cfg != s.id.Cfg {
		return policy.Endpoints{}, "runtime_core_identity_changed"
	}
	if s.info != nil {
		sum, err := platform.RegularSHA256(cfg, policy.MaxRuntimePolicyBytes)
		if err == nil && sum == s.sum && s.current(p, cfg) {
			return s.ep, ""
		}
		return policy.Endpoints{}, "runtime_core_identity_changed"
	}
	raw, fi, err := platform.ReadRegularFileInfo(cfg, policy.MaxRuntimePolicyBytes)
	if err != nil {
		return policy.Endpoints{}, "runtime_config_unreadable"
	}
	ep, tok := policy.ParseEndpoints(raw)
	if tok != "" {
		return policy.Endpoints{}, tok
	}
	s.info = fi
	if !s.current(p, cfg) {
		s.info = nil
		return policy.Endpoints{}, "runtime_core_identity_changed"
	}
	s.ep, s.sum = ep, platform.SHA256Hex(raw)
	return ep, ""
}

// ControllerRequest accepts fixed local API methods only. Path aliases
// select existing sampler limits, never an arbitrary URL or curl flags.
type ControllerRequest struct {
	Method, Path, Data string
	Connect, Timeout   int
	Index              *compiler.ReviewIndex
}

func proxySegment(s string) bool {
	if s == "" || s == "." || s == ".." {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || strings.IndexByte("-_.~", c) >= 0 {
			continue
		}
		if c != '%' || i+2 >= len(s) || !platform.ValidHex(s[i+1:i+3], true) {
			return false
		}
		i += 2
	}
	return true
}

func controllerLimit(method, path string) int {
	name, proxy := strings.CutPrefix(path, "/proxies/")
	switch method {
	case "GET":
		switch path {
		case "/version":
			return 16 << 10
		case "/providers/rules", "/rules":
			return 1 << 20
		case "/providers/proxies":
			return 4 << 20
		case "/connections", "/proxies":
			return 2 << 20
		}
		if proxy {
			key, q, delay := strings.Cut(name, "/delay?")
			if proxySegment(key) && (!delay || validDelay(q)) {
				return 64 << 10
			}
		}
		if q, ok := strings.CutPrefix(path, "/dns/query?name="); ok {
			host, typ, _ := strings.Cut(q, "&type=")
			if validLookupHost(host) && (typ == "A" || typ == "AAAA") {
				return 64 << 10
			}
		}
	case "DELETE":
		id, conn := strings.CutPrefix(path, "/connections/")
		if proxy && proxySegment(name) || conn && platform.ValidUUID(id) {
			return 1024
		}
	case "POST":
		if path == "/configs/geo" || path == "/upgrade/lgbm" {
			return 4096
		}
	case "PUT":
		sub, ok := strings.CutPrefix(path, "/providers/proxies/sub_")
		if path == "/configs?force=true" || ok && intent.ValidID(sub) {
			return 4096
		}
	}
	return 0
}

func validDelay(q string) bool {
	if url, ok := strings.CutPrefix(q, "url="); ok {
		url, ok = strings.CutSuffix(url, "&timeout=5000&expected=204")
		return ok && proxySegment(url)
	}
	tm, tail, ok := strings.Cut(q, "&expected=")
	status, url, found := strings.Cut(tail, "&url=")
	return ok && found && (tm == "timeout=3500" || tm == "timeout=2200" || tm == "timeout=2000") && proxySegment(status) && proxySegment(url)
}

// A status-like body suffix cannot stand in for curl's completion record.
// RS cannot occur unescaped in JSON. Each frame has an independent byte
// count. reduced counts wire bytes omitted by the single-table filter.
func controllerFrames(raw []byte, limits []int, method string, reduced int) []byte {
	result := raw[:0]
	for _, limit := range limits {
		frame, rest, ok := bytes.Cut(raw, []byte{0x1e})
		n := bytes.LastIndexByte(frame, '\n')
		if !ok || n < 0 || n+5 >= len(frame) || n+reduced > limit || frame[n+4] != ':' {
			return nil
		}
		status := string(frame[n+1 : n+4])
		if !isDigitStr(status) || status < "200" || status >= "300" && status < "400" || status >= "600" || string(frame[n+5:]) != strconv.Itoa(n+reduced) {
			return nil
		}
		body := bytes.TrimSpace(frame[:n])
		if status == "204" && n != 0 {
			return nil
		}
		if status == "200" && (method == "GET" || n > 0) && (len(body) == 0 || body[0] != '{' || !json.Valid(frame[:n])) {
			return nil
		}
		result = append(result, frame[:n+4]...)
		if len(limits) > 1 {
			result = append(result, 0x1e)
		}
		raw = rest
	}
	if len(raw) != 0 {
		return nil
	}
	return result
}

// Controller runs a single bounded curl, preserving each validated
// <body> LF <status> for the endpoint-specific decoders. No write retries.
func (p ProbeEnv) Controller(ctx context.Context, cfg string, r ControllerRequest) ([]byte, int) {
	if ctx.Err() != nil || r.Timeout <= 0 || r.Connect <= 0 || (r.Data != "") != (r.Path == "/configs?force=true") {
		return nil, -1
	}
	paths := []string{r.Path}
	sample := 0
	if r.Method == "GET" {
		switch r.Path {
		case "front-burst":
			sample = 32 << 10
		case "service-sample", "front-burst-end":
			sample = 16 << 10
		case "front-streams":
			sample = 256 << 10
		case "pair":
			paths = []string{"/connections", "/rules"}
		default:
			if strings.Contains(r.Path, "\x1e") {
				paths = strings.Split(r.Path, "\x1e")
				if len(paths) > 3 {
					return nil, -1
				}
				for _, part := range paths {
					if !strings.HasPrefix(part, "/proxies/") {
						return nil, -1
					}
				}
			}
		}
	}
	if sample != 0 {
		paths[0] = "/connections"
	}
	limits := make([]int, len(paths))
	wire, maxFile := 0, 0
	for i, path := range paths {
		n := controllerLimit(r.Method, path)
		if n == 0 {
			return nil, -1
		}
		if sample != 0 {
			n = sample
		}
		limits[i] = n
		wire += n + 16
		maxFile = max(maxFile, n)
	}
	ep, tok := p.resolveEndpoints(ctx, cfg, false)
	if tok != "" || ctx.Err() != nil {
		return nil, -1
	}
	host := strings.Replace(ep.CtrlConnectHost, "%", "%25", 1)
	base := "http://" + host + ":" + strconv.Itoa(ep.CtrlPort)
	head := ep.ControllerHeader()
	args := []string{"-q", "-s", "--globoff", "--proto", "=http", "--max-redirs", "0", "--noproxy", "*",
		"--connect-timeout", strconv.Itoa(r.Connect), "--max-time", strconv.Itoa(r.Timeout),
		"--max-filesize", strconv.Itoa(maxFile), "--write-out", "\n%{http_code}:%{size_download}\x1e"}
	if len(paths) > 1 {
		args = append(args, "--fail-early")
	}
	if r.Method != "GET" {
		args = append(args, "-X", r.Method)
	}
	if r.Data != "" {
		args = append(args, "-H", "Content-Type: application/json", "--data-raw", r.Data)
	}
	if strings.HasPrefix(r.Path, "/dns/query?") {
		args = append(args, "--config", "-")
		head = "url = " + strconv.Quote(base+r.Path) + "\n"
		if ep.Secret != "" {
			head += "header = " + strconv.Quote("Authorization: Bearer "+ep.Secret) + "\n"
		}
	} else {
		args = append(args, "--header", "@-", "--")
		for _, path := range paths {
			args = append(args, base+path)
		}
	}
	bin := p.ProbeCurlBin
	if bin == "" {
		bin = "curl"
	}
	var dst io.Writer
	var f ControllerTable
	if r.Method == "GET" && len(paths) == 1 && (sample != 0 || r.Path == "/connections" || r.Path == "/proxies" && r.Index != nil) {
		f.Limit, f.Index = wire, r.Index
		dst = &f
	}
	in := []byte(head)
	out, rc, err := platform.RunBounded(ctx, p.Run, bin, args, in, dst, wire)
	clear(in)
	if s := controllerOf(ctx); s != nil {
		s.Lock()
		valid := s.current(&p, cfg)
		if r.Method != "GET" {
			s.info = nil
			s.ep = policy.Endpoints{}
		}
		s.Unlock()
		if !valid {
			return nil, -1
		}
	}
	if rc != 0 {
		return nil, rc
	}
	if err != nil || ctx.Err() != nil {
		return nil, -1
	}
	if ep.CtrlCls == "private" && p.localityError(ctx, ep) != "" {
		return nil, -1
	}
	reduced := 0
	if dst != nil {
		if f.total > wire {
			return nil, 63
		}
		if f.bad {
			return nil, -1
		}
		out = f.data
		reduced = f.total - len(out)
	}
	out = controllerFrames(out, limits, r.Method, reduced)
	if out == nil || ctx.Err() != nil {
		return nil, -1
	}
	if dst != nil {
		// The sampler's size classes include only the legacy LF + status,
		// not curl's wire-length suffix. Pad after removing that suffix.
		f.data, f.total = out, len(out)+reduced
		out = f.Bytes()
	}
	return out, 0
}
