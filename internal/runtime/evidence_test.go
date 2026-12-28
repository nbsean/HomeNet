// SPDX-License-Identifier: GPL-3.0-or-later
package runtime

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/nbsean/HomeNet/internal/compiler"
)

func TestEvidenceStorm(t *testing.T) {
	var s FlowSample
	s.Signal = "failed"
	s.At = 118
	if n := testing.AllocsPerRun(100, func() {
		s.Window = evidence{}
		var r evidenceRound
		for i := 0; i < 1000; i++ {
			if r.take("a") != (i == 0) {
				t.Fatal("duplicate scheduling")
			}
			s.Window.record(110, 109, "failed")
		}
		if !r.take("b") || r.take("c") || s.Confirmed(118) {
			t.Fatal("round exceeded capacity or promoted a replay")
		}
	}); n != 0 {
		t.Fatal("allocations", n)
	}
	for _, tc := range []struct {
		at, source int64
		result     string
		ok         bool
	}{
		{117, 116, "failed", false}, {118, 109, "failed", false}, {118, 119, "failed", false},
		{118, 117, "failed", true}, {118, 117, "checked", false}, {118, -1, "failed", false},
		{155, 153, "failed", false}, {109, 108, "failed", false},
	} {
		v := s
		v.At = tc.at
		v.Window.record(tc.at, tc.source, tc.result)
		if v.Confirmed(tc.at) != tc.ok || v.Confirmed(156) {
			t.Fatal(tc)
		}
	}
}

func TestEvidenceFlow(t *testing.T) {
	for _, mode := range []string{"confirmed", "stale", "success", "pin", "moved", "unknown", "gap", "pressure", "wrong-path", "first-ok"} {
		t.Run(mode, func(t *testing.T) {
			idx, exits := dependencyFixture()
			delete(exits, "hq_ip")
			var now int64
			calls := 0
			get := func(path string) []byte {
				switch path {
				case "/proxies/A":
					if now > 130 && mode == "pin" {
						return []byte(`{"type":"Fallback","fixed":"P","now":"P","alive":true,"all":["REJECT","P"]}`)
					}
					return []byte(`{"type":"Fallback","now":"P","alive":true,"all":["REJECT","P"]}`)
				case "/proxies/P":
					return []byte(`{"type":"Fallback","now":"X","alive":true,"all":["X","Y"],` + probeSnapshot(time.Unix(70, 0), 10, gateURL) + "}")
				case "/proxies/X":
					at, ms := now-1, 0
					if now > 130 {
						switch mode {
						case "success":
							ms = 3
						case "stale":
							at = 129
						case "unknown":
							return []byte("{}")
						}
					}
					return []byte("{" + probeSnapshot(time.Unix(at, 0), ms, gateURL) + "}")
				case "/proxies/front":
					return []byte(`{"type":"Fallback","now":"F","alive":true,"all":["REJECT","F"]}`)
				case "front-burst":
					id := "id"
					if now > 130 && mode == "wrong-path" {
						id = "another"
					}
					if now > 130 && mode == "gap" {
						return nil
					}
					return []byte(`{"connections":[` + flowJSON(id, "A", int(now), 100) + "]}")
				case compiler.RecoveryDelayPath("P"):
					calls++
					if mode == "first-ok" {
						return nil
					}
					return []byte("failed")
				}
				t.Fatal("unexpected controller request")
				return nil
			}
			ev := map[string]MediaEvent{"AI": {To: "pool:pool", At: 20}}
			w := FlowWatch{}
			for _, now = range []int64{100, 115, 130, 130, 145} {
				w.Ready = func() bool { return now <= 130 || mode != "pressure" }
				if now == 145 && mode == "moved" {
					ev["AI"] = MediaEvent{To: "pool:pool", At: 140}
				}
				ObserveMedia(idx, &w, false, exits, ev, map[string]MediaBudget{}, now, get, nil)
				raw, err := json.Marshal(w)
				w = FlowWatch{}
				if err != nil || json.Unmarshal(raw, &w) != nil || w.Paths["AI"].Confirmed(now) != (mode == "confirmed" && now == 145) {
					t.Fatal("invalid cross-worker confirmation", now, w)
				}
			}
			if calls != 1 || w.Cooldown != 220 {
				t.Fatal("probe budget changed")
			}
		})
	}
}

