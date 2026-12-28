// SPDX-License-Identifier: GPL-3.0-or-later
package surface

import (
	"encoding/json"
	"io"
	"maps"
	"os"
	"strconv"

	"github.com/nbsean/HomeNet/internal/compiler"
	"github.com/nbsean/HomeNet/internal/intent"
	"github.com/nbsean/HomeNet/internal/platform"
	"github.com/nbsean/HomeNet/internal/task"
	"github.com/nbsean/HomeNet/internal/txn"
)

// Local administrative entry point. The read-only network_review RPC has
// no write path. A slow private preflight must not run in the rpcd worker.
func cmdPublicPlan(c *cli) int {
	raw, err := io.ReadAll(io.LimitReader(os.Stdin, task.MaxPlanBytes+1))
	if err != nil || len(raw) > task.MaxPlanBytes {
		return cliIntentError(c, codeInvalidParam)
	}
	val, err := intent.DecodeJSON(raw)
	req, ok := val.(map[string]any)
	if err != nil || !ok {
		return cliIntentError(c, codeInvalidParam)
	}
	e := c.newEngine()
	defer e.Close()
	e.Log = func(string) {}
	// The JSON CLI owns stdout. Raw child diagnostics can include private
	// paths on either stream, including during restore prechecks.
	e.Out, e.RawErr = e.Log, nil
	return cliGuardEmit(c, "network_review", localPlan(e, req))
}

type projectionReview struct {
	trial               publicTrial
	saved               func(*retainedIndex, *savedReview, string, compiler.Mode, compiler.PublicFile, string, int) func()
	sealedBase          *compiler.PublicGeneration
	restore             func(string, compiler.Mode, []byte, *compiler.PublicReport) bool
	edge                func(string, string, int) (*compiler.ProjectionComparison, func(), string)
	basis, scope, issue string
	inspect             func(*txn.PublicLedger, string, compiler.Mode, [2]string, *compiler.PublicReport) (string, bool)
	check               func(compiler.Mode, *compiler.PublicReport, func(map[string]string, string) bool, bool) bool
	verified            func(*txn.PublicLedger, string) bool
}

func (p *projectionReview) forReport(r *compiler.PublicReport) *projectionReview {
	if r.DownloadPreview() {
		return p
	}
	return nil
}

func (p *projectionReview) approvedScope(basis string) string {
	if p == nil {
		return basis
	}
	if basis != p.basis {
		return ""
	}
	return p.scope
}

func (p *projectionReview) preflight(e *txn.Engine, md compiler.Mode, id string, r *compiler.PublicReport, match func(map[string]string, string) bool, prepare bool) bool {
	if p != nil || r.DownloadPreview() {
		return p != nil && p.check != nil && r.DownloadPreview() && p.check(md, r, match, prepare)
	}
	return e.CheckForSwitch(md, id, r, match, prepare)
}

