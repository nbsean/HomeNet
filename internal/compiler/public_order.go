// SPDX-License-Identifier: GPL-3.0-or-later
package compiler

import "strings"

// PublicPreserve names a witnessed takeover. Only the compiler chooses the
// position. Counts describe checked partitions, not an estimate of domain count.
type PublicPreserve struct {
	PublicException
	Subgroup      *SubgroupOrigin `json:"subgroup,omitempty"`
	Effective     *Position       `json:"effective_position,omitempty"`
	Restored      int             `json:"restored_witnesses"`
	OtherReplaced []string        `json:"additional_replaced_keep,omitempty"`
	Replaced      string          `json:"replaced_keep,omitempty"`
}

// Move the existing service line just before a named download binding.
// The segment assigns its ordering rank only. It keeps its original semantic
// kind and exit. Personal subgroups use the compiler tiers instead. Never cross an IP-only row,
// change a source payload or demote an earlier protection or ad rule.
func (p *PublicPreserve) reorder(rows []taggedRule) bool {
	if p == nil || p.Subgroup != nil {
		return true
	}
	if !downloadSource(p.Source) || !strings.HasSuffix(p.Owner, "_domain") {
		return false
	}
	at, from := -1, -1
	for i, r := range rows {
		id, _, ok := ruleSetRef(r.text)
		if !ok {
			continue
		}
		switch id {
		case p.Source:
			if at >= 0 || r.seg != segFiles {
				return false
			}
			at = i
		case p.Owner:
			if from >= 0 || r.seg != segChosen {
				return false
			}
			from = i
		}
	}
	if at < 0 || from <= at {
		return false
	}
	for _, r := range rows[at:from] {
		// A service may cross only disjoint business terms. The full
		// comparison below rejects any changed owner on either lane.
		if r.seg == segNormalBusiness {
			continue
		}
		id, _, ok := ruleSetRef(r.text)
		if !ok || (r.seg != segFiles && r.seg != segChosen) || !(strings.HasSuffix(id, "_domain") || id == "sk_download" || id == "sk_download_extra") {
			return false
		}
	}
	item := rows[from]
	copy(rows[at+1:from+1], rows[at:from])
	item.seg = segFiles
	rows[at] = item
	return true
}

// Re-evaluate the same predicates with the reordered production model.
// Every changed lane must be a new download claim against the old owner.
// Hidden is retained on the uncorrected witness. Clear only the proved
// owner/source pair, never other services, pre-existing overlaps or ads.
func (o *publicOrder) applyOrder(c *PublicChange, b *generation, x PublicException) {
	p := o.move
	if p == nil || p.Subgroup == nil && b.hits&b.bits[p.Owner] == 0 {
		return
	}
	raw := c.After
	c.After = o.reordered.lookup(b, c.Domain, x)
	if c.After == raw {
		return
	}
	c.Unordered = &raw
	for i, h := range []*PublicHit{&c.After.Traffic, &c.After.DNS} {
		old, claim, code := &c.Before.Traffic, &raw.Traffic, "ORDER_COLLATERAL"
		if i == 1 {
			old, claim, code = &c.Before.DNS, &raw.DNS, "DNS_ORDER_COLLATERAL"
		}
		if *h == *claim {
			continue
		}
		restored := *h
		restored.Hidden = ""
		if x.Domain == c.Domain || claim.Kind != "download" || claim.Source != p.Source || claim.Hidden != p.Owner ||
			claim.Target == "REJECT" || claim.Target == "BLOCK" || h.Source != p.Owner || h.Hidden != p.Source ||
			(h.Kind != "service" && h.Kind != "fixed" && !(p.Subgroup != nil && h.Kind == "business" && h.Owner == p.Subgroup.Business)) || restored != *old {
			appendMember(&c.Risks, code)
			continue
		}
		*h = restored
	}
}

// Admission requires an actual suffix takeover on the supplied witness.
// An optional newly proposed keep may be absorbed only if the same move
// restores both original winners for that keep as well.
func (o *publicOrder) orderWitness(a, b *generation, name string, group bool) string {
	if !a.point(name) || !b.point(name) {
		return "integrity"
	}
	p := o.move
	if group && b.suffixHits&b.bits[p.Source] == 0 {
		return "invalid_order"
	}
	c := o.compare(name, a, b, PublicException{})
	if c.Unordered == nil || c.Before != c.After || len(c.Risks) != 0 || c.Unordered.Traffic.Source != p.Source || c.Before.Traffic.Source != p.Owner {
		return "invalid_order"
	}
	if (p.Subgroup != nil || !group) && (c.Unordered.DNS.Source != p.Source || c.Before.DNS.Source != p.Owner) {
		return "invalid_order"
	}
	return ""
}
