package txn

import (
	"context"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/nbsean/HomeNet/internal/platform"
)

// Rollback ports cmd_rollback (homenet:2970-3054). Selection order:
// pending → tx-state.json → last → newest snapshot. An explicitly named
// snapshot that is missing or fails verification is an error and never falls
// back to any other snapshot (F-13).
func (e *Engine) Rollback(ctx context.Context, explicit string) int {
	return e.rollback(ctx, explicit, false)
}

// WebRollback cannot use a named snapshot to bypass a controlled review.
// A pending retry may select only the unfinished transaction, never last.
func (e *Engine) WebRollback(ctx context.Context, explicit string) int {
	return e.rollback(ctx, explicit, true)
}

func (e *Engine) rollback(ctx context.Context, explicit string, web bool) int {
	pending := web && e.ledgerPending()
	allowed := func() bool {
		if !web {
			return true
		}
		if pending {
			return explicit == "" && e.ledgerPending()
		}
		return !e.ledgerPending() && e.ordinaryAllowed()
	}
	if !allowed() {
		return ExitErr
	}
	e.Log("=== [rollback] 快照预检 -> 统一事务锁 -> 复核快照与清单 -> 原子恢复重载 ===")
	if !e.snapshotVersionOK() {
		return ExitErr
	}
	// A foreign archive cannot even create the lock file. Repeat selection
	// and verification under lock so a concurrent publisher cannot silently
	// redirect the restore or cause a stale pending marker to be written.
	snap, code, done := e.rollbackTarget(explicit)
	if done {
		return code
	}
	if !e.DryRun {
		if !e.acquireLock() || !allowed() || !e.snapshotVersionOK() {
			return ExitErr
		}
		again, code, done := e.rollbackTarget(explicit)
		if done {
			return code
		}
		if again != snap {
			return e.fail("恢复目标已变化，请重新核对快照")
		}
	}
	return e.rollbackLocked(ctx, snap)
}

// The caller selected and verified this exact archive under the transaction lock.
func (e *Engine) rollbackLocked(ctx context.Context, snap string) int {
	if !e.checkRestore(snap, true) {
		e.Warn("恢复目标与本机授权基线不一致")
		if e.ledgerPending() {
			return ExitRestoreF
		}
		return ExitErr
	}
	if e.PublicExpired() || e.predecessorCheck != nil && markerRef(e.backup("last")) != filepath.Base(snap) {
		return ExitErr
	}
	if !e.pinRestore(filepath.Base(snap)) {
		if e.hasMarker("pending") || e.hasMarker("tx-state.json") {
			return ExitRestoreF
		}
		return ExitErr
	}
	if e.DryRun {
		e.Log("[dry-run] 计划执行: 安全恢复受管清单路径 -> 清理 cache.db/残余临时文件与断链 -> " + e.Env.NetworkInit + " reload -> " + e.Env.OpenClashInit + " start -> 健康核验")
		return ExitOK
	}
	if e.predecessorCheck != nil {
		e.PublicCommitted = true
		child, cancel := e.recoveryContext()
		defer cancel()
		ctx = child
	}
	e.Log("正在执行安全快照恢复: " + snap)
	if !e.restoreVerified(ctx, snap) {
		e.Warn("RESTORE_FAILED: 快照恢复或服务重载健康核验失败，保留 pending 标记供重试！")
		return ExitRestoreF
	}
	e.finishMarkers("")
	if e.RollbackIssue != "" || e.ledgerPending() {
		return ExitRestoreF
	}
	e.Log("RESTORED: 快照恢复与服务重载及健康核验全部完成。")
	return ExitOK
}

func (e *Engine) rollbackTarget(explicit string) (string, int, bool) {
	if explicit == "" {
		return e.selectImplicit(e.hasMarker("pending") || e.hasMarker("tx-state.json"))
	}
	snap := explicit
	if !strings.Contains(explicit, "/") {
		snap = e.backup(explicit)
	}
	if !isFile(snap) {
		return "", e.fail("显式指定的快照不存在（拒绝静默回退至其他快照）: " + explicit), true
	}
	// Entry name gate (shared with task_start_rollback): runs before any
	// verification or restore; the existence check above is a read-only
	// stat kept first for bash message parity.
	if !platform.RollbackSnapshotNameOK(filepath.Base(explicit)) {
		return "", e.fail("显式指定的快照名称非法（拒绝静默回退至其他快照）: " + strconv.Quote(explicit)), true
	}
	if !e.verifyArchive(snap) {
		return "", e.fail("显式指定的快照未通过安全与受管清单校验（拒绝静默回退至其他快照）: " + explicit), true
	}
	return snap, 0, false
}

