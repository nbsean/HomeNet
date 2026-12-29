// SPDX-License-Identifier: GPL-3.0-or-later

package compiler

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/netip"
	"path"
	"slices"
	"sort"
	"strconv"
	"strings"

	"github.com/nbsean/HomeNet/internal/intent"
	"github.com/nbsean/HomeNet/internal/policy"
	"github.com/nbsean/HomeNet/internal/vault"
)

// v1.6.0 PR C: adoption of an existing OpenClash configuration into the
// fixed v4 intent (decision D3). Adopt is pure: it reads the bounded YAML
// view and the selected UCI values the caller passes in, and returns an
// intent document, the credentials to store, and a redacted report. The
// report never carries a URL, domain, IP address, credential or file
// content: sources are hash prefixes and values are classes. The report is
// typed (compact code) and handed out as a JSON-decoded map.

// AdoptInput is everything adoption reads.
type AdoptInput struct {
	// Clean is an explicit, separate authorization to discard an over-limit
	// expanded table. Never infer it from a failed ordinary import.
	Clean     bool
	ReadCache CacheReader
	Sites     GeoStream
	Low       bool
	Config    []byte            // the active OpenClash YAML (source file)
	UCI       map[string]string // openclash.config.* values (selected keys)
	Running   []byte            // the running copy (optional): its extra rule providers are reported as injected
	Hooks     AdoptHooks
	// ProviderFiles (v1.6.0 PR V): cached provider files of the
	// self-hosted providers, by provider name (read on the router).
	ProviderFiles map[string][]byte
	// Subscriptions (v2.0.0): OpenClash subscription entries (config name ->
	// subscribe URL, from UCI config_subscribe). A config whose nodes were
	// expanded inline adopts the entry named like the config file.
	Subscriptions map[string]string
}

// AdoptHooks are the router-side counts adoption reports (D5).
type AdoptHooks struct {
	OverwriteLines int // non-comment lines of openclash_custom_overwrite.sh
	DNSServers     int // enabled openclash dns_servers sections
	DnsmasqServers int // dhcp.@dnsmasq[0].server entries
}

// Adoption is the result of Adopt.
type Adoption struct {
	Doc    map[string]any
	Creds  []intent.NewCred
	Report map[string]any
	Errors vault.ValidationErrors
	// Seeds (v1.6.0): adopted airport id -> source provider name; the
	// adoption seeds sub_<id>.yaml from that provider's cache.
	Seeds map[string]string
}

// Severity of a dropped item.
const (
	DropBlocker = "blocker" // apply refused until resolved
	DropSignoff = "signoff" // apply needs the explicit confirmation
)

type adDrop struct {
	ID       string `json:"id"`
	Kind     string `json:"kind"`
	Severity string `json:"severity"`
	Code     string `json:"code"`
	Count    int    `json:"count"`
	Hint     string `json:"hint,omitempty"`
}

type adSub struct {
	Name     string `json:"name"`
	Src      string `json:"src"`
	Status   string `json:"status"`
	Reason   string `json:"reason,omitempty"`
	ID       string `json:"id,omitempty"`
	Role     string `json:"role,omitempty"`
	Priority int    `json:"priority,omitempty"`
	Filter   bool   `json:"filter,omitempty"`
}

type adSet struct {
	Name     string `json:"name"`
	Behavior string `json:"behavior,omitempty"`
	Format   string `json:"format,omitempty"`
	Type     string `json:"type,omitempty"`
	Interval int    `json:"interval_s,omitempty"`
	Src      string `json:"src,omitempty"`
	Builtin  string `json:"builtin_equivalent,omitempty"`
	Status   string `json:"status"`
	ID       string `json:"id,omitempty"`
}

type adRule struct {
	Pos       int    `json:"pos"`
	Type      string `json:"type"`
	Match     string `json:"match,omitempty"`
	Target    string `json:"target"`
	NoResolve bool   `json:"no_resolve,omitempty"`
	V4        string `json:"v4,omitempty"`
	Status    string `json:"status"`
	Reason    string `json:"reason,omitempty"`
}

type adGroup struct {
	Name      string `json:"name"`
	Type      string `json:"type"`
	Members   int    `json:"members"`
	Providers int    `json:"providers"`
	V4        string `json:"v4,omitempty"`
	Status    string `json:"status"`
	Reason    string `json:"reason,omitempty"`
}

type adListener struct {
	Type   string `json:"type"`
	Port   int    `json:"port"`
	Listen string `json:"listen"`
	Status string `json:"status"`
	Reason string `json:"reason"`
}

type adUCI struct {
	Key  string `json:"key"`
	From string `json:"from"`
	To   string `json:"to"`
}

type adReportInvariants struct {
	RouterSelfProxy   string `json:"router_self_proxy"`
	RouterSelfProxyOK bool   `json:"router_self_proxy_ok"`
	RedirectDNS       string `json:"enable_redirect_dns"`
	RedirectDNSOK     bool   `json:"enable_redirect_dns_ok"`
	DnsmasqServers    int    `json:"dnsmasq_server_lines"`
	IPv6              bool   `json:"ipv6"`
}

type adReportHooks struct {
	Overwrite int    `json:"custom_overwrite_lines"`
	DNS       int    `json:"custom_dns_servers"`
	CustomDNS string `json:"enable_custom_dns"`
	Action    string `json:"action"`
}

type adReportGeneral struct {
	IPv6      bool   `json:"ipv6"`
	FindProc  string `json:"find_process_mode,omitempty"`
	SmartCore string `json:"smart_core"`
}

type adReportCounts struct {
	Relays      int `json:"relays,omitempty"`
	RuleSets    int `json:"rule_sets"`
	CustomRules int `json:"custom_rules"`
	Airports    int `json:"airports"`
}

