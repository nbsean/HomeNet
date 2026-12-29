// SPDX-License-Identifier: GPL-3.0-or-later
package runtime

import "testing"

func TestSubscriptionCounterBounds(t *testing.T) {
	for _, tc := range []struct {
		in   string
		want [4]int64
	}{
		{`{}`, [4]int64{-1, -1, -1, -1}},
		{`{"Upload":0,"Download":90,"Total":100,"Expire":0}`, [4]int64{0, 90, 100, 0}},
		{`{"Download":11,"Expire":1}`, [4]int64{-1, 11, -1, 1}},
		{`{"Upload":-1,"Download":null,"Total":2.5,"Expire":1e10}`, [4]int64{-1, -1, -1, -1}},
		{`{"Upload":9223372036854775807,"Download":9223372036854775808,"Total":18446744073709551616,"Expire":-5}`, [4]int64{9223372036854775807, -1, -1, -1}},
	} {
		rows, ok := ParseSubStatus(`{"providers":{"sub_x":{"proxies":[],"subscriptionInfo":` + tc.in + `}}}`)
		if !ok || len(rows) != 1 {
			t.Fatal(tc)
		}
		v := rows[0]
		if got := [4]int64{v.Upload, v.Download, v.Total, v.Expire}; got != tc.want {
			t.Fatal(tc, got)
		}
	}
}
