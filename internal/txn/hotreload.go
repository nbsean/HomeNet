// SPDX-License-Identifier: GPL-3.0-or-later

package txn

import (
	"bytes"
	"context"
	"encoding/json"
	"maps"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/nbsean/HomeNet/internal/compiler"
	"github.com/nbsean/HomeNet/internal/platform"
	"github.com/nbsean/HomeNet/internal/policy"
	"github.com/nbsean/HomeNet/internal/runtime"
)

// v1.6.0 PR H: controller hot-reload (D-new, decision 5). A v4 apply whose
// new generation differs from the applied one only in the homenet-owned
// sections is applied by PUT /configs?force=true on the running core: no
// OpenClash stop/start, so dnsmasq is never restarted. The core PID must
// stay the same; on any failure the previous running copy is PUT back, and
// if that fails too the result is RESTORE_FAILED (never a silent restart).

// Reasons of the hot path.
const (
	ReasonHotRevertFailed = "hot_reload_revert_failed"
	ReasonHotReverted     = "hot_reload_reverted"
	ReasonWindowRequired  = "maintenance_window_required"
)

// hotState is what the hot path decided (nil = restart class).
type hotState struct {
	changed                 bool
	running                 string // the running copy the core was started with
	prev                    []byte // its bytes before the reload
	next                    []byte // the overlay
	pid, ticks              string
	candidate               bool
	earlyUntil              time.Time // original first check after the candidate PUT
	registered              bool      // restoring a snapshot with a verified applied record
	loaded                  string
	original, before, input txFile
	priorID                 string
	source                  string // digest of the durable pre-reload configuration
}

// hotPlan returns a hot plan when the staged generation may be hot-applied.
func (e *Engine) hotPlan(ctx context.Context) *hotState {
	if e.v4 == nil || e.Env.HotReloadOff || e.adopting {
		return nil
	}
	prior, err := compiler.Applied(e.v4Staging())
	if err != nil {
		return nil // first v4 apply (or adoption): restart class
	}
	prevGen, fi, err1 := platform.ReadRegularFileInfo(e.v4.target, 4<<20)
	nextGen, err2 := platform.ReadRegularFile(e.v4.staged.Config, 4<<20)
	if err1 != nil || err2 != nil {
		return nil
	}
	if e.uciChanges(ctx) {
		return nil
	}
	id, tok := e.settleSample(ctx)
	if tok != "" || id.Cfg == "" {
		return nil
	}
	run, ri, err := platform.ReadRegularFileInfo(id.Cfg, 4<<20)
	if err != nil {
		return nil
	}
	ov, ok := compiler.Overlay(run, prevGen, nextGen, e.uciGet(ctx, "openclash.config.auto_smart_switch") == "1")
	if !ok {
		return nil
	}
	e.oldSubs, e.newSubs = subscriptionSources(prevGen), subscriptionSources(nextGen)
	if id.Cfg == e.v4.target && !bytes.Equal(ov, nextGen) {
		return nil
	}
	return &hotState{original: txFile{e.v4.target, fi}, before: txFile{id.Cfg, ri}, source: prior.ConfigSHA256, priorID: prior.GenerationID, changed: !bytes.Equal(prevGen, nextGen) || !bytes.Equal(run, ov), running: id.Cfg, prev: run, next: ov, pid: id.PID, ticks: id.Ticks}
}

// windowRequired: this router gates restart-class applies behind an
// explicit maintenance-window confirmation (env, or the marker file the
// adoption writes into the config directory).
func (e *Engine) windowRequired() bool {
	return e.Env.RequireWindow || isFile(e.etcDir()+"/require-window")
}

// uciChanges reports a managed key the apply would change.
func (e *Engine) uciChanges(ctx context.Context) bool {
	for _, kv := range uciManagedKeys {
		if e.uciGet(ctx, "openclash.config."+kv[0]) != e.uciValue(kv[0], kv[1]) {
			return true
		}
	}
	for _, kv := range e.smartUCI() {
		if e.uciGet(ctx, "openclash.config."+kv[0]) != kv[1] {
			return true
		}
	}
	return false
}

