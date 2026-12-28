// SPDX-License-Identifier: GPL-3.0-or-later
package compiler

import (
	"errors"
	"slices"
	"strings"

	"github.com/nbsean/HomeNet/internal/business"
	"github.com/nbsean/HomeNet/internal/intent"
)

// The resolver target is a one-member selector. It cannot route traffic
// to a network or run a health check. Both DoH endpoints are IP literals.
const blockedResolver = "HomeNet-DNS-Block"

var ErrBusinessFallback = errors.New("UNSUPPORTED_BUSINESS_FALLBACK")

func businessSources(doc map[string]any) bool {
	if raw, present := doc["business"]; present {
		return asMap(raw)["preset"] != "blank"
	}
	return mapField(doc, "general")["business_rules"] == true
}

// These are catalog keys, never domains. A missing dedicated pool must
// not silently turn a sensitive service into an ordinary subscription.
var presetServices = [...]struct{ id, balanced, dedicated string }{
	{"openai", "AI", "AI"},
	{"anthropic", "AI", "AI"},
	{"paypal", "HQ_IP", "HQ_IP"},
	{"telegram", "PROXY", "HQ_IP"},
	{"google", "PROXY", "HQ_IP"},
	{"github", "PROXY", "PROXY"},
	{"apple", "DIRECT_FIRST", "LOW_COST"},
	{"discord", "PROXY", "PROXY"},
	{"docker", "PROXY", "LOW_COST"},
}

// BusinessDefaults returns effective catalog bindings. Explicit provider
// choices override preset destinations. Plan owns the preceding exact and
// suffix predicates, including fixed bindings.
func BusinessDefaults(doc map[string]any) map[string]string {
	out := serviceBindings(doc)
	if businessSources(doc) {
		g := mapField(doc, "general")
		intent.IncludeStaticServices(out, mapField(g, "disabled_rules"), g["rule_profile"] == "minimal")
	}
	for k, v := range partBindings(doc) {
		out["part:"+k] = v
	}
	return out
}

func serviceBindings(doc map[string]any) map[string]string {
	out := BusinessAssignments(doc)
	for id, target := range out {
		out[id] = effectiveBusinessTarget(doc, target)
	}
	return out
}

// BusinessAssignments returns the enabled service bindings before applying
// empty-pool refusal. They are for display only, never an authorization input.
func BusinessAssignments(doc map[string]any) map[string]string {
	out := map[string]string{}
	preset := asStr(mapField(doc, "business")["preset"])
	if preset == "blank" {
		return out
	}
	g := mapField(doc, "general")
	off := mapField(g, "disabled_rules")
	for _, s := range presetServices {
		target := s.balanced
		if preset == "dedicated" {
			target = s.dedicated
		}
		out[s.id] = target
	}
	for id, v := range mapField(doc, "service_routes") {
		out[id] = asStr(v)
	}
	for id := range out {
		if off[id] == true || g["rule_profile"] == "minimal" && intent.ServiceOmitted(id) {
			delete(out, id)
		}
	}
	return out
}

func effectiveBusinessTarget(doc map[string]any, target string) string {
	if target == "AI" || target == "HQ_IP" {
		group := asMap(mapField(doc, "sensitive")[strings.ToLower(target)])
		if len(listField(group, "pools")) == 0 && !(group["fail_closed"] == false && group["fallback"] == "PROXY") {
			return "REJECT"
		}
	}
	return target
}

// Use the same inheritance, switches and empty-pool treatment for
// rendering, DNS refusal, diff display and authorization.
func partBindings(doc map[string]any) map[string]string {
	if !businessSources(doc) {
		return nil
	}
	g := mapField(doc, "general")
	off, parts := mapField(g, "disabled_rules"), mapField(g, "business_parts")
	out := map[string]string{}
	for _, part := range businessParts {
		if off["@"+part.key] != true {
			out[part.key] = effectiveBusinessTarget(doc, part.destination(parts))
		}
	}
	return out
}

type businessBinding struct {
	ordered, blank, block bool
	rows                  []taggedRule
	slots                 map[string]int
	policy                *business.Plan
	resources             business.Resources
	err                   error
}

// CheckBusiness validates an already normalized document before saving.
// Use the same projection and resource graph as compilation. No provider
// lookup, credential resolution, rendering or staging is performed here.
func CheckBusiness(doc map[string]any) error {
	_, err := InspectBusiness(doc)
	return err
}

// GroupLimit applies to the complete compiled model, including built-ins.
const GroupLimit = maxGroups

// BusinessInspection is scoped to one validated document. Its graph and
// policy are derived together, before any path or permission comparisons.
type BusinessInspection struct {
	Policy    *business.Plan
	Resources business.Resources
	Groups    int
}

