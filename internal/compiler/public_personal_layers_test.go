// SPDX-License-Identifier: GPL-3.0-or-later
package compiler

import (
	"fmt"
	"slices"
	"testing"
)

func personalLayerDoc(t *testing.T, preset string, directLayer, paymentLayer int) map[string]any {
	t.Helper()
	d := publicDoc(preset)
	d["airports"] = asList(d["airports"])[:1]
	d["self_nodes"] = asList(d["self_nodes"])[:1]
	d["self_pools"] = []any{pathMap{"id": "fixed", "members": []any{"hk1"}}}
	delete(d, "general")
	delete(d, "sensitive")
	d["exit_groups"] = []any{pathMap{"id": "game", "members": []any{"pool:fixed"}, "fail_closed": true}}
	rule := func(id, owner, template, domain, target string, layer, priority int) pathMap {
		r := businessRule(id, "personal", "suffix", domain, target, "follow")
		r["owner"], r["template"], r["confirmed"] = owner, template, true
		r["layer"], r["priority"], r["strict"] = layer, priority, id == "payment"
		return r
	}
	asMap(d["business"])["rules"] = []any{
		rule("call", "voice", "call", "voice.example", "DIRECT", directLayer, 10),
		rule("payment", "game", "payment", "pay.example", "pool:fixed", paymentLayer, 16),
		rule("download", "game", "download", "dl.game.example", "DIRECT", 9, 20),
		rule("cdn", "game", "service", "cdn.game.example", "DIRECT", directLayer, 30),
		rule("main", "game", "game", "game.example", "exit:game", 9, 40),
	}
	md := mustV4(t, d)
	mustCompile(t, md)
	return md.Intent.Doc
}

func checkPersonalPair(t *testing.T, got PublicResult, source, traffic, dns, hidden string) {
	t.Helper()
	if got.Traffic.Source != source || got.DNS.Source != source || got.Traffic.Target != traffic || got.DNS.Target != dns ||
		got.Traffic.Hidden != hidden || got.DNS.Hidden != hidden || got.Traffic.Unknown != "" || got.DNS.Unknown != "" {
		t.Fatalf("want %s %s/%s hidden=%q, got %+v", source, traffic, dns, hidden, got)
	}
}

func checkLayerChange(t *testing.T, r PublicReport, source, target, claim string, ahead bool) {
	t.Helper()
	q := r.Query
	if r.State != "blocked" || q == nil || r.PermitPlan(true, r.Permission, false) {
		t.Fatal(r.State, q)
	}
	dns := target
	if source == "MATCH" {
		dns = "PROXY"
	}
	checkPersonalPair(t, q.Before, source, target, dns, "")
	switch {
	case claim == "":
		if q.Before != q.After || len(q.Risks) != 0 {
			t.Fatal("collateral change", q)
		}
		return
	case ahead:
		checkPersonalPair(t, q.After, source, target, dns, claim)
		if !slices.Equal(q.Risks, []string{"SOURCE_HIDDEN", "DNS_SOURCE_HIDDEN"}) {
			t.Fatal(q.Risks)
		}
		return
	case claim == "ads_domain":
		checkPersonalPair(t, q.After, claim, "REJECT", "BLOCK", source)
	case claim == "sk_download":
		checkPersonalPair(t, q.After, claim, "LOW_COST", "LOW_COST", source)
	default:
		t.Fatal("unknown fixture", claim)
	}
	for _, risk := range []string{"BUSINESS_HIDDEN", "DNS_BUSINESS_HIDDEN", "OWNER_LOST", "DNS_OWNER_LOST"} {
		if !slices.Contains(q.Risks, risk) {
			t.Fatal("missing", risk, q.Risks)
		}
	}
}

// Moving just these two services ahead of downloads must not move them
// ahead of ads or change the parent game route on either chain.
func TestPublicPersonalDownloadLayers(t *testing.T) {
	for _, preset := range []string{"balanced", "dedicated"} {
		for _, layer := range []int{9, 6} {
			t.Run(fmt.Sprintf("%s/layer%d", preset, layer), func(t *testing.T) {
				d := personalLayerDoc(t, preset, layer, 2)
				a := testIndex(t, d, "a", map[string]string{
					"sk_download": "+.keep.example",
					"ads_domain":  "+.retained.example",
				})
				b := testIndex(t, d, "b", map[string]string{
					"sk_download": "+.cdn.game.example\t+.keep.example\t+.voice.example",
					"ads_domain":  "+.blocked.cdn.game.example\t+.blocked.voice.example\t+.promo.game.example\t+.retained.example",
				})
				check := func(domain, source, target, claim string) {
					t.Run(domain, func(t *testing.T) {
						r := ReviewPublic(d, a, b, domain, PublicException{})
						checkLayerChange(t, r, source, target, claim, layer == 6 && claim == "sk_download")
					})
				}
				for _, name := range []string{"", "img."} {
					check(name+"voice.example", "rule:call", "DIRECT", "sk_download")
					check(name+"cdn.game.example", "rule:cdn", "DIRECT", "sk_download")
					check(name+"blocked.voice.example", "rule:call", "DIRECT", "ads_domain")
					check(name+"blocked.cdn.game.example", "rule:cdn", "DIRECT", "ads_domain")
					check(name+"promo.game.example", "rule:main", "exit:game", "ads_domain")
					check(name+"game.example", "rule:main", "exit:game", "")
					check(name+"dl.game.example", "rule:download", "DIRECT", "")
				}
				check("nocdn.game.example", "rule:main", "exit:game", "")
				check("notvoice.example", "MATCH", "NO_MATCH", "")
			})
		}
	}
}

func TestPublicPersonalPaymentLayers(t *testing.T) {
	for _, preset := range []string{"balanced", "dedicated"} {
		for _, layer := range []int{2, 9} {
			t.Run(fmt.Sprintf("%s/layer%d", preset, layer), func(t *testing.T) {
				d := personalLayerDoc(t, preset, 9, layer)
				a := testIndex(t, d, "a", map[string]string{"ads_domain": "+.retained.example"})
				b := testIndex(t, d, "b", map[string]string{"ads_domain": "+.metric.pay.example\t+.retained.example"})
				check := func(domain, claim string) {
					t.Run(domain, func(t *testing.T) {
						r := ReviewPublic(d, a, b, domain, PublicException{})
						checkLayerChange(t, r, "rule:payment", "pool:fixed", claim, layer == 2)
						if p := r.Paths["pool:fixed"].Path; p == nil || p.Landing != "node:hk1" {
							t.Fatal("fixed landing", p)
						}
					})
				}
				check("pay.example", "")
				check("api.pay.example", "")
				check("metric.pay.example", "ads_domain")
				check("img.metric.pay.example", "ads_domain")
			})
		}
	}
}
