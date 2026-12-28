// SPDX-License-Identifier: GPL-3.0-or-later
package surface

import (
	"encoding/json"

	"github.com/nbsean/HomeNet/internal/business"
	"github.com/nbsean/HomeNet/internal/compiler"
	"github.com/nbsean/HomeNet/internal/intent"
	"github.com/nbsean/HomeNet/internal/txn"
)

func comparePersonal(from, to intent.Loaded, sum string, off json.Number) (map[string]any, business.ReviewResult, bool) {
	tx := cfgTx{vaultSum: sum}
	p := tx.checkBusinessChange(from, to.Doc, map[string]any{"business_review": map[string]any{"mode": "preview", "offset": off}})
	review, ok := p["business_review"].(business.ReviewResult)
	return p, review, ok
}

// A replay must reproduce the registered YAML and the actual local files.
// On execution keep both the before and after inventories fenced until commit.
func verifyReplay(e *txn.Engine, g *txn.PublicGeneration, md compiler.Mode, r *compiler.PublicReport, guard bool) (string, func(bool) bool) {
	assets, yaml := e.PublicInventory(md, g.Index, r)
	if yaml != g.Sum {
		return "", nil
	}
	key := publicInputs(e, cfgDir(), r, g.Index, assets, yaml, false, g)
	if guard && key != "" {
		return key, bindSwitch(e, r, g.Index, assets, yaml, g, key)
	}
	return key, nil
}

type savedReview struct {
	engine         *txn.Engine
	ledger         *txn.PublicLedger
	active         *txn.PublicGeneration
	manifest       *compiler.Manifest
	index          *retainedIndex
	pair           *compiler.ProjectionComparison
	prior          intent.Loaded
	personalOffset json.Number
	apply          bool

	personal map[string]any
	need     bool
	guard    func(bool) bool
}

// Reconstruct the actual left endpoint using its own stored private intent.
// The comparison is for display only. Compilation uses the original bound
// replay of the saved document, never the display report.
func (s *savedReview) compare(md compiler.Mode, file compiler.PublicFile, r *compiler.PublicReport, domain string, offset int) string {
	e, l, a, m := s.engine, s.ledger, s.active, s.manifest
	stamp := eventStamp(cfgDir(), e.Env, m, a)
	r.State = "unproven_baseline"
	if stamp == "" {
		return ""
	}
	if m.SecretsSHA256 != md.SecretsSHA256 && s.pair != nil {
		return ""
	}
	same := m.MatchesInputs(&md)
	fix := s.index.fix
	prior := s.prior
	var old, delta compiler.PublicReport
	if s.pair != nil {
		// This exact active intent and the left report were authenticated
		// by the same sweep, while all the edit locks were held.
		if prior.SHA256 != m.IntentSHA256 || !s.pair.Before.DownloadPreview() {
			return ""
		}
		if s.index.remove != nil {
			if !same {
				r.State = "unapplied_intent"
				return ""
			}
			// The withdrawal sweep already compares the effective and
			// uncorrected hits. Never replace it with a personal delta.
			*r = s.pair.After
			return stamp
		}
		if s.pair.Delta.State != "compared" || !s.pair.After.DownloadPreview() {
			if s.pair.After.State == "overlap_recheck_required" {
				r.State = s.pair.After.State
			}
			return ""
		}
		old, *r, delta = s.pair.Before, s.pair.After, s.pair.Delta
		if same {
			s.index.delta = &delta
			return stamp
		}
	} else {
		if same {
			*r = compiler.ReplayPublic(md.Intent.Doc, [2]compiler.PublicFile{file, file}, domain, fix, offset)
			return stamp
		}
		h := e.History(l)
		if h == nil || h.Docs[a.ID].Intent != m.IntentSHA256 || h.Docs[a.ID].Secrets != md.SecretsSHA256 || m.SecretsSHA256 != md.SecretsSHA256 {
			return ""
		}
		var ok bool
		prior, ok = e.HistoryIntent(h, a.ID, md.Vault)
		if !ok {
			return ""
		}
		old, *r, delta = compiler.CompareSaved([2]map[string]any{prior.Doc, md.Intent.Doc}, file, fix, domain, offset)
		if r.State != "reviewable" || old.State != "reviewable" {
			return ""
		}
	}
	if old.ScopeChanged || old.Recipe().Key() != a.Fix {
		return ""
	}
	live := md
	live.Intent, live.IntentSHA256 = prior, prior.SHA256
	active, guard := verifyReplay(e, a, live, &old, s.apply)
	if active == "" || s.apply && guard == nil {
		return ""
	}
	s.guard = guard
	p, review, ok := comparePersonal(prior, md.Intent, md.SecretsSHA256, s.personalOffset)
	if !ok {
		return ""
	}
	if delta.State != "compared" || review.Blocked {
		return ""
	}
	s.index.delta = &delta
	if fix != nil && fix.Subgroup != nil {
		p["subgroup_id"] = fix.Subgroup.ID
		p["active_declared_position"] = fix.DeclaredPosition(prior.Doc)
		p["saved_declared_position"] = fix.DeclaredPosition(md.Intent.Doc)
		p["active_effective_position"] = old.Preserve.Effective
	}
	// Section hints only. Do not expose previous values or the vault.
	var sections []string
	if m.SecretsSHA256 != md.SecretsSHA256 {
		sections = append(sections, "credentials")
	}
	for _, k := range []string{"general", "business", "airports", "self_nodes", "self_pools", "front_groups", "exit_groups", "service_routes", "custom_rules", "sensitive", "inbound"} {
		if businessDigest(prior.Doc[k]) != businessDigest(md.Intent.Doc[k]) {
			sections = append(sections, k)
		}
	}
	p["changed_sections"] = sections
	s.personal = p
	s.need = delta.PersonalFallback || (review.RequiresPermission || delta.Permission) && !permissionNote(cfgDir(), stamp, md.SecretsSHA256, md.IntentSHA256, false)
	return businessDigest([]any{stamp, active, review.Fingerprint, s.need})
}