// hotApply runs the hot path; it returns the apply exit code.
func (e *Engine) hotApply(ctx context.Context, h *hotState) int {
	parent := ctx
	id := runtime.CoreIdentity{PID: h.pid, Ticks: h.ticks, Cfg: h.running}
	ctx = runtime.WithController(parent, id)
	e.Log("[apply] 热重载：仅订阅 / 节点 / 策略组 / 规则变化，经控制器重新加载，不重启 OpenClash 与 dnsmasq")
	if !h.original.matches(h.source) || !h.before.same() || !e.v4.stage.matches(e.v4.staged.Manifest.ConfigSHA256) {
		return e.fail("热重载输入已变化，请重新检查")
	}
	retain := h.changed || e.public != nil
	snap := e.snapshotForApply(retain)
	if snap == "" {
		return e.fail("热重载前无法创建可恢复快照，已中止，未修改现网")
	}
	if !retain {
		// A byte-identical reload still performs a PUT. Its pending
		// reference must resolve to the current generation, never last.
		defer func() {
			if !e.ledgerPending() && !e.protectedRefs()[filepath.Base(snap)] && !removeSnapshot(snap) {
				e.Warn("临时回滚快照未清理")
			}
		}()
	}
	h.loaded = h.running
	if !platform.MatchesPrivateFile(h.running, h.next) {
		h.loaded = h.running + ".homenet-new"
		if platform.WritePrivateFile(h.loaded, h.next) != nil {
			return e.fail("热重载暂存文件写入失败，未做任何修改")
		}
		defer os.Remove(h.loaded)
	}
	h.input = pinFile(h.loaded)
	backup := e.protectRules(ctx, h)
	if backup.dir != "" {
		defer e.releaseTemp(backup.dir)
	}
	logStart, _ := os.Lstat("/tmp/openclash.log")
	defer e.sourceWarnings(logStart)
	// Prepare the rollback point before touching the controller. Reuse the
	// same marker as a restart so disk pressure cannot strand an older last.
	if !e.claimPublic(snap) || writeMarker(e.backup("pending"), filepath.Base(snap)) != nil {
		return e.fail("热重载前无法登记回滚点，未修改现网")
	}
	ready := len(e.newSubs) == len(e.v4Airports()) && e.alignSubscriptions(e.oldSubs, e.newSubs)
	if ready {
		e.restoreLKGIfBroken(e.newSubs)
	}
	started := time.Now()
	sent := false
	if ready && h.input.matches(platform.SHA256Hex(h.next)) && h.original.same() && h.before.same() {
		status := e.ctlReload(ctx, h.running, h.loaded)
		if status == "" || ctx.Err() != nil {
			// A lost reply does not mean the PUT stopped. Never race it
			// with a second PUT or publish this generation.
			// Keep source-keyed parked files and owner markers in place
			// until explicit recovery stops the core and aligns the slots.
			if e.previousIntact(h) {
				e.recoverRules(backup) // missing/empty only, no overwrites
			}
			e.NetworkIssue = "reload_request"
			e.RecoveryReason = ReasonHotRevertFailed
			e.Err("热重载请求结果未确认，已停止操作，请核对回滚点")
			return ExitRestoreF
		}
		sent = status == "204" || status == "200"
	}
	requested := time.Now()
	valid := sent && e.hotSettled(ctx, h, true)
	settled := time.Now()
	if valid && !e.recoverNetwork(ctx, h, h.next) {
		e.NetworkIssue = "egress_dns"
		valid = false
	}
	var nodes map[string]int
	if valid {
		nodes = runtime.SubNodeCounts(e.ctlBody(ctx, h.running, "/providers/proxies"))
		// An unchanged, expired subscription is still a warning on the
		// original path. Don't rely on a transient early snapshot.
		if h.early() {
			for name := range e.newSubs {
				if nodes[name] < 1 {
					h.waitNormal(ctx)
					nodes = runtime.SubNodeCounts(e.ctlBody(ctx, h.running, "/providers/proxies"))
					break
				}
			}
		}
		valid = ctx.Err() == nil && e.replacementsReady(nodes) && e.sameHotCore(ctx, h)
	}
	e.Log("hot_put_ms=" + strconv.FormatInt(requested.Sub(started).Milliseconds(), 10) +
		" hot_settle_ms=" + strconv.FormatInt(settled.Sub(requested).Milliseconds(), 10) +
		" hot_network_ms=" + strconv.FormatInt(time.Since(settled).Milliseconds(), 10))
	// A reload is not durable until BOTH files and the applied record agree.
	wrote := false
	if valid && h.input.same() && h.before.same() && h.original.same() && e.v4.stage.same() {
		wrote = platform.WritePrivateIfChanged(h.running, h.next) == nil
		e.v4.running = pinFile(h.running)
	}
	if !wrote || !e.promoteV4() {
		if valid {
			e.PersistenceIssue = "write"
			e.Warn("热重载未能写回，正在恢复原配置及缓存")
		} else if !ready {
			e.Warn("订阅缓存来源切换失败，保留原配置")
		} else if !sent {
			e.NetworkIssue = "reload_request"
			e.Warn("热重载请求失败，正在经控制器恢复上一份配置")
		} else {
			e.Warn("热重载后检查失败，正在经控制器恢复上一份配置")
		}
		e.recoverRules(backup)
		// Include newly added slots in the undo. An existing owner
		// marker identifies any partially prepared replacement.
		old := e.oldSubs
		if !maps.Equal(old, e.newSubs) {
			old = maps.Clone(old)
			for name := range e.newSubs {
				if _, ok := old[name]; !ok {
					old[name] = ""
				}
			}
		}
		if !e.alignSubscriptions(old, e.oldSubs) {
			e.RecoveryReason = ReasonHotRevertFailed
			e.Err("无法安全恢复原订阅缓存，请检查存储状态")
			return ExitRestoreF
		}
		e.restoreLKGIfBroken(e.oldSubs)
		// Only undo our own write. A concurrent third version needs recovery.
		if wrote && h.running != e.v4.target && platform.MatchesPrivateFile(h.running, h.next) && h.original.same() {
			if platform.WritePrivateIfChanged(h.running, h.prev) != nil {
				return e.hotUnconfirmed()
			}
		}
		if !e.previousIntact(h) {
			return e.hotUnconfirmed()
		}
		// Undoing our running-copy write replaces the inode. Bind a fresh
		// controller operation only after rechecking the original bytes.
		if wrote {
			ctx = runtime.WithController(parent, id)
		}
		if ready {
			status := ""
			if e.sameHotCore(ctx, h) {
				status = e.ctlReload(ctx, h.running, h.running)
			}
			if (status != "204" && status != "200") || !e.hotSettled(ctx, h, false) {
				e.RecoveryReason = ReasonHotRevertFailed
				e.Err("热重载恢复失败：控制器不可用或恢复后检查未通过（不会自动重启 OpenClash，请手动检查）")
				return ExitRestoreF
			}
			e.recoverNetwork(ctx, h, h.prev)
			if !e.previousIntact(h) {
				return e.hotUnconfirmed()
			}
		}
		e.finishMarkers("")
		e.RecoveryReason = ReasonHotReverted
		return ExitRestored
	}
	if !e.commitReady() || !h.input.same() || !e.v4.running.matches(platform.SHA256Hex(h.next)) {
		return e.hotUnconfirmed()
	}
	if !e.v4Commit() {
		return ExitRestoreF
	}
	if retain {
		e.finishMarkers(filepath.Base(snap))
		if e.RollbackIssue == "" {
			e.prune(e.Env.KeepSnapshots)
		}
	} else {
		e.finishMarkers("")
	}

	e.Log("热重载完成：代理内核进程未变化（PID " + h.pid + "）")
	// v2.4.0: the caches the reloaded core runs on (nil on any error: no copy)
	e.providerWarnings(nodes)
	e.saveLKG(nodes, e.newSubs)
	if e.PersistenceIssue == "" && e.RollbackIssue == "" {
		e.trimSubscriptions()
	}
	return ExitOK
}

