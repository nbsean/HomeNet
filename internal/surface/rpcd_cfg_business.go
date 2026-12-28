// SPDX-License-Identifier: GPL-3.0-or-later

package surface

import (
	"encoding/json"
	"errors"
	"maps"
	"os"
	"sort"
	"strconv"

	"github.com/nbsean/HomeNet/internal/business"
	"github.com/nbsean/HomeNet/internal/compiler"
	"github.com/nbsean/HomeNet/internal/intent"
	"github.com/nbsean/HomeNet/internal/platform"
	"github.com/nbsean/HomeNet/internal/vault"
)

// Preview shares the admin ACL and the exact proposed input with commit.
// It must not create an empty configuration, recover a journal, rotate
// anything or send traffic. Writes always repeat admission under .cfg.lock.
func withBusinessRequest(p map[string]any, fn func(*cfgTx) map[string]any) map[string]any {
	r, ok := p["business_review"].(map[string]any)
	if !ok {
		return withVault(fn)
	}
	// A changed credential file also invalidates a pending review. Never
	// include the vault or its standalone digest in a response.
	run := func(dir string) map[string]any {
		st, sum, err := vault.LoadWithDigest(dir, true)
		if errors.Is(err, vault.ErrSchemaUnsupported) {
			return cfgErr(codeSchemaUnsupported)
		}
		if err != nil {
			return cfgErr(codeInternal)
		}
		// Both handlers load the current document or require first install.
		// Batch preview can only touch a private, in-memory first-install vault.
		if p["initial"] != nil {
			present, err := platform.RegularFileExists(intent.Path(dir))
			if err != nil {
				return cfgErr(codeInternal)
			}
			if present {
				return cfgErr(codeConflict)
			}
		}
		tx := cfgTx{dir: dir, st: st, vaultSum: sum}
		if code := tx.bindEvent(r["mode"] == "preview"); code != "" {
			return cfgErr(code)
		}
		return fn(&tx)
	}
	switch r["mode"] {
	case "confirm":
		if !validParams(r, []paramSpec{{"mode", kindString, true}, {"fingerprint", kindString, true}, {"changes", kindBool, true}, {"permission", kindBool, false}}) {
			return cfgErr(codeInvalidParam)
		}
		return withCfgLock(run)
	case "preview":
		if !validParams(r, []paramSpec{
			{"mode", kindString, true}, {"offset", kindInt, false},
			{"path_target", kindString, false}, {"path_previous", kindString, false},
			{"path_failures", kindArray, false}, {"path_domain", kindString, false},
		}) {
			return cfgErr(codeInvalidParam)
		}
		if r["path_target"] == nil && (r["path_previous"] != nil || r["path_failures"] != nil) ||
			r["path_target"] != nil && p["initial"] != nil ||
			r["path_domain"] != nil && (r["path_failures"] == nil || r["path_domain"] == "") {
			return cfgErr(codeInvalidParam)
		}
	default:
		return cfgErr(codeInvalidParam)
	}
	dir := cfgDir()
	if platform.PairPending(dir) {
		return cfgErr("E_RECOVERY_REQUIRED")
	}
	out := run(dir)
	if platform.PairPending(dir) {
		return cfgErr("E_RECOVERY_REQUIRED")
	}
	return out
}

func businessPrecheck(doc map[string]any) map[string]any {
	_, invalid := inspectBusiness(doc)
	return invalid
}

func inspectBusiness(doc map[string]any) (compiler.BusinessInspection, map[string]any) {
	cfg, _ := doc["business"].(map[string]any)
	routes, _ := doc["service_routes"].(map[string]any)
	if cfg["preset"] == "blank" && len(routes) > 0 {
		return compiler.BusinessInspection{}, cfgFieldError("service_routes", vault.CodeConflict)
	}
	checked, err := compiler.InspectBusiness(doc)
	if err != nil {
		return compiler.BusinessInspection{}, cfgFieldError("business", err.Error())
	}
	return checked, nil
}

const businessPage = 16

// Both lists are paged. A cap on presentation must never truncate the
// comparison, the set of blockers or the decision to require permission.
func reviewWindow[T any](items []T, offset int) []T {
	return items[min(offset, len(items)):min(offset+businessPage, len(items))]
}