// The engine lock covers selection through cleanup. A retry must name the
// same target as every existing journal, even with an explicit CLI argument.
func (e *Engine) pinRestore(ref string) bool {
	pending := e.backup("pending")
	if e.Retry != nil {
		// An idle request must not become a retry while it is queued.
		stale := e.ledgerPending()
		if *e.Retry != "" {
			stale = *e.Retry != platform.RecoveryRetry(pending, platform.TransactionState(e.backup("tx-state.json")))
		}
		if stale {
			e.Stale = true
			return false
		}
	}
	present := e.hasMarker("pending")
	if present && markerRef(pending) != ref || e.hasMarker("tx-state.json") && e.txStateSnapshot() != ref {
		e.Err("恢复目标与未完成事务不符，请核对 pending 和 tx-state.json，仅重试原目标。撤销接管请使用 homenet adopt restore")
		return false
	}
	if !present && e.predecessorCheck != nil && e.sealed != nil && e.sealed.reinstate != "" {
		ref = e.sealed.reinstate
	}
	if !present && !e.DryRun && writeMarker(pending, ref) != nil {
		e.Err("无法登记恢复目标，请检查备份目录和可用空间（未停服）")
		return false
	}
	return true
}

// finishMarkers promotes the already synced pending reference on commit, or
// removes it after a verified restore. Retire tx-state first: until both steps
// succeed pending must still outrank any older last during implicit rollback.
func (e *Engine) finishMarkers(next string) {
	pending := e.backup("pending")
	if next != "" {
		b, err := platform.ReadRegularFile(pending, 256)
		if err != nil || string(b) != next+"\n" {
			e.RollbackIssue = "snapshot"
			e.Warn("回滚标记异常，请核对快照 " + next)
			return
		}
	}
	if !removeMarker(e.backup("tx-state.json")) {
		e.RollbackIssue = "cleanup"
	} else if next != "" {
		if os.Rename(pending, e.backup("last")) != nil {
			e.RollbackIssue = "snapshot"
			e.Warn("回滚点登记失败，请核对快照 " + next)
			return
		}
	} else if !removeMarker(pending) {
		e.RollbackIssue = "cleanup"
	}
	dir, err := os.Open(e.Env.BackupDir)
	if err == nil {
		err = dir.Sync()
		dir.Close()
	}
	if err != nil || e.RollbackIssue != "" {
		e.RollbackIssue = "cleanup"
		e.Warn("事务标记清理未完成，请检查备份目录")
	}
}

func removeMarker(path string) bool {
	st, err := os.Lstat(path)
	return os.IsNotExist(err) || err == nil && st.Mode().IsRegular() && os.Remove(path) == nil
}

// selectImplicit returns (snapshot, exitCode, done). done=true means the
// command already finished with exitCode.
func (e *Engine) selectImplicit(unfinished bool) (string, int, bool) {
	var snap string
	switch {
	case e.hasMarker("pending"):
		ref := markerRef(e.backup("pending"))
		if strings.HasPrefix(ref, "adopt-") {
			e.Err("接管事务未完成，请使用 homenet adopt restore 重试")
			return "", ExitRestoreF, true
		}
		if !e.validRef(ref) {
			e.Warn("RESTORE_FAILED: pending 标记引用无效或快照缺失 (" + ref + ")，拒绝静默跳过！")
			return "", ExitRestoreF, true
		}
		snap = e.backup(ref)
	case e.hasMarker("tx-state.json"):
		ref := e.txStateSnapshot()
		if !e.validRef(ref) {
			e.Warn("RESTORE_FAILED: tx-state.json 引用无效或快照缺失 (" + ref + ")，拒绝静默跳过！")
			return "", ExitRestoreF, true
		}
		snap = e.backup(ref)
	case e.hasMarker("last"):
		ref := markerRef(e.backup("last"))
		if !e.validRef(ref) {
			return "", e.fail("last 标记引用无效或快照缺失 (" + ref + ")，拒绝静默跳过！"), true
		}
		snap = e.backup(ref)
	default:
		// v2.4.0: no marker names a snapshot: the newest one that has its checksum
		// (an archive published without one is skipped, never restored unverified)
		for _, f := range e.snapshotsNewestFirst() {
			if isFile(f.path + ".sha256") {
				snap = f.path
				break
			}
		}
	}
	if snap == "" || !isFile(snap) {
		if e.DryRun {
			e.Log("[dry-run] 未在 " + e.Env.BackupDir + " 检测到现有快照文件；实际恢复时将强制校验目录边界、SHA256 与受管清单完整性（仅允许 etc/config 与 etc/openclash）。")
			return "", ExitOK, true
		}
		return "", e.fail("未在 " + e.Env.BackupDir + " 找到可用快照文件"), true
	}
	if !e.verifyArchive(snap) {
		if unfinished {
			e.Warn("RESTORE_FAILED: 未完成事务快照校验失败，保留 pending 标记供人工排查！")
			return "", ExitRestoreF, true
		}
		return "", e.fail("快照校验失败，拒绝恢复并已保持现网原样: " + snap), true
	}
	return snap, 0, false
}