func (h *hotState) early() bool { return time.Now().Before(h.earlyUntil) }

func (h *hotState) waitNormal(ctx context.Context) {
	if d := time.Until(h.earlyUntil); d > 0 {
		sleepFor(ctx, d)
	}
}

func (e *Engine) sameHotCore(ctx context.Context, h *hotState) bool {
	id, tok := e.settleSample(ctx)
	if tok != "" || id.PID != h.pid || id.Ticks != h.ticks || id.Cfg != h.running || ctx.Err() != nil {
		e.NetworkIssue = "core_changed"
		e.Warn("热重载后代理内核进程变化或不可见")
		return false
	}
	return true
}

// hotSettled checks the reloaded core: same process, /version 200, the rule
// provider names and non-empty rules of the loaded text, and (when strict) the drift verify.
func (e *Engine) hotSettled(ctx context.Context, h *hotState, strict bool) bool {
	raw := h.prev
	if strict {
		raw = h.next
	}
	names := ruleNames(raw)
	// Keep three attempts over six seconds. A recovery always retains
	// the original cadence, as do whole-second simulated clocks.
	h.earlyUntil = time.Time{}
	if strict && e.Sleep == nil && h.ticks != "" {
		h.earlyUntil = time.Now().Add(2 * time.Second)
	}
	for i := 0; i < 3; i++ {
		if h.earlyUntil.IsZero() {
			e.sleep(ctx, 2)
		} else {
			sleepFor(ctx, [...]time.Duration{250 * time.Millisecond, 1750 * time.Millisecond, 4 * time.Second}[i])
		}
		if ctx.Err() != nil || !e.sameHotCore(ctx, h) {
			return false
		}
		if e.ctlCall(ctx, h.running, "GET", "/version", "") != "200" {
			if strict {
				e.NetworkIssue = "controller"
			}
			continue
		}
		if missing := missingRule(names, e.ctlBody(ctx, h.running, "/providers/rules")); missing != "" {
			if strict {
				e.NetworkIssue = "rule_provider"
			}
			if i == 2 {
				e.missingRuleWarning(missing)
			}
			continue
		}
		if strict {
			e.NetworkIssue = ""
			if !e.verifyPair(e.v4.stage, h.input, true) {
				e.NetworkIssue = "policy_drift"
				return false
			}
		}
		h.candidate = strict
		return true
	}
	return false
}

