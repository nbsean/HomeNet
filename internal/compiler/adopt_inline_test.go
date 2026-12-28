// SPDX-License-Identifier: GPL-3.0-or-later
package compiler

import (
	"os"
	"strings"
	"testing"
)

func inlineExample() string {
	const template = `proxy-providers:
  b: {type: http, url: https://secondary.example/sub, proxy: DIRECT, exclude-filter: "(?i)Self-(Direct|Relay)-"}
  a: {type: http, url: https://primary.example/sub, proxy: DIRECT, exclude-filter: "(?i)Self-(Direct|Relay)-"}
proxies:
VMESS  - {name: US-5, type: vless, network: xhttp, server: 192.0.2.5, port: 443, uuid: 11111111-2222-4333-8444-555555555555, tls: true, udp: true, servername: private.example, client-fingerprint: chrome, fingerprint: "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", xhttp-opts: {host: private.example, path: /demo}, dialer-proxy: common}
proxy-groups:
  - {name: front-a, type: url-test, use: [a], tolerance: 100, uselightgbm: true}
  - {name: front-b, type: url-test, use: [b], tolerance: 100, uselightgbm: true}
  - {name: 🌐 全局FALLBACK, type: fallback, proxies: [front-a, front-b]}
  - {name: common, type: fallback, proxies: [front-a, 🌐 全局FALLBACK]}
  - {name: 💰 低成本前置, type: fallback, proxies: [front-b, common]}
  - {name: five, type: url-test, proxies: [HK-1, HK-2, HK-3, HK-4, US-5], tolerance: 100, uselightgbm: true}
  - {name: single, type: url-test, proxies: [HK-4], tolerance: 100, uselightgbm: true}
  - {name: pair, type: fallback, proxies: [HK-2, HK-3]}
  - {name: 🤖 AI专用, type: fallback, proxies: [REJECT, pair]}
  - {name: 💎 高质量IP专用, type: fallback, proxies: [REJECT, pair]}
  - {name: Proxies, type: fallback, proxies: [five, 🌐 全局FALLBACK]}
  - {name: 成本优化, type: fallback, proxies: [single, Proxies]}
rules:
  - DOMAIN,voice.example,成本优化
  - DOMAIN,brain.example,🤖 AI专用
  - DOMAIN,pay.example,💎 高质量IP专用
  - MATCH,Proxies
`
	var nodes strings.Builder
	for _, i := range []string{"1", "2", "3", "4"} {
		nodes.WriteString(strings.ReplaceAll("  - {name: HK-#, type: vmess, network: http, server: 192.0.2.#, port: 80, uuid: 11111111-2222-4333-8444-555555555555, alterId: 0, cipher: auto, udp: true, http-opts: {method: GET, path: [/one]}, dialer-proxy: common}\n", "#", i))
	}
	return strings.Replace(template, "VMESS", nodes.String(), 1)
}

func TestInlineRelayTemplate(t *testing.T) {
	cfg := inlineExample()
	ad := adoptGeneric(t, cfg, genericUCI(), nil)
	if ad.Report["blockers"] != float64(0) || len(ad.Creds) != 7 || len(listField(ad.Doc, "self_nodes")) != 5 {
		t.Fatalf("refused %v", ad.Report["drops"])
	}
	out := compileAdopted(t, ad)
	for _, k := range []string{"xhttp-opts:", "aaaaaaa", "client-fingerprint:", "dialer-proxy:", "tolerance: 100"} {
		if !strings.Contains(out, k) {
			t.Fatal("missing transport or policy")
		}
	}
	for _, token := range []string{"192.0.2.", "/demo", "555555555555", "private.example", "aaaaaaa", "/one"} {
		if strings.Contains(mustJSON(t, ad.Report), token) {
			t.Fatal("leaked")
		}
	}
	m := newPlan(ad.Doc).build()
	if len(m.proxies) != 5 {
		t.Fatal("nodes lost")
	}
	for _, node := range m.proxies {
		if node.dialer != gStd {
			t.Fatal("shared front lost")
		}
	}
	cold := AdoptFallback(ad.Doc, map[string]int{"sub_a": 0, "sub_b": 3})
	if cold == nil || cold.Backup != subGroupPrefix+"b" || cold.Front != gStd || len(cold.Pools) != 4 ||
		cold.Pools[0].Strategy != "url-test" || cold.Pools[2].Name != cold.Pools[3].Name ||
		!sameList(cold.Root, []string{poolGroupPrefix + "land", gGlobal}) ||
		!sameList(cold.Pools[0].Members, m.groups[m.gidx[poolGroupPrefix+"land"]].proxies) {
		t.Fatal("missing or misrouted relay recovery probe")
	}
	for name, members := range map[string][]string{gStd: {subGroupPrefix + "a", gGlobal}, gLow: {subGroupPrefix + "b", gStd}, gAI: {"REJECT", poolGroupPrefix + "land_ai"}, gHQ: {"REJECT", poolGroupPrefix + "land_ai"}, gProxies: {poolGroupPrefix + "land", gGlobal}, gCost: {poolGroupPrefix + "land_low", gProxies}, poolGroupPrefix + "land_low": {m.proxies[3].name}, poolGroupPrefix + "land_ai": {m.proxies[1].name, m.proxies[2].name}} {
		if !sameList(m.groups[m.gidx[name]].proxies, members) {
			t.Errorf("wrong order %s", name)
		}
	}
	for _, v := range [][2]string{{"/demo", "/new"}, {"[HK-2, HK-3]", "[HK-3, HK-2]"}, {"192.0.2.1", "192.0.2.31"}, {"aaaaaaa", "bbbbbbb"}, {"HK-4]", "HK-3]"}} {
		alt := adoptGeneric(t, strings.Replace(cfg, v[0], v[1], 1), genericUCI(), nil)
		if alt.Report["blockers"] != float64(0) || alt.Report["confirm"] == ad.Report["confirm"] {
			t.Fatal("stale confirmation", v[0])
		}
	}
}

