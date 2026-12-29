// SPDX-License-Identifier: GPL-3.0-or-later
package nezha

import (
	"maps"
	"strings"
	"testing"
)

func TestNaiveManager(t *testing.T) {
	opts := NodeOptions{"proto": "naive", "region": "US", "name": "n", "sni": "probe.example", "method": "host", "backend": "custom", "artifact": "local", "transport": "quic", "site": "static", "uot_version": "2"}
	if field := NodesRequest(5, "add", opts).Validate(); field != "" {
		t.Fatal(field)
	}
	for k, v := range map[string]string{"proto": "anytls", "artifact": "../exec", "transport": "http", "site": "http", "backend": "caddy", "uot_version": "3", "host": "probe.example", "image": "unsafe"} {
		bad := maps.Clone(opts)
		bad[k] = v
		if NodesRequest(5, "add", bad).Validate() == "" {
			t.Error("accepted", k)
		}
	}
	delete(opts, "artifact")
	opts["backend"] = "caddy"
	if NodesRequest(5, "add", opts).Validate() != "uot_version" {
		t.Fatal("Caddy UoT")
	}
	delete(opts, "site")
	for _, backend := range []string{"sing-box", "caddy", ""} {
		opts["backend"] = backend
		if backend == "" {
			delete(opts, "backend")
		}
		for _, version := range []string{"1", "2"} {
			opts["uot_version"] = version
			if NodesRequest(5, "add", opts).Validate() != "uot_version" {
				t.Fatal("managed UoT", backend, version)
			}
		}
		opts["uot_version"] = "off"
		if NodesRequest(5, "add", opts).Validate() != "" {
			t.Fatal("valid TCP configuration", backend)
		}
	}
	opts["backend"] = "caddy"
	opts["uot_version"] = "off"
	if NodesRequest(5, "add", opts).Validate() != "" {
		t.Fatal("Caddy TCP")
	}
	s := strings.Replace(goodStatus, `"protocol":"vless-reality"`, `"protocol":"naive","backend":"caddy","naive_transport":"https","uot_version":"off"`, 1)
	s = strings.Replace(s, `"engine":"xray"`, `"engine":"caddy"`, 1)
	s = strings.Replace(s, `"groups":`, `"observations":[{"engine":"sing-box","kind":"naive"}],"groups":`, 1)
	if r, ok := ParseStatus([]byte(s), 7); !ok || len(r.Observations) != 1 {
		t.Fatal("status")
	}
	if _, ok := ParseStatus([]byte(strings.Replace(s, `"off"`, `"2"`, 1)), 7); ok {
		t.Fatal("bad status")
	}
}