type adReport struct {
	Rebuild       adBill             `json:"rebuild"`
	RelayTemplate string             `json:"relay_template,omitempty"`
	OK            bool               `json:"ok"`
	Subscriptions []adSub            `json:"subscriptions"`
	RuleSets      []adSet            `json:"rule_sets"`
	Rules         []adRule           `json:"rules"`
	Groups        []adGroup          `json:"groups"`
	Listeners     []adListener       `json:"listeners"`
	Invariants    adReportInvariants `json:"invariants"`
	Hooks         adReportHooks      `json:"hooks"`
	UCIDiff       []adUCI            `json:"uci_diff"`
	General       adReportGeneral    `json:"general"`
	Counts        adReportCounts     `json:"counts"`
	Signoff       []string           `json:"signoff"`
	Drops         []adDrop           `json:"drops"`
	Blockers      int                `json:"blockers"`
	Confirm       string             `json:"confirm"`
}

// adoptBusiness maps the source policy names the adoption recognises to v4
// rule targets ("|name=TARGET|" table; a string scan is smaller than a map).
const adoptBusiness = "|" + gProxies + "=PROXY|" + gCost + "=LOW_COST|" + gDirect1st + "=DIRECT_FIRST|" + gChina + "=CHINA|AI专用=AI|" +
	gAI + "=AI|高质量IP专用=HQ_IP|" + gHQ + "=HQ_IP|" + gStream + "=STREAM|" + gNetflix + "=NETFLIX|Youtube=YOUTUBE|" + gYouTube +
	"=YOUTUBE|DIRECT=DIRECT|REJECT=REJECT|REJECT-DROP=REJECT|"

func businessTarget(name string) string {
	if strings.ContainsAny(name, "|=") {
		return ""
	}
	if i := strings.Index(adoptBusiness, "|"+name+"="); i >= 0 {
		rest := adoptBusiness[i+len(name)+2:]
		return rest[:strings.IndexByte(rest, 124)]
	}
	return ""
}

// adoptBuiltin are rules v4 always emits itself (LAN and China segments),
// "|"-delimited.
const adoptBuiltin = "|IP-CIDR,10.0.0.0/8,DIRECT|IP-CIDR,172.16.0.0/12,DIRECT|IP-CIDR,192.168.0.0/16,DIRECT|IP-CIDR,127.0.0.0/8,DIRECT" +
	"|IP-CIDR,169.254.0.0/16,DIRECT|IP-CIDR,100.64.0.0/10,DIRECT|GEOSITE,cn,CHINA|GEOIP,CN,CHINA|"

// adoptBuiltinDirect: source rules whose DIRECT target the compiled config
// already covers (LAN segments and the China segment, whose group defaults
// to DIRECT); values lower-cased.
const adoptBuiltinDirect = "|GEOSITE,cn|GEOIP,cn|GEOIP,lan|GEOSITE,private|GEOIP,private|DOMAIN-SUFFIX,lan|DOMAIN-SUFFIX,local|"

// Typed intent fragments (compact code; decoded into the intent map once).
type adAirport struct {
	ID       string `json:"id"`
	Role     string `json:"role"`
	Priority int    `json:"priority"`
	Ref      string `json:"subscription_ref"`
	Label    string `json:"label"`
}

type adRuleSet struct {
	ID       string `json:"id"`
	Behavior string `json:"behavior"`
	Format   string `json:"format"`
	Ref      string `json:"url_ref,omitempty"`
	URL      string `json:"url,omitempty"` // v2.1.0: public sets stay inline
	Interval int    `json:"interval_s,omitempty"`
}

type adCustom struct {
	Type      string `json:"type"`
	Value     string `json:"value"`
	Target    string `json:"target"`
	NoResolve bool   `json:"no_resolve,omitempty"`
}

type adDocGeneral struct {
	Smart    string         `json:"smart_core,omitempty"`
	Media    map[string]any `json:"media_exits,omitempty"`
	Preset   string         `json:"network_preset,omitempty"`
	LightGBM bool           `json:"smart_lightgbm,omitempty"`
	IPv6     bool           `json:"ipv6"`
	FindProc string         `json:"find_process_mode,omitempty"`
	Landing  string         `json:"default_landing_pool,omitempty"`
	LowCost  string         `json:"low_cost_pool,omitempty"`
}

type adDoc struct {
	Exits     []map[string]any `json:"exit_groups,omitempty"`
	Fronts    []adFront        `json:"front_groups,omitempty"`
	Schema    int              `json:"schema_version"`
	Airports  []adAirport      `json:"airports"`
	RuleSets  []adRuleSet      `json:"rule_sets,omitempty"`
	Custom    []adCustom       `json:"custom_rules"`
	Nodes     []adSelfNode     `json:"self_nodes"`
	Pools     []adPool         `json:"self_pools"`
	General   adDocGeneral     `json:"general"`
	Sensitive map[string]any   `json:"sensitive"`
}

// Never infer a tunnel or a listener from an imported policy.
const adoptFixed = `{"tunnels":[],"personal_ref":null,"inbound":{"enabled":false,"lan_allow":[],"listeners":[]}}`

type adoptCtx struct {
	exits       map[string]string
	runningSets []string
	direct      map[string]bool
	routes      map[string]string
	builtin     map[string]string
	in          AdoptInput
	root        *policy.BoundedNode
	groups      map[string]*policy.BoundedNode
	order       []string
	selfPPs     map[string]bool // proxy providers with override.dialer-proxy
	rep         adReport
	creds       []intent.NewCred
	used        map[string]bool
	sh          *shState          // v1.6.0 PR V: adopted self-hosted nodes
	seeds       map[string]string // v1.6.0: airport id -> source provider name
}

