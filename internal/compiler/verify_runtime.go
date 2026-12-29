package compiler

import (
	"maps"
	"sort"
	"strings"

	"github.com/nbsean/HomeNet/internal/platform"
	"github.com/nbsean/HomeNet/internal/policy"
)

// VerifyRuntime is the v4 runtime policy check run after apply: the config
// the core actually loaded must carry exactly the published policy
// sections (groups, self nodes and their dialers, providers, rules, the
// OpenClash-stable dns fields) and
// must itself satisfy I-1..I-4. Findings name the drifted section only.
// smartOK (OpenClash Smart on, read by the caller like the v3 verifier)
// tolerates exactly one rewrite: see smartRewrite.
func VerifyRuntime(renderedPath, runtimePath string, md Mode, smartOK bool, root ...string) []Finding {
	return verifyRuntime(renderedPath, runtimePath, md, smartOK, nil, root...)
}

// Only a frozen projection may recognize its exact local download paths.
// Normal runtime verification never accepts those paths. Ownership and
// retained dependencies are checked separately, under the provider lock.
func (p *FrozenProjections) VerifyCopies(rendered, live string, md Mode, smart bool) bool {
	return p != nil && md.V4() && p.inputs.IndexSum != "" && len(verifyRuntime(rendered, live, md, smart, p)) == 0
}

func (frozen *FrozenProjections) trialPaths() map[string]string {
	var trial map[string]string
	if frozen != nil {
		trial = make(map[string]string)
		for _, f := range frozen.preview.batch {
			trial[f.Source] = "./" + f.Rel
		}
	}
	return trial
}

func verifyRuntime(renderedPath, runtimePath string, md Mode, smartOK bool, frozen *FrozenProjections, root ...string) []Finding {
	_, run, out := verifiedPair(renderedPath, runtimePath, smartOK, frozen, root...)
	if run == nil {
		return out
	}
	// OpenClash may append to proxy-server-nameserver (yml_change.sh:913-931).
	run.dns.proxyServer = nil
	exp := expect{sensitive: map[string]bool{}}
	if md.V4() {
		exp = newPlan(md.Intent.Doc).expectOf()
		// Exact download restorations can route DNS independently. The raw
		// intent alone has no row for these compiler-generated predicates.
		if frozen != nil {
			if md.IntentSHA256 != frozen.intent || md.SecretsSHA256 != frozen.secrets {
				return []Finding{{"runtime_drift", sevFail, "intent"}}
			}
			exp.dnsVia = frozen.preview.dnsVia
		}
	}
	return append(out, checkModel(run, exp, "runtime.")...)
}

// PreviousRelay uses only the registered source and its verified running copy.
// The newly saved intent cannot describe the target of a failed reload.
func PreviousRelay(source, running, dir string, smart bool, nodes map[string]int) *FallbackProbe {
	m, _, findings := verifiedPair(source, running, smart, nil, dir)
	if m == nil || len(findings) != 0 || len(m.providers) != 2 || len(nodes) != 2 {
		return nil
	}
	order := m.selectEdges(gGlobal)
	if len(order) != 2 || !sameList(m.selectEdges(gLow), []string{order[1], gStd}) {
		return nil
	}
	for i, name := range order {
		id, ok := strings.CutPrefix(name, subGroupPrefix)
		key := providerPrefix + id
		n, found := nodes[key]
		if !ok || !found || n < 0 || (i == 0) != (n == 0) || !sameList(m.selectEdges(name), []string{"provider:" + key}) {
			return nil
		}
	}
	return m.relayFallback(&FallbackProbe{Global: gGlobal, Order: order, Backup: order[1]})
}

