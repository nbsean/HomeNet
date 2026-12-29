package txn

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/nbsean/HomeNet/internal/compiler"
	"github.com/nbsean/HomeNet/internal/platform"
	"github.com/nbsean/HomeNet/internal/runtime"
)

// v4 sync/apply. A router without an intent (unmanaged) or with an invalid
// one refuses sync and apply with exit 1 and zero side effects.

// v4State is the bound v4 transaction (nil until sync / preflight bind it;
// rollback and restore run without one).
type v4State struct {
	mode                   compiler.Mode
	staged                 compiler.Staged
	target                 string
	stage, source, running txFile
}

// runner is the engine's exec seam (production: platform.ExecRunner).
func (e *Engine) runner() platform.Runner {
	if e.Run != nil {
		return e.Run
	}
	return platform.ExecRunner{}
}

func (e *Engine) etcDir() string {
	if e.EtcDir != "" {
		return e.EtcDir
	}
	return platform.EtcDir()
}

func (e *Engine) v4Staging() string { return compiler.StagingDir(e.Env.StagingDir) }

func (e *Engine) generationPaths() compiler.Paths {
	return compiler.Paths{Staging: e.v4Staging(), ConfigDir: e.Env.ConfigDir, OpenClashDir: e.Env.OpenClashDir}
}

func (e *Engine) v4Target() string { return compiler.ConfigPath(e.Env.ConfigDir) }

// modeGate returns the mode and, when the command must stop here, its exit
// code (ok=false): only a valid v4 intent continues.
func (e *Engine) modeGate(cmd string) (compiler.Mode, bool, int) {
	md := compiler.DetectMode(e.etcDir())
	switch md.Kind {
	case compiler.ModeInvalid:
		e.Err(cmd + " 已拒绝：intent.json 存在但无效（" + errPaths(md) + "），请先修正意图配置")
		return md, false, ExitErr
	case compiler.ModeUnmanaged:
		if cmd == "apply" && e.GenerationID != "" {
			e.Stale = true
		}
		e.Err(cmd + " 已拒绝：本路由器尚未由 HomeNet 管理（没有 intent.json）。请先在控制台接管现有配置或新建配置")
		return md, false, ExitErr
	}
	return md, true, 0
}

func errPaths(md compiler.Mode) string {
	s := ""
	for i, f := range md.Errors {
		if i == 4 {
			return s + ",..."
		}
		if s != "" {
			s += ","
		}
		s += f.Path + ":" + f.Code
	}
	return s
}