func srcHash(s string) string {
	h := sha256.Sum256([]byte(s))
	return "#" + hex.EncodeToString(h[:4])
}

func (a *adoptCtx) drop(id, kind, sev, code string, n int) {
	a.rep.Drops = append(a.rep.Drops, adDrop{ID: id, Kind: kind, Severity: sev, Code: code, Count: n})
}

// Keep only the names of injected providers across the two parses.
func runningSetNames(data []byte) []string {
	if len(data) != 0 {
		root, _ := policy.ParseBoundedYAML(data, policy.MaxRuntimePolicyBytes, 0)
		if p := get(root, "rule-providers"); p != nil {
			return p.Keys()
		}
	}
	return nil
}

// Adopt maps an OpenClash configuration to a v5 intent plan.
func Adopt(in AdoptInput) Adoption {
	a := &adoptCtx{in: in, groups: map[string]*policy.BoundedNode{}, selfPPs: map[string]bool{}, used: map[string]bool{}}
	if !bytes.Equal(in.Config, in.Running) {
		a.runningSets = runningSetNames(in.Running)
	}
	a.direct, a.routes, a.builtin = map[string]bool{}, map[string]string{}, map[string]string{}
	root, err := policy.ParseBoundedYAML(in.Config, policy.MaxRuntimePolicyBytes, 0)
	if err != nil || root == nil || root.Kind != policy.YMap {
		return Adoption{Errors: vault.ValidationErrors{{Path: "config", Code: vault.CodeType}}}
	}
	a.root = root
	gs, _ := seqOrEmpty(get(root, "proxy-groups"))
	for _, g := range gs {
		if n := scalar(get(g, "name")); n != "" {
			if a.groups[n] != nil {
				a.drop("groups", "group", DropBlocker, "ambiguous_group", 1)
			}
			a.groups[n] = g
			a.order = append(a.order, n)
		}
	}
	d := adDoc{Schema: intent.SchemaVersion}
	d.Airports = a.subscriptions()
	var ids map[string]string
	d.RuleSets, ids = a.ruleSets()
	// An expanded subscription can supply ordinary inline nodes, but its URL
	// does not preserve a local relay's dialer, consumers or reject guards.
	px, _ := seqOrEmpty(get(root, "proxies"))
	relays, directNaive := 0, 0
	for _, node := range px {
		if scalar(get(node, "dialer-proxy")) != "" {
			relays++
		} else if scalar(get(node, "type")) == "naive" {
			directNaive++
		} else {
			name := scalar(get(node, "name"))
			if _, dup := a.direct[name]; dup || a.groups[name] != nil {
				a.drop("proxies", "group", DropBlocker, "ambiguous_group", 1)
			}
			a.direct[name] = scalar(get(node, "type")) == "direct"
		}
	}
	inline := relays + directNaive
	var findProc bool
	if inline > 0 {
		a.inlineAliases()
		a.inlineExits(&d)
	} else if a.sh == nil && !a.validEdges() {
		a.drop("groups", "group", DropBlocker, "invalid_graph", 1)
	}
	d.Custom, findProc = a.rules(ids, inline > 0)
	a.groupMap()
	a.listeners()
	ipv6 := in.UCI["ipv6_enable"] == "1" // v2.0.0: IPv6 kept as the router has it
	d.General.IPv6 = ipv6
	if findProc {
		d.General.FindProc, a.rep.General.FindProc = "strict", "strict"
	}
	airports := d.Airports
	// Missing dedicated pools are blocked. Import never grants an airport
	// fallback for AI or high-quality traffic.
	sens := func(pools []string) map[string]any {
		return map[string]any{"pools": pools, "fail_closed": true, "fallback": "REJECT"}
	}
	d.Nodes, d.Pools = []adSelfNode{}, []adPool{}
	sig := []string{}
	if a.selfHostedDoc(&d) {
		d.Sensitive = map[string]any{"ai": sens([]string{a.sh.sensPool}), "hq_ip": sens([]string{a.sh.sensPool})}
	} else {
		d.Sensitive = map[string]any{"ai": sens([]string{}), "hq_ip": sens([]string{})}
		appendMember(&sig, "sensitive_blocked")
	}
	if inline > 0 {
		ad, reason := a.inlineRelays(d, px)
		if reason == "" {
			d = ad
			sig = []string{"inline_relay_matched"}
			a.rep.Counts.Relays = relays
			a.rep.RelayTemplate = "共享前置，保留日常和低成本落地顺序，AI 和高质量 IP 拒绝优先，无可用落地时拒绝。按模板重建名称和探活计划"
			if relays == 0 {
				sig = []string{"naive_direct"}
				a.rep.RelayTemplate = ""
			}
		} else {
			hint := "内联中转无法自动保留前置、分流和拒绝策略。请保留原配置并备份，在独立配置中重建并核对后再切换"
			if reason == "naive_tls" {
				hint = "Naive 仅允许 HTTPS 或 QUIC，请核对 SNI 和 CA，禁止跳过证书验证"
			} else if reason == "naive_auth" {
				hint = "Naive 需要有效的用户名和密码"
			} else if reason == "naive_udp" {
				hint = "Naive 需要同时声明 UDP 和 UoT，并核对版本"
			} else if reason == "naive_dialer" {
				hint = "Naive 前置缺失或存在多层引用"
			} else if reason == "naive_field" {
				hint = "Naive 包含无法完整保留的字段"
			} else if reason == "inline_relay_endpoint" {
				hint = "节点参数或前置引用无法完整复现。请备份并核对传输方式、证书、地区与共享前置"
			} else if reason == "inline_smart_unsupported" {
				hint = "Smart 组的筛选、成员或回退策略无法等价还原，请手动配置"
			}
			a.rep.Drops = append(a.rep.Drops, adDrop{
				ID: "proxies", Kind: "relay", Severity: DropBlocker, Code: reason, Count: inline, Hint: hint,
			})
		}
	} else if a.hasSmart() {
		a.drop("groups", "group", DropBlocker, "inline_smart_unsupported", 1)
	}
	if len(airports) == 0 && (len(d.Nodes) == 0 || directNaive == 0) {
		code := "no_upstream"
		if len(px) > 0 {
			code = "inline_proxies_no_subscription" // nodes expanded inline, no subscription entry to adopt
		}
		a.drop("airports", "subscription", DropBlocker, code, 0)
	}
	a.finalizeRules(&d, &sig, inline)
	r := &a.rep
	if r.Drops == nil {
		r.Drops = []adDrop{}
	}
	u, h := in.UCI, in.Hooks
	r.Invariants.RouterSelfProxy, r.Invariants.RedirectDNS = u["router_self_proxy"], u["enable_redirect_dns"]
	r.Invariants.RouterSelfProxyOK, r.Invariants.RedirectDNSOK = u["router_self_proxy"] == "0", u["enable_redirect_dns"] == "2"
	r.Invariants.DnsmasqServers, r.Invariants.IPv6 = h.DnsmasqServers, ipv6
	if !r.Invariants.RouterSelfProxyOK {
		appendMember(&sig, "router_self_proxy_kept") // never written by the cutover
	}
	r.Hooks.Overwrite, r.Hooks.DNS, r.Hooks.CustomDNS, r.Hooks.Action = h.OverwriteLines, h.DNSServers, u["enable_custom_dns"], "disable_after_backup"
	if h.OverwriteLines > 0 {
		appendMember(&sig, "custom_overwrite_disabled")
	}
	if h.DNSServers > 0 || u["enable_custom_dns"] == "1" {
		appendMember(&sig, "custom_dns_disabled")
	}
	for _, kv := range UCIManaged() {
		want := kv[1]
		switch kv[0] {
		case "ipv6_enable", "ipv6_dns":
			want = map[bool]string{true: "1", false: "0"}[ipv6]
		case "enable_respect_rules":
			want = "0"
		}
		if cur, ok := u[kv[0]]; !ok || cur != want {
			r.UCIDiff = append(r.UCIDiff, adUCI{kv[0], u[kv[0]], want})
		}
	}
	r.OK, r.General.IPv6, r.General.SmartCore = true, ipv6, orDefault(d.General.Smart, "keep")
	r.Counts.RuleSets, r.Counts.CustomRules, r.Counts.Airports = len(d.RuleSets), len(d.Custom), len(airports)
	sort.Strings(sig)
	r.Signoff = sig
	for _, d := range r.Drops {
		if d.Severity == DropBlocker {
			r.Blockers++
		}
	}
	db, _ := json.Marshal(d)
	doc := decodeObj(db)
	if doc == nil {
		return Adoption{Errors: vault.ValidationErrors{{Path: "config", Code: vault.CodeType}}}
	}
	for k, v := range decodeObj([]byte(adoptFixed)) {
		doc[k] = v
	}
	doc["business"] = map[string]any{"preset": "balanced", "rules": []any{}}
	routes := map[string]any{}
	for id, target := range a.routes {
		routes[id] = target
	}
	doc["service_routes"] = routes
	a.reviewBill(doc)
	r.redact()
	// Bind hidden inputs and the selected disposition as well as the
	// bounded report. Two identically masked sources are not interchangeable.
	digestState := sha256.New()
	for _, raw := range [][]byte{in.Config, in.Running, db} {
		digest := sha256.Sum256(raw)
		digestState.Write(digest[:])
	}
	if pp := get(root, "proxy-providers"); pp != nil {
		for _, p := range pp.Keys() {
			if data, ok := in.ProviderFiles[p]; ok {
				digestState.Write([]byte(p))
				digest := sha256.Sum256(data)
				digestState.Write(digest[:])
			}
		}
	}
	enc := json.NewEncoder(digestState)
	_ = enc.Encode(a.creds)
	_ = enc.Encode(in.UCI)
	_ = enc.Encode(r)
	r.Confirm = hex.EncodeToString(digestState.Sum(nil)[:6])
	b, _ := json.Marshal(r)
	if len(b) > 47<<10 {
		// Keep every disposition, risk and sign-off even when the
		// optional sample would overflow the RPC response budget.
		r.Rules, r.Groups, r.RuleSets = nil, nil, nil
		b, _ = json.Marshal(r)
	}
	var rep map[string]any
	_ = json.Unmarshal(b, &rep)
	return Adoption{Doc: doc, Creds: a.creds, Report: rep, Seeds: a.seeds}
}

