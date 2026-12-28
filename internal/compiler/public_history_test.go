// SPDX-License-Identifier: GPL-3.0-or-later
package compiler

import "testing"

func TestPublicHistoryOrder(t *testing.T) {
	first, next := publicDoc("balanced"), publicDoc("balanced")
	first["service_routes"] = map[string]any{"telegram": "LOW_COST"}
	file := memoryFile(testIndex(t, first, "a", map[string]string{"telegram_domain": "+.msg.example"}))
	a := [2]map[string]any{first, next}
	pair := [2]PublicFile{file, file}
	r := CompareHistory(a, pair, [2]*PublicRecipe{}, "x.msg.example", 0)
	if r.Query == nil || r.Total < 2 || r.State != "compared" || r.fileBinding != "" || r.authorized {
		t.Fatal(r)
	}
	for _, c := range append(r.Changes, *r.Query) {
		if c.Before.Traffic.Kind != "fixed" || c.Before.DNS.Target != "LOW_COST" || c.After.DNS.Target != "PROXY" || c.After.Traffic.Kind != "service" {
			t.Fatal(c)
		}
	}
	pair[1].Receipt = "missing"
	if x := CompareHistory(a, pair, [2]*PublicRecipe{}, "x.msg.example", 0); x.Query != nil || x.State == "compared" {
		t.Fatal(x)
	}
}
