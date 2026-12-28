// SPDX-License-Identifier: GPL-3.0-or-later
package compiler

import (
	"maps"
	"slices"
	"strings"
	"testing"

	"github.com/nbsean/HomeNet/tests/indexfixture"
)

// A service may be inactive for business comparison while a selected
// package still needs every advertised MRS to be safe for staging.
func TestOptionalEvidence(t *testing.T) {
	paths := map[string]string{}
	terms := map[string]string{}
	for _, id := range strings.Fields(PublicMetaDomains + " " + PublicOptionalDomains +
		" GEOSITE:paypal@cn sk_apple sk_download sk_download_extra sk_microsoft sk_reject") {
		paths[id] = indexPath(id)
	}
	build := func(rev string) PublicFile {
		raw := indexfixture.Build(paths, terms, rev, PublicCatalog)
		return memoryFile(indexfixture.WithIP(t, raw, rev))
	}
	const host = "video.catalog.example"
	terms["youtube_domain"] = host
	a, b := build("a"), build("b")
	if len(paths) != 33 || slices.Sorted(maps.Keys(paths))[32] != "youtube_domain" || len(RuleInputs(a)) != 27 {
		t.Fatal("full optional set should place YouTube at bit 33")
	}
	for _, preset := range []string{"balanced", "dedicated"} {
		d := publicDoc(preset)
		d["service_routes"] = map[string]any{"youtube": "DIRECT"}
		r := ReviewPublicFiles(d, [2]PublicFile{a, b}, host, PublicException{}, 0, false)
		if r.State != "reviewable" || r.Query == nil {
			t.Fatal(preset, r.State, r.Missing)
		}
		for _, side := range []PublicResult{r.Query.Before, r.Query.After} {
			for _, lane := range []PublicHit{side.Traffic, side.DNS} {
				if lane.Source != "youtube_domain" || lane.Target != "DIRECT" {
					t.Fatal(preset, lane)
				}
			}
		}
	}
	for _, id := range strings.Fields(PublicOptionalDomains) {
		terms[id] = ""
		gap := build("c")
		delete(terms, id)
		if RuleInputs(gap) != nil {
			t.Fatalf("silently dropped missing %s", id)
		}
		svc := strings.TrimSuffix(id, "_domain")
		d := publicDoc("balanced")
		d["service_routes"] = map[string]any{svc: "PROXY"}
		for _, pair := range [][2]PublicFile{{a, gap}, {gap, b}, {gap, gap}} {
			r := ReviewPublicFiles(d, pair, host, PublicException{}, 0, false)
			if r.State != "incomplete" || !slices.Equal(r.Missing, []string{id}) || r.PermitCorrection(true, true) {
				t.Fatal(id, r.State, r.Missing)
			}
		}
		asMap(d["general"])["disabled_rules"] = map[string]any{svc: true}
		r := ReviewPublicFiles(d, [2]PublicFile{a, gap}, host, PublicException{}, 0, false)
		if r.State != "reviewable" || len(r.Missing) != 0 {
			t.Fatal(id, r.State, r.Missing)
		}
	}
}
