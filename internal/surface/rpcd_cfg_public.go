// SPDX-License-Identifier: GPL-3.0-or-later
package surface

import (
	"encoding/json"
	"errors"
	"os"
	"strconv"
	"strings"

	"github.com/nbsean/HomeNet/internal/business"
	"github.com/nbsean/HomeNet/internal/compiler"
	"github.com/nbsean/HomeNet/internal/intent"
	"github.com/nbsean/HomeNet/internal/platform"
	"github.com/nbsean/HomeNet/internal/vault"
)

// Fixed files only. The producer's receipt is not part of the RPC.
// The caller cannot supply provider data, overrides or a different intent.
const publicReceipt = "public-review.lock"

var publicSlots = [2]string{"public-current.rules", compiler.PublicCandidateFile}

func readLocalIndex(dir, file string, limit int) ([]byte, bool) {
	b, info, e := platform.ReadRegularFileInfo(platform.JoinPath(dir, file), limit)
	return b, e == nil && info.Mode().Perm()&0022 == 0
}

// Only the explicit boolean true qualifies. Presence is checked separately
// wherever the protocol distinguishes omission from an explicit false.
func planFlag(m map[string]any, key string) bool { return m[key] == true }

func publicReply(state string) cfgReply {
	return map[string]any{"state": state, "runtime": "unverified", "scope": "domain", "controlled": false, "ip_scope": "excluded", "public_switch": false, "verified": false}
}

func reviewPublic(name string, opts map[string]any) map[string]any {
	return reviewWithCheck(name, opts, nil)
}

// Only the local CLI can supply a preflight callback. The RPC schema is unchanged.
func reviewWithCheck(name string, opts map[string]any, check localPublicCheck) map[string]any {
	return publicReview(name, opts, check, nil, nil)
}

type localPublicCheck func(compiler.Mode, string, *compiler.PublicReport) bool

// Only the local CLI may supply a verified retained index. No path from RPC.
type retainedIndex struct {
	file, receipt string
	fix           *compiler.PublicRecipe
	remove        *compiler.Withdrawal
	ads, download bool
	// Never edit the compiler-bound right-hand replay before validation.
	open    func(compiler.Mode, compiler.PublicFile, string, int) func()
	delta   *compiler.PublicReport
	compare func(compiler.Mode, compiler.PublicFile, *compiler.PublicReport, string, int) string
}

func publicReview(name string, opts map[string]any, check, inspect localPublicCheck, saved *retainedIndex) cfgReply {
	return publicReviewWithTrial(name, opts, check, inspect, saved, nil)
}

// A trial may bind evidence to a read-only response. Only the private
// transaction reviewer can additionally supply a guarded preflight.
type publicTrial struct {
	inspect func(compiler.Mode, [2]string, *compiler.PublicReport) (string, bool)
	open    func(string, string) (func() *compiler.PublicGeneration, func())
}

