// SPDX-License-Identifier: GPL-3.0-or-later
package compiler

import (
	"slices"
	"time"
)

// Withdrawal is a subtraction from the active recipe. It cannot add a new
// exception, change an owner or apply a different package or personal intent.
type Withdrawal struct {
	Cuts  []PublicException `json:"exceptions,omitempty"`
	Order PublicException   `json:"preserve"`
}

func (p *PublicRecipe) Adjusted() bool { return p != nil && (len(p.Cuts) > 0 || p.Order != nil) }

// RestoreFlags classifies the effects being removed, independently of any
// remaining regrouping or expanded path that needs a separate confirmation.
func (w *Withdrawal) RestoreFlags() (ads, downloads bool) {
	downloads = w.Order.Domain != ""
	for _, x := range w.Cuts {
		ads = ads || x.Source == "ads_domain"
		downloads = downloads || downloadSource(x.Source)
	}
	return
}

// For two independently replayed endpoints only, recognize the return
// of an exact, previously acknowledged claim. Do not infer consent from
// equal target names. The right replay proves its complete overlap and
// scope. Any other new obstruction still blocks the comparison.
func (o *publicOrder) compareRetainedFrom(old *publicOrder) {
	o.from = old
	if !old.replay.downloads() || !o.replay.downloads() || !old.replay.includes(o.replay) {
		return
	}
	w := &Withdrawal{}
	for _, x := range old.replay.Cuts {
		if exactAt(o.replay.Cuts, x.Domain).Domain == "" {
			w.Cuts = append(w.Cuts, x)
		}
	}
	if old.replay.Order != nil && o.replay.Order == nil {
		w.Order = *old.replay.Order
	}
	o.withdraw = w
}

// A fresh predecessor review can reinstate only the exact keeps
// subtracted from this endpoint. It cannot exchange owners or move groups.
func (p *PublicRecipe) includes(after *PublicRecipe) bool {
	if after == nil || after.Overlap == "" || !p.Adjusted() || len(after.Cuts) > len(p.Cuts) {
		return false
	}
	for _, x := range after.Cuts {
		if exactAt(p.Cuts, x.Domain) != x {
			return false
		}
	}
	if after.Order != nil {
		if p.Order == nil || *after.Order != *p.Order || (p.Subgroup == nil) != (after.Subgroup == nil) {
			return false
		}
		if p.Subgroup != nil && *p.Subgroup != *after.Subgroup {
			return false
		}
	}
	return len(after.Cuts) < len(p.Cuts) || p.Order != nil && after.Order == nil
}

func (w *Withdrawal) remaining(p *PublicRecipe) ([]PublicException, PublicException, bool) {
	var kept []PublicException
	var move PublicException
	if p.Order != nil {
		move = *p.Order
	}
	if w.Order != (PublicException{}) {
		if w.Order != move {
			return nil, move, false
		}
		move = PublicException{}
	} else if len(w.Cuts) == 0 {
		return nil, move, false
	}
	for _, x := range p.Cuts {
		if exactAt(w.Cuts, x.Domain) != x {
			kept = append(kept, x)
		}
	}
	return kept, move, len(kept)+len(w.Cuts) == len(p.Cuts)
}

// Only the two lanes of the specific formerly corrected pair may lose
// precedence. Refuse mixed owners, collateral shadows and denied downloads.
// This check runs at every suffix partition, including unnamed siblings.
func (w *Withdrawal) restores(c *PublicChange) bool {
	if w == nil || c.Before == c.After {
		return false
	}
	h, d := &c.After.Traffic, &c.After.DNS
	x := exactAt(w.Cuts, c.Domain)
	switch h.Kind {
	case "ad":
		if x.Source != "ads_domain" || h.Target != "REJECT" || d.Target != "BLOCK" {
			return false
		}
	case "download":
		if x.Domain == "" {
			x = w.Order
		}
		if x.Domain == "" || h.Target == "REJECT" || d.Target == "BLOCK" || c.Before.Traffic.Target == "REJECT" || c.Before.DNS.Target == "BLOCK" {
			return false
		}
	default:
		return false
	}
	return h.Source == x.Source && d.Source == x.Source && d.Kind == h.Kind && h.Hidden == x.Owner && d.Hidden == x.Owner &&
		c.Before.Traffic.Source == x.Owner && c.Before.DNS.Source == x.Owner && c.Before.Traffic.protected() && c.Before.DNS.protected()
}

func ReviewWithdrawal(doc map[string]any, files [2]PublicFile, name string, p *PublicRecipe, offset int, w *Withdrawal) PublicReport {
	var active preparedReview
	return reviewWithdrawal(doc, files, name, p, offset, w, &active)
}

// The sealed transaction also needs the intact left endpoint. Authenticate
// that exact report without opening the proof or scanning the index twice.
func reviewWithdrawal(doc map[string]any, files [2]PublicFile, name string, p *PublicRecipe, offset int, w *Withdrawal, active *preparedReview) PublicReport {
	if w == nil || !p.Adjusted() || len(w.Cuts) > len(p.Cuts) || len(p.Cuts) > PublicMaxExceptions {
		return PublicReport{State: "invalid_withdrawal"}
	}
	selection := *w
	selection.Cuts = slices.Clone(w.Cuts)
	base := reviewBase{recipe: p, withdraw: &selection}
	if !p.downloads() {
		return reviewBatch(doc, files, name, nil, PublicException{}, offset, false, base)
	}

	// Rebuild the whole registered endpoint, including corrections about
	// to disappear. The post-withdrawal scope cannot prove those owners.
	// Share the verified handles, streaming writers and deadline.
	var next preparedReview
	active.prepare(doc, files, "", nil, PublicException{}, 0, false, reviewBase{recipe: p})
	if active.plan == nil {
		return active.out
	}
	next.a, next.b = active.a, active.b
	next.prepare(doc, files, name, nil, PublicException{}, offset, false, base)
	if next.plan == nil {
		return next.out
	}
	if why := walkSweeps(active.a, active.b, time.Now().Add(5*time.Second), active.plan, next.plan); why != "" {
		return PublicReport{State: why}
	}
	active.finish("")
	if !active.out.DownloadPreview() || active.out.ScopeChanged || active.out.guarded.Key() != p.Key() {
		return PublicReport{State: "unproven_baseline"}
	}
	next.finish("")
	return next.out
}

func (r *PublicReport) PermitWithdrawal(confirm, permission, order, ads, downloads bool) bool {
	w := r.Withdrawal
	r.authorized = false
	if w == nil || r.guarded != nil || r.DownloadStatus != "" {
		return false
	}
	wantAds, wantDownload := w.RestoreFlags()
	r.authorized = confirm && r.State == "reviewable" && r.fileBinding != "" && permission == r.Permission && order == (r.Preserve != nil) && ads == wantAds && downloads == wantDownload
	return r.authorized
}