// CLI and the private administrator task use the same dispatcher. A sealed
// review is selected by the registered endpoint or by compiler evidence.
func localPlan(e *txn.Engine, req map[string]any) map[string]any {
	invalid := func() map[string]any { return cfgErr(codeInvalidParam) }
	op, _ := req["action"].(string)
	if !publicRequestOK(req) {
		return invalid()
	}
	dir := cfgDir()
	if op == "read" {
		if _, err := os.Lstat(dir); os.IsNotExist(err) {
			return planStatus(txn.PublicLedger{}, "empty", e)
		}
	}
	if platform.PairPending(dir) {
		return cfgErr("E_RECOVERY_REQUIRED")
	}
	// Do not invoke intent.Lock's recovery side effects from the ledger.
	lock, err := platform.TryLockFileNoFollow(platform.JoinPath(dir, intent.LockName))
	if err != nil {
		return cfgErr(codeBusy)
	}
	defer lock.Close()
	path := platform.JoinPath(dir, "public-plan")
	l, head := txn.ReadLedger(path)
	if head == "" || platform.PairPending(dir) {
		return cfgErr("E_RECOVERY_REQUIRED")
	}
	if op == "read" {
		return planStatus(l, head, e)
	}
	switch op {
	case "save", "approve", "cancel", "revoke", "activate", "apply_saved", "withdraw", "restore_history", "rollback_predecessor", "resume_http":
		if cfgRecoveryPending(e.Env.BackupDir) {
			return cfgErr("E_RECOVERY_REQUIRED")
		}
	}
	conflict := func() map[string]any { return cfgErr(codeConflict) }
	if req["head"] != head && !(op == "history" && req["head"] == nil) {
		return conflict()
	}
	if op == "history" || op == "preview_history" || op == "restore_history" || op == "preview_predecessor" || op == "rollback_predecessor" {
		return historyPlan(e, l, head, req)
	}
	switch op {
	case "review_saved", "apply_saved", "review_withdraw", "withdraw", "resume_http":
		return savedPlan(e, l, head, req)
	}
	var trial *publicTrial
	var projections *projectionReview
	if l.Claim != nil && op != "cancel" && op != "revoke" {
		lock := e.AcquireLock
		if op == "preview" || op == "review" || op == "review_grant" {
			lock = e.PublicReadLock
		}
		if !lock() {
			return cfgErr(codeBusy)
		}
		if op == "review" || op == "review_grant" || op == "approve" {
			if a, state := e.PublicBase(l.Claim); a == nil && state != "runtime_guard_required" {
				return cfgErr("E_BASELINE_REQUIRED")
			}
		}
		projections = newProjectionReview(e, req)
		if projections != nil {
			trial = &projections.trial
			trial.inspect = func(md compiler.Mode, pair [2]string, r *compiler.PublicReport) (string, bool) {
				return projections.inspect(&l, head, md, pair, r)
			}
		}
	}
	switch op {
	case "preview":
		name, _ := req["domain"].(string)
		opts := maps.Clone(req["proposal"].(map[string]any))
		for _, k := range []string{"offset", "fingerprint"} {
			if v, ok := req[k]; ok {
				opts[k] = v
			}
		}
		var issue string
		if trial == nil {
			trial = &publicTrial{}
			trial.inspect = func(md compiler.Mode, pair [2]string, report *compiler.PublicReport) (string, bool) {
				assets, yaml, why := e.TrialInventory(md, pair[1], report, &l)
				issue = why
				return publicBasis(e, dir, report, pair[0], assets, yaml), false
			}
		}
		r := publicReviewWithTrial(name, opts, nil, nil, nil, trial)
		if projections != nil {
			issue = projections.issue
		}
		if issue != "" && r["download_check"] != nil {
			r.set("download_local_issue", issue)
		}
		r.set("head", head)
		return r
	case "activate":
		return activatePlan(e, l, head, req, projections, trial)
	case "cancel":
		if l.Draft == nil {
			return conflict()
		}
		l.Draft = nil
		l.Last = "cancelled"
	case "revoke":
		if l.Grant == nil {
			return conflict()
		}
		l.Revoked = l.Grant.Sequence
		l.Grant = nil
		l.Last = "revoked"
	case "save":
		if (l.Draft != nil) != planFlag(req, "replace_draft") {
			return conflict()
		}
		opts := req["proposal"].(map[string]any)
		proposed := maps.Clone(opts)
		proposed["fingerprint"] = req["fingerprint"]
		r := publicReviewWithTrial("", proposed, nil, nil, nil, trial)
		if r["ok"] == false {
			return r
		}
		if r["state"] != "reviewable" || r["download_check"] != nil && (projections == nil || projections.scope == "") {
			return conflict()
		}
		report := r["comparison"].(compiler.PublicReport)
		// Only drop keeps proved redundant by this successful move. Never
		// rewrite the previous grant or transfer a previous permission.
		if p := report.Preserve; p != nil && p.Replaced != "" {
			opts = map[string]any{"preserve": opts["preserve"]}
			if report.Retired {
				opts["retire_obsolete"] = true
			}
			fix := report.Recipe()
			if fix == nil {
				return conflict()
			}
			if len(fix.Cuts) > 0 {
				items := fix.Cuts
				var list []any
				for _, x := range items {
					list = append(list, map[string]any{"domain": x.Domain, "owner": x.Owner, "source": x.Source})
				}
				opts["exceptions"] = list
			}
			next := publicReviewWithTrial("", opts, nil, nil, nil, trial)
			if next["state"] != "reviewable" || next["current_index"] != r["current_index"] || next["candidate_index"] != r["candidate_index"] || next["saved_revision"] != r["saved_revision"] {
				return conflict()
			}
			r = next
		}
		l.Draft = &txn.PublicProposal{Options: opts, Fingerprint: r["fingerprint"].(string), Current: r["current_index"].(string), Candidate: r["candidate_index"].(string), Sequence: l.Sequence + 1}
		l.Last = "saved"
	default:
		p := l.Draft
		if op == "review_grant" {
			p = l.Grant
		}
		if p == nil {
			return conflict()
		}
		opts := maps.Clone(p.Options)
		opts["fingerprint"] = p.Fingerprint
		var scope string
		denied := false
		token := func() string { return businessDigest([]any{"local-approval-1", head, p.Fingerprint, scope}) }
		var check, inspect localPublicCheck
		if op == "approve" {
			if !planFlag(req, "confirm") || planFlag(req, "replace_grant") != (l.Grant != nil) {
				return conflict()
			}
			for _, k := range []string{"confirm", "permission", "order_permission", "confirm_retirement"} {
				if v, ok := req[k]; ok {
					opts[k] = v
				}
			}
			check = func(md compiler.Mode, receipt string, report *compiler.PublicReport) bool {
				if planFlag(req, "accept_scope_change") != report.ScopeChanged || planFlag(req, "permission") != report.Permission || planFlag(req, "order_permission") != (report.Preserve != nil) {
					denied = true
					return false
				}
				gate := projections.forReport(report)
				return gate.preflight(e, md, receipt, report, func(assets map[string]string, yaml string) bool {
					scope = gate.approvedScope(publicBasis(e, dir, report, p.Current, assets, yaml))
					return scope != "" && req["challenge"] == token()
				}, false)
			}
		} else {
			if v, ok := req["offset"]; ok {
				opts["offset"] = v
			}
			inspect = func(md compiler.Mode, receipt string, report *compiler.PublicReport) bool {
				if gate := projections.forReport(report); gate != nil {
					scope = gate.scope
					return scope != ""
				}
				assets, yaml := e.PublicInventory(md, receipt, report)
				scope = publicBasis(e, dir, report, p.Current, assets, yaml)
				return scope != ""
			}
		}
		name, _ := req["domain"].(string)
		result := publicReviewWithTrial(name, opts, check, inspect, nil, trial)
		if result["ok"] == false {
			return result
		}
		if denied {
			return cfgFieldError("packages.permission", "permission_required")
		}
		if result["state"] == "memory" {
			return cfgErr("E_MEMORY")
		}
		if result["state"] == "precheck_failed" || result["state"] == "unproven_inputs" {
			if scope != "" && req["challenge"] != token() {
				return conflict()
			}
			fail := cfgErr("E_PRECHECK_FAILED")
			fail["state"] = result["state"]
			return fail
		}
		if result["state"] != "reviewable" || result["current_index"] != p.Current || result["candidate_index"] != p.Candidate || scope == "" {
			return conflict()
		}
		if op != "approve" {
			if _, key := txn.ReadLedger(path); key != head {
				return conflict()
			}
			result.set("head", head)
			result.set("inputs_verified", true)
			result.set("precheck", "not_run")
			result.set("sequence", l.Sequence)
			if op == "review_grant" {
				if scope != p.Scope {
					return conflict()
				}
				result.set("grant_state", "revalidated")
				if projections != nil && projections.scope != "" {
					result.set("activation", "runtime_check_required")
				} else if a, _ := e.PublicBase(l.Claim); a == nil {
					result.set("activation", "baseline_required")
				} else if a.Index == "" {
					result.set("activation", "unverified_http")
				} else if a.Index != p.Current {
					result.set("activation", "wrong_current")
				}
			} else {
				result.set("challenge", token())
				if l.Grant != nil {
					result.set("replacing", l.Grant)
				}
			}
			return result
		}
		if result["verified"] != true {
			return conflict()
		}
		if l.Grant != nil {
			p.Replaces = l.Grant.Sequence
		}
		p.Permission = planFlag(req, "permission")
		p.Reorder = planFlag(req, "order_permission")
		p.ScopeChange = planFlag(req, "accept_scope_change")
		p.Sequence = l.Sequence + 1
		p.Scope = scope
		l.Grant, l.Draft = p, nil
		l.Last = "authorized"
	}
	out := writePlan(e, &l, head)
	if op == "approve" && out["ok"] != false {
		out.set("precheck", "passed")
	}
	return out
}

