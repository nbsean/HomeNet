//go:build linux

// SPDX-License-Identifier: GPL-3.0-or-later
package surface

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"

	"strings"
	"testing"

	"github.com/nbsean/HomeNet/internal/compiler"
	"github.com/nbsean/HomeNet/tests/indexfixture"
)

// The source list comes from the checked public inventory. All contents
// are synthetic, with no access to the network or to real router files.
func publicFixture(t *testing.T, revision string, terms map[string]string) []byte {
	t.Helper()
	raw, e := os.ReadFile("../../rules/public/inventory.json")
	var catalog struct {
		Sources map[string]struct{ Path, Format string }
	}
	if e != nil || json.Unmarshal(raw, &catalog) != nil {
		t.Fatal("catalog")
	}
	paths := map[string]string{}
	for id, s := range catalog.Sources {
		if !strings.HasPrefix(id, "inline:") && (s.Format == "domain" || s.Format == "classical" || s.Format == "GEOSITE") {
			paths[id] = s.Path
		}
	}
	return indexfixture.Build(paths, terms, revision, compiler.PublicCatalog)
}

func stagePublic(t *testing.T, b *cfgBox, old, next map[string]string) {
	t.Helper()
	var hashes string
	for i, data := range [][]byte{publicFixture(t, "a", old), publicFixture(t, "b", next)} {
		if e := os.WriteFile(filepath.Join(b.etc, publicSlots[i]), data, 0600); e != nil {
			t.Fatal(e)
		}
		hashes += indexfixture.Receipt(data) + "\n"
	}
	if e := os.WriteFile(filepath.Join(b.etc, publicReceipt), []byte(hashes), 0600); e != nil {
		t.Fatal(e)
	}
}

func inspectPublic(t *testing.T, b *cfgBox, name string, options policyMap, state string) policyMap {
	t.Helper()
	before := dirDigest(t, b.etc)
	r := b.ok("network_review", policyMap{"query": "packages:" + name, "draft": options})
	if r["state"] != state || r["runtime"] != "unverified" || r["public_switch"] != false || dirDigest(t, b.etc) != before {
		t.Fatalf("%s want %s: %v", name, state, r)
	}
	return r
}

func TestPublicRPCSavedPolicy(t *testing.T) {
	b, d, rules := policySetup(t)
	call := rules[2].(policyMap)
	call["enabled"], call["confirmed"], call["domain"] = true, true, "voice.game.example"
	d["service_routes"] = policyMap{"telegram": "LOW_COST"}
	savePolicy(t, b, policyDraft(d, 0))
	yaml := stagePolicy(t, b)
	for _, part := range []string{"DOMAIN,pay.game.example,🛡️ 自建-fixed", "DOMAIN-SUFFIX,game.example,Exit-game", "RULE-SET,telegram_domain,", "#HomeNet-DNS-Block", "Front-front"} {
		if !strings.Contains(yaml, part) {
			t.Fatal("missing in staged output", part)
		}
	}
	inspectPublic(t, b, "", policyMap{}, "unavailable")
	a := map[string]string{"telegram_domain": "+.tg.example"}
	stagePublic(t, b, a, a)
	for _, v := range [][4]string{
		{"TG.EXAMPLE.", "telegram_domain", "LOW_COST", "LOW_COST"},
		{"game.example", "rule:main", "exit:game", "exit:game"},
		{"pay.game.example", "rule:payment", "pool:fixed", "DIRECT"},
		{"voice.game.example", "rule:voice", "pool:fixed", "pool:fixed"},
		{"dl.game.example", "rule:files", "PROXY", "pool:fixed"},
		{"deny.game.example", "rule:deny", "REJECT", "BLOCK"},
	} {
		r := inspectPublic(t, b, v[0], policyMap{}, "reviewable")
		c := r["comparison"].(policyMap)
		q := c["query"].(policyMap)["after"].(policyMap)
		tr, dns := q["traffic"].(policyMap), q["dns"].(policyMap)
		if tr["source"] != v[1] || tr["target"] != v[2] || dns["target"] != v[3] || dns["source"] != v[1] {
			t.Fatal(q)
		}
		if v[1] == "rule:payment" && dns["dns_mode"] != "independent" || v[1] == "rule:files" && dns["dns_mode"] != "standalone" {
			t.Fatal(dns)
		}
		if v[1] == "rule:payment" && (!strings.Contains(js(t, c["configured_paths"]), "node:n2") || !strings.Contains(js(t, c["configured_paths"]), "node:n1")) {
			t.Fatal(c["configured_paths"])
		}
	}
	for _, src := range []string{"ads_domain", "sk_download", "sk_apple"} {
		for _, name := range []string{"game.example", "voice.game.example", "pay.game.example", "dl.game.example", "tg.example"} {
			stagePublic(t, b, a, map[string]string{src: name, "telegram_domain": "+.tg.example"})
			r := inspectPublic(t, b, name, policyMap{}, "blocked")
			q := r["comparison"].(policyMap)["query"].(policyMap)
			risks := js(t, q["risks"])
			if !strings.Contains(risks, "BUSINESS_HIDDEN") || !strings.Contains(risks, "DNS_BUSINESS_HIDDEN") || q["after"].(policyMap)["traffic"].(policyMap)["source"] != src {
				t.Fatal(q)
			}
			b.fail("network_review", js(t, policyMap{"query": "packages:", "draft": policyMap{"fingerprint": r["fingerprint"], "confirm": true, "permission": true}}), codeValidation)
		}
	}
}