func InspectBusiness(doc map[string]any) (BusinessInspection, error) {
	if _, present := doc["business"]; !present {
		return BusinessInspection{}, nil
	}
	p := newPlan(doc)
	if p.business.err != nil {
		return BusinessInspection{}, p.business.err
	}
	m := p.build()
	m.customSets = customSetSpecs(doc)
	rows := p.rules(doc, "")
	if !p.checkProjection(doc, m, rows) {
		return BusinessInspection{}, business.ErrConfig
	}
	return BusinessInspection{p.business.policy, p.business.resources, len(m.groups)}, nil
}

// checkProjection checks the resulting order, after any public corrections.
// Full compilation also inserts inbound rules before pruning the model.
func (p *plan) checkProjection(doc map[string]any, m *model, rows []taggedRule) bool {
	m.setRules(rows, len(activeRoutes(doc)) > 0)
	m.pruneRegionGroups()
	return !hasFail(checkRuleOrder(rows)) && !hasFail(checkModel(m, p.expectRules(rows), ""))
}

func bindBusiness(doc map[string]any, p *plan) businessBinding {
	raw, present := doc["business"]
	if !present {
		return businessBinding{}
	}
	cfg, err := business.Decode(raw)
	if err != nil {
		return businessBinding{err: err}
	}
	// The blank preset drops optional catalog providers. Never accept a
	// document that would silently discard a saved provider assignment.
	if cfg.Preset == "blank" && len(mapField(doc, "service_routes")) != 0 {
		return businessBinding{err: business.ErrConfig}
	}
	resources := business.ResourcesFrom(doc)
	bp, err := business.Compile(cfg, resources)
	if err != nil {
		return businessBinding{err: err}
	}
	// Check declarations before projection. A shadowed rule can disappear
	// from Emit when an exact DNS override or exclusion is present.
	for _, r := range cfg.Rules {
		if r.Enabled && r.Fallback != "" && r.Fallback != "REJECT" {
			// A separate selector would need its own probes. Only configured
			// pool and exit policies are supported here.
			return businessBinding{err: ErrBusinessFallback}
		}
	}
	var exact, suffix, keywords []string
	for _, rawRule := range listField(doc, "custom_rules") {
		r := effectiveCustom(doc, asMap(rawRule))
		if r["disabled"] == true {
			continue
		}
		if dns := strField(r, "dns_target"); dns != "" && (r["target"] == "REJECT" || effectiveBusinessTarget(doc, dns) == "REJECT") {
			return businessBinding{err: business.ErrDNS}
		}
		if r["priority"] != "force" || r["target"] != "REJECT" {
			continue
		}
		value := strField(r, "value")
		switch r["type"] {
		case "DOMAIN":
			exact = append(exact, value)
		case "DOMAIN-SUFFIX":
			suffix = append(suffix, value)
		case "DOMAIN-KEYWORD":
			keywords = append(keywords, value)
		}
	}
	if err := bp.CheckForcedDeny(exact, suffix, keywords); err != nil {
		return businessBinding{err: err}
	}
	rules, err := bp.Emit()
	if err != nil {
		return businessBinding{err: err}
	}
	b := businessBinding{ordered: true, blank: cfg.Preset == "blank", policy: bp, resources: resources}
	seen := map[string]bool{}
	if p.dnsVia == nil {
		p.dnsVia = map[string]string{}
	}
	block := func(line string) {
		b.block = true
		p.dnsVia[line] = blockedResolver
	}
	if !b.blank {
		off := mapField(p.general, "disabled_rules")
		if p.profile != "minimal" && p.profile != "no_adblock" {
			if off["@ads"] != true && off["ads"] != true {
				block("RULE-SET,ads_domain,REJECT")
			}
			if p.general["sukka_reject"] == true && off["sk_reject"] != true {
				block("RULE-SET,sk_reject,REJECT")
			}
		}
		bindings := partBindings(doc)
		for _, part := range businessParts {
			if bindings[part.key] == "REJECT" {
				block("RULE-SET," + part.provider + ",REJECT")
			}
		}
		for id, target := range serviceBindings(doc) {
			if target == "REJECT" {
				block("RULE-SET," + id + "_domain,REJECT")
			}
		}
	}
	for _, x := range listField(doc, "custom_rules") {
		r := effectiveCustom(doc, asMap(x))
		if r["target"] == "REJECT" && r["disabled"] != true && (r["type"] == "DOMAIN" || r["type"] == "DOMAIN-SUFFIX" || r["type"] == "RULE-SET") {
			block(customRule(r))
		}
	}
	// Emit may have materialized an exclusion with a narrower child
	// before its parent. A provider tier must never reverse that order.
	// In particular, never lift the child to make an unsafe move work.
	delayed := false
	for i, r := range rules {
		// System resolver keys precede every inline provider. They cannot
		// represent an independent, remote or blocked business policy.
		for _, key := range dnsSystemKeys {
			root := strings.TrimPrefix(key, "+.")
			if r.Domain == root || strings.HasSuffix(r.Domain, "."+root) {
				return businessBinding{err: business.ErrDNS}
			}
		}
		kind := "DOMAIN"
		if r.Match == "suffix" {
			kind = "DOMAIN-SUFFIX"
		}
		target := resolveRuleTarget(r.Exit)
		via := target
		if resources[r.Exit].Reject {
			target, via, b.block = "REJECT", blockedResolver, true
		} else if r.DNS != "follow" {
			via = resolveRuleTarget(r.DNS)
		}
		line := kind + "," + r.Domain + "," + target
		// The first identical line owns DNS too, including when it
		// shadows a custom rule that had its own DNS override.
		if !seen[line] {
			seen[line] = true
			p.dnsVia[line] = via
			seg := businessTier(r)
			if delayed && seg != segNormalBusiness {
				for _, prev := range rules[:i] {
					if layerRank[businessTier(prev)] > layerRank[seg] &&
						(prev.Domain == r.Domain ||
							r.Match == "suffix" && strings.HasSuffix(prev.Domain, "."+r.Domain) ||
							prev.Match == "suffix" && strings.HasSuffix(r.Domain, "."+prev.Domain)) {
						return businessBinding{err: business.ErrDelegate}
					}
				}
			}
			delayed = delayed || seg != segSystem
			b.rows = append(b.rows, taggedRule{seg, line})
		}
	}
	return b
}