func (e *Engine) previousIntact(h *hotState) bool {
	m, err := compiler.Applied(e.v4Staging())
	return err == nil && m.GenerationID == h.priorID && m.ConfigSHA256 == h.source && h.original.matches(h.source) && pinFile(h.running).matches(platform.SHA256Hex(h.prev))
}

func (e *Engine) hotUnconfirmed() int {
	e.RecoveryReason = ReasonHotRevertFailed
	e.PersistenceIssue = "write"
	e.Err("热重载配置无法核对，请检查回滚点并恢复")
	return ExitRestoreF
}

// ctlReload asks the running core to load path (PUT /configs?force=true);
// the bearer travels on curl's stdin.
func (e *Engine) ctlReload(ctx context.Context, cfg, path string) string {
	b, _ := json.Marshal(map[string]string{"path": path})
	return e.ctlCall(ctx, cfg, "PUT", "/configs?force=true", string(b))
}

func ruleNames(raw []byte) []string {
	root, err := policy.ParseBoundedYAML(raw, policy.MaxRuntimePolicyBytes, policy.MaxYAMLAliases)
	if err != nil || root.Kind != policy.YMap {
		return nil
	}
	for i, key := range root.Keys() {
		if key == "rule-providers" && root.Vals()[i].Kind == policy.YMap {
			return root.Vals()[i].Keys()
		}
	}
	return nil
}

// A different non-empty set must not mask a missing provider. OpenClash may
// inject additional providers, so check the required subset in both directions of apply.
func rulesLoaded(names []string, body string) bool { return missingRule(names, body) == "" }
func missingRule(names []string, body string) string {
	var response struct {
		Providers map[string]struct{ RuleCount int }
	}
	if len(names) == 0 || json.Unmarshal([]byte(body), &response) != nil || len(response.Providers) == 0 {
		return "?"
	}
	for _, name := range names {
		if response.Providers[name].RuleCount <= 0 {
			return name
		}
	}
	return ""
}

// ctlCall returns the HTTP status of one controller call.
func (e *Engine) ctlCall(ctx context.Context, cfg, method, path, data string) string {
	out, _ := e.ctlResponse(ctx, cfg, method, path, data, 20)
	return statusOf(out)
}

func statusOf(out string) string {
	if i := strings.LastIndexByte(out, '\n'); i >= 0 {
		return out[i+1:]
	}
	return ""
}

func (e *Engine) ctlBody(ctx context.Context, cfg, path string) string {
	out, _ := e.ctlResponse(ctx, cfg, "GET", path, "", 20)
	i := strings.LastIndexByte(out, '\n')
	if i < 0 || out[i+1:] != "200" {
		return ""
	}
	return out[:i]
}

func (e *Engine) ctlResponse(ctx context.Context, cfg, method, path, data string, sec int) (string, bool) {
	if e.Ctl != nil { // test seam: "<body>\n<status>"
		return e.Ctl(method, path, data), ctx.Err() == context.DeadlineExceeded
	}
	p := e.ProbeEnv(true)
	p.ProbeCurlBin = "" // CLI probe overrides never control transaction writes.
	req := runtime.ControllerRequest{Method: method, Path: path, Data: data, Connect: 3, Timeout: sec}
	if path == "/proxies" {
		req.Index = &compiler.ReviewIndex{} // discard unrelated node histories
	}
	out, rc := p.Controller(ctx, cfg, req)
	return string(out), rc == 28 || ctx.Err() == context.DeadlineExceeded
}
