package txn

import (
	"context"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/nbsean/HomeNet/internal/compiler"
	"github.com/nbsean/HomeNet/internal/intent"
	"github.com/nbsean/HomeNet/internal/platform"
	"github.com/nbsean/HomeNet/internal/policy"
)

// runInit runs an init script (or the network init) in the foreground with
// inherited stdio, never capturing it (bash `_run_interruptible` /
// `"$OPENCLASH_INIT" start 9>&-`): a daemonized grandchild holding the
// streams cannot turn a successful start into a failure. true when rc==0.
func (e *Engine) runInit(ctx context.Context, path, verb string) bool {
	var env []string
	if path == e.Env.OpenClashInit {
		// Ruby parses OpenClash's inline -e source using the locale even
		// with -E UTF-8. C.UTF-8 works on musl without a locale archive.
		env = []string{"LC_ALL=C.UTF-8", "LANG=C.UTF-8", "LC_CTYPE=C.UTF-8"}
	}
	code, err := platform.RunInherit(ctx, path, []string{verb}, env...)
	return err == nil && code == 0
}

// verifyArchive is the native safety gate: archive guard (location, name,
// symlink, sha256, bomb limits) then policy safe-restore --dry-run
// --require-manifest. "" = pass.
func (e *Engine) verifyArchive(snap string) bool {
	if fi, err := os.Lstat(snap + ".sha256"); err != nil || !fi.Mode().IsRegular() || fi.Size() > 4096 {
		e.Warn("[restore-guard] 缺少或无效的 SHA256 校验文件: " + snap + ".sha256")
		return false
	}
	if reason := e.guardSnapshot(snap); reason != "" {
		e.Warn("[restore-guard] " + reason)
		return false
	}
	m, err := compiler.SnapshotRecord(snap + ".applied.json")
	if err != nil && err != compiler.ErrNoStaging {
		e.Warn("[restore-guard] 无法核对快照的生效记录")
		return false
	}
	res := policy.ReviewRestore(e.Env.BackupDir, snap, e.Env.RestoreRoot, m.ConfigSHA256)
	errText, code := res.ErrText, res.Code
	e.stderrRaw(errText)
	return code == 0
}

// Managed snapshots cover OpenClash and UCI, never intent.json or secrets.
// Do not prune, stop services or initiate rollback against an incompatible
// local intent. Missing intent is still allowed for unmanaged recovery.
func (e *Engine) snapshotVersionOK() bool {
	if intent.CheckStoredVersion(e.etcDir()) != nil {
		e.Err("intent.json 格式或版本不受支持，已拒绝快照操作")
		return false
	}
	return true
}

// restoreSnapshot ports restore_snapshot (homenet:2903-2959) with the native
// guard in front of the policy restore (which re-verifies sha256 itself).
func (e *Engine) restoreSnapshot(ctx context.Context, snap string) bool {
	if !e.snapshotVersionOK() || !e.verifyArchive(snap) {
		return false
	}
	return e.restoreVerified(ctx, snap)
}

// Missing registration is a valid initial state, not permission to retire a
// registration installed by another writer while services were restarting.
func (f txFile) unchanged() bool {
	if f.info != nil {
		return f.same()
	}
	_, err := os.Lstat(f.path)
	return os.IsNotExist(err)
}