func TestPublicRPCReceiptAuthorization(t *testing.T) {
	b, d, _ := policySetup(t)
	savePolicy(t, b, policyDraft(d, 0))
	a := map[string]string{"telegram_domain": "tg.example"}
	n := map[string]string{"telegram_domain": "tg.example", "ads_domain": "tg.example"}
	stagePublic(t, b, a, n)
	r := inspectPublic(t, b, "", policyMap{}, "blocked")
	ex := policyMap{"domain": "tg.example", "source": "ads_domain", "owner": "telegram_domain"}
	o := policyMap{"exception": ex}
	v := inspectPublic(t, b, "tg.example", o, "reviewable")
	o["confirm"], o["fingerprint"] = true, r["fingerprint"]
	fail := func(code string) {
		t.Helper()
		b.fail("network_review", js(t, policyMap{"query": "packages:", "draft": o}), code)
	}
	fail(codeConflict)
	o["fingerprint"] = v["fingerprint"]
	fail(codeValidation)
	o["permission"] = true
	if inspectPublic(t, b, "", o, "reviewable")["verified"] != true {
		t.Fatal("dry confirmation")
	}
	stagePublic(t, b, a, a)
	fail(codeConflict)
	stagePublic(t, b, a, n)
	b.ok("secret_set", policyMap{"ref": "unbound_test", "type": "url", "value": cfgCanaryURL + "rev"})
	fail(codeConflict)
	o["fingerprint"] = inspectPublic(t, b, "", policyMap{"exception": ex}, "reviewable")["fingerprint"]
	d["service_routes"] = policyMap{"telegram": "LOW_COST"}
	savePolicy(t, b, policyDraft(d, 1))
	fail(codeConflict)
	stagePublic(t, b, n, a)
	o = policyMap{"confirm": true, "fingerprint": inspectPublic(t, b, "", policyMap{}, "reviewable")["fingerprint"]}
	fail(codeValidation)
	o["permission"] = true
	inspectPublic(t, b, "", o, "reviewable")
}

func TestPublicRPCClosedInputs(t *testing.T) {
	b, d, _ := policySetup(t)
	savePolicy(t, b, policyDraft(d, 0))
	stagePublic(t, b, nil, nil)
	for _, p := range []policyMap{
		{"query": "packages:", "draft": d},
		{"query": "packages:", "draft": policyMap{"rules": "untrusted"}},
		{"query": "packages:", "dns_probe": true},
		{"query": "packages:bad/path"},
	} {
		b.fail("network_review", js(t, p), codeInvalidParam)
	}
	path := filepath.Join(b.etc, publicSlots[1])
	if e := os.WriteFile(path, []byte("changed"), 0600); e != nil {
		t.Fatal(e)
	}
	inspectPublic(t, b, "", policyMap{}, "integrity")
	if e := os.Truncate(path, compiler.PublicIndexBytes+1); e != nil {
		t.Fatal(e)
	}
	inspectPublic(t, b, "", policyMap{}, "unavailable")
	if e := os.Rename(path, path+".saved"); e != nil {
		t.Fatal(e)
	}
	if e := os.Symlink(filepath.Join(b.etc, publicSlots[0]), path); e != nil {
		t.Fatal(e)
	}
	inspectPublic(t, b, "", policyMap{}, "unavailable")
	if e := os.Mkdir(filepath.Join(b.etc, ".cfg-stage"), 0700); e != nil {
		t.Fatal(e)
	}
	before := dirDigest(t, b.etc)
	b.fail("network_review", js(t, policyMap{"query": "packages:"}), "E_RECOVERY_REQUIRED")
	if before != dirDigest(t, b.etc) {
		t.Fatal("preview ran recovery")
	}
	b.env = append(b.env, "HOMENET_PROC_MEMINFO=/dev/null")
	inspectPublic(t, b, "", policyMap{}, "memory")
}

