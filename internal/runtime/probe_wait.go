package runtime

import (
	"context"
	"strconv"
)

// WaitReady ports wait_for_controller_and_providers (homenet:1886-1936):
// best effort, always returns; settle/timeout are the raw
// APPLY_SETTLE_SECS / APPLY_READY_TIMEOUT values (defaults 12 / 30).
func (p ProbeEnv) WaitReady(ctx context.Context, explicitCfg, settleRaw, timeoutRaw string) {
	settle, timeout := atoiDefault(settleRaw, 12), atoiDefault(timeoutRaw, 30)
	if settle <= 0 || timeout <= 0 {
		return
	}
	r := &probeRun{p: p, ctx: ctx}
	if !r.curlQuiet() {
		return
	}
	for elapsed := 0; elapsed < timeout; elapsed += 2 {
		if ctx.Err() != nil {
			return
		}
		if r.readyOnce(explicitCfg) {
			p.Log("控制面板与订阅源 Provider 已就绪（额外等待 " + strconv.Itoa(elapsed) + "s）")
			return
		}
		p.sleep(2)
	}
	p.Warn("等待控制面板与订阅源 Provider 就绪超时（" + strconv.Itoa(timeout) + "s），继续执行正式双路探活判定")
}

// atoiDefault mirrors `${VAR:-def}` + `^[0-9]+$` (non-numeric → -1, which
// the caller treats like bash's early return).
func atoiDefault(raw string, def int) int {
	if raw == "" {
		return def
	}
	if !isDigitStr(raw) {
		return -1
	}
	n, err := strconv.Atoi(raw)
	if err != nil {
		return -1
	}
	return n
}

func (r *probeRun) curlQuiet() bool {
	bin := r.p.ProbeCurlBin
	if bin == "" {
		bin = r.p.look("curl")
	}
	if bin == "" || !isExecutable(bin) {
		return false
	}
	r.curl = bin
	return true
}

func (r *probeRun) readyOnce(explicitCfg string) bool {
	quiet := r.p
	quiet.Log = func(string) {}
	quiet.Warn = quiet.Log
	id, e := Locate(r.ctx, quiet.Locate, quiet.InApply, explicitCfg)
	if e != "" {
		return false
	}
	// A new readiness sample must be able to observe a rewritten config.
	root := r.ctx
	r.ctx = WithController(root, id)
	defer func() { r.ctx = root }()
	r.cfg = id.Cfg
	ep, e := quiet.resolveEndpoints(r.ctx, r.cfg, false)
	if e != "" || !quiet.checkEndpoints(r.ctx, id.PID, &ep) {
		return false
	}
	code, _ := r.ctrlGetTimed("/version", 2, 4)
	if code != "200" {
		return false
	}
	code, body := r.ctrlGetTimed("/providers/proxies", 2, 5)
	if code != "200" {
		return false
	}
	ok, _, _ := subSummary(body, false) // providers are sub_<id>
	return ok || r.p.NoSubs
}