// The caller verified this exact archive under the transaction lock before
// writing the journal. SafeRestore repeats the check before extraction.
func (e *Engine) restoreVerified(ctx context.Context, snap string) (ok bool) {
	if e.fallback != nil {
		// A successful network check alone cannot certify a restored pair.
		defer func() {
			if !ok {
				e.NetworkState = "unverified"
			}
		}()
	}
	if !e.restoreAllowed(snap) {
		return false
	}
	// Only publish a departing branch after its pending marker is durable.
	// A power cut before this point leaves the old branch selected. Retry
	// from rollback or automatic recovery follows this same path.
	if code := e.rememberDeparture(); code != "" {
		e.Err(code)
		return false
	}
	record := snap + ".applied.json"
	original, companion := pinFile(platform.JoinPath(e.v4Staging(), "applied.json")), pinFile(record)
	var leaving departure
	if companion.info == nil {
		e.departing(ctx, &leaving)
	}
	if isExecutable(e.Env.OpenClashInit) && !e.runInit(ctx, e.Env.OpenClashInit, "stop") {
		e.Warn("恢复前停止 OpenClash 返回非零，继续执行安全文件恢复")
	}
	previous := e.oldSubs
	if previous == nil {
		previous = e.activeSources()
	}
	res := policySafeRestore(e.Env.BackupDir, snap, e.Env.RestoreRoot, false)
	out, errText, code := res.OutText, res.ErrText, res.Code
	e.stderrRaw(errText)
	if code != 0 {
		return false
	}
	if platform.LookPath("uci") != "" {
		_, _, _, _ = e.Run.Run(ctx, "uci", []string{"revert", "openclash"}, nil)
	}
	needReload := true
	switch strings.TrimRight(out, "\n") {
	case "NETWORK_RELOAD=0":
		needReload = false
	case "NETWORK_RELOAD=1":
	default:
		e.Warn("未获取到有效 network reload 判据，按保守策略执行 network reload")
	}
	if isFile(e.Env.CacheDB) && os.Remove(e.Env.CacheDB) != nil {
		return false
	}
	sources := e.activeSources()
	if !e.alignSubscriptions(previous, sources) {
		e.Warn("无法安全恢复原订阅缓存，请检查存储状态")
		return false
	}
	e.restoreLKGIfBroken(sources)
	if !e.checkRestoredConfig(ctx) {
		return false
	}
	if !e.reloadAndStart(ctx, needReload, companion.info != nil) || e.predecessorCheck != nil && !e.predecessorCheck(ctx) {
		return false
	}
	// Both automatic recovery and manual rollback retire pending only after
	// reconciling the applied generation with the restored configuration.
	if !e.restoreAllowed(snap) || !original.unchanged() || !companion.unchanged() {
		return false
	}
	exists, err := platform.RegularFileExists(record)
	if err == nil {
		if exists {
			err = compiler.ReconcileApplied(e.v4Staging(), e.liveCfg(), record, func(m compiler.Manifest) (string, string, bool) {
				// A retry from another process has no in-memory guard. A
				// controlled manual restore must still prove the live pair.
				if e.predecessorCheck == nil && m.PublicIndex != "" && !e.verifyRestoredRuntime(ctx, m, filepath.Base(snap)) {
					return "", "", false
				}
				digest, ok := e.rollbackIntent(snap, m)
				if ok && digest != m.IntentSHA256 && m.EditBinding != "" {
					l, key := ReadLedger(e.ledgerPath())
					g, _ := l.Claim.Endpoint(m)
					if key == "" || g == nil || g.Seal == "" || e.fallback == nil ||
						e.fallback.refresh != nil && !e.fallback.refresh(filepath.Base(snap)) {
						return "", "", false
					}
					m.IntentSHA256 = digest
					m.EditBinding, _ = g.EditBinding(&m, e.Env, e.etcDir())
					ok = m.EditBinding != ""
				}
				return digest, m.EditBinding, ok
			})
		} else {
			if _, statErr := os.Lstat(e.liveCfg()); os.IsNotExist(statErr) {
				e.Warn("快照恢复后没有受管配置，OpenClash 可能使用备用配置。请核对实际配置和入站监听，确认原业务是否恢复")
				leaving.retireCopy()
			}
			err = compiler.ForgetApplied(e.v4Staging())
			if err == nil {
				e.Warn("快照无代际记录，恢复后生效版本未知")
			}
		}
	}
	if err != nil {
		e.Warn("无法核对恢复后的代际记录，保留回滚点供重试")
		return false
	}
	return true
}

func (e *Engine) checkRestoredConfig(ctx context.Context) bool {
	cfg := e.liveCfg()
	if !isFile(cfg) {
		return true
	}
	if !nonEmptyFile(cfg) {
		e.Warn("恢复后主配置为空: " + cfg)
		return false
	}
	if b, err := os.ReadFile(cfg); err == nil && strings.Contains(string(b), "<INPUT_") {
		e.Warn("恢复后主配置仍含 <INPUT_...> 占位符: " + cfg)
		return false
	}
	if isExecutable(e.Env.CoreBin) && !e.corePrecheck(ctx, cfg) {
		e.Warn("恢复后内核静态配置校验失败")
		return false
	}
	return true
}

func (e *Engine) reloadAndStart(ctx context.Context, needReload, registered bool) bool {
	if needReload {
		root, ni := e.Env.RestoreRoot, e.Env.NetworkInit
		if (root == "/" || ni != "/etc/init.d/network") && isExecutable(ni) && !e.runInit(ctx, ni, "reload") {
			return false
		}
	} else {
		e.Log("本次恢复未涉及 network/wireless 配置，跳过 network reload")
	}
	if isExecutable(e.Env.OpenClashInit) && !e.runInit(ctx, e.Env.OpenClashInit, "start") {
		return false
	}
	return e.restoredHealthy(ctx, registered)
}

// restoredHealthy ports verify_restored_service_health (homenet:2878-2901).
func (e *Engine) restoredHealthy(ctx context.Context, registered bool) bool {
	if e.Env.ProbeServiceCmd != "" {
		if _, code := platform.RunShell(ctx, e.Env.ProbeServiceCmd); code != 0 {
			e.Warn("恢复后服务健康校验失败（PROBE_SERVICE_CMD 返回非零）")
			return false
		}
		return true
	}
	if e.Env.RestoreRoot != "/" {
		return true
	}
	// v1.5.0 PR A: a bare pgrep accepted a core that lived for one look
	// before OpenClash's start_fail disabled it (seen on a real router).
	if !e.settledHealthy(ctx) {
		return false
	}
	id, tok := e.settleSample(ctx)
	if tok != "" {
		e.RecoveryReason = ReasonUnstable
		return false
	}
	cfg := id.Cfg
	if e.fallback != nil {
		cfg = e.v4Target() // restoredPair checks both copies after startup
	}
	raw, err := platform.ReadRegularFile(cfg, 4<<20)
	if err != nil || !e.recoverNetwork(ctx, &hotState{running: id.Cfg, pid: id.PID, registered: registered}, raw) {
		e.RecoveryReason = "restored_network_unverified"
		return false
	}
	return true
}

func intOr(raw string, def int) int {
	if raw == "" {
		return def
	}
	n, err := strconv.Atoi(raw)
	if err != nil {
		return def
	}
	return n
}