func localPublicRules(c business.Config) []business.Rule {
	var out []business.Rule
	for _, r := range c.Rules {
		if r.Enabled && (r.Kind == "ad" || r.Kind == "download" || r.Kind == "accelerator") {
			out = append(out, r)
		}
	}
	return out
}

func businessDigest(v any) string {
	b, err := json.Marshal(v)
	if err != nil {
		return ""
	}
	return platform.SHA256Hex(b)
}

// Check both the provider-backed defaults and the authored domain plan.
// A provider binding identifies an exit, not proof of provider contents.
// No synthetic domain is introduced to infer provider membership.
func (tx *cfgTx) checkBusinessChange(cur intent.Loaded, doc, p map[string]any) map[string]any {
	request, _ := p["business_review"].(map[string]any)
	if !cur.Present {
		_, err := os.Lstat(platform.JoinPath(platform.LoadCLIEnv().BackupDir, "adopt-active"))
		if !os.IsNotExist(err) || !compiler.DefaultPaths().CanInitialize() {
			return cfgErr(codeConflict)
		}
	}
	if cur.Present && !cur.Valid {
		return cfgFieldError("business", vault.CodeConflict)
	}

	cfg, err := business.Decode(doc["business"])
	if err != nil {
		return cfgFieldError("business", vault.CodeType)
	}
	old := business.Config{Preset: "balanced", Rules: []business.Rule{}}
	before := map[string]string{}
	after := compiler.BusinessDefaults(doc)
	if cur.Present {
		old, err = business.Decode(cur.Doc["business"])
		if err != nil {
			return cfgFieldError("business", vault.CodeConflict)
		}
		before = compiler.BusinessDefaults(cur.Doc)
	}
	// A provider edit is never writable here. Keep its local conflict
	// report available even when it cannot be rendered as a delegation.
	publicEdit := businessDigest(localPublicRules(old)) != businessDigest(localPublicRules(cfg))
	checked, invalid := inspectBusiness(doc)
	if invalid != nil {
		if !publicEdit || request["path_target"] != nil {
			return invalid
		}
		if request["mode"] != "preview" {
			return cfgFieldError("business", business.ErrBlocked.Error())
		}
		checked.Resources = business.ResourcesFrom(doc)
		checked.Policy, err = business.Compile(cfg, checked.Resources)
		if err != nil {
			return cfgFieldError("business", vault.CodeConflict)
		}
	}
	same := businessDigest(old) == businessDigest(cfg)
	var bypass business.ReviewResult
	checkNewBypasses(cur.Doc, doc, &bypass)
	if request == nil && same && !cur.Present && !bypass.RequiresPermission {
		return nil
	}
	active := business.Unconfigured()
	var prev business.Resources
	if cur.Present {
		prev = business.ResourcesFrom(cur.Doc)
		active, err = business.Compile(old, prev)
		if err != nil {
			return cfgFieldError("business", vault.CodeConflict)
		}
	}
	next, candidate := checked.Resources, checked.Policy
	if candidate == nil {
		return cfgFieldError("business", vault.CodeConflict)
	}
	result, err := business.Review(active, candidate)
	if err != nil && !errors.Is(err, business.ErrCoverage) {
		return cfgFieldError("business", vault.CodeConflict)
	}
	if why := tx.recipe.CheckSubgroup(doc); why != "" {
		result.AddIssue(why, "block", tx.recipe.Subgroup.ID, "", "")
	}
	// Registered corrections have their own withdrawal permissions. Do
	// not strand them by pausing the personal group that owns the rule.
	for _, id := range tx.recipe.PersonalOwners() {
		for i := range old.Rules {
			r := &old.Rules[i]
			if r.ID == id && cfg.Paused(r) {
				result.AddIssue("WITHDRAWAL_REQUIRED", "block", id, "", "")
			}
		}
	}
	engineFingerprint := result.Fingerprint
	if bypass.RequiresPermission {
		result.RequiresPermission = true
		result.Issues = append(result.Issues, bypass.Issues...)
	}
	// Compare effective choices even when a service keeps its symbolic
	// target and only the front, landing or allowed fallback changed.
	if cur.Present {
		checkCustomPaths(cur.Doc, doc, prev, next, &result)
		targets := maps.Clone(before)
		maps.Copy(targets, after)
		ids := make([]string, 0, len(targets))
		for id := range targets {
			ids = append(ids, id)
		}
		sort.Strings(ids)
		for _, id := range ids {
			if business.Expands(prev, next, before[id], after[id]) {
				result.AddIssue("PERMISSION_EXPANDED", "review", id, "", after[id])
			} else if business.SelectionChanged(prev, next, before[id], after[id]) {
				result.AddIssue("DEFAULT_SELECTION_CHANGED", "review", id, "", after[id])
			}
		}
	}
	// A change to an ordered backup can leave the first choice unchanged.
	for i := range result.Issues {
		if result.Issues[i].Code == "DEFAULT_SELECTION_CHANGED" {
			same = false
			break
		}
	}
	// Exact and suffix declarations have proof only inside the closed plan.
	// No package installer is attached here. Unseen provider siblings cannot
	// be cleared by accepting an ordinary personal rule edit.
	if publicEdit {
		result.AddIssue("PROVIDER_COVERAGE_UNKNOWN", "block", "", "", "")
	}
	if request == nil && same && maps.Equal(before, after) && !result.RequiresPermission && !result.Blocked && len(result.Changes) == 0 {
		return nil
	}
	// Bind both revisions and all proposed settings. This is a change
	// detector only. The caller still needs existing administrative rights.
	result.Fingerprint = businessDigest([]any{cur.SHA256, cur.Revision, tx.vaultSum, tx.event, doc, p["items"], engineFingerprint, before, after})
	if request["mode"] == "preview" {
		if request["path_target"] != nil {
			// A path inspection is never a confirmation for saving settings.
			result.Fingerprint = businessDigest([]any{result.Fingerprint, request})
		}
		offset := 0
		if n, ok := request["offset"].(json.Number); ok {
			offset, err = strconv.Atoi(n.String())
			if err != nil || offset < 0 || offset > max(len(result.Changes), len(result.Issues)) {
				return cfgErr(codeInvalidParam)
			}
		}
		rowCount, issueCount := len(result.Changes), len(result.Issues)
		result.Changes = reviewWindow(result.Changes, offset)
		result.Issues = reviewWindow(result.Issues, offset)
		reply := make(cfgReply, 11)
		reply.set("business_review", result)
		reply.set("saved_revision", cur.Revision)
		reply.set("defaults_before", before)
		reply.set("defaults_after", after)
		reply.set("defaults_assigned", compiler.BusinessAssignments(doc))
		reply.set("change_count", rowCount)
		reply.set("issue_count", issueCount)
		reply.set("offset", offset)
		reply.set("page_size", businessPage)
		reply.set("provider_coverage", "unverified")
		reply.set("public_switch", false)
		if tx.active != "" {
			reply.set("active_generation", tx.active)
		}
		if target, ok := request["path_target"].(string); ok {
			previous := target
			if key, supplied := request["path_previous"].(string); supplied {
				if _, found := prev[key]; !found {
					return cfgErr(codeInvalidParam)
				}
				previous = key
			}
			if _, found := next[target]; !found || offset != 0 {
				return cfgErr(codeInvalidParam)
			}
			paths := map[string]any{
				"target": target, "previous": previous, "groups": checked.Groups, "limit": compiler.GroupLimit,
				"saved": pathSummary(prev[previous]), "draft": pathSummary(next[target]),
				"expanded": business.Expands(prev, next, previous, target),
			}
			if failures, ok := request["path_failures"].([]any); ok {
				if result.Blocked || !simulatePaths(paths, candidate, target, request, failures) {
					return cfgErr(codeInvalidParam)
				}
			}
			reply.set("path_review", paths)
		}
		return reply
	}
	if result.Blocked {
		return cfgFieldError("business", business.ErrBlocked.Error())
	}
	if request == nil {
		return cfgFieldError("business_review", business.ErrConfirmation.Error())
	}
	if result.Fingerprint == "" || request["fingerprint"] != result.Fingerprint {
		return cfgErr(codeConflict)
	}
	if request["changes"] != true {
		return cfgFieldError("business_review.changes", business.ErrConfirmation.Error())
	}
	if result.RequiresPermission && request["permission"] != true {
		return cfgFieldError("business_review.permission", business.ErrPermission.Error())
	}
	// Only an explicitly requested and reviewed expansion can issue a receipt.
	tx.aligned = tx.aligned && result.RequiresPermission
	if err := business.Admit(active, candidate, business.Confirmation{Fingerprint: engineFingerprint, Changes: true, Permission: request["permission"] == true}); err != nil {
		return cfgFieldError("business", err.Error())
	}
	return nil
}
