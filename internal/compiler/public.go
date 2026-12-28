// SPDX-License-Identifier: GPL-3.0-or-later
package compiler

import (
	"encoding/hex"
	"strings"

	"github.com/nbsean/HomeNet/internal/business"
)

// Source paths are derived from the same tables as the emitter. Runtime
// GeoSite is independent of the PayPal DNS provider.
func indexPath(id string) string {
	if id == "GEOSITE:paypal@cn" {
		return "paypal@cn"
	}
	spec, ok := providerSource(id)
	if !ok || spec[0] == "ipcidr" {
		return ""
	}
	if _, ok := sukka.lookup(id); ok {
		return spec[1] + ".txt"
	}
	return "geo/" + spec[1] + ".mrs"
}

func hexID(s string, n int) bool {
	if len(s) != n || strings.ToLower(s) != s {
		return false
	}
	_, err := hex.DecodeString(s)
	return err == nil
}

type publicRow struct {
	id, target, kind, term string
}
type publicOrder struct {
	from       *publicOrder // read-only comparison of two independently verified endpoints
	pause      *pauseReview // saved comparison only, never a routing rule
	withdraw   *Withdrawal
	replay     *PublicRecipe
	priorOrder *publicOrder
	move       *PublicPreserve
	reordered  *publicOrder
	policy     *business.Plan
	resources  business.Resources
	lanes      [2][]publicRow
	pinned     map[string]bool
	active     map[string]bool
}

// Project the production rules and nameserver-policy separately. IP
// predicates do not participate in this pre-resolution domain comparison.
func publicSequence(doc map[string]any) (*publicOrder, bool) {
	return publicSequenceFor(doc, nil)
}
func publicSequenceFor(doc map[string]any, preserve *PublicPreserve, trials ...PublicChange) (*publicOrder, bool) {
	if asStr(doc["personal_ref"]) != "" || asMap(doc["business"])["preset"] == "blank" && len(asMap(doc["service_routes"])) > 0 {
		return nil, false
	}
	doc = preserve.project(doc)
	p := newPlan(doc)
	if p.business.err != nil || !p.business.ordered {
		return nil, false
	}
	m := p.build()
	m.customSets = customSetSpecs(doc)
	rows := p.rules(doc, "")
	if !preserve.reorder(rows) {
		return nil, false
	}
	rows, ok := p.downloadRows(rows, trials)
	if !ok {
		return nil, false
	}
	if !p.checkProjection(doc, m, rows) || len(rows) < 3 || rows[0].text != quicReject || rows[1].text != innerDownload {
		return nil, false
	}
	o := &publicOrder{pinned: p.pinned, policy: p.business.policy, resources: p.business.resources, active: map[string]bool{}}
	byID := map[string]publicRow{}
	for _, r := range rows[2:] {
		k, key, t, _ := ruleFields(r.text)
		row := publicRow{id: key, target: inspectTarget(t), kind: "service"}
		switch r.seg {
		case segAdblock:
			row.kind = "ad"
		case segCDN:
			row.kind = "accelerator"
		case segFiles:
			if preserve == nil || key != preserve.Owner {
				row.kind = "download"
			}
		case segSystem, segPriorityBusiness, segNormalBusiness:
			row.kind = "business"
		case segProtect, segLAN, segDomesticSensitive:
			row.kind = "system"
		case segChina:
			row.kind = "domestic"
		case segCustom, segNormal, segExtra:
			row.kind = "local"
		}
		if k == "RULE-SET" && asMap(doc["service_routes"])[serviceID(r.text)] != nil && row.kind != "system" && row.kind != "local" {
			row.kind = "fixed"
		}
		switch k {
		case "DOMAIN", "DOMAIN-SUFFIX":
			if !business.CanonicalDomain(key) {
				return nil, false
			}
			if k == "DOMAIN-SUFFIX" {
				key = "+." + key
			}
			row.term = key
			row.id = "inline:" + key
		case "RULE-SET":
			if m.ruleSets[key] == "ipcidr" && strings.HasSuffix(r.text, ",no-resolve") {
				continue
			}
			if indexPath(key) == "" {
				return nil, false
			}
			o.active[key] = true
		case "GEOSITE":
			row.id = k + ":" + key
			if indexPath(row.id) == "" {
				return nil, false
			}
			o.active[row.id] = true
		case "IP-CIDR", "IP-CIDR6":
			if !strings.HasSuffix(r.text, ",no-resolve") {
				return nil, false
			}
			continue
		case "MATCH":
			row = publicRow{"MATCH", "NO_MATCH", "default", ""}
		default:
			return nil, false
		}
		if row.target == "" {
			return nil, false
		}
		o.lanes[0] = append(o.lanes[0], row)
		if _, ok := byID[row.id]; !ok {
			byID[row.id] = row
		}
	}
	for i, d := range m.dns.policy {
		if i < len(dnsSystemKeys) {
			if d.key != dnsSystemKeys[i] || len(d.vals) != 1 || d.vals[0] != "system" {
				return nil, false
			}
			o.lanes[1] = append(o.lanes[1], publicRow{"system:" + d.key, "SYSTEM", "system", d.key})
			continue
		}
		ids, ok := strings.CutPrefix(d.key, "rule-set:")
		if !ok || len(d.vals) == 0 {
			return nil, false
		}
		target := ""
		for _, v := range d.vals {
			via := "DIRECT"
			if _, group, found := strings.Cut(v, "#"); found {
				via = inspectTarget(group)
				if group == blockedResolver {
					via = "BLOCK"
				}
			}
			if via == "" || target != "" && target != via {
				return nil, false
			}
			target = via
		}
		for _, id := range strings.Split(ids, ",") {
			keys, inline := m.inlineDNS[id]
			if !inline {
				keys = []string{id}
			}
			for _, key := range keys {
				if inline {
					key = "inline:" + key
				}
				row, ok := byID[key]
				if !ok {
					return nil, false
				}
				row.target = target
				o.lanes[1] = append(o.lanes[1], row)
			}
		}
	}
	o.lanes[1] = append(o.lanes[1], publicRow{"MATCH", inspectTarget(dnsDefaultGroup), "default", ""})
	return o, true
}

func termHit(term, name string) bool {
	if root, ok := strings.CutPrefix(term, "+."); ok {
		return root == name || strings.HasSuffix(name, "."+root)
	}
	return term == name
}

func (g *generation) matches(row publicRow, name string) (bool, bool) {
	if row.id == "MATCH" {
		return true, true
	}
	if row.term != "" {
		return termHit(row.term, name), true
	}
	bit := g.bits[row.id]
	return bit&g.hits != 0, bit != 0 && bit&g.allow != 0
}