func businessTier(r business.Rule) uint8 {
	switch r.Layer {
	case 6:
		return segPriorityBusiness
	case 9, 11:
		return segNormalBusiness
	}
	return segSystem
}

func businessSegment(seg uint8) bool {
	return seg == segSystem || seg == segPriorityBusiness || seg == segNormalBusiness
}

// Merge the three local tiers into the actual provider order. System
// prelude and explicit layer 2 stay first. Layer 6 is below ads, layer 9
// below downloads. Both DNS and traffic consume these same tagged rows.
func (b businessBinding) insert(base []taggedRule) []taggedRule {
	if !b.ordered {
		return base
	}
	out := make([]taggedRule, 0, len(base)+len(b.rows))
	out = append(out, base[:2]...)
	tiers := []uint8{segSystem, segPriorityBusiness, segNormalBusiness}
	for _, row := range base[2:] {
		for len(tiers) > 0 && layerRank[tiers[0]] < layerRank[row.seg] {
			for _, v := range b.rows {
				if v.seg == tiers[0] {
					out = append(out, v)
				}
			}
			tiers = tiers[1:]
		}
		if b.blank {
			switch row.seg {
			case segTunnel, segLAN, segCustom, segNormal, segExtra, segPersonal,
				segDomesticSensitive, segProtect, segChina, segFinal:
			default:
				continue
			}
		}
		out = append(out, row)
	}
	return out
}

func (p *plan) expectRules(rows []taggedRule) expect {
	e := p.expectOf()
	if len(e.business.rows) > 0 {
		e.business.slots = make(map[string]int, len(e.business.rows))
		for i, r := range rows {
			if i >= 2 && businessSegment(r.seg) {
				e.business.slots[r.text] = i
			}
		}
	}
	return e
}

func (b businessBinding) guard(m *model) {
	if b.ordered {
		// Empty provider filters may otherwise silently bypass a required
		// front. Guard ordinary and regional provider groups alike.
		for i := range m.groups {
			if len(m.groups[i].use) > 0 {
				m.groups[i].emptyFallback = "REJECT"
			}
		}
	}
	if b.block {
		m.addGroup(group{name: blockedResolver, typ: "select", proxies: []string{"REJECT"}})
	}
}

func (c *checker) businessChecks() {
	b := c.exp.business
	if b.err != nil {
		c.add("business_policy", sevFail, "business")
		return
	}
	if !b.ordered {
		return
	}
	// Re-read the emitted sequence including its provider boundaries.
	// On a running projection the registered source fixes the order and
	// VerifyRuntime compares every rule and resolver with that source.
	prefix := 2
	for _, row := range b.rows {
		pos := prefix
		if row.seg == segSystem {
			prefix++
		}
		if b.slots != nil {
			pos = b.slots[row.text]
		} else if row.seg != segSystem {
			pos = slices.Index(c.m.rules, row.text)
		}
		if pos < 2 || len(c.m.rules) <= pos || c.m.rules[pos] != row.text {
			c.add("business_order", sevFail, "rules")
			break
		}
	}
	// Even a blank plan carries domestic protection predicates. Dropping
	// the complete inline inventory must not skip the ordered DNS check.
	if len(c.m.inlineDNS) == 0 {
		c.add("dns_binding", sevFail, "dns.nameserver-policy")
	}
	for _, g := range c.m.groups {
		if len(g.use) > 0 && g.emptyFallback != "REJECT" {
			c.add("business_empty_provider", sevFail, "groups")
		}
	}
	if b.block {
		i, ok := c.m.gidx[blockedResolver]
		if !ok || c.m.groups[i].typ != "select" || len(c.m.groups[i].use) != 0 ||
			!slices.Equal(c.m.groups[i].proxies, []string{"REJECT"}) {
			c.add("business_dns_block", sevFail, "groups")
		}
	}
}