func TestPublicRPCPagesAndLateBlock(t *testing.T) {
	b, d, _ := policySetup(t)
	savePolicy(t, b, policyDraft(d, 0))
	var names []string
	for i := 0; i < 17; i++ {
		names = append(names, fmt.Sprintf("a%02d.example", i))
	}
	old := map[string]string{"ads_domain": strings.Join(names, "\t"), "telegram_domain": "z.example"}
	next := map[string]string{"ads_domain": "z.example", "telegram_domain": "z.example"}
	stagePublic(t, b, old, next)
	r := inspectPublic(t, b, "", policyMap{}, "blocked")
	fp := r["fingerprint"]
	if r["change_count"] != float64(18) {
		t.Fatal(r["change_count"])
	}
	seen := map[string]bool{}
	for i := 0; i < 3; i++ {
		p := inspectPublic(t, b, "pay.game.example", policyMap{"fingerprint": fp, "offset": 6 * i}, "blocked")
		c := p["comparison"].(policyMap)
		if c["requires_permission"] != true {
			t.Fatal("earlier releases lost")
		}
		path := c["configured_paths"].(policyMap)["pool:fixed"].(policyMap)
		if len(path) != 2 || path["dns"] != nil || path["dns_source"] != nil {
			t.Fatal(path)
		}
		rows := c["changes"].([]any)
		if len(rows) != 6 {
			t.Fatal(len(rows))
		}
		for _, v := range rows {
			name := v.(policyMap)["domain"].(string)
			if seen[name] {
				t.Fatal("duplicate witness")
			}
			seen[name] = true
			if name == "z.example" && (i != 2 || !strings.Contains(js(t, v), "BUSINESS_HIDDEN")) {
				t.Fatal(v)
			}
		}
	}
	if !seen["z.example"] {
		t.Fatal("lost final conflict")
	}
	b.fail("network_review", js(t, policyMap{"query": "packages:", "draft": policyMap{"fingerprint": fp, "confirm": true, "permission": true}}), codeValidation)
	stagePublic(t, b, next, next)
	b.fail("network_review", js(t, policyMap{"query": "packages:", "draft": policyMap{"fingerprint": fp, "offset": 6}}), codeConflict)
}

func TestPublicRPCProtectionPrecedence(t *testing.T) {
	b, d, _ := policySetup(t)
	savePolicy(t, b, policyDraft(d, 0))
	stagePublic(t, b, map[string]string{"ads_domain": "deny.example"}, map[string]string{"ads_domain": "deny.example", "private_domain": "deny.example"})
	r := inspectPublic(t, b, "deny.example", policyMap{}, "reviewable")
	c := r["comparison"].(policyMap)
	q := c["query"].(policyMap)
	if c["requires_permission"] != true || !strings.Contains(js(t, q["risks"]), "DNS_RELEASE") || q["after"].(policyMap)["traffic"].(policyMap)["target"] != "DIRECT" {
		t.Fatal(q)
	}
	b.fail("network_review", js(t, policyMap{"query": "packages:", "draft": policyMap{"fingerprint": r["fingerprint"], "confirm": true}}), codeValidation)
}

func TestPublicRPCStreamScope(t *testing.T) {
	b, d, rules := policySetup(t)
	voice := rules[2].(policyMap)
	voice["enabled"], voice["domain"], voice["confirmed"] = true, "voice.game.example", true
	savePolicy(t, b, policyDraft(d, 0))
	var before []string
	for i := 0; i < 10000; i++ {
		before = append(before, fmt.Sprintf("a%05d.example", i))
	}
	padding := strings.Join(before, "\t")
	old := map[string]string{"ads_domain": padding}
	last := "dl.game.example\tgame.example\tpay.game.example\tvoice.game.example"
	stagePublic(t, b, old, map[string]string{"ads_domain": padding + "\t" + last})
	review := inspectPublic(t, b, "", policyMap{}, "blocked")
	if review["change_count"] != float64(4) {
		t.Fatal(review["change_count"])
	}
	for _, host := range strings.Split(last, "\t") {
		r := inspectPublic(t, b, host, policyMap{"lookup": true}, "lookup")
		if r["controlled"] != false || r["fingerprint"] != nil || r["verified"] != false {
			t.Fatal("point lookup issued decision")
		}
		c := r["comparison"].(policyMap)
		q := c["query"].(policyMap)
		if !strings.Contains(js(t, q["risks"]), "BUSINESS_HIDDEN") || q["after"].(policyMap)["dns"].(policyMap)["target"] != "BLOCK" {
			t.Fatal(host, q)
		}
		if host == "pay.game.example" && q["before"].(policyMap)["dns"].(policyMap)["target"] != "DIRECT" {
			t.Fatal(q)
		}
		if host == "dl.game.example" && q["before"].(policyMap)["dns"].(policyMap)["dns_mode"] != "standalone" {
			t.Fatal(q)
		}
	}
	for _, opts := range []policyMap{{"lookup": true, "confirm": true}, {"lookup": true, "offset": 6}, {"lookup": true, "fingerprint": review["fingerprint"]}} {
		b.fail("network_review", js(t, policyMap{"query": "packages:game.example", "draft": opts}), codeInvalidParam)
	}
}

