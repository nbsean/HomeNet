// SPDX-License-Identifier: GPL-3.0-or-later
package compiler

import (
	"context"
	"slices"
	"strconv"
	"strings"

	"github.com/nbsean/HomeNet/internal/intent"
)

// The ledger is independent of the bounded detail page. Counts are computed
// from the complete source, including rows beyond the preview limit.
type adBill struct {
	positions  []int
	Source     int               `json:"source"`
	Absorbed   int               `json:"absorbed"`
	Duplicates int               `json:"duplicates"`
	Expanded   int               `json:"expanded"`
	Removed    int               `json:"removed_sets"`
	Dropped    int               `json:"dropped"`
	Discarded  int               `json:"discarded"`
	Available  bool              `json:"clean_available,omitempty"`
	Clean      bool              `json:"clean,omitempty"`
	Routes     map[string]string `json:"service_routes,omitempty"`
	Changed    int               `json:"changed"`
	Risks      []adRisk          `json:"shadowed,omitempty"`
	Partial    bool              `json:"partial,omitempty"`
}

// A familiar key or group label alone never proves what a provider contains.
// Accept only the exact path, format and behavior emitted by this compiler.
func adoptProvider(row adSet, url string) string {
	if row.Format != "mrs" || row.Behavior != "domain" || row.Interval != 0 && row.Interval != 86400 {
		return ""
	}
	k, ok := strings.CutPrefix(url, ruleProviderBase+"geosite/")
	if !ok || !strings.HasSuffix(k, ".mrs") || strings.ContainsAny(k, "/?#%") {
		return ""
	}
	return strings.TrimSuffix(k, ".mrs")
}

func (a *adoptCtx) serviceRule(kind, val string, r *adRule, inline bool) bool {
	id := ""
	switch kind {
	case "GEOSITE":
		id = strings.ToLower(val)
	case "RULE-SET":
		id = a.builtin[val]
	}
	// For relays keep the original target in the detail row until
	// inlineGraph verifies every edge. Approximations must stay blocked.
	if id == "" || r.NoResolve || inline && r.Status != "carry" {
		return false
	}
	switch id {
	case "category-ads-all":
		if r.V4 != "REJECT" {
			return false
		}
	case "cn", "private":
		if r.V4 != "DIRECT" && (id != "cn" || r.V4 != "CHINA") {
			return false
		}
	default:
		if !intent.KnownService(id) {
			return false
		}
		// Never infer an exception through a provider or loose group alias.
		switch id {
		case "openai", "anthropic":
			if r.V4 != "REJECT" {
				r.V4 = "AI"
			}
		case "paypal":
			if r.V4 != "REJECT" {
				r.V4 = "HQ_IP"
			}
		}
		if prev := a.routes[id]; prev != "" && prev != r.V4 {
			a.drop("routes", "rule", DropBlocker, "conflicting_service", 1)
			return false
		}
		a.routes[id] = r.V4
	}
	// A local GeoSite database or a moved provider can have different coverage
	// and ordering. Require a visible sign-off for the service reconstruction.
	a.rep.Rebuild.Changed++
	a.rep.Rebuild.Absorbed++
	r.Status = "builtin"
	return true
}

func (a *adoptCtx) finalizeRules(d *adDoc, sig *[]string, relays int) {
	b := &a.rep.Rebuild
	b.Routes = a.routes
	if b.Changed > 0 {
		appendMember(sig, "service_rebuild")
	}
	if b.Expanded > intent.MaxRules {
		b.Available = relays == 0 && len(d.Airports) > 0 && len(d.RuleSets) <= intent.MaxRuleSets && a.sh == nil
		for _, drop := range a.rep.Drops {
			if drop.Severity == DropBlocker {
				b.Available = false
			}
		}
		if b.Available && a.in.Clean {
			b.Clean = true
			b.Discarded = b.Expanded
			d.Custom = []adCustom{}
			d.General.FindProc, a.rep.General.FindProc = "", ""
			appendMember(sig, "discard_expanded")
		} else {
			a.drop("custom_rules", "rule", DropBlocker, "too_many_rules", b.Expanded)
			// A truncated plan must never be mistaken for a valid candidate.
			d.Custom = nil
		}
	}
	if a.in.Clean && !b.Clean {
		a.drop("rules", "rule", DropBlocker, "clean_unavailable", 1)
	}
	if b.Expanded <= intent.MaxRules || b.Clean {
		used := map[string]bool{}
		for _, r := range d.Custom {
			if r.Type == "RULE-SET" {
				used[r.Value] = true
			}
		}
		kept := d.RuleSets[:0]
		for _, s := range d.RuleSets {
			if used[s.ID] {
				kept = append(kept, s)
				continue
			}
			b.Removed++
			for i := range a.rep.RuleSets {
				if a.rep.RuleSets[i].ID == s.ID {
					a.rep.RuleSets[i].Status = "builtin"
				}
			}
			if s.Ref != "" {
				for i, c := range a.creds {
					if c.Ref == s.Ref {
						a.creds = append(a.creds[:i], a.creds[i+1:]...)
						break
					}
				}
			}
		}
		d.RuleSets = kept
	}
	if len(d.RuleSets) > intent.MaxRuleSets {
		a.drop("rule_sets", "rule_set", DropBlocker, "too_many_sets", len(d.RuleSets))
	}
}