// syncV4 compiles, runs the core precheck on the staged text and publishes
// the generation. It never touches live files.
func (e *Engine) syncV4(ctx context.Context, md compiler.Mode) int {
	e.Log("=== [sync] 意图编译 -> DFS 不变量 I-1~I-5 -> 规则序 C1-C10 -> 暂存代际 ===")
	skel, err := compiler.LoadSkeleton(compiler.SkeletonPath())
	if err != nil {
		return e.fail("未找到配置骨架文件: " + compiler.SkeletonPath())
	}
	coreOK := isExecutable(e.Env.CoreBin)
	var slot *os.File
	if coreOK {
		slot, err = e.coreSlot(ctx)
		if err != nil {
			return e.fail("内核探测无法取得资源锁，现有配置未变")
		}
	}
	probeCtx, finish := e.registerCheck(ctx)
	var probe runtime.CoreProbe
	stopProbe := func() {}
	// A compiler-only rootfs may have neither a core nor procfs. Guard
	// every actual core probe, including version checks during dry runs.
	if coreOK {
		probe = runtime.SyncFeatureProbe(e.Env.CoreBin, e.DryRun)
		probeCtx, stopProbe = watchPrecheck(probeCtx, readPressure)
	}
	if probeCtx.Err() != nil {
		finish()
		if slot != nil {
			slot.Close()
		}
		stopProbe()
		return e.fail("内存余量不足，取消本次内核探测" + e.pressureMessage(probeCtx))
	}
	env, err := runtime.CompileEnvProbe(probeCtx, e.runner(), probe, md, e.Env.CoreBin, coreOK, e.Warn)
	probeErr := probeCtx.Err()
	stopProbe()
	finish()
	if slot != nil {
		slot.Close()
	}
	if probeErr != nil {
		return e.fail("内核探测已取消，现有配置未变" + e.pressureMessage(probeCtx))
	}
	if err != nil {
		return e.fail("意图编译未通过: inbound_router_addrs@inbound（无法只读获取路由器自身地址，拒绝生成外部回连入站）")
	}
	v, err := compiler.CompileEnv(md, skel, env)
	if err != nil {
		fs := compiler.ErrFindings(err)
		for _, f := range fs {
			if strings.HasPrefix(f.Code, "naive_") {
				return e.fail(naiveFailure(f.Code))
			}
		}
		return e.fail("意图编译未通过: " + compiler.FailCodes(fs))
	}
	if e.DryRun {
		e.Log("[dry-run] 意图编译与 I-5 复验通过（未写入任何文件）")
		return ExitOK
	}
	if !e.acquireLock() {
		return ExitErr
	}
	if !e.currentInputs(md) {
		return ExitErr
	}
	if !e.ordinaryAllowed() {
		return e.fail("请先核对生效登记及配置，受控规则需要按生效代重新复核")
	}
	man, err := compiler.Stage(e.v4Staging(), v)
	if err != nil {
		return e.fail("暂存代际写入失败")
	}
	cfg := filepath.Join(compiler.PendingDir(e.v4Staging()), "generations", man.GenerationID, compiler.ConfigName)
	e.v4 = &v4State{mode: md, target: e.v4Target()} // precheck links sub_* caches
	if isExecutable(e.Env.CoreBin) || len(compiler.NaiveProfiles(md)) != 0 {
		if !isExecutable(e.Env.CoreBin) || !e.corePrecheck(ctx, cfg) {
			compiler.Discard(e.v4Staging(), &man)
			return e.fail("内核静态预检未通过，已丢弃暂存代际 " + man.GenerationID)
		}
		e.Log("内核静态预检通过！")
	}
	e.GenerationOut, e.WarnCodes = man.GenerationID, compiler.WarnCodes(man.Findings)
	e.Log("暂存代际 " + man.GenerationID + " 已登记就绪（未修改现网文件），请运行 homenet apply --generation " + man.GenerationID + " 发布。")
	if len(env.RouterAddrs) > 0 { // T-C V2-4: only when listeners made sync collect router_addrs
		e.Log("router_addrs 仅在 sync 时采集，路由器接口 IP 变动后须重新 sync")
	}
	return ExitOK
}

// The initial mode check precedes the engine lock. Configuration writers
// use a separate lock, so compare a fresh validated view under the engine
// lock before staging or applying a generation, including a hot reload.
func (e *Engine) currentInputs(md compiler.Mode) bool {
	now := compiler.DetectMode(e.etcDir())
	if !now.V4() || now.IntentSHA256 != md.IntentSHA256 || now.SecretsSHA256 != md.SecretsSHA256 {
		e.Stale = true
		e.Err("E_STALE: stale_generation（意图配置版本或内容已变化，请重新检查配置）")
		return false
	}
	return true
}

// applyV4Preflight is the locked re-check before any side effect: the
// active generation still matches the requested id and the intent and
// secrets digests it was compiled from.
func (e *Engine) applyV4Preflight(md compiler.Mode) bool {
	e.Log("[preflight] 暂存代际双检（持锁后、副作用前）...")
	pending := e.hasMarker("pending")
	if e.adopting {
		pending = e.adoptRef == "" || markerRef(e.backup("pending")) != e.adoptRef
	}
	if pending || e.hasMarker("tx-state.json") {
		e.Err("preflight 失败：检测到未完成事务标记 (" + e.backup("pending") + ")，请先执行 ./homenet rollback 完成恢复！")
		return false
	}
	if !e.currentInputs(md) {
		return false
	}
	dir := e.v4Staging()
	if e.public != nil {
		dir = e.public.dir
		if h := e.public.history; h != nil {
			if md.IntentSHA256 != h.source || md.SecretsSHA256 != h.mode.SecretsSHA256 {
				return false
			}
			md = h.mode
		}
	} else if !e.ordinaryAllowed() {
		e.Stale = true
		e.Err("应用已拒绝：请核对生效登记及配置")
		return false
	}
	st, err := compiler.VerifyStaged(dir, e.GenerationID, md)
	switch {
	case err == compiler.ErrStale:
		e.Stale = true
		e.Err("E_STALE: stale_generation（代际或意图/凭据摘要已变化，请重新执行 sync 预检）")
		return false
	case err != nil:
		e.Err("preflight 失败：未找到有效的暂存代际，请先执行 ./homenet sync")
		return false
	}
	if e.public == nil && st.Manifest.PublicIndex != "" || e.public != nil && !e.public.claim.Next.Matches(&st.Manifest) {
		return false
	}
	if platform.LookPath("uci") == "" || !isExecutable(e.Env.OpenClashInit) {
		e.Err("preflight 失败：未检测到 OpenWrt uci 工具或 " + e.Env.OpenClashInit)
		return false
	}
	e.v4 = &v4State{mode: md, staged: st, stage: pinFile(st.Config), target: e.v4Target()}
	e.WarnCodes = compiler.WarnCodes(st.Manifest.Findings)
	e.Log("[preflight] 全量预检通过（已绑定 generation=" + st.Manifest.GenerationID + "）。")
	return true
}