func TestInlineRelayFailClosed(t *testing.T) {
	cfg := inlineExample()
	for _, v := range [][2]string{
		{"[REJECT, pair]", "[pair, REJECT]"}, {"[REJECT, pair]", "[REJECT, Proxies]"}, {"[front-a, 🌐 全局FALLBACK]", "[front-a, DIRECT]"}, {"[front-a, front-b]", "[front-b, front-a]"}, {"[front-b, common]", "[front-a, common]"}, {"[single, Proxies]", "[single, DIRECT]"}, {"[HK-2, HK-3]", "[HK-2, DIRECT]"}, {"[HK-2, HK-3]", "[HK-2, HK-2]"}, {"use: [b]", "use: [a]"}, {"[HK-4]", "[missing]"}, {"[HK-4]", "[HK-4], filter: other"},
		{"path: [/one]", "path: [/one, /two]"}, {"path: [/one]", "path: [/one], headers: {Extra: [hidden]}"}, {"path: [/one]", "path: [/one], headers: {Host: [a.example,b.example]}"}, {"path: /demo", "path: /demo, mode: packet-up"}, {"tls: true", "tls: true, skip-cert-verify: true"}, {"dialer-proxy: common", "dialer-proxy: DIRECT"}, {"pay.example,💎 高质量IP专用", "pay.example,HK-2"},
	} {
		ad := adoptGeneric(t, strings.Replace(cfg, v[0], v[1], 1), genericUCI(), nil)
		if ad.Report["blockers"] == float64(0) || len(listField(ad.Doc, "self_nodes")) > 0 || len(ad.Creds) != 2 {
			t.Fatal("unsafe partial import", v)
		}
	}
}

func TestInlineRelayAllGroups(t *testing.T) {
	const other = `  - {name: 🛡️ 自建直连, type: fallback, proxies: [REJECT]}
  - {name: 🛡️ 自建中转, type: fallback, proxies: [HK-1, HK-2, HK-3, HK-4, US-5, REJECT]}
  - {name: 直连优先, type: select, proxies: [DIRECT, Proxies]}
  - {name: Netflix, type: select, proxies: [Proxies, 成本优化]}
  - {name: YouTube, type: select, proxies: [Proxies, 成本优化]}
  - {name: 海外流媒体, type: select, proxies: [Proxies, 成本优化]}
  - {name: 中国, type: select, proxies: [DIRECT, Proxies]}
  - {name: NO-MATCH, type: select, proxies: [Proxies, DIRECT]}
  - {name: ⬇️ 下载回退, type: fallback, proxies: [Proxies, DIRECT]}
rules:
  - AND,((NETWORK,UDP),(DST-PORT,443)),REJECT
  - IN-TYPE,INNER,⬇️ 下载回退`
	cfg := strings.Replace(inlineExample(), "rules:", other, 1)
	ad := adoptGeneric(t, cfg, genericUCI(), nil)
	if ad.Report["blockers"] != float64(0) || len(listField(ad.Report, "drops")) > 0 {
		t.Fatalf("refused %v", ad.Report["drops"])
	}
	compileAdopted(t, ad)
	for _, pair := range [][2]string{{"INNER", "OTHER"}, {"[Proxies, DIRECT]}\nrules:", "[DIRECT, Proxies]}\nrules:"}, {"voice.example,成本优化", "voice.example,⬇️ 下载回退"}, {"brain.example,🤖 AI专用", "brain.example,unknown"}, {"common", "DIRECT"}, {"MATCH,Proxies", "MATCH,Proxies\n  - DOMAIN,extra.example,Proxies"}} {
		a := adoptGeneric(t, strings.ReplaceAll(cfg, pair[0], pair[1]), genericUCI(), nil)
		if a.Report["blockers"] == float64(0) {
			t.Fatal("accepted invalid routing", pair)
		}
	}
}

func TestReloadRelayRegisteredPair(t *testing.T) {
	dir := t.TempDir()
	source, running := dir+"/source", dir+"/running"
	raw := compileAdopted(t, adoptGeneric(t, inlineExample(), genericUCI(), nil))
	put := func(path, data string) {
		if err := os.WriteFile(path, []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
	}
	put(source, raw)
	put(running, raw)
	nodes := map[string]int{"sub_a": 0, "sub_b": 3}
	check := func(n map[string]int) *FallbackProbe {
		return PreviousRelay(source, running, dir, false, n)
	}
	if got := check(nodes); got == nil || got.Backup != subGroupPrefix+"b" || len(got.Pools) != 4 {
		t.Fatalf("lost previous pair: %#v", got)
	}
	for _, bad := range []map[string]int{
		{"sub_a": 0, "sub_b": -1}, {"sub_a": 1, "sub_b": 3}, {"sub_a": 0, "sub_b": 0}, {"sub_other": 0, "sub_b": 3},
	} {
		if check(bad) != nil {
			t.Fatal("unproven fallback")
		}
	}
	put(running, strings.ReplaceAll(raw, subGroupPrefix+"b", subGroupPrefix+"other"))
	if check(nodes) != nil {
		t.Fatal("accepted runtime drift")
	}
}