// Use the actual ranked business/advertising/download table. A missing
// local cache is incomplete evidence, never permission to delete a rule.
func (a *adoptCtx) reviewBill(doc map[string]any) {
	b := &a.rep.Rebuild
	if len(a.rep.Rules) > 64 {
		a.rep.Rules = a.rep.Rules[:64]
	}
	if a.rep.Blockers != 0 || len(listField(doc, "custom_rules")) == 0 {
		return
	}
	read := a.in.ReadCache
	if read == nil {
		read = func(string) []byte { return nil }
	}
	findings, partial := InspectLocalRules(context.Background(), doc, a.in.Low, ReviewCache(doc, nil, read), a.in.Sites)
	b.Partial = partial
	for _, f := range findings {
		b.Partial = b.Partial || f.Limited || f.Kind == "unchecked"
		for _, hit := range f.Matches {
			if hit.Earlier && (hit.Peer == 0 || f.Kind == "conflict") {
				b.Risks = append(b.Risks, adRisk{b.positions[f.Index-1], f.Index, hit.Peer, hit.Layer, hit.Service, hit.DNS})
				break
			}
		}
	}
	if len(b.Risks) > 0 {
		appendMember(&a.rep.Signoff, "rule_order_review")
	}
}

type adRisk struct {
	Pos     int    `json:"pos"`
	Index   int    `json:"index"`
	Peer    int    `json:"peer,omitempty"`
	Layer   uint8  `json:"layer,omitempty"`
	Service string `json:"service,omitempty"`
	DNS     bool   `json:"dns,omitempty"`
}

// Source strings are untrusted even in ostensibly structural fields.
// Use local row numbers so equal names never link two unrelated reports.
func (r *adReport) redact() {
	for i := range r.Rules {
		v := &r.Rules[i]
		if v.Type != "MATCH" && !slices.Contains(intent.RuleTypes, v.Type) {
			v.Type = "other"
		}
		v.Target = ""
		if r.Rebuild.Clean && (v.Status == "carry" || v.Status == "approx") {
			v.Status = "discarded"
		}
	}
	for i := range r.Groups {
		v := &r.Groups[i]
		if v.V4 == v.Name {
			v.V4 = "mapped"
		}
		v.Name = "#" + strconv.Itoa(i+1)
		v.Type = safeAdType(v.Type)
	}
	for i := range r.Subscriptions {
		r.Subscriptions[i].Name = "#" + strconv.Itoa(i+1)
	}
	for i := range r.RuleSets {
		v := &r.RuleSets[i]
		v.Name = "#" + strconv.Itoa(i+1)
		if v.Status != "carry" && v.Status != "builtin" && v.Status != "duplicate" {
			v.Format, v.Type, v.Behavior = "", "", ""
		}
	}
	for i := range r.Listeners {
		r.Listeners[i].Type = safeAdType(r.Listeners[i].Type)
	}
	for i := range r.Drops {
		v := &r.Drops[i]
		if id, _, ok := strings.Cut(v.ID, ":"); ok && id != "rule" {
			v.ID = id + ":" + strconv.Itoa(i+1)
		}
	}
	for i := range r.UCIDiff {
		v := &r.UCIDiff[i]
		if v.From != "0" && v.From != "1" && v.From != "2" && v.From != "" {
			v.From = "*"
		}
	}
	for _, v := range []*string{&r.Invariants.RouterSelfProxy, &r.Invariants.RedirectDNS, &r.Hooks.CustomDNS} {
		if *v != "" && *v != "0" && *v != "1" && *v != "2" {
			*v = "*"
		}
	}
	// Excessive metadata must not hide sign-offs or turn a truncated report
	// into permission to apply. Recompute totals before clipping detail rows.
	r.Groups = r.Groups[:min(48, len(r.Groups))]
	r.RuleSets = r.RuleSets[:min(64, len(r.RuleSets))]
	r.Listeners = r.Listeners[:min(12, len(r.Listeners))]
	r.Subscriptions = r.Subscriptions[:min(16, len(r.Subscriptions))]
	if len(r.Drops) > 32 {
		r.Drops = append(r.Drops[:31], adDrop{ID: "config", Kind: "config", Severity: DropBlocker, Code: "too_many_drops", Count: len(r.Drops) - 31})
		r.Blockers++
		r.Rebuild.Available = false
	}
}

func safeAdType(s string) string {
	switch s {
	case "select", "url-test", "fallback", "smart", "load-balance", "http", "socks", "mixed", "vmess", "vless", "trojan", "ss":
		return s
	}
	return "other"
}