func verifiedPair(renderedPath, runtimePath string, smartOK bool, frozen *FrozenProjections, root ...string) (*model, *model, []Finding) {
	trial := frozen.trialPaths()
	type endpoints [2]*policy.BoundedNode
	var a, b endpoints
	providersOK := true
	load := func(p string, out *endpoints, published bool) (*model, bool) {
		b, err := platform.ReadRegularFile(p, policy.MaxRuntimePolicyBytes)
		if err != nil || frozen != nil && published && sha256Hex(b) != frozen.inputs.Sum {
			return nil, false
		}
		root, err := policy.ParseBoundedYAML(b, policy.MaxRuntimePolicyBytes, policy.MaxYAMLAliases)
		if err != nil || root.Kind != policy.YMap {
			return nil, false
		}
		*out = endpoints{get(root, "proxies"), get(root, "proxy-providers")}
		m, ok := modelWithTrial(root, trial)
		providersOK = providersOK && ok && m.runtimeProviders(root, !published)
		return m, ok
	}
	ren, ok1 := load(renderedPath, &a, true)
	run, ok2 := load(runtimePath, &b, false)
	if !ok1 || !ok2 {
		return nil, nil, []Finding{{"runtime_config_unreadable", sevFail, "config"}}
	}
	var out []Finding
	dir := ""
	if len(root) == 1 {
		dir = root[0]
	}
	if !providersOK || !maps.Equal(ren.ruleShapes, run.ruleShapes) || frozen == nil && !run.verifyFiles(dir) {
		out = appendFailure(out, "runtime_drift", "rule-providers")
	}
	for _, s := range []struct {
		name string
		ok   bool
	}{
		{"proxy-groups", groupSig(ren, nil) == groupSig(run, smartBase(ren, smartOK))},
		{"proxies", sameEndpoint(a[0], b[0])},
		{"proxy-providers", sameEndpoint(a[1], b[1])},
		{"rules", sameList(ren.rules, run.rules)},
	} {
		if !s.ok {
			out = appendFailure(out, "runtime_drift", s.name)
		}
	}
	// R6: the dns fields OpenClash never rewrites (dnsSig).
	if !sameDNS(ren.dns, run.dns) {
		out = appendFailure(out, "runtime_drift", "dns")
	}
	return ren, run, out
}

// smartBase is the rendered model the runtime groups may be read against
// when Smart is on (nil = exact comparison).
func smartBase(ren *model, smartOK bool) *model {
	if smartOK {
		return ren
	}
	return nil
}

// smartRewrite reports the only tolerated group drift: OpenClash Smart
// rewrites the type of a rendered url-test/load-balance group to smart
// (yml_rules_change.sh, auto_smart_switch). The rendered group at the same
// index must carry the same name; members, use, order and count still go
// through the byte-exact signature. fallback/select never qualify, and the
// two self node groups are excluded by name as well.
func smartRewrite(base *model, i int, g group) bool {
	if base == nil || i >= len(base.groups) || g.typ != "smart" || g.name == gSelfDirect || g.name == gSelfRelay {
		return false
	}
	r := base.groups[i]
	return r.name == g.name && (r.typ == "url-test" || r.typ == "load-balance")
}

func groupSig(m, base *model) string {
	var b strings.Builder
	for i, g := range m.groups {
		typ := g.typ
		if smartRewrite(base, i, g) {
			typ = base.groups[i].typ
		}
		b.WriteString(g.name + "|" + typ + "|" + strings.Join(g.proxies, ",") + "|" + strings.Join(g.use, ",") + "\n")
		if mediaProbeGroup(g) {
			b.WriteString("media-probe|" + g.probeURL + "|" + g.expectedStatus + "|" + g.interval + "\n")
		}
		if g.emptyFallback != "" {
			b.WriteString("empty-fallback|" + g.emptyFallback + "\n")
			if g.filter != "" {
				b.WriteString("filter|" + g.filter + "\n")
			}
		}
	}
	return b.String()
}

// Compare connection data without serializing credentials into diagnostics.
// Respect sequence order but allow mapping key order and YAML style changes.
func sameEndpoint(a, b *policy.BoundedNode) bool {
	if a == nil || b == nil {
		return a == b
	}
	if a.Kind != b.Kind || a.Value != b.Value || len(a.Keys()) != len(b.Keys()) || len(a.Items()) != len(b.Items()) {
		return false
	}
	for i, k := range a.Keys() {
		if !sameEndpoint(a.Vals()[i], get(b, k)) {
			return false
		}
	}
	for i, v := range a.Items() {
		if !sameEndpoint(v, b.Items()[i]) {
			return false
		}
	}
	return true
}

func boolWord(b bool) string {
	if b {
		return "true"
	}
	return "false"
}

// FailCodes renders the fail findings as "code@path" tokens for logs (no
// values ever appear in a finding).
func FailCodes(fs []Finding) string {
	var out []string
	for _, f := range fs {
		if f.Severity == sevFail {
			appendMember(&out, f.Code+"@"+f.Path)
		}
	}
	return strings.Join(out, ",")
}

// WarnCodes is the sorted, unique set of warn finding codes (B4 task
// result warn_codes; codes only, never a path or value).
func WarnCodes(fs []Finding) []string {
	seen, out := map[string]bool{}, []string{}
	for _, f := range fs {
		if f.Severity == sevWarn && !seen[f.Code] {
			seen[f.Code] = true
			appendMember(&out, f.Code)
		}
	}
	sort.Strings(out)
	return out
}

// ErrFindings returns the findings carried by a compile error.
func ErrFindings(err error) []Finding { return compileFindings(err) }

// RecoveryPools derives targets from the active generation, including after a
// rollback. Probe named groups only, never individual subscription nodes.
func RecoveryPools(raw []byte) (pools, groups []string) {
	return (*FrozenProjections)(nil).RecoveryPools(raw)
}

