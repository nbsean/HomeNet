// SPDX-License-Identifier: GPL-3.0-or-later
package compiler

import (
	"encoding/json"
	"slices"
	"strings"
)

// PublicRecipe describes the effective actions, never approval or replaced
// draft keeps. A download plan is not a baseline until read through the
// trusted local endpoint. The registration binding is not a wire field.
type PublicRecipe struct {
	registered     string
	editOwners     []string          // IDs only, never usable as a correction
	endpoint       string            // verified generation identity, local to this read
	DownloadOwners string            `json:"download_owners,omitempty"`
	Subgroup       *SubgroupOrigin   `json:"subgroup,omitempty"`
	Overlap        string            `json:"overlap,omitempty"`
	Receipt        string            `json:"receipt"`
	Cuts           []PublicException `json:"cuts,omitempty"`
	Order          *PublicException  `json:"order,omitempty"`
	Scope          string            `json:"-"`
}

// PersonalOwners is for pre-save conflict checks, never for replay.
func (p *PublicRecipe) PersonalOwners() []string {
	if p == nil {
		return nil
	}
	ids := slices.Clone(p.editOwners)
	for _, cut := range p.Cuts {
		if id, ok := strings.CutPrefix(cut.Owner, "rule:"); ok {
			ids = append(ids, id)
		}
	}
	return ids
}

func (p *PublicRecipe) Key() string {
	if p == nil {
		return ""
	}
	parts := []any{p.Receipt, p.Cuts, p.Order}
	if p.Subgroup != nil {
		parts = append(parts, p.Subgroup)
	}
	if p.Overlap != "" {
		parts = append(parts, p.Overlap)
	}
	if p.DownloadOwners != "" {
		parts = append(parts, p.DownloadOwners)
	}
	data, _ := json.Marshal(parts)
	return sha256Hex(data)
}

func (p *PublicRecipe) downloads() bool {
	return p != nil && (p.registered != "" || p.DownloadOwners != "" || slices.ContainsFunc(p.Cuts, func(x PublicException) bool { return downloadSource(x.Source) }))
}

// Snapshot the payload only. Registration must be established separately
// against the selected endpoint, not copied from another view.
func (p *PublicRecipe) snapshot() *PublicRecipe {
	out := *p
	out.registered, out.endpoint = "", ""
	out.editOwners = nil
	out.Cuts = slices.Clone(p.Cuts)
	if p.Order != nil {
		order := *p.Order
		out.Order = &order
	}
	if p.Subgroup != nil {
		group := *p.Subgroup
		out.Subgroup = &group
	}
	return &out
}

// Only the local claim may select a previously applied exact keep.
func (p *PublicRecipe) registeredKeeps() bool {
	return p.registered != "" && p.registered == p.Key()+p.Scope
}

// Ad derivation never consumes a download request. A mixed registration
// may prove the ad file independently, not the rest of the generation.
func adItems(cuts []PublicException) []PublicException {
	var ads []PublicException
	for _, x := range cuts {
		if !downloadSource(x.Source) {
			ads = append(ads, x)
		}
	}
	return ads
}

// Bind the stable personal business behind a rule ID. Exit and DNS changes
// affect the reviewed scope, but cannot silently reassign a rule to a new owner.
func (o *publicOrder) downloadOwners(cuts []PublicException) string {
	var owners []string
	for _, x := range cuts {
		if !downloadSource(x.Source) {
			continue
		}
		owners = append(owners, x.Domain, x.Source, x.Owner)
		if strings.HasPrefix(x.Owner, "rule:") {
			selected, err := o.policy.Query(x.Domain)
			if err != nil || "rule:"+selected.First != x.Owner || selected.Owner == "" {
				return ""
			}
			owners = append(owners, selected.Owner)
		}
	}
	// Bind the full enabled set independently of the selected exact points.
	// The last withdrawal leaves a nonempty dependency digest.
	main, extra := o.active["sk_download"], o.active["sk_download_extra"]
	if !main && !extra {
		return ""
	}
	data, _ := json.Marshal([]any{main, extra, owners})
	return sha256Hex(data)
}

func (r *PublicReport) Recipe() *PublicRecipe {
	if r == nil || r.fileBinding == "" {
		return nil
	}
	if r.guarded != nil {
		if !r.DownloadPreview() {
			return nil
		}
		return r.guarded.snapshot()
	}
	if r.State != "reviewable" || r.DownloadStatus != "" || len(r.Downloads) != 0 || r.Correction == nil && r.Preserve == nil && r.Overlap == "" {
		return nil
	}
	var cuts []PublicException
	if cut := r.Correction; cut != nil {
		cuts = append([]PublicException{cut.PublicException}, cut.Additional...)
	}
	return r.recipe(cuts)
}

func (r *PublicReport) recipe(cuts []PublicException) *PublicRecipe {
	p := &PublicRecipe{Overlap: r.Overlap, Scope: r.scope, Receipt: r.receipt, Cuts: cuts}
	if r.Preserve != nil {
		if r.Preserve.Subgroup != nil {
			group := *r.Preserve.Subgroup
			p.Subgroup = &group
		}
		order := r.Preserve.PublicException
		p.Order = &order
	}
	return p
}

// ReplayPublic revalidates the *executed* overlay on one retained receipt
// for a saved edit. It cannot compare or authorize a different rule package.
func ReplayPublic(doc map[string]any, files [2]PublicFile, name string, p *PublicRecipe, offset int) PublicReport {
	return reviewBatch(doc, files, name, nil, PublicException{}, offset, false, reviewBase{recipe: p})
}

// Saved edits use the saved intent on both sides. A cross-package
// review additionally requires it to match the registered intent.
// Reconstruct the effective source order before comparing. Only
// the exact proved download/owner pair may lose its shadow annotation.
// applyOrder independently verifies both lanes and all collateral effects.
func (o *publicOrder) previous(g *generation, name string) PublicResult {
	p := o.replay
	if p == nil {
		return o.lookup(g, name, PublicException{})
	}
	x := exactAt(p.Cuts, name)
	if p.Order == nil || o.priorOrder == nil {
		return o.lookup(g, name, x)
	}
	prev := o.priorOrder.lookup(g, name, x)
	for _, h := range []*PublicHit{&prev.Traffic, &prev.DNS} {
		if h.Source == p.Order.Owner && h.Hidden == p.Order.Source {
			h.Hidden = ""
		}
	}
	return prev
}