func TestPublicRPCLongLocal(t *testing.T) {
	b, d, rules := policySetup(t)
	name := strings.Repeat("a.", 48) + "local.example"
	rules[1].(policyMap)["domain"] = name
	savePolicy(t, b, policyDraft(d, 0))
	stagePublic(t, b, nil, nil)
	for _, mode := range []string{"reviewable", "lookup"} {
		r := inspectPublic(t, b, name, policyMap{"lookup": mode == "lookup"}, mode)
		c := r["comparison"].(policyMap)
		q := c["query"].(policyMap)
		if q["after"].(policyMap)["traffic"].(policyMap)["source"] != "rule:payment" || q["risks"] != nil || c["change_count"] != float64(0) {
			t.Fatal(q)
		}
	}
}

func TestPublicRPCCorrectionScope(t *testing.T) {
	b, d, rules := policySetup(t)
	call := rules[2].(policyMap)
	call["enabled"], call["confirmed"], call["domain"] = true, true, "voice.game.example"
	d["service_routes"] = policyMap{"telegram": "LOW_COST"}
	savePolicy(t, b, policyDraft(d, 0))
	old := map[string]string{"telegram_domain": "tg.example"}
	ex := policyMap{"domain": "tg.example", "owner": "telegram_domain", "source": "ads_domain"}
	trial := policyMap{"exception": ex}
	stagePublic(t, b, old, map[string]string{"telegram_domain": "tg.example", "ads_domain": "+.ads.example\ttg.example"})
	var fp any
	for _, row := range [][3]string{
		{"tg.example", "telegram_domain", "LOW_COST"},
		{"child.ads.example", "ads_domain", "BLOCK"},
		{"voice.game.example", "rule:voice", "pool:fixed"},
		{"pay.game.example", "rule:payment", "DIRECT"},
		{"dl.game.example", "rule:files", "pool:fixed"},
		{"deny.game.example", "rule:deny", "BLOCK"},
	} {
		r := inspectPublic(t, b, row[0], trial, "reviewable")
		cmp := r["comparison"].(policyMap)
		hit := cmp["query"].(policyMap)["after"].(policyMap)
		if fp != nil && r["fingerprint"] != fp || cmp["correction"].(policyMap)["form"] != "text" || hit["traffic"].(policyMap)["source"] != row[1] || hit["dns"].(policyMap)["target"] != row[2] {
			t.Fatal(row, hit)
		}
		if row[0] == "pay.game.example" && !strings.Contains(js(t, cmp["configured_paths"]), "node:n1") {
			t.Fatal("front missing")
		}
		fp = r["fingerprint"]
	}
	confirm := policyMap{"fingerprint": fp, "exception": ex, "confirm": true, "permission": true}
	if inspectPublic(t, b, "", confirm, "reviewable")["verified"] != true {
		t.Fatal("missing confirmation")
	}
	if inspectPublic(t, b, "tg.example", policyMap{}, "blocked")["verified"] != false {
		t.Fatal("trial leaked")
	}
	// The same exact owner survives a simulated cut. It still cannot be
	// approved if a suffix would keep matching or if the source floats.
	for _, v := range [][3]string{
		{"ads_domain", "+.tg.example\ttg.example", "suffix_coverage"},
		{"sk_download", "tg.example", "runtime_guard_required"},
	} {
		ex["source"] = v[0]
		stagePublic(t, b, old, map[string]string{"telegram_domain": "tg.example", v[0]: v[1]})
		r := inspectPublic(t, b, "tg.example", trial, "blocked")
		cmp := r["comparison"].(policyMap)
		form := cmp["download_status"]
		if v[0] == "ads_domain" {
			form = cmp["correction"].(policyMap)["form"]
		} else if r["download_check"] != "not_checked" || cmp["correction"] != nil {
			t.Fatal(r["download_check"])
		}
		if form != v[2] || cmp["query"] == nil || r["verified"] != false {
			t.Fatal(v, cmp["correction"])
		}
		confirm["fingerprint"] = r["fingerprint"]
		b.fail("network_review", js(t, policyMap{"query": "packages:", "draft": confirm}), codeValidation)
	}
}