// A sealed restore uses the exact installed source, never file paths
// inferred from the live copy. A nil groups result means no verified plan.
func (p *FrozenProjections) RecoveryPools(raw []byte) (pools, groups []string) {
	pools, groups, _ = p.RecoveryTargets(raw)
	return
}

// RecoveryTargets also identifies the single shared landing behind both
// REJECT-first sensitive exits. Never infer a pool from controller labels.
func (p *FrozenProjections) RecoveryTargets(raw []byte) (pools, groups []string, shared string) {
	return p.RecoveryBindings(raw, nil)
}

// RecoveryBindings also records the candidate members that may prove
// each dedicated exit. A successful check of an unrelated pool is useless.
func (p *FrozenProjections) RecoveryBindings(raw []byte, bindings map[string][]string) (pools, groups []string, shared string) {
	if p != nil && (p.inputs.IndexSum == "" || sha256Hex(raw) != p.inputs.Sum) {
		return
	}
	root, err := policy.ParseBoundedYAML(raw, policy.MaxRuntimePolicyBytes, policy.MaxYAMLAliases)
	if err != nil || root.Kind != policy.YMap {
		return
	}
	m, ok := modelWithTrial(root, p.trialPaths())
	if !ok {
		return
	}
	groups = []string{}
	seen := map[string]bool{}
	addPool := func(name string) {
		if !seen[name] {
			appendMember(&pools, name)
			seen[name] = true
		}
	}
	// A guard that is on REJECT cannot rediscover a healthy first hop by
	// probing a landing node. Refresh its low-cost groups before the pools.
	if i, ok := m.gidx[gLowOnly]; ok {
		for _, name := range m.groups[i].proxies {
			if strings.HasPrefix(name, subGroupPrefix) {
				addPool(name)
			}
		}
	}
	targets := []string{gProxies, gAI, gHQ, gNetflix, gYouTube, gStream}
	// Never warm a guarded selector on REJECT. Probe its known first-hop
	// members before landing pools, at most once per distinct member.
	used := map[string]bool{}
	for i := range m.proxies {
		if d := m.proxies[i].dialer; firstHop(d) {
			used[d] = true
		}
	}
	for i := range m.groups {
		g := &m.groups[i]
		if used[g.name] {
			for _, x := range g.proxies {
				_, self := m.pidx[x]
				if self || strings.HasPrefix(x, subGroupPrefix) || regionGroupID(x) != "" {
					addPool(x)
				}
			}
		} else if strings.HasPrefix(g.name, exitPrefix) {
			appendMember(&targets, g.name)
		}
	}
	var ai string
	for _, name := range targets {
		i, found := m.gidx[name]
		if !found {
			continue
		}
		g := &m.groups[i]
		media := mediaKey(name) != ""
		if media && g.typ != "fallback" {
			continue
		}
		bound := false
		for _, member := range g.proxies {
			if !strings.HasPrefix(member, poolGroupPrefix) && !((media || strings.HasPrefix(name, exitPrefix)) && (strings.HasPrefix(member, subGroupPrefix) || regionGroupID(member) != "")) {
				continue
			}
			bound = true
			addPool(member)
			if bindings != nil && name != gProxies {
				bindings[name] = append(bindings[name], member)
			}
			if g.typ == "fallback" && len(g.proxies) == 2 && g.proxies[0] == "REJECT" {
				if name == gAI {
					ai = member
				} else if name == gHQ && member == ai {
					shared = member
				}
			}
		}
		if bound && name != gProxies {
			appendMember(&groups, name)
		}
	}
	return
}

// RecoveryProbeURL is shared by the ordinary fallback and its targeted
// checks. A controller-reported URL never supplies a request destination.
const RecoveryProbeURL = probeURL

func RecoveryDelayPath(group string) string {
	return "/proxies/" + policy.URLQuote(group) + "/delay?timeout=3500&expected=204&url=" + policy.URLQuote(probeURL)
}

// MediaDelayPath only accepts a compiler-known group and its verified
// member. Match the exact URL and status range used by the core's fallback.
func MediaDelayPath(group, member string, site bool) string {
	key := mediaKey(group)
	if key == "" || member == "" {
		return ""
	}
	url, status := MediaProbeTarget(group, site)
	return "/proxies/" + policy.URLQuote(member) + "/delay?timeout=2200&expected=" + policy.URLQuote(status) + "&url=" + policy.URLQuote(url)
}

// MediaProbeTarget identifies the compiler-owned history to verify after a
// test. Never issue a request using an arbitrary controller URL.
func MediaProbeTarget(group string, site bool) (string, string) {
	if site {
		return mediaEndpoint(mediaKey(group))
	}
	return probeURL, "204"
}