func publicReviewWithTrial(name string, opts map[string]any, check, inspect localPublicCheck, saved *retainedIndex, trial *publicTrial) cfgReply {
	name = strings.ToLower(strings.TrimSuffix(name, "."))
	if name != "" && !business.CanonicalDomain(name) || !validParams(opts, []paramSpec{
		{"retire_obsolete", kindBool, false}, {"confirm_retirement", kindBool, false}, {"lookup", kindBool, false}, {"offset", kindInt, false}, {"fingerprint", kindString, false}, {"confirm", kindBool, false}, {"permission", kindBool, false}, {"exceptions", kindArray, false}, {"exception", kindObject, false}, {"preserve", kindObject, false}, {"order_permission", kindBool, false},
	}) {
		return cfgErr(codeInvalidParam)
	}
	items, move, ok := publicChoices(opts)
	if !ok {
		return cfgErr(codeInvalidParam)
	}
	offset := 0
	if n, ok := opts["offset"].(json.Number); ok {
		var e error
		if offset, e = strconv.Atoi(n.String()); e != nil || offset < 0 {
			return cfgErr(codeInvalidParam)
		}
	}
	confirm := planFlag(opts, "confirm")
	sealed := saved != nil && saved.open != nil
	if saved != nil && saved.fix != nil {
		items = saved.fix.Cuts
		if saved.fix.Order != nil {
			move = *saved.fix.Order
		}
	}
	if confirm && offset != 0 || !confirm && planFlag(opts, "permission") || planFlag(opts, "order_permission") && (!confirm || !sealed && move.Domain == "") {
		return cfgErr(codeInvalidParam)
	}
	lookup := planFlag(opts, "lookup")
	if lookup && (sealed || move.Domain != "" || name == "" || confirm || offset != 0 || opts["fingerprint"] != nil) {
		return cfgErr(codeInvalidParam)
	}
	dir := cfgDir()
	slot, e := platform.LockHeavy(dir)
	if e != nil {
		return cfgErr(codeBusy)
	}
	defer slot.Close()
	if !reviewMemory(platform.LoadPaths()) {
		return publicReply("memory")
	}
	if platform.PairPending(dir) {
		return cfgErr("E_RECOVERY_REQUIRED")
	}
	st, sum, e := vault.LoadWithDigest(dir, true)
	if e != nil {
		return cfgErr(codeInternal)
	}
	cur, e := intent.Load(dir, st)
	if errors.Is(e, intent.ErrSchemaUnsupported) {
		return cfgErr(codeSchemaUnsupported)
	}
	if e != nil || !cur.Present || !cur.Valid {
		return cfgErr(codeValidation)
	}

	halt := func(state string) map[string]any {
		if confirm || offset != 0 || opts["fingerprint"] != nil {
			return cfgErr(codeConflict)
		}
		return publicReply(state)
	}
	var pair [2]compiler.PublicFile
	var attrs [2]os.FileInfo
	var hashes [2]string
	var receipt []byte
	files := publicSlots
	if saved != nil {
		files = [2]string{saved.file, saved.file}
		hashes = [2]string{saved.receipt, saved.receipt}
	} else {
		receipt, ok = readLocalIndex(dir, publicReceipt, 130)
		if !ok || len(receipt) != 130 || receipt[64] != '\n' || receipt[129] != '\n' {
			return halt("unavailable")
		}
		hashes = [2]string{string(receipt[:64]), string(receipt[65:129])}
	}
	for i, file := range files {
		if i == 1 && saved != nil && saved.compare != nil {
			pair[i], attrs[i] = pair[0], attrs[0]
			break
		}
		f, info, err := platform.OpenRegularRead(platform.JoinPath(dir, file), compiler.PublicIndexBytes)
		if err != nil {
			return halt("unavailable")
		}
		defer f.Close()
		if info.Mode().Perm()&0022 != 0 {
			return halt("unavailable")
		}
		attrs[i] = info
		pair[i] = compiler.PublicFile{Reader: f, Size: info.Size(), Receipt: hashes[i]}
	}
	var report compiler.PublicReport
	var previous *compiler.PublicGeneration
	var recipe *compiler.PublicRecipe
	var ledgerHead string
	// The active view must expire before releasing the heavy slot. Only the
	// internal transaction reviewer can open one, never RPC or JSON input.
	var recheck func() *compiler.PublicGeneration
	if saved == nil {
		var claim *compiler.PublicClaim
		previous, claim, ledgerHead = registeredPublic(dir, hashes[0], cur.SHA256, sum)
		if previous != nil {
			if previous.Seal != "" {
				if trial == nil || trial.open == nil {
					return halt("unproven_baseline")
				}
				current, release := trial.open(ledgerHead, previous.ID)
				if release == nil {
					return halt("unproven_baseline")
				}
				defer release()
				recheck = current
				previous = current()
			}
			if recipe, ok = claim.Recipe(previous); !ok {
				return halt("unproven_baseline")
			}
		}
		if ledgerHead == "" {
			return halt("unproven_baseline")
		}
	}
	retire := planFlag(opts, "retire_obsolete")
	if retire && (recipe == nil || lookup) || planFlag(opts, "confirm_retirement") != (confirm && retire) {
		return cfgErr(codeInvalidParam)
	}
	md := compiler.Mode{Kind: compiler.ModeV4, Intent: cur, Vault: st, IntentSHA256: cur.SHA256, SecretsSHA256: sum}
	var bound string
	if sealed {
		if confirm != (check != nil) || saved.compare == nil {
			return cfgErr(codeInvalidParam)
		}
		release := saved.open(md, pair[0], name, offset)
		if release == nil {
			return halt("unproven_baseline")
		}
		defer release()
		items = saved.fix.Cuts
		if saved.fix.Order != nil {
			move = *saved.fix.Order
		}
	}
	if saved != nil && saved.compare != nil {
		bound = saved.compare(md, pair[0], &report, name, offset)
		if ((report.State == "reviewable" || report.DownloadPreview()) && bound == "") || report.State == "unproven_baseline" {
			return halt("unproven_baseline")
		}
	} else if recipe != nil {
		report = compiler.ReviewUpdatePlan(cur.Doc, pair, name, items, move, offset, lookup, recipe, retire)
	} else if saved != nil && saved.remove != nil {
		report = compiler.ReviewWithdrawal(cur.Doc, pair, name, saved.fix, offset, saved.remove)
	} else {
		report = compiler.ReviewPublicBatch(cur.Doc, pair, name, items, move, offset, lookup)
	}
	projected := sealed && report.DownloadPreview() && (saved.delta != nil || report.Withdrawal != nil) && bound != ""
	if saved != nil && saved.fix != nil && report.State != "reviewable" && !projected {
		if confirm {
			return cfgErr(codeConflict)
		}
		res := publicReply("correction_recheck_required")
		res.set("reason", report.State)
		return res
	}
	if report.State == "integrity" {
		return halt("integrity")
	}
	downloadCheck := ""
	if report.DownloadPreview() {
		downloadCheck = "not_checked"
		if projected {
			downloadCheck = "sealed_files_verified"
		}
		if trial != nil {
			bound, projected = trial.inspect(md, hashes, &report)
			if projected && (bound == "" || saved != nil || retire || lookup || confirm && check == nil) {
				return cfgErr(codeConflict)
			}
			downloadCheck = "cache_or_files_unproven"
			if bound != "" {
				downloadCheck = "candidate_cache_verified"
			}
		}
	}
	// Include complete decision inputs, never the paging cursor or search term.
	fingerprint := businessDigest([]any{"HND2-review-2", cur.Revision, cur.SHA256, sum, hashes, items, move, report.Correction, report.Preserve, report.State, report.Permission, previous, report.ScopeChanged, report.Withdrawal, report.Overlap, report.Retired, bound})
	if fingerprint == "" || opts["fingerprint"] != nil && opts["fingerprint"] != fingerprint || (confirm || offset != 0) && opts["fingerprint"] == nil {
		return cfgErr(codeConflict)
	}

	eligible := report.State == "reviewable" || projected
	if inspect != nil && (!eligible || !inspect(md, hashes[1], &report)) {
		return publicReply("unproven_inputs")
	}
	if check != nil {
		// Only a corrected preflight takes explicit invocation-scoped consent.
		if !eligible || opts["fingerprint"] != fingerprint || lookup || offset != 0 || !confirm && (len(items) != 0 || move.Domain != "") {
			return cfgErr(codeConflict)
		}
		if projected {
			if w := report.Withdrawal; w != nil {
				ads, downloads := w.RestoreFlags()
				if saved == nil || saved.remove == nil || saved.ads != ads || saved.download != downloads {
					return cfgErr(codeConflict)
				}
			}
			if !confirm || planFlag(opts, "permission") != report.Permission || planFlag(opts, "order_permission") != (report.Preserve != nil) {
				return cfgErr(codeConflict)
			}
		} else if saved != nil && saved.remove != nil {
			if !report.PermitWithdrawal(confirm, planFlag(opts, "permission"), planFlag(opts, "order_permission"), saved.ads, saved.download) {
				return cfgErr(codeConflict)
			}
		} else if confirm && (retire || len(items) != 0 || move.Domain != "") && !report.PermitUpdate(confirm, planFlag(opts, "permission"), planFlag(opts, "order_permission"), retire) {
			return cfgErr(codeConflict)
		}
		if !check(md, hashes[1], &report) {
			return publicReply("precheck_failed")
		}
	}
	// No persistent cache: re-read identities after evaluating both lanes.
	same := func(file string, max int, want string) bool {
		got, e := platform.RegularSHA256(file, max)
		if want == "" {
			return os.IsNotExist(e)
		}
		return e == nil && got == want
	}
	if !same(intent.Path(dir), intent.MaxFileBytes, cur.SHA256) || !same(vault.Path(dir), vault.MaxFileBytes, sum) || platform.PairPending(dir) {
		return cfgErr(codeConflict)
	}
	for i, file := range files {
		info, e := os.Lstat(platform.JoinPath(dir, file))
		if e != nil || !platform.SameRevision(attrs[i], info) {
			return cfgErr(codeConflict)
		}
	}
	if saved == nil {
		again, ok := readLocalIndex(dir, publicReceipt, 130)
		after, _, head := registeredPublic(dir, hashes[0], cur.SHA256, sum)
		if !ok || recheck != nil && recheck() == nil || head == "" || head != ledgerHead || (previous != nil) != (after != nil) || previous != nil && previous.ID != after.ID || string(again) != string(receipt) || platform.PairPending(dir) {
			return cfgErr(codeConflict)
		}
	}
	if confirm {
		if !eligible {
			return cfgFieldError("packages", business.ErrBlocked.Error())
		}
		if report.Preserve != nil && !planFlag(opts, "order_permission") {
			return cfgFieldError("packages.order_permission", business.ErrPermission.Error())
		}
		if report.Permission && !planFlag(opts, "permission") {
			return cfgFieldError("packages.permission", business.ErrPermission.Error())
		}
	}
	display := report
	if saved != nil && saved.delta != nil {
		d := saved.delta
		// Build a detached display value only after binding and preflight.
		display.Evidence, display.Paths, display.PriorPaths = d.Evidence, d.Paths, d.PriorPaths
		display.Changes, display.Query, display.Total, display.Checked = d.Changes, d.Query, d.Total, d.Checked
		display.Existing, display.ExistingExample = d.Existing, d.ExistingExample
	}
	total := display.Total
	if offset > total {
		return cfgErr(codeInvalidParam)
	}
	const page = compiler.PublicPage
	r := publicReply(display.State)
	if projected {
		r.set("state", "reviewable")
		r.set("projection_review", "runtime_check_required")
	}
	if downloadCheck != "" {
		r.set("download_check", downloadCheck)
	}
	r.set("catalog", compiler.PublicCatalog)
	r.set("saved_revision", cur.Revision)
	r.set("current_index", hashes[0])
	r.set("candidate_index", hashes[1])
	r.set("verified", confirm)
	r.set("comparison", display)
	if previous != nil {
		r.set("active_generation", previous.ID)
	}
	if display.State == "correction_recheck_required" {
		r.set("candidate_projection", "uncorrected")
	}

	// Bound serialization before the generic credential guard round trip.
	if payload, err := json.Marshal(r); err != nil || len(payload) > 48<<10 {
		return halt("output_budget")
	}
	if lookup {
		return r
	}
	r.set("fingerprint", fingerprint)
	r.set("change_count", total)
	r.set("offset", offset)
	r.set("page_size", page)
	return r
}

