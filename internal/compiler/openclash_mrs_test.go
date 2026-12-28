// SPDX-License-Identifier: GPL-3.0-or-later

package compiler

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const mrsProvider = `  oc-cn-domain:
    type: http
    interval: 43200
    behavior: domain
    format: mrs
    url: https://raw.githubusercontent.com/MetaCubeX/meta-rules-dat/meta/geo/geosite/cn.mrs
    path: ./rule_provider/oc-cn-domain.mrs
`

const mrsFilter = "    - rule-set:oc-cn-domain\n"

func mrsCopy(t *testing.T, s string) string {
	t.Helper()
	i := strings.Index(s, "  fake-ip-filter:\n")
	if i < 0 || !strings.Contains(s, "rule-providers:\n") {
		t.Fatal("missing fixture sections")
	}
	j := i + len("  fake-ip-filter:\n")
	for strings.HasPrefix(s[j:], "    ") || strings.HasPrefix(s[j:], "\n") {
		j += strings.IndexByte(s[j:], '\n') + 1
	}
	return strings.Replace(s[:j]+mrsFilter+s[j:], "rule-providers:\n", "rule-providers:\n"+mrsProvider, 1)
}

func TestOpenClashMRS(t *testing.T) {
	md := mustV4(t, fixtureDoc())
	src := string(mustCompile(t, md).text)
	live := mrsCopy(t, src)
	dir := t.TempDir()
	a, b := filepath.Join(dir, "source"), filepath.Join(dir, "live")
	write := func(path, text string) {
		t.Helper()
		if err := os.WriteFile(path, []byte(text), 0600); err != nil {
			t.Fatal(err)
		}
	}
	write(a, src)
	check := func(name, run string, want bool) {
		t.Helper()
		write(b, run)
		fs := verifyPair(t, md, src, run, false)
		if (FailCodes(fs) == "") != want || RuntimeRuleSet(a, b, dir, "") != want {
			t.Errorf("%s: want %v, got %s", name, want, FailCodes(fs))
		}
	}
	check("absent", src, true)
	check("injected", live, true)
	check("explicit", strings.Replace(live, "  fake-ip-filter:", "  fake-ip-filter-mode: blacklist\n  fake-ip-filter:", 1), true)
	rule := strings.Replace(strings.Replace(live, mrsFilter, "", 1), "  fake-ip-filter:\n",
		"  fake-ip-filter-mode: rule\n  fake-ip-filter:\n    - RULE-SET,oc-cn-domain,real-ip\n", 1)
	check("rule", rule, true)
	check("wrong rule action", strings.Replace(rule, "oc-cn-domain,real-ip", "oc-cn-domain,fake-ip", 1), false)
	check("wrong mode", strings.Replace(rule, "filter-mode: rule", "filter-mode: blacklist", 1), false)
	check("missing reference in rule mode", strings.Replace(rule, "RULE-SET,oc-cn-domain", "RULE-SET,other", 1), false)
	for _, pair := range [][2]string{
		{mrsFilter, ""}, {mrsProvider, ""}, {mrsFilter, mrsFilter + mrsFilter},
		{mrsFilter, mrsFilter + "    - x.invalid\n"},
		{"  fake-ip-filter:", "  fake-ip-filter-mode: whitelist\n  fake-ip-filter:"},
		{"enhanced-mode: fake-ip", "enhanced-mode: redir-host"},
		{"type: http", "type: file"}, {"interval: 43200", "interval: 43201"},
		{"behavior: domain", "behavior: classical"}, {"format: mrs", "format: yaml"},
		{"raw.githubusercontent.com/MetaCubeX", "cdn.invalid/MetaCubeX"},
		{"oc-cn-domain.mrs", "other.mrs"}, {mrsProvider, mrsProvider + "    proxy: DIRECT\n"},
		{mrsProvider, mrsProvider + "  rogue:\n    type: http\n    behavior: domain\n"},
	} {
		changed := strings.Replace(live, pair[0], pair[1], 1)
		if strings.Contains(mrsProvider, pair[0]) {
			changed = strings.Replace(live, mrsProvider, strings.Replace(mrsProvider, pair[0], pair[1], 1), 1)
		}
		if changed == live {
			t.Fatal("no mutation", pair[0])
		}
		check(pair[0], changed, false)
	}
	write(a, live)
	write(b, live)
	if FailCodes(verifyPair(t, md, live, live, false)) == "" || RuntimeRuleSet(a, b, dir, "") {
		t.Fatal("runtime-only name in source")
	}
	for _, p := range [][2]string{
		{"\nrules:\n", "\nrules:\n  - RULE-SET,oc-cn-domain,DIRECT\n"},
		{"  nameserver-policy:\n", "  nameserver-policy:\n    \"rule-set:oc-cn-domain\": [\"127.0.0.1\"]\n"},
	} {
		if FailCodes(verifyPair(t, md, src, strings.Replace(live, p[0], p[1], 1), false)) == "" {
			t.Fatal("injected policy accepted", p[0])
		}
	}
}

func TestOpenClashMRSOverlay(t *testing.T) {
	md := mustV4(t, fixtureDoc())
	src := string(mustCompile(t, md).text)
	live := mrsCopy(t, src)
	out, ok := Overlay([]byte(live), []byte(src), []byte(src), false)
	if !ok || !strings.Contains(string(out), mrsFilter) || FailCodes(verifyPair(t, md, src, string(out), false)) != "" {
		t.Fatal("lost injected filter or provider")
	}
	for i := 0; i < 2; i++ {
		out, ok = Overlay(out, []byte(src), []byte(src), false)
		if !ok || strings.Count(string(out), mrsFilter) != 1 || strings.Count(string(out), mrsProvider) != 1 {
			t.Fatal("lost or repeated injection")
		}
	}
	plain := strings.Replace(src, "*.lan", "+.oc-cn-domain.example", 1)
	next := strings.Replace(src, "*.lan", "*.example", 1)
	data, valid := Overlay([]byte("# oc-cn-domain\n"+plain), []byte(plain), []byte(next), false)
	if !valid || !strings.Contains(string(data), "*.example") || FailCodes(verifyPair(t, md, plain, plain, false)) != "" {
		t.Fatal("domain or comment mistaken for injection")
	}
	if _, ok := Overlay([]byte(live), []byte(src), []byte(next), false); ok {
		t.Fatal("changed input needs a controlled restart")
	}
	if _, ok := Overlay([]byte(strings.Replace(live, mrsFilter, "", 1)), []byte(src), []byte(src), false); ok {
		t.Fatal("damaged injection")
	}
}