func TestPublicOrderRPC(t *testing.T) {
	b, d, rules := policySetup(t)
	call := rules[2].(policyMap)
	call["enabled"], call["confirmed"], call["domain"] = true, true, "voice.game.example"
	d["service_routes"] = policyMap{"telegram": "pool:fixed"}
	savePolicy(t, b, policyDraft(d, 0))
	move := policyMap{"owner": "telegram_domain", "source": "sk_download", "domain": "one.msg.example"}
	keep := policyMap{"owner": "telegram_domain", "source": "sk_download", "domain": "two.msg.example"}
	a := map[string]string{"telegram_domain": "+.msg.example", "sk_download": "+.bulk.example"}
	n := map[string]string{"telegram_domain": "+.msg.example", "sk_download": "+.bulk.example\t+.msg.example"}
	stagePublic(t, b, a, n)
	trial := policyMap{"preserve": move, "exception": keep}
	before := dirDigest(t, b.etc)
	r := inspectPublic(t, b, "deep.unnamed.msg.example", trial, "reviewable")
	cmp := r["comparison"].(policyMap)
	if cmp["preserve"].(policyMap)["replaced_keep"] != keep["domain"] || cmp["correction"] != nil || cmp["requires_permission"] != true {
		t.Fatal("keep", cmp["preserve"])
	}
	for _, part := range []string{"node:n1", "node:n2", "pool:fixed"} {
		if !strings.Contains(js(t, cmp["configured_paths"]), part) {
			t.Fatal(part)
		}
	}
	for _, row := range [][3]string{
		{"pay.game.example", "rule:payment", "DIRECT"},
		{"voice.game.example", "rule:voice", "pool:fixed"},
		{"dl.game.example", "rule:files", "pool:fixed"},
		{"deny.game.example", "rule:deny", "BLOCK"},
		{"deep.unnamed.msg.example", "telegram_domain", "pool:fixed"},
		{"other.bulk.example", "sk_download", "LOW_COST"},
	} {
		item := inspectPublic(t, b, row[0], trial, "reviewable")
		hit := item["comparison"].(policyMap)["query"].(policyMap)["after"].(policyMap)
		if item["fingerprint"] != r["fingerprint"] || hit["traffic"].(policyMap)["source"] != row[1] || hit["dns"].(policyMap)["target"] != row[2] {
			t.Fatal(row, hit)
		}
	}
	confirm := policyMap{"confirm": true, "exception": keep, "preserve": move, "fingerprint": r["fingerprint"], "permission": true}
	reject := func(code string) {
		t.Helper()
		b.fail("network_review", js(t, policyMap{"query": "packages:", "draft": confirm}), code)
	}
	reject(codeValidation)
	confirm["order_permission"] = true
	confirm["permission"] = false
	reject(codeValidation)
	confirm["permission"] = true
	if inspectPublic(t, b, "", confirm, "reviewable")["verified"] != true || before != dirDigest(t, b.etc) {
		t.Fatal("dry grant")
	}
	delete(confirm, "exception")
	reject(codeConflict)
	confirm["exception"] = keep
	if inspectPublic(t, b, "", policyMap{}, "blocked")["verified"] != false {
		t.Fatal("leak")
	}
	// These layer 9 terms follow downloads. A narrow order grant
	// cannot swallow an unrelated change, or replace a keep on failure.
	for _, name := range []string{"pay.game.example", "voice.game.example", "dl.game.example", "deny.game.example"} {
		n["sk_download"] = "+.bulk.example\t+.msg.example\t" + name
		stagePublic(t, b, a, n)
		reject(codeConflict)
		bad := inspectPublic(t, b, name, trial, "blocked")["comparison"].(policyMap)
		if bad["preserve"].(policyMap)["replaced_keep"] != nil || !strings.Contains(js(t, bad["query"]), "BUSINESS_HIDDEN") {
			t.Fatal(name, bad["query"])
		}
		alt := policyMap{"preserve": policyMap{"owner": "rule:files", "source": "sk_download", "domain": name}}
		inspectPublic(t, b, name, alt, "unsupported_order")
	}
}