// promoteV4 installs the staged config (PROMOTING phase).
func (e *Engine) promoteV4() bool {
	if !e.v4.stage.same() || compiler.Promote(e.v4.staged, e.v4.target) != nil {
		e.Warn("代际 " + e.tx.genID + " 原子发布失败")
		return false
	}
	e.v4.source = pinFile(e.v4.target)
	if !e.v4.source.matches(e.v4.staged.Manifest.ConfigSHA256) {
		return false
	}
	e.Log("已从代际 " + e.tx.genID + " 原子发布配置至现网路径")
	return true
}

// uciValue: config_path points at HomeNet-v4.yaml, ipv6_enable / ipv6_dns
// derive from intent.general.ipv6 and enable_respect_rules is 0 (OpenClash
// rewrites dns.respect-rules from it; the v4 config publishes false). The
// managed key set is fixed (25); nothing outside openclash.config is
// written.
func (e *Engine) uciValue(key, def string) string {
	switch key {
	case "config_path":
		return e.v4.target
	case "ipv6_enable", "ipv6_dns":
		return compiler.UCIIPv6(e.v4.mode)
	case "enable_respect_rules":
		return "0"
	}
	return def
}

// smartUCI are the three OpenClash Smart keys an intent with
// general.smart_core sets together; nil when unset (the router settings
// stay untouched). Binaries are never changed.
func (e *Engine) smartUCI() [][2]string {
	switch compiler.SmartSetting(e.v4.mode) {
	case "on":
		return [][2]string{{"smart_enable", "1"}, {"auto_smart_switch", "1"}, {"core_type", "Smart"}}
	case "off":
		return [][2]string{{"smart_enable", "0"}, {"auto_smart_switch", "0"}, {"core_type", "Meta"}}
	}
	return nil
}

// v4Commit records the applied generation (commit tail).
func (e *Engine) v4Commit() bool {
	switch compiler.MarkApplied(e.v4Staging(), e.v4.staged) {
	case nil:
		e.retainRules(time.Now())
	case compiler.ErrAppliedCleanup:
		e.PersistenceIssue = "cleanup"
		e.Warn("生效版本已记录，暂存文件清理未完成")
	default:
		e.PersistenceIssue = "marker"
		e.Warn("配置已加载，但生效记录写入失败，请检查存储空间后重新检查并生效")
		return false
	}
	if !e.v4.published() {
		e.PersistenceIssue = "write"
		e.Err("生效登记期间配置发生变化，已保留回滚点")
		return false
	}
	return true
}

// liveCfg is the config the core runs: HomeNet-v4.yaml in the config dir.
func (e *Engine) liveCfg() string { return e.v4Target() }

// v4VerifyPolicy: the runtime identity checks plus the v4 structural check
// of the running copy against the published config.
func (e *Engine) v4VerifyPolicy(ctx context.Context, rendered string, exp runtime.CoreIdentity) bool {
	p := e.ProbeEnv(true)
	rt, tok := runtime.Locate(ctx, p.Locate, true, "")
	if tok != "" {
		e.Warn("RUNTIME_POLICY_DRIFT: 无法从运行核心进程定位生效配置文件（偏离字段: " + tok + "）")
		return false
	}
	if exp.PID != "" && rt != exp {
		e.Warn("RUNTIME_POLICY_DRIFT: 探活后策略校验前核心身份发生变化（偏离字段: runtime_core_identity_changed）")
		return false
	}
	v := runtime.PolicyEnv{Probe: p, RuntimeCoreSmart: e.Env.RuntimeCoreSmart}
	return e.verifyPair(e.v4.source, pinFile(rt.Cfg), v.SmartAllowed(ctx))
}
