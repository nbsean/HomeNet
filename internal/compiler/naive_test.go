// SPDX-License-Identifier: GPL-3.0-or-later
package compiler

import (
	"github.com/nbsean/HomeNet/internal/intent"
	"github.com/nbsean/HomeNet/internal/policy"
	"github.com/nbsean/HomeNet/internal/vault"
	"strings"
	"testing"
)

func TestNaiveDirectOnly(t *testing.T) {
	const cfg = `proxies:
  - {name: HK-1, type: naive, username: user, password: pass, server: dial.invalid, port: 443}
proxy-groups:
  - {name: daily, type: fallback, proxies: [HK-1]}
  - {name: 🤖 AI专用, type: fallback, proxies: [REJECT, daily]}
  - {name: 💎 高质量IP专用, type: fallback, proxies: [REJECT, daily]}
  - {name: Proxies, type: fallback, proxies: [daily]}
  - {name: 成本优化, type: fallback, proxies: [daily, Proxies]}
rules:
  - MATCH,Proxies
`
	ad := adoptGeneric(t, cfg, genericUCI(), nil)
	if ad.Report["blockers"] != float64(0) || len(ad.Creds) != 1 {
		t.Fatal("standalone", ad.Report["drops"])
	}
	st := vault.New()
	if err := st.Put(ad.Creds[0].Ref, ad.Creds[0].Cred, ""); err != nil {
		t.Fatal(err)
	}
	res := intent.Validate(ad.Doc, st)
	if len(res.Errors) != 0 {
		t.Fatal(res.Errors)
	}
	md := Mode{Kind: ModeV4, Vault: st}
	md.Intent.Doc = res.Doc
	v, err := CompileEnv(md, skeleton(t), Env{CoreChecked: true, Core: "v1.19.36", Naive: map[string]string{"https/off": "yes"}})
	if err != nil || strings.Contains(string(v.text), "dialer-proxy:") {
		t.Fatal("direct node not preserved", ErrFindings(err))
	}
	if ad := adoptGeneric(t, strings.Replace(cfg, "[REJECT, daily]", "[daily, DIRECT]", 1), genericUCI(), nil); ad.Report["blockers"] == float64(0) {
		t.Fatal("weakened policy")
	}
}

func TestNaiveEmittedAndProbed(t *testing.T) {
	for _, tr := range []string{"https", "quic"} {
		for _, v := range []string{"off", "1", "2"} {
			md := vmessMode(t, map[string]string{"protocol": "naive", "username": "user", "password": "pass", "server": "dial.invalid", "port": "443", "transport": tr, "sni": "probe.invalid", "uot_version": v})
			if need, _ := CoreRequirement(md); need != "v1.19.36" {
				t.Fatal("wrong floor")
			}
			env := Env{CoreChecked: true, Core: "v1.19.36"}
			for result, code := range map[string]string{"": "naive_unknown", "no": "naive_unsupported", "failed": "naive_probe_failed", "memory": "naive_low_memory"} {
				env.Naive = map[string]string{tr + "/" + v: result}
				_, err := CompileEnv(md, skeleton(t), env)
				wantCode(t, err, code)
			}
			env.Naive = map[string]string{tr + "/" + v: "yes"}
			got, err := CompileEnv(md, skeleton(t), env)
			if err != nil {
				t.Fatal(ErrFindings(err))
			}
			text := string(got.text)
			if !strings.Contains(text, "type: naive") || !strings.Contains(text, "protocol: "+tr) || !strings.Contains(text, "sni: \"probe.invalid\"") || strings.Contains(text, "skip-cert-verify") || strings.Contains(text, "udp-over-tcp: true") != (v != "off") || v != "off" && !strings.Contains(text, "udp-over-tcp-version: "+v) {
				t.Fatal("wrong transport or UDP policy")
			}
		}
	}
}

func TestNaiveAdoption(t *testing.T) {
	base := inlineExample()
	start := strings.Index(base, "  - {name: HK-1,")
	end := strings.Index(base[start:], "\n") + start
	const node = "  - {name: HK-1, type: naive, username: sentinel, password: secretword, server: dial.invalid, port: 443"
	for _, dialer := range []string{"", ", dialer-proxy: common"} {
		cfg := base[:start] + node + dialer + ", udp: true, udp-over-tcp: true, udp-over-tcp-version: 0}" + base[end:]
		ad := adoptGeneric(t, cfg, genericUCI(), nil)
		if ad.Report["blockers"] != float64(0) {
			t.Fatal("naive relay rejected", ad.Report["drops"])
		}
		found := false
		for _, c := range ad.Creds {
			if f := c.Cred.Fields; f["protocol"] == "naive" {
				found = f["transport"] == "https" && f["uot_version"] == "1"
			}
		}
		if !found || strings.Contains(mustJSON(t, ad.Report), "sentinel") {
			t.Fatal("incorrect import or leak")
		}
		for _, extra := range []string{", protocol: http", ", skip-cert-verify: false", ", quic: true", ", alpn: [h2]", ", protcol: https", ", extra-headers: {}"} {
			bad := adoptGeneric(t, strings.Replace(cfg, node, node+extra, 1), genericUCI(), nil)
			if bad.Report["blockers"] == float64(0) || len(bad.Creds) > 2 {
				t.Fatal("unsafe partial import")
			}
		}
	}
	for _, extra := range []string{", udp: true", ", udp-over-tcp: true", ", udp-over-tcp-version: 1", ", ca: invalid", ", username2: invalid", ", tls: false"} {
		root, err := policy.ParseBoundedYAML([]byte(node+extra+"}"), policy.MaxRuntimePolicyBytes, 0)
		if err != nil {
			t.Fatal(err)
		}
		if _, reason := naiveFields(root.Items()[0]); reason == "" {
			t.Fatal("accepted unsupported option")
		}
	}
}