func publicChoices(opts map[string]any) ([]compiler.PublicException, compiler.PublicException, bool) {
	var move compiler.PublicException
	var items []compiler.PublicException
	entries, many := opts["exceptions"].([]any)
	if many && (opts["exception"] != nil || len(entries) == 0 || len(entries) > compiler.PublicMaxExceptions) {
		return nil, move, false
	}
	if opts["exception"] != nil {
		entries = []any{opts["exception"]}
	}
	parse := func(v any) (compiler.PublicException, bool) {
		raw, ok := v.(map[string]any)
		if !ok || !validParams(raw, []paramSpec{{"domain", kindString, true}, {"owner", kindString, true}, {"source", kindString, true}}) {
			return compiler.PublicException{}, false
		}
		item := compiler.PublicException{Domain: raw["domain"].(string), Source: raw["source"].(string), Owner: raw["owner"].(string)}
		return item, business.CanonicalDomain(item.Domain) && item.Source != "" && item.Owner != "" && len(item.Source) <= 128 && len(item.Owner) <= 128
	}
	for _, v := range entries {
		item, ok := parse(v)
		if !ok {
			return nil, move, false
		}
		items = append(items, item)
	}
	if raw := opts["preserve"]; raw != nil {
		var ok bool
		move, ok = parse(raw)
		if !ok {
			return nil, move, false
		}
	}
	return items, move, true
}

// Use the same read-only ledger decoder and manifest selector as the
// transaction. A raw receipt cannot stand in for a missing personal overlay.
// Preview does not claim runtime verification. Private checks and apply
// additionally require the registered files to remain intact.
func registeredPublic(dir, current, intentSum, secretSum string) (*compiler.PublicGeneration, *compiler.PublicClaim, string) {
	l, key := compiler.ReadPublicLedger(platform.JoinPath(dir, "public-plan"))
	env := platform.LoadCLIEnv()
	m, err := compiler.Applied(compiler.StagingDir(env.StagingDir))
	if l.Claim == nil && m.PublicIndex == "" {
		return nil, nil, key
	}
	if err != nil || key == "" {
		return nil, nil, ""
	}
	a, _ := l.Claim.Endpoint(m)
	if a == nil {
		return nil, nil, ""
	}
	if a.Index == "" {
		return nil, nil, key
	}
	if a.Index != current || m.IntentSHA256 != intentSum || m.SecretsSHA256 != secretSum {
		return nil, nil, ""
	}
	sum, e := platform.RegularSHA256(compiler.ConfigPath(env.ConfigDir), 8<<20)
	if e != nil || sum != a.Sum {
		return nil, nil, ""
	}
	return a, l.Claim, key
}