func writePlan(e *txn.Engine, l *txn.PublicLedger, head string) cfgReply {
	if platform.PairPending(cfgDir()) || platform.Upgrading() {
		return cfgErr(codeConflict)
	}
	if l.Claim != nil && !e.AcquireLock() {
		return cfgErr(codeBusy)
	}
	if cfgRecoveryPending(e.Env.BackupDir) {
		return cfgErr("E_RECOVERY_REQUIRED")
	}
	if e.PublicExpired() {
		return cfgErr("E_TIMEOUT")
	}
	e.PublicCommitted = true
	head = l.Commit(platform.JoinPath(cfgDir(), "public-plan"), head)
	if head == "" {
		return cfgErr("E_RECOVERY_REQUIRED")
	}
	return ledgerResponse(*l, head, e)
}

// Caller holds the intent/plan lock. Acquire the transaction lock before
// evaluating either endpoint and keep both through publication and recovery.
func activatePlan(e *txn.Engine, l txn.PublicLedger, head string, req map[string]any, projections *projectionReview, trial *publicTrial) map[string]any {
	p := l.Grant
	n, _ := req["grant_sequence"].(json.Number)
	if p == nil || n.String() != strconv.FormatUint(p.Sequence, 10) || p.Sequence <= l.Revoked || !planFlag(req, "confirm") || !planFlag(req, "window_confirmed") || e.DryRun {
		return cfgErr(codeConflict)
	}
	if !e.AcquireLock() {
		return cfgErr(codeBusy)
	}
	// A raw current index cannot stand in for a corrected active projection.
	before, state := e.PublicBase(l.Claim)
	// A sealed source can only be opened under the review's heavy lock.
	// Defer its identity check to that callback. Never infer initialization.
	renew := projections != nil && state == "runtime_guard_required"
	if before == nil && !renew {
		return cfgErr("E_BASELINE_REQUIRED")
	}
	init := !renew && before.Index == ""
	if init != planFlag(req, "accept_unverified_http") {
		return cfgErr("E_UNVERIFIED_HTTP")
	}
	if planFlag(req, "initialize") != init || init && (p.Current != p.Candidate || len(p.Options) != 0) || !init && (!renew && p.Current != before.Index || p.Current == p.Candidate) {
		return cfgErr(codeConflict)
	}
	dir := cfgDir()
	opts := maps.Clone(p.Options)
	opts["confirm"], opts["permission"], opts["order_permission"], opts["fingerprint"] = true, p.Permission, p.Reorder, p.Fingerprint
	if p.Options["retire_obsolete"] == true {
		opts["confirm_retirement"] = true
	}
	var valid func(bool) bool
	stale := false
	result := publicReviewWithTrial("", opts, func(md compiler.Mode, receipt string, r *compiler.PublicReport) bool {
		if renew {
			before = projections.sealedBase
			if before == nil || before.Index != p.Current || !r.RenewsProjection(before) {
				return false
			}
		}
		if r.ScopeChanged != p.ScopeChange || before.Modified != (len(r.Continuity) > 0) || r.Permission != p.Permission || (r.Preserve != nil) != p.Reorder || receipt != p.Candidate {
			return false
		}
		m, err := compiler.Applied(compiler.StagingDir(e.Env.StagingDir))
		if err != nil || !m.MatchesInputs(&md) {
			stale = true
			return false
		}
		projections = projections.forReport(r)
		return projections.preflight(e, md, receipt, r, func(assets map[string]string, yaml string) bool {
			scope := publicBasis(e, dir, r, p.Current, assets, yaml)
			if scope == "" || projections.approvedScope(scope) != p.Scope {
				stale = true
				return false
			}
			valid = bindSwitch(e, r, p.Current, assets, yaml, nil, scope)
			return valid != nil
		}, true)
	}, nil, nil, trial)
	if stale {
		return cfgErr(codeConflict)
	}
	if result["ok"] == false {
		return result
	}
	if result["verified"] != true || result["current_index"] != p.Current || valid == nil {
		return cfgErr("E_PRECHECK_FAILED")
	}

	return finishPlan(e, head, before, "", valid, projections)
}