// decodeObj decodes a JSON object the way intent.DecodeJSON does (numbers
// as json.Number, the form intent.Validate reads).
func decodeObj(b []byte) map[string]any {
	v, _ := intent.DecodeJSON(b)
	m, _ := v.(map[string]any)
	return m
}

// subscriptions: http proxy providers without a dialer-proxy override become
// airports (URL into the vault); self-hosted providers are a blocker.
func (a *adoptCtx) subscriptions() []adAirport {
	airports := []adAirport{}
	pp := get(a.root, "proxy-providers")
	if pp == nil || pp.Kind != policy.YMap {
		return a.subscriptionEntry(airports)
	}
	first := a.firstProvider()
	names := []string{}
	for _, n := range pp.Keys() {
		if n == first {
			names = append([]string{n}, names...)
		} else {
			appendMember(&names, n)
		}
	}
	for _, name := range names {
		p := get(pp, name)
		url := scalar(get(p, "url"))
		row := adSub{Name: name, Src: srcHash(url), Status: "drop"}
		switch {
		case scalar(get(get(p, "override"), "dialer-proxy")) != "":
			a.selfPPs[name] = true // groups over it are superseded by the v4 pools
			if !a.selfHosted(name, p, &row) {
				a.drop("provider:"+name, "self_hosted_provider", DropBlocker, row.Reason, 1)
			}
		case !strings.HasPrefix(url, "https://") || len(airports) >= intent.MaxAirports:
			row.Reason = "unsupported_url"
			a.drop("provider:"+name, "subscription", DropSignoff, row.Reason, 1)
		default:
			prio := len(airports) + 1
			id, label := a.subscriptionName(name, prio)
			role := "fallback"
			if prio == 1 {
				role = "standard"
			}
			a.addURL(id+"_url", url)
			airports = append(airports, adAirport{id, role, prio, id + "_url", label})
			if a.seeds == nil {
				a.seeds = map[string]string{}
			}
			a.seeds[id] = name
			row.Status, row.ID, row.Role, row.Priority, row.Filter = "carry", id, role, prio, scalar(get(p, "filter")) != ""
		}
		a.rep.Subscriptions = append(a.rep.Subscriptions, row)
	}
	if len(airports) == 0 {
		return a.subscriptionEntry(airports)
	}
	return airports
}

