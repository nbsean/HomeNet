// SPDX-License-Identifier: GPL-3.0-or-later
package surface

import (
	"encoding/json"
	"maps"
	"strconv"
	"strings"

	"github.com/nbsean/HomeNet/internal/business"
	"github.com/nbsean/HomeNet/internal/compiler"
	"github.com/nbsean/HomeNet/internal/intent"
	"github.com/nbsean/HomeNet/internal/platform"
	"github.com/nbsean/HomeNet/internal/txn"
	"github.com/nbsean/HomeNet/internal/vault"
)

// Return names only for rules on this private page. Never borrow labels
// from the current saved document or return the historical document.
func historyNames(doc map[string]any, ids map[string]bool) map[string]string {
	cfg, _ := doc["business"].(map[string]any)
	rules, _ := cfg["rules"].([]any)
	names := map[string]string{}
	for _, raw := range rules {
		r, _ := raw.(map[string]any)
		id, _ := r["id"].(string)
		name, _ := r["name"].(string)
		if name != "" && ids[id] {
			names[id] = name
		}
	}
	return names
}

type historySide struct {
	Names     map[string]string                  `json:"rule_names,omitempty"`
	Proof     string                             `json:"index_sha256,omitempty"`
	Render    string                             `json:"config_sha256,omitempty"`
	Declared  *compiler.Position                 `json:"declared_position,omitempty"`
	Effective *compiler.Position                 `json:"effective_position,omitempty"`
	ID        string                             `json:"generation_id"`
	Index     string                             `json:"index"`
	Digest    string                             `json:"intent_digest"`
	Revision  int                                `json:"revision"`
	Recipe    *compiler.PublicRecipe             `json:"recipe,omitempty"`
	Match     bool                               `json:"inputs_match"`
	Paths     map[string]compiler.ConfiguredPath `json:"paths,omitempty"`
	Reason    string                             `json:"reason,omitempty"`
	Source    string                             `json:"source,omitempty"`
}