func TestEvidenceSharedLanding(t *testing.T) {
	idx, exits := dependencyFixture()
	ev, b := map[string]MediaEvent{}, map[string]MediaBudget{}
	checks := 0
	get := func(path string) []byte {
		switch path {
		case "/proxies/A":
			return []byte(`{"type":"Fallback","now":"REJECT","all":["REJECT","P"]}`)
		case "/proxies/H":
			return []byte(`{"type":"Fallback","now":"daily","alive":true,"all":["P","daily"]}`)
		case "/proxies/P":
			return []byte(`{"type":"Fallback","now":"X","alive":true,"all":["X","Y"]}`)
		case "/proxies/front":
			return []byte(`{"type":"Fallback","now":"F","alive":true,"all":["REJECT","F"]}`)
		case compiler.RecoveryDelayPath("P"):
			checks++
			if checks == 3 {
				return nil
			}
			return []byte("failed")
		}
		t.Fatal("unexpected request")
		return nil
	}
	for _, now := range []int64{100, 108, 117, 130} {
		ObserveMedia(idx, nil, false, exits, ev, b, now, get, nil)
		if now == 117 && (b["AI"].Since != 108 || b["AI"].Seen != 117 || b["AI"].Witness == 0 || b["AI"].Witness != b["HQ_IP"].Witness) {
			t.Fatal("missing shared witness", b)
		}
	}
	if checks != 3 || b["AI"].Witness != 0 || ev["AI"].To != "REJECT" {
		t.Fatal("unexpected policy change", checks, b)
	}
}

func TestEvidenceFamily(t *testing.T) {
	for _, tc := range []struct {
		v6         bool
		status, rr int
		ip, want   string
	}{
		{false, 0, 1, "192.0.2.1", "ipv4"}, {true, 0, 28, "2001:db8::1", "ipv6"},
		{false, 0, 28, "2001:db8::1", "unknown"}, {true, 2, 28, "", "unknown"}, {true, 3, 28, "", "unknown"},
	} {
		idx, _ := dependencyFixture()
		n := 0
		x := ProbeDNSFamily(idx, "synthetic.invalid", tc.v6, func(p string) []byte {
			if strings.HasPrefix(p, "/dns/query?") {
				n++
				return []byte(fmt.Sprintf(`{"Status":%d,"Answer":[{"Type":%d,"Data":%q}]}`, tc.status, tc.rr, tc.ip))
			}
			return nil
		})
		if n != 1 || x["answer_family"] != tc.want || (x["signals"] != nil) != (tc.status == 2) {
			t.Fatal("incorrect family or resolver failure")
		}
	}
}

func TestEvidenceDestination(t *testing.T) {
	idx, _ := dependencyFixture()
	ev := map[string]MediaEvent{"AI": {From: "REJECT", To: "pool:pool", At: 30}}
	family := map[string]string{"destination": "unknown", "exit": "unknown"}
	pins := map[string]string{}
	h := map[string]any{"families": family, "media": map[string][]string{"AI": {"pool:pool"}}, "pins": pins}
	check := func(want string, rows ...string) {
		family["destination"] = "unknown"
		RecoveryTraffic(&idx, ev, h, 60, func() []byte {
			return []byte(`{"connections":[` + strings.Join(rows, ",") + `]}`)
		}, map[string]DatagramActivity{})
		if family["destination"] != want || family["exit"] != "unknown" {
			t.Fatal("incorrect attribution", family)
		}
	}
	v4 := strings.Replace(flowJSON("a", "A", 16, 64), `"host"`, `"destinationIP":"192.0.2.1","host"`, 1)
	v6 := strings.Replace(v4, "192.0.2.1", "2001:db8::1", 1)
	check("ipv4", v4)
	check("ipv6", v6)
	check("both", v4, v6)
	check("unknown", strings.Replace(v4, `"tcp"`, `"udp","destinationPort":"443"`, 1))
	pins["AI"] = "fixed"
	check("unknown", v4)
}