// subscriptionEntry (v2.0.0): a config without an http proxy provider (the
// OpenClash subscription download expands the nodes inline) adopts the
// OpenClash subscription entry whose name is the config file name.
func (a *adoptCtx) subscriptionEntry(airports []adAirport) []adAirport {
	name := strings.TrimSuffix(strings.TrimSuffix(path.Base(a.in.UCI["config_path"]), ".yaml"), ".yml")
	url := a.in.Subscriptions[name]
	if name == "" || name == "." || !strings.HasPrefix(url, "https://") || strings.ContainsAny(url, " \t\r\n|") {
		return airports
	}
	id, label := a.subscriptionName(name, 1)
	a.addURL(id+"_url", url)
	a.rep.Subscriptions = append(a.rep.Subscriptions, adSub{Name: name, Src: srcHash(url), Status: "carry", Reason: "subscription_entry", ID: id, Role: "standard", Priority: 1})
	return append(airports, adAirport{id, "standard", 1, id + "_url", label})
}

// Prefer the primary upstream edge over declaration or regional group order.
func (a *adoptCtx) firstProvider() string {
	if root := a.members(a.inlineRoot()); len(root) == 2 {
		if upstream := a.members(root[1]); len(upstream) == 2 {
			if use, _ := strList(get(a.groups[upstream[0]], "use")); len(use) == 1 {
				return use[0]
			}
		}
	}
	for _, n := range a.order {
		g := a.groups[n]
		if use, _ := strList(get(g, "use")); len(use) == 1 && scalar(get(g, "filter")) != "" {
			return use[0]
		}
	}
	return ""
}

// ruleSets: every rule provider referenced by a RULE-SET rule is carried as
// a v4 rule set (URL into the vault); unreferenced ones are reported unused,
// runtime-injected ones are not adopted.
func (a *adoptCtx) ruleSets() ([]adRuleSet, map[string]string) {
	refd := map[string]bool{}
	if get(a.root, "rule-providers") != nil {
		rules, _ := strList(get(a.root, "rules"))
		for _, r := range rules {
			if name, _, ok := ruleSetRef(r); ok {
				refd[strings.TrimSpace(name)] = true
			}
		}
	}
	ids := map[string]string{}
	var sets []adRuleSet
	shared := map[adRuleSet]string{}
	if rp := get(a.root, "rule-providers"); rp != nil && rp.Kind == policy.YMap {
		for _, name := range rp.Keys() {
			p := get(rp, name)
			url := scalar(get(p, "url"))
			row := adSet{Name: name, Behavior: scalar(get(p, "behavior")), Format: scalar(get(p, "format")), Type: scalar(get(p, "type")),
				Interval: atoiOr(scalar(get(p, "interval")), 0), Src: srcHash(url)}
			if row.Format == "" {
				row.Format = "yaml"
			}
			switch {
			case !refd[name]:
				row.Status = "unused"
			case row.Type != "http" || !strings.HasPrefix(url, "https://") || !slices.Contains(intent.RuleSetBehaviors, row.Behavior) || !slices.Contains(intent.RuleSetFormats, row.Format):
				row.Status = "drop"
				a.drop("rule_set:"+name, "rule_set", DropSignoff, "unsupported_provider", 1)
			default:
				a.builtin[name] = adoptProvider(row, url)
				if id := a.builtin[name]; id == "cn" || id == "private" || id == "category-ads-all" || id != "" && intent.KnownService(id) {
					row.Builtin = id
				}
				s := adRuleSet{Behavior: row.Behavior, Format: row.Format, URL: url, Interval: row.Interval}
				if id := shared[s]; id != "" {
					row.Status, row.ID, ids[name] = "duplicate", id, id
					a.rep.Rebuild.Removed++
					break
				}
				id := a.ruleSetID(name)
				shared[s] = id
				s.ID = id
				if !intent.PublicRuleSetURL(url) { // v2.1.0: only private / tokenized sets go to the vault
					s.URL, s.Ref = "", "rs_"+id
					a.addURL(s.Ref, url)
				}
				if row.Interval < 3600 || row.Interval > 604800 {
					s.Interval = 0
				}
				sets = append(sets, s)
				ids[name] = id
				row.Status, row.ID = "carry", id
			}
			a.rep.RuleSets = append(a.rep.RuleSets, row)
		}
	}
	have := get(a.root, "rule-providers")
	for _, n := range a.runningSets {
		if get(have, n) == nil {
			a.rep.RuleSets = append(a.rep.RuleSets, adSet{Name: n, Status: "injected"})
		}
	}
	return sets, ids
}