// The preview and execution share the sealed inputs and compare both
// endpoints. Neither uses the mutable incoming candidate or a saved draft.
func historyPlan(e *txn.Engine, l txn.PublicLedger, head string, req map[string]any) map[string]any {
	previous := req["action"] == "preview_predecessor" || req["action"] == "rollback_predecessor"
	apply := req["action"] == "restore_history" || req["action"] == "rollback_predecessor"
	if apply && !e.AcquireLock() || !apply && l.Claim != nil && !e.PublicReadLock() {
		return cfgErr(codeBusy)
	}
	var projections *projectionReview
	if sealedID(e, l.Claim) != "" {
		projections = newProjectionReview(e, req)
		if projections == nil {
			return cfgErr("E_BASELINE_REQUIRED")
		}
	}
	if req["action"] != "history" || projections != nil {
		dir := cfgDir()
		slot, err := platform.LockHeavy(dir)
		if err != nil {
			return cfgErr(codeBusy)
		}
		defer slot.Close()
		if !reviewMemory(platform.LoadPaths()) {
			return cfgErr("E_MEMORY")
		}
	}
	h := e.History(&l)
	res := publicReply("history")
	res.set("head", head)
	res.set("can_restore", false)
	res.set("precheck", "not_run")
	if h == nil {
		return cfgErr("E_HISTORY_INCOMPLETE")
	}
	name, _ := req["domain"].(string)
	personalOff, _ := req["personal_offset"].(json.Number)
	if personalOff == "" {
		personalOff = "0"
	}
	var err error
	off := 0
	if n, ok := req["offset"].(json.Number); ok {
		off, err = strconv.Atoi(n.String())
	}
	if (off != 0 || personalOff != "0") && req["fingerprint"] == nil {
		return cfgErr(codeConflict)
	}
	if err != nil || off < 0 || name != "" && !business.CanonicalDomain(name) {
		return cfgErr(codeInvalidParam)
	}
	var pair *compiler.ProjectionComparison
	var point *txn.PublicPoint
	var a *txn.PublicGeneration
	kind := "history"
	if projections != nil && (previous || h.Branch != nil) {
		var release func()
		var reason string
		pair, release, reason = projections.edge(head, name, off)
		if pair == nil {
			if apply || req["fingerprint"] != nil {
				return cfgErr(codeConflict)
			}
			res.set("state", "unavailable")
			res.set("reason", reason)
			if !previous {
				res.set("state", "record_only")
				res.set("history", []any{map[string]any{"generation_id": h.Branch.ID, "index": h.Branch.Index, "state": "record_only", "reason": reason}})
			}
			return res
		}
		defer release()
	}
	if previous {
		kind = "predecessor"
		res.set("kind", kind)
		a, _ = e.PublicBase(l.Claim)
		if a != nil {
			res.set("active_generation", a.ID)
			res.set("active_index", a.Index)
		}
		var why string
		point, why = e.Predecessor(&l, h, a)
		if why != "" {
			if apply || req["fingerprint"] != nil {
				return cfgErr(codeConflict)
			}
			res.set("state", "unavailable")
			res.set("reason", why)
			return res
		}
		// Select a local view of the matching endpoint. Neither the independent
		// branch nor its rebuildable/record-only flags authorize this edge.
		h.Branch = &point.Before
		h.Recipe, _ = l.Claim.Recipe(h.Branch)
		h.Rebuildable, h.RecordOnly = false, false
	}
	b := h.Branch
	if b == nil {
		if req["action"] != "history" {
			return cfgErr(codeConflict)
		}
		res.set("history", []any{})
		return res
	}
	info := map[string]any{"generation_id": b.ID, "index": b.Index, "modified": b.Modified, "intent_digest": h.Docs[b.ID].Intent, "state": "record_only"}
	if b.Origin != "" {
		info["original_generation_id"] = b.Origin
	}
	if previous {
		res.set("predecessor", info)
		if point.Barrier {
			res.set("reinstates_withdrawn", true)
		}
		res.set("generation_id", b.ID)
	} else {
		res.set("history", []any{info})
	}
	if req["action"] != "history" && (!previous || req["generation_id"] != nil) && req["generation_id"] != b.ID {
		return cfgErr(codeConflict)
	}
	stop := func(reason string) map[string]any {
		if apply || req["fingerprint"] != nil {
			return cfgErr(codeConflict)
		}
		info["state"] = "record_only"
		info["reason"] = reason
		res.set("reason", reason)
		res.set("state", "record_only")
		return res
	}
	if !previous {
		a, _ = e.PublicBase(l.Claim)
	}
	if a == nil || a.Index == "" {
		return stop("unproven_baseline")
	}
	res.set("active_generation", a.ID)
	res.set("active_index", a.Index)
	if !previous && a.Origin == b.ID && a.Sum == b.Sum && a.Index == b.Index {
		return stop("already_restored")
	}
	if !previous && (h.RecordOnly || !e.BranchReady(h)) {
		return stop("missing_files")
	}
	dir := cfgDir()
	st, sum, err := vault.LoadWithDigest(dir, true)
	if err != nil || sum != h.Docs[b.ID].Secrets || sum != h.Docs[a.ID].Secrets {
		return stop("credentials_changed")
	}
	info["state"] = "needs_review"
	if h.Rebuildable && !e.HistoryIntact(b) {
		info["rebuild_required"] = true
	}
	if req["action"] == "history" {
		return res
	}
	saved, err := intent.Load(dir, st)
	if err != nil || !saved.Valid || !saved.Present {
		return stop("invalid_saved_intent")
	}
	m, err := compiler.Applied(compiler.StagingDir(e.Env.StagingDir))
	if err != nil || !a.Matches(&m) || m.IntentSHA256 != h.Docs[a.ID].Intent || m.SecretsSHA256 != sum {
		return stop("unproven_baseline")
	}
	res.set("saved_revision", saved.Revision)
	res.set("saved_differs", saved.SHA256 != m.IntentSHA256)
	fixes := [2]*compiler.PublicRecipe{nil, h.Recipe}
	fixes[0], _ = l.Claim.Recipe(a)
	var docs [2]intent.Loaded
	var files [2]compiler.PublicFile
	var inputs [2]string
	var sides [2]historySide
	var guards [2]func(bool) bool
	var modes [2]compiler.Mode
	var reports [2]*compiler.PublicReport
	if previous || pair != nil {
		res.set("saved_digest", saved.SHA256)
		res.set("saved_action", "preserve")
		if (!previous || a.Origin != "") && saved.SHA256 == m.IntentSHA256 {
			res.set("saved_action", "restore_new_revision")
		}
		res.set("restart_required", true)
	}
	observed := map[string]string{}
	if pair != nil && !previous {
		observed["branch"] = pair.HistoryBasis
	}
	for i, g := range []*txn.PublicGeneration{a, b} {
		var ok bool
		docs[i], ok = e.HistoryIntent(h, g.ID, st)
		if !ok {
			return stop("invalid_history_intent")
		}
		var r compiler.PublicReport
		if pair != nil {
			if i == 0 {
				r = pair.Before
			} else {
				r = pair.After
			}
		} else {
			f, stat, err := platform.OpenRegularRead(platform.JoinPath(dir, g.ProofName()), compiler.PublicIndexBytes)
			if err != nil {
				return stop("missing_files")
			}
			defer f.Close()
			files[i] = compiler.PublicFile{Reader: f, Size: stat.Size(), Receipt: g.Index}
			r = compiler.ReplayPublic(docs[i].Doc, [2]compiler.PublicFile{files[i], files[i]}, name, fixes[i], 0)
			if r.State != "reviewable" || r.ScopeChanged || r.Recipe().Key() != g.Fix {
				return stop("replay_failed")
			}
		}
		md := compiler.Mode{Kind: compiler.ModeV4, Intent: docs[i], IntentSHA256: docs[i].SHA256, Vault: st, SecretsSHA256: sum}
		inputs[i], guards[i] = verifyReplay(e, g, md, &r, apply && (pair != nil || previous || i == 0))
		modes[i], reports[i] = md, &r
		side := historySide{ID: g.ID, Index: g.Index, Digest: docs[i].SHA256, Revision: docs[i].Revision, Recipe: fixes[i], Match: inputs[i] != "", Paths: r.Paths}
		if g.Seal != "" {
			side.Proof, side.Render = g.Proof, g.Sum
		}
		if r.Preserve != nil {
			side.Effective = r.Preserve.Effective
			side.Declared = fixes[i].DeclaredPosition(docs[i].Doc)
		}
		if inputs[i] == "" {
			side.Reason = "inputs_unverified"
			for _, src := range r.Evidence[1].Sources {
				if g.Seal == "" && src.Active && src.Status == "FLOATING_REFERENCE" {
					got, _ := platform.AssetDigest(e.Env.OpenClashDir, "rule_provider/"+src.ID+".txt", "", 8<<20)
					observed[src.ID] = got
					if got != src.Digest {
						side.Reason, side.Source = "floating_cache_mismatch", src.ID
					}
				}
			}
		}
		sides[i] = side
	}
	personal, review, ok := comparePersonal(docs[0], docs[1], sum, personalOff)
	if !ok {
		return cfgErr(codeInvalidParam)
	}
	var delta compiler.PublicReport
	if pair != nil {
		delta = pair.Delta
	} else {
		delta = compiler.CompareHistory([2]map[string]any{docs[0].Doc, docs[1].Doc}, files, fixes, name, off)
	}
	if delta.State != "compared" && delta.State != "blocked" {
		return stop(delta.State)
	}
	if off > delta.Total {
		return cfgErr(codeInvalidParam)
	}
	token := businessDigest([]any{kind, head, inputs, observed, saved.SHA256, a.ID, b.ID, review.Fingerprint})
	if token == "" || req["fingerprint"] != nil && req["fingerprint"] != token {
		return cfgErr(codeConflict)
	}
	if _, k := txn.ReadLedger(platform.JoinPath(dir, "public-plan")); k != head || platform.PairPending(dir) || platform.Upgrading() || !e.HistoryIntact(a) || !e.BranchReady(h) || e.History(&l) == nil {
		return cfgErr(codeConflict)
	}
	res.set("state", "needs_review")
	res.set("fingerprint", token)
	res.set("personal", personal)
	res.set("comparison", delta)
	ids := map[string]bool{}
	for i := range review.Changes {
		diff := &review.Changes[i]
		ids[diff.Before.First], ids[diff.After.First] = true, true
	}
	for i := range delta.Changes {
		diff := &delta.Changes[i]
		for _, source := range []string{diff.Before.Traffic.Source, diff.Before.DNS.Source, diff.After.Traffic.Source, diff.After.DNS.Source} {
			if id, ok := strings.CutPrefix(source, "rule:"); ok {
				ids[id] = true
			}
		}
	}
	for i, key := range []string{"before", "after"} {
		sides[i].Names = historyNames(docs[i].Doc, ids)
		res[key] = sides[i]
	}
	res.set("requires_permission", review.RequiresPermission || delta.Permission || b.Modified)
	res.set("requires_order_confirmation", h.Recipe != nil && h.Recipe.Order != nil)
	res.set("requires_exception_confirmation", h.Recipe != nil && len(h.Recipe.Cuts) > 0)
	if pair != nil && h.Recipe != nil && h.Recipe.Overlap != "" && fixes[0] != nil && fixes[0].Key() != h.Recipe.Key() {
		res.set("restores_overlap", true)
		res.set("requires_exception_confirmation", len(h.Recipe.Cuts) > 0 || len(fixes[0].Cuts) > 0)
		res.set("requires_order_confirmation", h.Recipe.Order != nil || fixes[0].Order != nil)
	}
	res.set("requires_personal_permission", review.RequiresPermission || delta.PersonalFallback)
	res.set("window_required", true)
	res.set("fresh_approval_required", true)
	res.set("offset", off)
	res.set("page_size", compiler.PublicPage)
	guarded := previous || pair != nil
	sameSubs := !guarded || sameSubscriptions(docs)
	runtimeOK := !guarded || e.RegisteredRuntime(a, modes[0])
	if guarded {
		res.set("runtime_verified", runtimeOK)
	}
	if !previous && (saved.Revision >= intent.MaxRevision || pair != nil && saved.Revision+1 >= intent.MaxRevision) {
		return stop("revision_limit")
	}
	if !sameSubs || !runtimeOK || !previous && saved.SHA256 != m.IntentSHA256 || delta.State == "blocked" || review.Blocked || inputs[1] == "" || inputs[0] == "" || info["rebuild_required"] == true {
		if apply {
			return cfgErr("E_HISTORY_RECHECK_REQUIRED")
		}
		res.set("reason", "recheck_required")
		if !sameSubs {
			res.set("reason", "subscription_sources_changed")
		} else if !runtimeOK {
			res.set("reason", "runtime_unverified")
		} else if !previous && res["saved_differs"] == true {
			res.set("reason", "unapplied_intent")
		}
		if info["rebuild_required"] == true {
			res.set("reason", "rebuild_required")
		}
	} else {
		res.set("state", "reviewable")
		info["state"] = "reviewable"
		res.set("can_request_restore", true)
		res.set("challenge", businessDigest([]any{"restore-history", token, b.ID, b.Fix}))
		if apply {
			if e.DryRun || req["fingerprint"] != token || req["challenge"] != res["challenge"] || !planFlag(req, "confirm") || !planFlag(req, "window_confirmed") || req["accept_scope_change"] != nil ||
				planFlag(req, "permission") != res["requires_permission"] || planFlag(req, "personal_permission") != res["requires_personal_permission"] ||
				planFlag(req, "order_permission") != res["requires_order_confirmation"] || planFlag(req, "exception_permission") != res["requires_exception_confirmation"] {
				return cfgErr(codeConflict)
			}
			if guarded {
				for i, g := range []*txn.PublicGeneration{a, b} {
					if guards[i] == nil || !guards[i](true) || !e.CheckRetained(modes[i], g, reports[i]) {
						return cfgErr("E_PRECHECK_FAILED")
					}
				}
				valid := func(before bool) bool { return guards[0](before) && guards[1](before) }
				if previous {
					return rollbackPrevious(e, head, point, a, modes, valid)
				}
				raw, err := intent.Encode(docs[1].Doc, saved.Revision+1)
				if err != nil || !valid(true) || !projections.restore(head, modes[0], raw, reports[1]) {
					return cfgErr("E_PRECHECK_FAILED")
				}
				return finishPlan(e, head, a, token, valid, projections)
			}
			return restoreHistory(e, req, head, token, a, b, h.Recipe, files[1], modes[1], saved.Revision, inputs[1], guards[0])
		}
	}
	return boundedPlan(res)
}

