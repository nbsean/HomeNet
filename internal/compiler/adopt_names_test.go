// SPDX-License-Identifier: GPL-3.0-or-later

package compiler

import (
	"strings"
	"testing"

	"github.com/nbsean/HomeNet/internal/intent"
)

func TestAdoptNames(t *testing.T) {
	a := &adoptCtx{used: map[string]bool{}}
	check := func(got, label, id, want string) {
		t.Helper()
		if got != id || label != want || !intent.ValidID(got) || len([]rune(label)) > 32 {
			t.Fatalf("got %q/%q, want %q/%q", got, label, id, want)
		}
	}
	id, text := a.subscriptionName("✈️ | sub_sub_2.0x IPLC 官网", 1)
	check(id, text, "main", "✈️ 主力订阅")
	id, text = a.subscriptionName("机场【provider2】 ✈️", 2)
	check(id, text, "backup", "✈️ 备用订阅")
	id, text = a.subscriptionName("✈️ ⚡ sub_【CloudRiver】 | IPLC 2.0x 官网", 3)
	check(id, text, "cloudriver", "✈️ CloudRiver")
	id, text = a.subscriptionName("sub_CloudRiver", 4)
	check(id, text, "cloudriver2", "✈️ CloudRiver 2")
	id, text = a.nodeName("🇭🇰 香港 01 (IPLC) 2.0x", "HK", 1)
	check(id, text, "hk1", "🇭🇰 香港-01")
	id, text = a.nodeName("HK【BWH】⚡|官网", "HK", 2)
	check(id, text, "hk_bwh", "🇭🇰 香港-BWH")
	id, text = a.nodeName("US-5", "US", 1)
	check(id, text, "us1", "🇺🇸 美国-01")
	for name, want := range map[string]string{"rs_rs_CloudRiver": "cloudriver3", "rs_rs_google_domain": "r_google_domain", "rs_node_front_pool_shop": "shop", "rs_规则集": "set", "rule-set-system-abcdefghijklmnopqr": "set_system_abcde"} {
		if id := a.ruleSetID(name); id != want || !intent.ValidID(id) {
			t.Fatalf("set %s => %s (want %s)", name, id, want)
		}
	}
	for i := 0; i < 20; i++ {
		id, label := a.subscriptionName(strings.Repeat("Ab", 32), i)
		if !intent.ValidID(id) || len([]rune(label)) > 32 {
			t.Fatal(id, label)
		}
	}
}

func TestAdoptJoinedRegionName(t *testing.T) {
	a := &adoptCtx{used: map[string]bool{}}
	for _, tc := range []struct{ raw, region, id, label string }{
		{"香港BWH", "HK", "hk_bwh", "🇭🇰 香港-BWH"},
		{"🚀🇭🇰 IEPL 香港BWH专线中转 | BGP 2.0x", "HK", "hk_bwh2", "🇭🇰 香港-BWH 2"},
		{"新加坡Oracle", "SG", "sg_oracle", "🇸🇬 新加坡-Oracle"},
		{"SingaporeOracle IEPL", "SG", "sg_oracle2", "🇸🇬 新加坡-Oracle 2"},
		{"Hong KongBWH", "HK", "hk_bwh3", "🇭🇰 香港-BWH 3"},
		{"香港HKAcme", "HK", "hk_acme", "🇭🇰 香港-Acme"},
		{"HK-IEPL BGP 专线 中转 01", "HK", "hk1", "🇭🇰 香港-01"},
	} {
		id, label := a.nodeName(tc.raw, tc.region, 1)
		if id != tc.id || label != tc.label || !intent.ValidID(id) {
			t.Errorf("got %q / %q, want %q / %q", id, label, tc.id, tc.label)
		}
	}
}

func TestAdoptProviderPaths(t *testing.T) {
	const src = `proxy-providers:
  old: {url: https://old.invalid/sub, path: source-old}
  same: {url: https://same.invalid/sub, path: source-same}
  self: {url: https://self.invalid/sub, path: source-self, override: {dialer-proxy: first}}
  missing: {path: source-missing}
`
	run := strings.NewReplacer("old.invalid", "new.invalid", "source-self", "active-self", ", path: source-same", "").Replace(src)
	all := ProviderPaths([]byte(src), []byte(run), false)
	self := SelfHostedProviderPaths([]byte(src), []byte(run))
	if len(all) != 2 || all["same"] != "source-same" || all["self"] != "active-self" || len(self) != 1 || self["self"] != "active-self" {
		t.Fatal(all, self)
	}
	if SelfHostedProviderPaths([]byte(src), nil)["self"] != "source-self" || len(SelfHostedProviderPaths([]byte(src), []byte(strings.Replace(run, "self.invalid", "stale.invalid", 1)))) != 0 || SelfHostedProviderPaths([]byte(src), []byte(src))["self"] != "source-self" {
		t.Fatal("stale cache reused or identical source lost")
	}
	for _, bad := range []string{"not: [", src + "---\na: b\n", src + "  same: {url: https://other.invalid/sub}\n"} {
		if len(ProviderPaths([]byte(bad), []byte(run), false)) != 0 || len(SelfHostedProviderPaths([]byte(src), []byte(bad))) != 0 {
			t.Fatal("invalid YAML yielded cache paths")
		}
	}
}