// Walk every source rule, but never build a second unbounded intent or a
// row-by-row JSON copy of a ten-thousand-entry expanded subscription.
func (a *adoptCtx) rules(ids map[string]string, inline bool) ([]adCustom, bool) {
	rules, ok := strList(get(a.root, "rules"))
	if !ok && get(a.root, "rules") != nil {
		a.drop("rules", "rule", DropBlocker, "malformed", 1)
	}
	bill := &a.rep.Rebuild
	bill.Source = len(rules)
	custom := []adCustom{}
	seen := map[string]bool{}
	type resolved struct {
		target      string
		approximate bool
	}
	targets := map[string]resolved{}
	findProc := false
	limit, overflow := 64, -1
	if inline {
		limit = intent.MaxRules
	}
	for i, r := range rules {
		kind, tail, _ := strings.Cut(r, ",")
		val, tail, has := strings.Cut(tail, ",")
		name, flags, _ := strings.Cut(tail, ",")
		kind, val, name = strings.TrimSpace(kind), strings.TrimSpace(val), strings.TrimSpace(name)
		var tmp adRule
		row := &tmp
		if i < limit {
			a.rep.Rules = append(a.rep.Rules, adRule{})
			row = &a.rep.Rules[len(a.rep.Rules)-1]
		}
		row.Pos, row.Type, row.Status = i+1, kind, "drop"
		if inline && (i == 0 && r == quicReject || i == 1 && r == innerDownload) {
			row.Target = r[strings.LastIndexByte(r, ',')+1:]
			row.V4, row.Status = row.Target, "builtin"
			bill.Absorbed++
			continue
		}
		if kind == "MATCH" && val != "" && !has && i == len(rules)-1 {
			row.Target, row.Status = val, "builtin"
			if !inline {
				row.V4, _ = a.mapTarget(val)
				// A default guarded exit cannot be represented by the
				// standard catch-all. Never downgrade it to a public exit.
				switch row.V4 {
				case "REJECT", "AI", "HQ_IP":
					a.drop("rules", "rule", DropBlocker, "unmapped_target", 1)
					continue
				case "PROXY":
				default:
					bill.Changed++
				}
			}
			bill.Absorbed++
			continue
		}
		if !inline && seen[r] {
			bill.Duplicates++
			row.Status = "duplicate"
			continue
		}
		seen[r] = true
		if i < limit {
			row.Match = valueClass(kind, val)
		}
		row.Target = name
		row.NoResolve = strings.TrimSpace(flags) == "no-resolve"
		route, found := targets[name]
		if !found {
			route.target, route.approximate = a.mapTarget(name)
			targets[name] = route
		}
		tgt := route.target
		switch {
		case !has || val == "" || flags != "" && !row.NoResolve:
			row.Reason = "malformed"
		case kind == "RULE-SET" && ids[val] == "":
			row.Reason = "rule_set_dropped"
		case tgt == "":
			row.Reason = "unmapped_target"
		case !slices.Contains(intent.RuleTypes, kind):
			row.Reason = "unsupported_type"
		case !strings.Contains(val, "|") && (strings.Contains(adoptBuiltin, "|"+kind+","+val+","+tgt+"|") || tgt == "DIRECT" && strings.Contains(adoptBuiltinDirect, "|"+kind+","+strings.ToLower(val)+"|")):
			row.Status, row.V4 = "builtin", tgt
			// Only the literal private ranges with no-resolve have
			// identical DNS semantics. Category sources, exit aliases
			// and resolving variants need an explicit review.
			if kind != "IP-CIDR" || !row.NoResolve || route.approximate {
				bill.Changed++
			}
			bill.Absorbed++
		default:
			row.V4, row.Status = tgt, "carry"
			if route.approximate {
				row.Status = "approx"
			}
			if a.serviceRule(kind, val, row, inline) {
				continue
			}
			if kind == "RULE-SET" {
				val = ids[val]
			}
			findProc = findProc || kind == "PROCESS-NAME"
			bill.Expanded++
			if bill.Expanded <= intent.MaxRules {
				bill.positions = append(bill.positions, i+1)
				custom = append(custom, adCustom{kind, val, row.V4, row.NoResolve && (kind == "RULE-SET" || kind == "IP-CIDR" || kind == "IP-CIDR6" || kind == "GEOIP")})
			}
		}
		if row.Reason != "" {
			bill.Dropped++
			if bill.Dropped <= 12 {
				a.drop("rule:"+strconv.Itoa(i+1), "rule", DropSignoff, row.Reason, 1)
			} else if bill.Dropped == 13 {
				overflow = len(a.rep.Drops)
				a.drop("rules", "rule", DropSignoff, "more_rules", 1)
			} else {
				a.rep.Drops[overflow].Count++
			}
		}
	}
	return custom, findProc
}

// mapTarget maps a source policy name to a v4 custom rule target.
func (a *adoptCtx) mapTarget(name string) (string, bool) {
	if name == "" {
		return "", false
	}
	if id := a.exits[name]; id != "" {
		return "exit:" + id, false
	}
	if a.direct[name] && a.groups[name] == nil {
		return "DIRECT", false
	}
	if scalar(get(a.groups[name], "fail_closed")) == "true" && businessTarget(name) == "" {
		return "REJECT", true
	}
	if t := businessTarget(name); t != "" {
		return t, name == "REJECT-DROP"
	}
	if t := a.defaultMember(name, 0); t != "" {
		return t, true
	}
	if strings.HasPrefix(name, "流媒体-") {
		return "STREAM", true
	}
	if a.groups[name] == nil || (a.reachesSelf(name, map[string]bool{}) && (a.sh == nil || a.selfBlocked())) {
		return "", false
	}
	return a.groupMeaning(name), true
}

