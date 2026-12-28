// SPDX-License-Identifier: GPL-3.0-or-later
package compiler

import "strings"

func downloadSource(s string) bool {
	return s == "sk_download" || s == "sk_download_extra"
}

// A source must win both unmodified lanes at precisely this host. Apply
// the same test to an old registered hit as to its proposed replacement.
func (o *publicOrder) exactDownload(g *generation, x PublicException, raw PublicResult) string {
	if g.suffixHits&g.bits[x.Source] != 0 {
		return "suffix_coverage"
	}
	for _, r := range o.lanes[0] {
		if r.id != x.Source && (r.kind == "ad" || r.kind == "accelerator" || downloadSource(r.id)) {
			if hit, known := g.matches(r, x.Domain); hit || !known {
				return "other_claim"
			}
		}
	}
	for _, h := range []*PublicHit{&raw.Traffic, &raw.DNS} {
		if h.Source != x.Source || h.Kind != "download" || h.Hidden != x.Owner || h.Target == "REJECT" || h.Target == "BLOCK" || h.Unknown != "" {
			return "unproven_claim"
		}
	}
	return ""
}

func (o *publicOrder) downloadTrial(a, b *generation, x PublicException) (PublicChange, string) {
	name := x.Domain
	raw := o.lookup(b, name, PublicException{})
	c := o.compare(name, a, b, x)
	c.Raw = &raw
	if reason := o.exactDownload(b, x, raw); reason != "" {
		return c, reason
	}
	if o.replay != nil && exactAt(o.replay.Cuts, name) == x {
		if a != b && o.exactDownload(a, x, o.lookup(a, name, PublicException{})) != "" {
			return c, "unproven_baseline"
		}
	} else if a.hits&a.bits[x.Source] != 0 {
		return c, "existing_claim"
	}
	if c.Unordered != nil || c.Before != c.After || len(c.Risks) != 0 {
		return c, "destination_changed"
	}
	for _, h := range []*PublicHit{&c.Before.Traffic, &c.Before.DNS} {
		business := h.Kind == "business" && strings.HasPrefix(h.Source, "rule:")
		service := (h.Kind == "fixed" || h.Kind == "service") && strings.HasSuffix(h.Source, "_domain")
		if (!business && !service) || h.Source != x.Owner || h.Unknown != "" || h.Hidden != "" || h.Target == "REJECT" || h.Target == "BLOCK" {
			return c, "unproven_owner"
		}
	}
	return c, ""
}

// Both the domain proof and private YAML assembly use this exact insertion.
// The caller cannot choose a target, resolver or insertion point.
func (p *plan) downloadRows(rows []taggedRule, trials []PublicChange) ([]taggedRule, bool) {
	for _, c := range trials {
		at := -1
		for i, r := range rows {
			id, _, ok := ruleSetRef(r.text)
			if !ok || id != c.Raw.Traffic.Source {
				continue
			}
			if r.seg != segFiles || at >= 0 {
				return nil, false
			}
			at = i
		}
		if at < 0 || p.dnsVia == nil {
			return nil, false
		}
		line := "DOMAIN," + c.Domain + "," + resolveRuleTarget(c.Before.Traffic.Target)
		via := resolveRuleTarget(c.Before.DNS.Target)
		if old := p.dnsVia[line]; old != "" && old != via {
			return nil, false
		}
		p.dnsVia[line] = via
		rows = append(rows, taggedRule{})
		copy(rows[at+1:], rows[at:])
		rows[at] = taggedRule{segFiles, line}
	}
	return rows, true
}

// Keep the proven business identity, but check actual first hits from
// the final ordered model, including compacted DNS groups. The hit masks
// come from the authenticated points already read for this request.
func (r *PublicReport) proveDownloads(doc map[string]any, b *generation, masks []uint64) bool {
	order, ok := publicSequenceFor(doc, r.Preserve, r.Downloads...)
	if !ok {
		return false
	}
	g := *b
	for i, c := range r.Downloads {
		g.hits = masks[i]
		for lane, want := range []string{c.Before.Traffic.Target, c.Before.DNS.Target} {
			proven := false
			for _, row := range order.lanes[lane] {
				hit, known := g.matches(row, c.Domain)
				if !known {
					return false
				}
				if hit {
					proven = row.term == c.Domain && row.target == want
					break
				}
			}
			if !proven {
				return false
			}
		}
	}
	return true
}

// The index has verified every page, term count and predicate hash by
// this point. Publish metadata only for a complete set within the shared
// derived-file allowance. HTTP cache identities remain separate inputs.
func (p *sweepPlan) finishDownloads(ev *IndexEvidence, ad *PublicCorrection) string {
	if len(p.downloads) == 0 {
		return ""
	}
	left := 8 << 20
	if ad != nil {
		left -= ad.Bytes
	}
	for _, w := range p.downloads {
		if w.Form != "text" || w.Bytes > left {
			return "budget"
		}
		left -= w.Bytes
	}
	for i := range ev.Sources {
		s := &ev.Sources[i]
		for _, w := range p.downloads {
			if s.ID == w.Source {
				v := w.result()
				if !ev.Complete || s.Status != "FLOATING_REFERENCE" || v.Terms != s.Count || v.Digest == "" {
					return "integrity"
				}
				s.TextSHA, s.TextBytes = v.Digest, v.Bytes
			}
		}
	}
	return ""
}

// Only the private compiler readback supplies the exact generated paths.
// Normal verification, audit, rollback and publication accept no such file.
func trialFile(trial map[string]string, id string, s ruleShape) bool {
	if !downloadSource(id) || s.typ != "file" || s.format != "text" || s.path == "" || trial[id] != s.path {
		return false
	}
	spec, ok := sukka.lookup(id)
	return ok && s.behavior == spec[0]
}

// A static DOMAIN would outlive a refresh of the HTTP provider.
// This result alone never authorizes staging or a production switch.
func (r *PublicReport) DownloadPreview() bool {
	return r.State == "blocked" && r.DownloadStatus == "runtime_guard_required" && r.fileBinding != "" && r.guarded != nil
}