func finishSwitch(e *txn.Engine, head string, before *txn.PublicGeneration, scope string, valid func(bool) bool) map[string]any {
	return finishPlan(e, head, before, scope, valid, nil)
}

func finishPlan(e *txn.Engine, head string, before *txn.PublicGeneration, scope string, valid func(bool) bool, projections *projectionReview) map[string]any {
	dir := cfgDir()
	rc, reason := e.ApplyChecked(head, before, scope, valid)
	if reason != "" {
		return cfgErr(reason)
	}
	l, key := txn.ReadLedger(platform.JoinPath(dir, "public-plan"))
	if key == "" {
		return cfgErr("E_RECOVERY_REQUIRED")
	}
	out := ledgerResponse(l, key, e)
	committed := projections != nil && (rc == txn.ExitOK || rc == txn.ExitSIGINT || rc == txn.ExitSIGTERM) &&
		key != head && out["activation"] == "runtime_guard_required" && projections.verified(&l, key)
	if committed {
		out.set("verified", true)
		out.set("modified", l.Claim.Next.Modified)
		if l.Claim.Next.Origin != "" {
			out.set("original_generation_id", l.Claim.Next.Origin)
		}
		out.set("applied", true)
		out.set("active_generation", l.Claim.Next.ID)
		out.set("active_index", l.Claim.Next.Index)
		out.set("activation", "registered")
	}
	out.set("exit_code", rc)
	if !committed && (rc != txn.ExitOK || key == head || out["applied"] != true || projections != nil) {
		code := "E_ACTIVATION_FAILED"
		if rc == txn.ExitRestored {
			code = "E_ACTIVATION_RESTORED"
			if before.Seal != "" && out["active_generation"] == before.ID {
				out.set("runtime", "verified_at_rollback")
			} else {
				out.set("runtime", "restored_config_only")
				out.set("dynamic_rules", "unverified")
			}
		}
		if rc == txn.ExitRestoreF || out["activation"] == "recovery_required" || cfgRecoveryPending(e.Env.BackupDir) || projections != nil && key != head && out["activation"] == "runtime_guard_required" {
			code = "E_RECOVERY_REQUIRED"
		}
		out.set("ok", false)
		out.set("code", code)
	} else {
		out.set("state", "registered")
		out.set("runtime", "verified_at_apply")
	}
	return out
}

// Bind the same inputs before consumption and after publication, when the
// original target and applied record have legitimately changed.
func bindSwitch(e *txn.Engine, r *compiler.PublicReport, index string, assets map[string]string, yaml string, saved *txn.PublicGeneration, scope string) func(bool) bool {
	dir := cfgDir()
	key := publicInputs(e, dir, r, index, assets, yaml, true, saved)
	if key == "" {
		return nil
	}
	return func(before bool) bool {
		if platform.PairPending(dir) {
			return false
		}
		want := key
		if before {
			want = scope
		}
		return publicInputs(e, dir, r, index, assets, yaml, !before, saved) == want
	}
}