// groupMeaning classifies a source group used as a rule target: a business
// keyword in its name, else the default member of a select group (DIRECT /
// REJECT, or a group defaulting to one), else a 直连 / 拦截 name, else PROXY.
func (a *adoptCtx) groupMeaning(name string) string {
	low := strings.ToLower(name)
	switch {
	case strings.Contains(low, "奈飞") || strings.Contains(low, "netflix"):
		return "NETFLIX"
	case strings.Contains(low, "油管") || strings.Contains(low, "youtube"):
		return "YOUTUBE"
	case strings.Contains(low, "流媒体") || strings.Contains(low, "stream"):
		return "STREAM"
	case strings.Contains(low, "openai") || strings.Contains(low, "chatgpt") || strings.Contains(low, "人工智能"):
		return "AI"
	}
	switch {
	case strings.Contains(name, "直连") || strings.Contains(low, "direct"):
		return "DIRECT"
	case strings.Contains(name, "拦截") || strings.Contains(name, "广告") || strings.Contains(low, "reject") || strings.Contains(low, "adblock"):
		return "REJECT"
	}
	return "PROXY"
}

// defaultMember follows the first member of a select group (bounded depth) and
// returns DIRECT / REJECT when that is where it lands.
func (a *adoptCtx) defaultMember(name string, depth int) string {
	g := a.groups[name]
	if g == nil || depth > 16 || scalar(get(g, "type")) != "select" && scalar(get(g, "type")) != "fallback" {
		return ""
	}
	px, _ := strList(get(g, "proxies"))
	if len(px) == 0 {
		return ""
	}
	if scalar(get(g, "type")) == "fallback" && px[0] != "REJECT" && px[0] != "REJECT-DROP" {
		return ""
	}
	if a.direct[px[0]] {
		return "DIRECT"
	}
	switch px[0] {
	case "DIRECT":
		return "DIRECT"
	case "REJECT", "REJECT-DROP":
		return "REJECT"
	}
	return a.defaultMember(px[0], depth+1)
}

// reachesSelf reports a group that (transitively) uses a self-hosted provider.
func (a *adoptCtx) reachesSelf(name string, seen map[string]bool) bool {
	g := a.groups[name]
	if g == nil || len(a.selfPPs) == 0 || seen[name] {
		return false
	}
	seen[name] = true
	use, _ := strList(get(g, "use"))
	for _, u := range use {
		if a.selfPPs[u] {
			return true
		}
	}
	px, _ := strList(get(g, "proxies"))
	for _, p := range px {
		if a.reachesSelf(p, seen) {
			return true
		}
	}
	return false
}

// groupMap reports every source group and its v4 counterpart.
func (a *adoptCtx) groupMap() {
	nd := 0
	for _, n := range a.order {
		g := a.groups[n]
		use, _ := strList(get(g, "use"))
		px, _ := strList(get(g, "proxies"))
		row := adGroup{Name: n, Type: scalar(get(g, "type")), Members: len(px), Providers: len(use), Status: "approx"}
		switch t := businessTarget(n); {
		case t != "" && t != "DIRECT" && t != "REJECT":
			row.V4, row.Status = targetGroup(t), "carry"
		case strings.HasPrefix(n, "流媒体-"):
			row.V4 = gStream
		case n == gNoMatch:
			row.V4, row.Status = gNoMatch, "carry"
		case a.reachesSelf(n, map[string]bool{}) && a.sh != nil && len(a.sh.nodes) > 0 && !a.selfBlocked():
			row.V4 = poolGroupPrefix + a.sh.daily
		case a.reachesSelf(n, map[string]bool{}):
			row.Status, row.Reason = "drop", "self_hosted_nodes"
			nd++
		case len(use) > 0 || regionOf(n) != "":
			row.V4 = "region"
		case strings.HasPrefix(n, "前置"):
			row.V4 = gStd + " / " + gLow
		default:
			row.V4 = gGlobal
		}
		a.rep.Groups = append(a.rep.Groups, row)
	}
	if nd > 0 {
		a.drop("groups", "group", DropSignoff, "self_hosted_groups", nd)
	}
}

func regionOf(name string) string {
	for _, r := range regionTable {
		if strings.HasPrefix(name, r.code+"-") || strings.Contains(name, regionZH(r.code)) || codeWord(name, r.code) {
			return r.code
		}
	}
	return ""
}

// codeWord: the region code as a separate upper-case token ("US 01", "[HK] x").
func codeWord(name, code string) bool {
	for i := strings.Index(name, code); i >= 0; {
		end := i + len(code)
		before := i == 0 || !isAlnum(name[i-1])
		after := end == len(name) || !isAlnum(name[end])
		if before && after {
			return true
		}
		j := strings.Index(name[end:], code)
		if j < 0 {
			break
		}
		i = end + j
	}
	return false
}

func isAlnum(c byte) bool {
	return c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9'
}

func regionZH(code string) string {
	const t = "HK香港|TW台湾|JP日本|SG新加坡|US美国|KR韩国|GB英国|DE德国"
	for _, e := range strings.Split(t, "|") {
		if strings.HasPrefix(e, code) {
			return e[2:]
		}
	}
	return "\x00"
}

// listeners: inbound listeners are re-created in the console after cutover.
func (a *adoptCtx) listeners() {
	items, _ := seqOrEmpty(get(a.root, "listeners"))
	for _, l := range items {
		cls := "specific"
		if s := scalar(get(l, "listen")); s == "0.0.0.0" || s == "::" || s == "" {
			cls = "any"
		}
		a.rep.Listeners = append(a.rep.Listeners, adListener{scalar(get(l, "type")), atoiOr(scalar(get(l, "port")), 0), cls, "drop", "recreate_after_cutover"})
	}
	if len(items) > 0 {
		a.drop("listeners", "listener", DropSignoff, "recreate_after_cutover", len(items))
	}
}

