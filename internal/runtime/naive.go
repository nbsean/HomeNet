// SPDX-License-Identifier: GPL-3.0-or-later

package runtime

import (
	"context"
	"strings"

	"github.com/nbsean/HomeNet/internal/intent"
	"github.com/nbsean/HomeNet/internal/platform"
)

// These inputs never contain any portion of a user's config. A control
// returning an unexpected success means the parser may ignore the option.
func probeNaive(ctx context.Context, probe CoreProbe, version, flavor string, profiles []string) map[string]string {
	results := map[string]string{}
	fail := func(reason string) map[string]string {
		for _, key := range profiles {
			results[key] = reason
		}
		return results
	}
	if flavor == "meta" && !intent.CoreAtLeast(version, "v1.19.36") {
		return fail("no")
	}
	if probe == nil {
		return fail("unknown")
	}
	const common = "proxies:\n- {name: p, type: naive, server: 127.0.0.1, port: 1, username: u, password: p, sni: probe.invalid, protocol: "
	const uot = ", udp: true, udp-over-tcp: true, udp-over-tcp-version: "
	p, _ := probe.(*featureProbe)
	test := func(body string, want int) string {
		if ctx.Err() != nil {
			return "failed"
		}
		cx, cancel := context.WithTimeout(platform.WithPrecheckGroup(ctx), envProbeTimeout)
		defer cancel()
		cfg := []byte("# naive-v1\n" + body + "rules: [\"MATCH,DIRECT\"]\n")
		var code int
		var ran bool
		if p != nil {
			code, ran = p.expect(cx, cfg, want)
		} else {
			code, ran = probe.Test(cx, cfg)
		}
		if !ran || cx.Err() != nil || code < 0 || code > 1 {
			if p != nil && !p.memory() {
				return "memory"
			}
			return "failed"
		}
		if code == want {
			return "yes"
		}
		if want == 1 {
			return "unknown"
		}
		return "no"
	}
	if state := test("", 0); state != "yes" {
		if state == "no" {
			state = "failed"
		}
		return fail(state)
	}
	controls := map[string]string{}
	for _, key := range profiles {
		parts := strings.Split(key, "/")
		protocol := parts[0]
		valid := protocol
		negative := []string{"h2"}
		if parts[1] != "off" {
			valid += uot + parts[1]
			negative = append(negative, protocol+uot+"3")
		}
		if len(parts) > 2 {
			negative = append(negative, protocol+", ca: invalid")
		}
		state := test(common+valid+"}\n", 0)
		if state == "yes" {
			for _, n := range negative {
				if controls[n] == "" {
					controls[n] = test(common+n+"}\n", 1)
				}
				if state = controls[n]; state != "yes" {
					break
				}
			}
		}
		results[key] = state
		if state == "failed" || state == "memory" {
			return fail(state)
		}
	}
	return results
}

// Publish only the exact profiles of a current sync whose complete
// positive and negative evidence is still bound to this executable.
func cachedNaiveReport(ctx context.Context, p *featureProbe, v, f string, profiles, caps []string) {
	if p.test != nil || p.dir == "" || len(profiles) == 0 {
		return
	}
	for key, status := range probeNaive(ctx, p, v, f, profiles) {
		if status == "no" {
			caps[0] = "no"
			continue
		}
		if status != "yes" {
			continue
		}
		caps[0] = "yes"
		tr, opt, _ := strings.Cut(key, "/")
		if tr == "https" {
			caps[1] = "yes"
		} else {
			caps[2] = "yes"
		}
		if !strings.HasPrefix(opt, "off") {
			caps[3] = "yes"
		}
	}
}

func probeNaiveReport(ctx context.Context, p CoreProbe, v, f string) []string {
	r := probeNaive(ctx, p, v, f, []string{"https/off", "quic/off", "https/2"})
	capability := func(k string) string {
		if r[k] == "yes" || r[k] == "no" {
			return r[k]
		}
		return "unknown"
	}
	h, q := capability("https/off"), capability("quic/off")
	overall := h
	if h != q {
		overall = "unknown"
		if h == "yes" || q == "yes" {
			overall = "yes"
		}
	}
	return []string{overall, h, q, capability("https/2")}
}
