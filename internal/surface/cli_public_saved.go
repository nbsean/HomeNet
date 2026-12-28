// SPDX-License-Identifier: GPL-3.0-or-later
package surface

import (
	"encoding/json"
	"path/filepath"

	"github.com/nbsean/HomeNet/internal/compiler"
	"github.com/nbsean/HomeNet/internal/txn"
)

// A saved edit keeps the registered recipe. A withdrawal instead requires
// unchanged intent and secrets. Both lanes use the index retained
// for the actual active generation, never the incoming review slots.
func savedPlan(e *txn.Engine, l txn.PublicLedger, head string, req map[string]any) map[string]any {
	if e.DryRun || l.Claim == nil {
		return cfgErr("E_BASELINE_REQUIRED")
	}
	lock := e.AcquireLock
	if req["action"] == "review_saved" || req["action"] == "review_withdraw" {
		lock = e.PublicReadLock
	}
	if !lock() {
		return cfgErr(codeBusy)
	}
	m, err := compiler.Applied(compiler.StagingDir(e.Env.StagingDir))
	if err != nil {
		return cfgErr("E_BASELINE_REQUIRED")
	}
	a, _ := l.Claim.Endpoint(m)
	var fix *compiler.PublicRecipe
	var projections *projectionReview
	if a != nil && a.Seal != "" {
		// Use only the descriptor to locate the retained file. A valid
		// endpoint and recipe are acquired later under the heavy lock.
		projections = newProjectionReview(e, req)
		if projections == nil || projections.saved == nil || len(a.Proof) != 64 || filepath.Base(a.Proof) != a.Proof {
			return cfgErr("E_BASELINE_REQUIRED")
		}
	} else {
		a, _ = e.PublicBase(l.Claim)
		var ok bool
		if fix, ok = l.Claim.Recipe(a); !ok {
			return cfgErr("E_BASELINE_REQUIRED")
		}
	}
	if a == nil {
		return cfgErr("E_BASELINE_REQUIRED")
	}
	if req["action"] == "resume_http" {
		if a.Index != "" || l.Grant != nil || !planFlag(req, "confirm") || !planFlag(req, "accept_unverified_http") {
			return cfgErr(codeConflict)
		}
		l.Claim, l.Last = nil, "ordinary"
		return writePlan(e, &l, head)
	}
	if a.Index == "" {
		return cfgErr("E_BASELINE_REQUIRED")
	}
	name, _ := req["domain"].(string)
	var unchanged, changed, scopeMismatch, full bool
	apply := req["action"] == "apply_saved" || req["action"] == "withdraw"
	opts := map[string]any{}
	index := &retainedIndex{file: a.ProofName(), receipt: a.Index, fix: fix}
	edit := savedReview{engine: e, ledger: &l, active: a, manifest: &m, index: index, apply: apply}
	if projections != nil {
		index.open = func(md compiler.Mode, file compiler.PublicFile, domain string, offset int) func() {
			release := projections.saved(index, &edit, head, md, file, domain, offset)
			fix, a = index.fix, edit.active
			return release
		}
	}
	remove, withdraw := req["remove"].(map[string]any)
	if withdraw {
		if projections == nil && !fix.Adjusted() || !validParams(remove, []paramSpec{{"exceptions", kindArray, false}, {"preserve", kindObject, false}}) {
			return cfgErr(codeInvalidParam)
		}
		list, move, ok := publicChoices(remove)
		if !ok || len(list) == 0 && move.Domain == "" {
			return cfgErr(codeInvalidParam)
		}
		index.remove = &compiler.Withdrawal{Cuts: list, Order: move}
		index.ads, index.download = planFlag(req, "restore_ads"), planFlag(req, "restore_download")
	} else {
		off, _ := req["personal_offset"].(json.Number)
		if off == "" {
			off = "0"
		}
		if off != "0" && req["fingerprint"] == nil {
			return cfgErr(codeConflict)
		}
		edit.personalOffset = off
	}
	if projections != nil || !withdraw {
		index.compare = edit.compare
	}
	if !apply {
		for _, k := range []string{"offset", "fingerprint"} {
			if v, ok := req[k]; ok {
				opts[k] = v
			}
		}
	}
	if apply {
		if !planFlag(req, "confirm") || !planFlag(req, "window_confirmed") {
			return cfgErr(codeConflict)
		}
		opts["confirm"], opts["fingerprint"] = true, req["fingerprint"]
		opts["permission"], opts["order_permission"] = planFlag(req, "permission"), planFlag(req, "order_permission")
	}
	var scope, challenge, savedPrefix string
	var valid func(bool) bool
	var check, inspect localPublicCheck
	run := func(md compiler.Mode, receipt string, r *compiler.PublicReport) bool {
		savedPrefix = md.IntentSHA256[:12]
		if receipt != a.Index || withdraw != (r.Withdrawal != nil) || r.Replay != (fix != nil) || !withdraw && (r.Permission != a.Modified || r.Recipe().Key() != a.Fix) {
			return false
		}
		unchanged = m.MatchesInputs(&md)
		if withdraw && !unchanged {
			scopeMismatch = true
			return false
		}
		if !withdraw && unchanged && (apply || name == "") {
			return false
		}
		changed = r.ScopeChanged || a.Modified && m.SecretsSHA256 != md.SecretsSHA256
		// The sealed recipe becomes available only after opening the active
		// endpoint. Require exactly the permissions for this effective replay.
		if apply && !withdraw && (a.Modified != planFlag(req, "permission") || (fix != nil && fix.Order != nil) != planFlag(req, "order_permission")) {
			scopeMismatch = true
			return false
		}
		if apply && (changed != planFlag(req, "accept_scope_change") || edit.need != planFlag(req, "personal_permission")) {
			scopeMismatch = true
			return false
		}
		match := func(assets map[string]string, yaml string) bool {
			scope = publicInputs(e, cfgDir(), r, a.Index, assets, yaml, false, a)
			if scope == "" {
				return false
			}
			challenge = businessDigest([]any{"saved-plan-3", head, scope, edit.need, a.ID, a.Proof, r.Withdrawal, r.Overlap})
			if !apply {
				return challenge != ""
			}
			if challenge == "" || challenge != req["challenge"] || edit.guard != nil && !edit.guard(true) {
				return false
			}
			valid = bindSwitch(e, r, a.Index, assets, yaml, a, scope)
			return valid != nil
		}
		if apply {
			ok := projections.preflight(e, md, receipt, r, match, true)
			if !ok && withdraw && valid != nil {
				full = r.DerivedFull(e.Env.OpenClashDir)
			}
			return ok
		}
		if projections != nil {
			ok := projections.preflight(e, md, receipt, r, match, false)
			if !ok && withdraw {
				full = r.DerivedFull(e.Env.OpenClashDir)
			}
			return ok
		}
		assets, yaml := e.PublicInventory(md, receipt, r)
		if withdraw {
			full = r.DerivedFull(e.Env.OpenClashDir)
		}
		return match(assets, yaml)
	}
	if apply {
		check = run
	} else {
		inspect = run
	}
	result := publicReview(name, opts, check, inspect, index)
	if scopeMismatch {
		return cfgErr(codeConflict)
	}
	if !apply && result["state"] == "correction_recheck_required" {
		return result
	}
	if !withdraw && !apply && name != "" && unchanged && result["state"] == "reviewable" {
		result["scope"], result["active_generation"] = "registered_intent", a.ID
		return result
	}
	if !withdraw && unchanged && (apply || name == "") {
		return cfgErr("E_NO_CHANGES")
	}
	if result["ok"] == false {
		return result
	}
	if result["state"] == "memory" {
		return cfgErr("E_MEMORY")
	}
	if challenge != "" && apply && challenge != req["challenge"] {
		return cfgErr(codeConflict)
	}
	if full {
		if apply {
			return cfgErr("E_DERIVED_LIMIT")
		}
		result.set("state", "derived_limit")
		result.set("precheck", "not_run")
		result.set("reason", "reuse_existing_or_reclaim_unreferenced")
		return result
	}
	if result["state"] != "reviewable" || scope == "" || challenge == "" {
		if !apply && result["state"] != "unproven_inputs" {
			return result
		}
		return cfgErr("E_PRECHECK_FAILED")
	}
	if !apply {
		result.set("head", head)
		result.set("challenge", challenge)
		result.set("active_generation", a.ID)
		result.set("precheck", "not_run")
		result.set("scope", "saved_intent")
		result.set("requires_scope_confirmation", changed)

		r := result["comparison"].(compiler.PublicReport)
		result.set("requires_order_confirmation", r.Preserve != nil)
		if edit.personal != nil {
			result.set("personal", edit.personal)
			result.set("saved_prefix", savedPrefix)
			result.set("requires_personal_permission", edit.need)
			return boundedPlan(result)
		}
		if withdraw {
			result.set("scope", "active_withdrawal")
			result["requires_restore_ads"], result["requires_restore_download"] = index.remove.RestoreFlags()
		}
		return result
	}
	if result["verified"] != true || valid == nil {
		return cfgErr("E_PRECHECK_FAILED")
	}
	if edit.guard != nil {
		next := valid
		valid = func(before bool) bool { return edit.guard(before) && next(before) }
	}
	if projections != nil {
		projections.scope = scope
	}
	return finishPlan(e, head, a, scope, valid, projections)
}