// valueClass is the redacted form of a rule value.
func valueClass(typ, v string) string {
	switch typ {
	case "DOMAIN", "DOMAIN-SUFFIX", "DOMAIN-KEYWORD":
		return "domain(len " + strconv.Itoa(len(v)) + ")"
	case "IP-CIDR", "IP-CIDR6", "SRC-IP-CIDR":
		p, err := netip.ParsePrefix(v)
		if err != nil {
			return "cidr/?"
		}
		a := p.Addr()
		if a.IsPrivate() || a.IsLoopback() || a.IsLinkLocalUnicast() || cgnat.Contains(a) {
			return "private cidr/" + strconv.Itoa(p.Bits())
		}
		return "cidr/" + strconv.Itoa(p.Bits())
	}
	return "value(len " + strconv.Itoa(len(v)) + ")"
}

var cgnat = netip.MustParsePrefix("100.64.0.0/10")

func uniqueAdoptID(name, fallback string, used map[string]bool, max int) string {
	var b strings.Builder
	us := false
	for _, r := range strings.ToLower(name) {
		ok := r >= 'a' && r <= 'z' || r >= '0' && r <= '9'
		if ok {
			b.WriteRune(r)
		} else if !us {
			b.WriteByte('_')
		}
		us = !ok
	}
	id := strings.Trim(b.String(), "_")
	if id == "" || id[0] < 'a' || id[0] > 'z' {
		id = fallback + "_" + id
	}
	if len(id) > max {
		id = strings.TrimRight(id[:max], "_")
	}
	base := id
	for n := 2; used[id]; n++ {
		s := strconv.Itoa(n)
		id = base[:min(len(base), max-len(s))] + s
	}
	used[id] = true
	return id
}

func truncLabel(s string) string {
	r := []rune(s)
	if len(r) > 32 {
		r = r[:32]
	}
	return string(r)
}

func atoiOr(s string, d int) int {
	if n, err := strconv.Atoi(strings.TrimSpace(s)); err == nil {
		return n
	}
	return d
}

// FallbackProbe describes the automatic chain to check, never a change of
// selection. The relay template can share a pool between several parents.
type FallbackProbe struct {
	Global, Backup, Front string
	Order, Root, Via      []string
	Pools                 []FallbackPool
}

type FallbackPool struct {
	Parent, Name, Strategy string
	Order, Members         []string
}

func AdoptFallback(doc map[string]any, nodes map[string]int) *FallbackProbe {
	airports := listField(doc, "airports")
	if len(nodes) < 2 || len(nodes) != len(airports) {
		return nil
	}
	f := &FallbackProbe{Global: gGlobal, Order: make([]string, len(airports)), Root: []string{gGlobal}}
	for i, a := range airports {
		id := strField(asMap(a), "id")
		n, ok := nodes[providerPrefix+id]
		if !ok || i == 0 && n != 0 {
			return nil
		}
		f.Order[i] = subGroupPrefix + id
		if n > 0 && f.Backup == "" {
			f.Backup = f.Order[i]
		}
	}
	if f.Backup == "" {
		return nil
	}
	if strField(mapField(doc, "general"), "default_landing_pool") == "" {
		return f
	}
	// The imported relay template uses one shared standard front. A
	// direct node, custom dialer or different member order is not evidence
	// of a cold global fallback, even if the first subscription is empty.
	p := newPlan(doc)
	if len(p.subs) != 2 || p.subs[0].role != "standard" || p.subs[1].role != "low_cost" {
		return nil
	}
	return p.build().relayFallback(f)
}

func (m *model) relayFallback(f *FallbackProbe) *FallbackProbe {
	f.Via = m.selectEdges(gStd)
	if !sameList(m.selectEdges(gGlobal), f.Order) || !sameList(f.Via, []string{f.Order[0], gGlobal}) {
		return nil
	}
	f.Front = gStd
	// Only a complete four-parent template can warm the pools. Retain the
	// ordinary upstream check when only the default path is eligible.
	parents := [...]string{gProxies, gCost, gAI, gHQ}
	pools := make([]FallbackPool, len(parents))
	for i, parent := range parents {
		j, ok := m.gidx[parent]
		if !ok || m.groups[j].typ != "fallback" {
			break
		}
		order := m.groups[j].proxies
		if len(order) != 2 || i == 0 && order[1] != gGlobal || i == 1 && order[1] != gProxies || i >= 2 && order[0] != "REJECT" {
			break
		}
		name := order[0]
		if i >= 2 {
			name = order[1]
		}
		pool, ok := m.gidx[name]
		if !ok || !m.standardPool(pool) {
			break
		}
		g := &m.groups[pool]
		pools[i] = FallbackPool{parent, name, g.typ, order, g.proxies}
		f.Pools = pools[:i+1]
	}
	if len(f.Pools) == 0 {
		return nil
	}
	f.Root = f.Pools[0].Order
	return f
}

func (m *model) standardPool(i int) bool {
	g := &m.groups[i]
	if len(g.proxies) == 0 || (g.typ != "url-test" && g.typ != "fallback") {
		return false
	}
	for _, member := range g.proxies {
		if j, ok := m.pidx[member]; !ok || m.proxies[j].dialer != gStd {
			return false
		}
	}
	return true
}

func (a *adoptCtx) addURL(ref, url string) {
	a.creds = append(a.creds, intent.NewCred{Ref: ref, Cred: vault.Cred{Type: vault.TypeURL, Value: url}})
}
