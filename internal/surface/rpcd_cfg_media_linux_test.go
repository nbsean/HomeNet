//go:build linux

// SPDX-License-Identifier: GPL-3.0-or-later
package surface

import (
	"testing"

	"github.com/nbsean/HomeNet/internal/business"
)

func TestMediaEffectivePermissions(t *testing.T) {
	for _, tt := range []struct {
		id, selector, override, expected string
		off                              bool
	}{
		{"youtube", "youtube", "", "YOUTUBE", false},
		{"youtube", "youtube", "YOUTUBE", "YOUTUBE", false},
		{"netflix", "netflix", "", "NETFLIX", false},
		{"spotify", "stream", "", "STREAM", false},
		{"youtube", "stream", "MEDIA_HK", "MEDIA_HK", false},
		{"youtube", "youtube", "DIRECT", "", false},
		{"youtube", "youtube", "", "", true},
	} {
		t.Run(tt.id+tt.override, func(t *testing.T) {
			b, d, _ := policySetup(t)
			media := policyMap{"members": []any{"pool:fixed"}, "fail_closed": true}
			g := policyMap{"layered_rules": true, "media_exits": policyMap{tt.selector: media}}
			d["general"] = g
			if tt.override != "" {
				d["service_routes"] = policyMap{tt.id: tt.override}
			}
			if tt.off {
				g["disabled_rules"] = policyMap{tt.id: true}
			}
			savePolicy(t, b, policyDraft(d, 0))
			if r := previewBusiness(t, b, policyDraft(d, 1)); r["requires_permission"] != false || len(r["issues"].([]any)) != 0 {
				t.Fatal("unchanged", r)
			}
			media["fail_closed"] = false
			p := policyDraft(d, 1)
			r := previewBusiness(t, b, p)
			want := tt.expected != ""
			if r["requires_permission"] != want || hasBusinessFinding(r, "PERMISSION_EXPANDED", tt.id, tt.expected) != want {
				t.Fatal("fallback scope", r["issues"])
			}
			if want {
				snap := dirDigest(t, b.etc)
				requirePolicyCode(t, b.fail("intent_set", js(t, p), codeValidation), business.ErrPermission.Error())
				if snap != dirDigest(t, b.etc) {
					t.Fatal("failed approval wrote data")
				}
				p["business_review"].(policyMap)["permission"] = true
			}
			b.ok("intent_set", p)
			media["fail_closed"] = true
			if narrowed := previewBusiness(t, b, policyDraft(d, 2)); narrowed["requires_permission"] != false {
				t.Fatal("restriction requested expansion", narrowed)
			}
		})
	}
}

func TestMediaReactivationAndPinnedTarget(t *testing.T) {
	b, d, _ := policySetup(t)
	g := policyMap{"rule_profile": "minimal"}
	d["general"] = g
	d["service_routes"] = policyMap{"youtube": "DIRECT"}
	savePolicy(t, b, policyDraft(d, 0))
	check := func(rev int, target string, expand bool) {
		t.Helper()
		p := policyDraft(d, rev)
		p["business_review"] = policyMap{"mode": "preview"}
		out := b.ok("intent_set", p)
		r := out["business_review"].(policyMap)
		a, _ := out["defaults_after"].(policyMap)["youtube"].(string)
		if a != target || hasBusinessFinding(r, "PERMISSION_EXPANDED", "youtube", "") != expand {
			t.Fatal(a, r["issues"])
		}
	}
	check(1, "", false)
	g["rule_profile"] = "standard"
	check(1, "DIRECT", true)
	savePolicy(t, b, policyDraft(d, 1))
	check(2, "DIRECT", false)
	delete(d, "service_routes")
	check(2, "YOUTUBE", true)
	savePolicy(t, b, policyDraft(d, 2))
	g["disabled_rules"] = policyMap{"youtube": true}
	check(3, "", false)
	savePolicy(t, b, policyDraft(d, 3))
	delete(g, "disabled_rules")
	check(4, "YOUTUBE", true)
}

func TestMediaRegionFrontReview(t *testing.T) {
	b, d, _ := policySetup(t)
	d["service_routes"] = policyMap{"youtube": "MEDIA_HK"}
	d["general"] = policyMap{"layered_rules": true, "media_exits": policyMap{"stream": policyMap{"members": []any{"pool:fixed"}, "fail_closed": true}}}
	savePolicy(t, b, policyDraft(d, 0))
	d["front_groups"].([]any)[0].(policyMap)["members"] = []any{"sub:s1:HK"}
	p := policyDraft(d, 1)
	r := previewBusiness(t, b, p)
	if !hasBusinessFinding(r, "PERMISSION_EXPANDED", "youtube", "MEDIA_HK") || !hasBusinessFinding(r, "PERMISSION_EXPANDED", "spotify", "STREAM") || hasBusinessFinding(r, "PERMISSION_EXPANDED", "netflix", "") {
		t.Fatal(r["issues"])
	}
	requirePolicyCode(t, b.fail("intent_set", js(t, p), codeValidation), business.ErrPermission.Error())
}
