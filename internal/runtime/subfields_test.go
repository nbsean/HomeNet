// SPDX-License-Identifier: GPL-3.0-or-later
package runtime

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/nbsean/HomeNet/internal/compiler"
)

func TestSubscriptionProjectionBoundaries(t *testing.T) {
	const p = `{"providers":{"sub_a":{"proxies":[{"name":"ok","alive":false}]}}}`
	for i, body := range []string{
		p + `{}`, p + "junk", strings.Replace(p, "ok", "\xff", 1),
		strings.Replace(p, "ok", `\ud800`, 1),
		strings.Replace(p, `"providers"`, `"Providers":{},"providers"`, 1),
		strings.Replace(p, `"sub_a"`, `"sub_a":{},"sub_\u0061"`, 1),
		strings.Replace(p, `"proxies"`, `"proxies":[],"Proxies"`, 1),
		strings.Replace(p, `"name"`, `"name":"ok","n\u0061me"`, 1),
		strings.Replace(p, `"name"`, `"Name":"ignored","name"`, 1),
		strings.Replace(p, `"alive"`, `"alive":true,"alive"`, 1),
		strings.Replace(p, `"alive"`, `"ALIVE":true,"alive"`, 1),
		strings.Replace(p, `"proxies"`, `"subscriptionInfo":{"Upload":1,"upload":2},"proxies"`, 1),
		strings.Replace(p, `"name"`, `"history":`+strings.Repeat("[", 129)+strings.Repeat("]", 129)+`,"name"`, 1),
		strings.Repeat(" ", 4<<20) + p,
	} {
		if SubNodeCounts(body) != nil {
			t.Errorf("invalid response %d accepted", i)
		}
		if row, m := SubSnapshot(body, "a"); row != nil || m.counts != nil {
			t.Errorf("partial snapshot %d compared", i)
		}
	}
	body := `{"providers":{"sub_a":{"proxies":[{"n\u0061me":"a\tb","alive":false,"history":[{"value":"],:{}\\\""}]}],"updatedAt":"unsafe","subscriptionInfo":{"Download":1.5,"Total":9223372036854775808,"Upload":-1,"Expire":0}}}}`
	row, m := SubSnapshot(body, "a")
	if row == nil || row.Nodes != 1 || row.Unknown != 0 || row.UpdatedAt != "" || row.Download != -1 || row.Total != -1 || row.Upload != -1 || row.Expire != 0 || !m.Present() {
		t.Fatal("field projection lost distinctions")
	}
	const node = `{"name":"n","alive":true}`
	full := strings.Replace(p, `{"name":"ok","alive":false}`, strings.Repeat(node+",", 19999)+node, 1)
	if SubNodeCounts(full)["sub_a"] != 20000 {
		t.Fatal("rejected boundary count")
	}
	tooMany := map[string]any{}
	for i := 0; i < 9; i++ {
		tooMany["sub_"+string(rune('a'+i))] = map[string]any{"proxies": []any{}}
	}
	wire, _ := json.Marshal(map[string]any{"providers": tooMany})
	if SubNodeCounts(string(wire)) != nil {
		t.Fatal("oversized provider table accepted")
	}
}

func TestSubscriptionRegionEquivalence(t *testing.T) {
	want := compiler.RegionFilters()
	var proxies []map[string]any
	for i, name := range []string{"Hong Kong | JP|KR", "hongkong SG", "UnitedStates TW HK", "United Kingdom", "US-英国-日本", "loſangleſ", "HK", "JP-TW|US|sG", "東京", "雪\"☃", "Singapore Korea Taiwan Germany", "a\\b,c[]", "UK 韩国", "United States", "GB", "fa\u0000lk"} {
		proxies = append(proxies, map[string]any{"name": name, "alive": i%2 == 0, "extra": []any{nil, map[string]any{"name": "ignored"}}})
	}
	b, _ := json.Marshal(map[string]any{"providers": map[string]any{"sub_a": map[string]any{"proxies": proxies}}})
	rows, inc, ok := RegionalStatus(string(b))
	if !ok || len(inc) != 0 || len(rows) != 1 || len(rows[0].Regions) != len(want) {
		t.Fatal("incomplete regional status")
	}
	for code, pattern := range want {
		var counts [2]int
		for _, p := range proxies {
			if pattern.MatchString(p["name"].(string)) {
				counts[1]++
				if p["alive"] == true {
					counts[0]++
				}
			}
		}
		if rows[0].Regions[code] != counts {
			t.Error(code)
		}
	}
}

func FuzzSubscriptionProjection(f *testing.F) {
	for _, seed := range []string{"", "HK", "jp,]}", "US\\", "a\\\"", "日本", "ſ", "x\nn"} {
		f.Add(seed, true)
	}
	f.Fuzz(func(t *testing.T, name string, alive bool) {
		b, _ := json.Marshal(name)
		body := `{"providers":{"sub_a":{"proxies":[{"name":` + string(b) + `,"alive":` + map[bool]string{true: "true", false: "false"}[alive] + `,"history":[` + string(b) + `]}]}}}`
		var value string
		if json.Unmarshal(b, &value) != nil || strings.ContainsRune(value, '\ufffd') {
			return
		}
		s, ok := ParseSubStatus(body)
		if ok != (strings.TrimSpace(value) != "" && len(value) <= 1024) || ok && (len(s) != 1 || s[0].Nodes != 1 || s[0].Unknown != 0 || (s[0].Alive == 1) != alive) {
			t.Fatal("mismatch")
		}
	})
}