func boundedPlan(res map[string]any) map[string]any {
	if data, err := json.Marshal(res); err != nil || len(data) > 48<<10 {
		return publicReply("output_budget")
	}
	return res
}

// Restore only from a fresh two-sided preview. Re-encode the target as a
// new revision and re-run the actual compiler before creating any claim.
func restoreHistory(e *txn.Engine, req map[string]any, head, token string, a, b *txn.PublicGeneration, fix *compiler.PublicRecipe, f compiler.PublicFile, md compiler.Mode, revision int, scope string, current func(bool) bool) map[string]any {
	raw, err := intent.Encode(md.Intent.Doc, revision+1)
	if err != nil {
		return cfgErr("E_HISTORY_LIMIT")
	}
	target, err := intent.LoadBytes(raw, md.Vault)
	if err != nil || !target.Valid || target.Revision <= revision {
		return cfgErr(codeConflict)
	}
	md.Intent, md.IntentSHA256 = target, target.SHA256
	r := compiler.ReplayPublic(target.Doc, [2]compiler.PublicFile{f, f}, "", fix, 0)
	if r.State != "reviewable" || r.ScopeChanged || r.Recipe().Key() != b.Fix || b.Modified && !r.PermitPlan(true, true, planFlag(req, "order_permission")) {
		return cfgErr(codeConflict)
	}
	var valid func(bool) bool
	ok := e.CheckHistory(md, raw, a, b, &r, func(files map[string]string, sum string) bool {
		if sum != b.Sum || current == nil || !current(true) || publicInputs(e, cfgDir(), &r, b.Index, files, sum, false, b) != scope {
			return false
		}
		targetOK := bindSwitch(e, &r, b.Index, files, sum, b, scope)
		if targetOK == nil {
			return false
		}
		valid = func(before bool) bool { return current(before) && targetOK(before) }
		return true
	})
	if !ok || valid == nil {
		return cfgErr("E_PRECHECK_FAILED")
	}
	return finishSwitch(e, head, a, token, valid)
}

// Recheck both exact layouts, including the registered projection and
// external dependencies. No proposal is consumed and no YAML is staged.
func rollbackPrevious(e *txn.Engine, head string, point *txn.PublicPoint, from *txn.PublicGeneration, modes [2]compiler.Mode, valid func(bool) bool) map[string]any {
	rc := e.RollbackPredecessor(head, point, modes, valid)
	if rc == txn.ExitRestoreF || cfgRecoveryPending(e.Env.BackupDir) {
		return cfgErr("E_RECOVERY_REQUIRED")
	}
	if rc != txn.ExitOK {
		return cfgErr(codeConflict)
	}
	l, key := txn.ReadLedger(platform.JoinPath(cfgDir(), "public-plan"))
	if key == "" {
		return cfgErr("E_RECOVERY_REQUIRED")
	}
	out := lockedStatus(l, key, e)
	if out["baseline"] != "registered" || out["active_generation"] != point.Before.ID {
		return cfgErr("E_RECOVERY_REQUIRED")
	}
	out.set("state", "rolled_back")
	out.set("rolled_back", true)
	out.set("runtime", "verified_at_rollback")
	out.set("from_generation", from.ID)
	out.set("pending", false)
	return out
}

// A changed subscription owner can park the live provider file mid-restore.
// Do not promise a verified rollback across that boundary. Source references
// stay private. The common vault digest was already checked on both sides.
func sameSubscriptions(docs [2]intent.Loaded) bool {
	keys := func(doc intent.Loaded) map[string]string {
		out := map[string]string{}
		airports, _ := doc.Doc["airports"].([]any)
		for _, row := range airports {
			m, _ := row.(map[string]any)
			id, _ := m["id"].(string)
			ref, _ := m["subscription_ref"].(string)
			out[id] = ref
		}
		return out
	}
	return maps.Equal(keys(docs[0]), keys(docs[1]))
}
