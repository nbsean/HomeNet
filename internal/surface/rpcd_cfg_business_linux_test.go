//go:build linux

// SPDX-License-Identifier: GPL-3.0-or-later
package surface

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/nbsean/HomeNet/internal/business"
	"github.com/nbsean/HomeNet/internal/compiler"
)

type policyMap = map[string]any

func localRule(id, kind, domain, exit string, rank int) policyMap {
	return policyMap{"id": id, "owner": "game", "kind": kind, "domain": domain, "match": "exact", "enabled": true, "exit": exit, "dns": "follow", "priority": rank}
}

// Take actual CLI/rpcd input. No mutation of an already validated Mode.
func policySetup(t *testing.T) (*cfgBox, policyMap, []any) {
	t.Helper()
	b := newCfgBox(t)
	b.seed()
	b.ok("secret_set", policyMap{"ref": "node_b", "type": "node", "fields": policyMap{
		"protocol": "vless-reality", "server": "198.51.100.8", "port": "443", "uuid": cfgCanaryUUID, "public_key": strings.Repeat("A", 43)}})
	d := minimalIntent()
	d["front_groups"] = []any{policyMap{"id": "front", "members": []any{"node:n1"}, "fallback": "reject"}}
	d["self_nodes"] = append(d["self_nodes"].([]any), policyMap{"id": "n2", "region": "US", "node_ref": "node_b", "mode": "relay", "via": policyMap{"front_group": "front"}})
	d["self_pools"] = []any{
		policyMap{"id": "fixed", "members": []any{"n2"}},
		policyMap{"id": "wide", "members": []any{"n2", "n1"}},
	}
	d["exit_groups"] = []any{policyMap{"id": "game", "members": []any{"pool:wide"}, "fail_closed": true}}
	main := localRule("main", "personal", "Game.Example.", "exit:game", 30)
	main["match"], main["template"], main["confirmed"] = "suffix", "game", true
	pay := localRule("payment", "personal", "pay.game.example", "pool:fixed", 10)
	pay["template"], pay["confirmed"], pay["strict"], pay["dns"] = "payment", true, true, "DIRECT"
	call := localRule("voice", "personal", "", "pool:fixed", 10)
	call["template"], call["enabled"] = "call", false
	deny := localRule("deny", "personal", "deny.game.example", "REJECT", 11)
	sub := localRule("files", "personal", "dl.game.example", "PROXY", 12)
	sub["template"], sub["confirmed"] = "download", true
	base := localRule("chat", "builtin", "chat.example", "PROXY", 15)
	base["owner"], base["match"], base["dedicated_exit"] = "messaging", "suffix", "pool:fixed"
	rules := []any{main, pay, call, deny, sub, base}
	d["business"] = policyMap{"preset": "balanced", "rules": rules, "standalone": []any{policyMap{"domain": "dl.game.example", "exit": "pool:fixed"}}}
	return b, d, rules
}

func policyDraft(d policyMap, rev int) policyMap { return policyMap{"base_revision": rev, "intent": d} }
func previewBusiness(t *testing.T, b *cfgBox, p policyMap) policyMap {
	t.Helper()
	p["business_review"] = policyMap{"mode": "preview"}
	before := dirDigest(t, b.etc)
	r := b.ok("intent_set", p)
	if r["public_switch"] != false || r["provider_coverage"] != "unverified" || dirDigest(t, b.etc) != before {
		t.Fatal("unsafe review")
	}
	v := r["business_review"].(policyMap)
	p["business_review"] = policyMap{"mode": "confirm", "changes": true, "permission": false, "fingerprint": v["fingerprint"]}
	return v
}
func savePolicy(t *testing.T, b *cfgBox, p policyMap) {
	t.Helper()
	r := previewBusiness(t, b, p)
	if r["blocked"] != false {
		t.Fatal("unexpected block", r["issues"])
	}
	if r["requires_permission"] == true {
		p["business_review"].(policyMap)["permission"] = true
	}
	b.ok("intent_set", p)
}
func hasBusinessFinding(r policyMap, code, target, by string) bool {
	for _, raw := range r["issues"].([]any) {
		i := raw.(policyMap)
		if i["code"] == code && (target == "" || i["target"] == target) && (by == "" || i["by"] == by) {
			return true
		}
	}
	return false
}
func requirePolicyCode(t *testing.T, m policyMap, code string) {
	t.Helper()
	if !strings.Contains(js(t, m["errors"]), code) {
		t.Fatalf("missing %s in %v", code, m["errors"])
	}
}

func stagePolicy(t *testing.T, b *cfgBox) string {
	t.Helper()
	md := compiler.DetectMode(b.etc)
	if !md.V4() || !md.Intent.Valid {
		t.Fatal("valid managed intent required", md.Errors)
	}
	skel, err := compiler.LoadSkeleton(filepath.Join("..", "..", "openclash", compiler.SkeletonName))
	if err != nil {
		t.Fatal(err)
	}
	v, err := compiler.Compile(md, skel)
	if err != nil {
		t.Fatalf("refused compilation: %#v", err)
	}
	root := t.TempDir()
	m, err := compiler.Stage(root, v)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := compiler.VerifyStaged(root, m.GenerationID, md); err != nil {
		t.Fatal(err)
	}
	out, err := os.ReadFile(filepath.Join(compiler.PendingDir(root), "generations", m.GenerationID, compiler.ConfigName))
	if err != nil {
		t.Fatal(err)
	}
	return string(out)
}

func TestBusinessProductRouteAndDNS(t *testing.T) {
	b, d, rules := policySetup(t)
	p := policyDraft(d, 0)
	before := dirDigest(t, b.etc)
	requirePolicyCode(t, b.fail("intent_set", js(t, p), codeValidation), business.ErrConfirmation.Error())
	preview := previewBusiness(t, b, p)
	if preview["blocked"] != false || len(preview["changes"].([]any)) == 0 || before != dirDigest(t, b.etc) {
		t.Fatal("bad admission")
	}
	conf := p["business_review"].(policyMap)
	conf["changes"] = false
	requirePolicyCode(t, b.fail("intent_set", js(t, p), codeValidation), business.ErrConfirmation.Error())
	conf["changes"] = true
	conf["permission"] = preview["requires_permission"]
	if b.ok("intent_set", p)["revision"] != float64(1) {
		t.Fatal("not saved")
	}
	content := stagePolicy(t, b)
	for _, s := range []string{"DOMAIN,pay.game.example,🛡️ 自建-fixed", "DOMAIN-SUFFIX,game.example,Exit-game", "DOMAIN,deny.game.example,REJECT", "Front-front", "#HomeNet-DNS-Block", "#🛡️ 自建-fixed", "RULE-SET,telegram_domain,Proxies", "RULE-SET,sk_download,"} {
		if !strings.Contains(content, s) {
			t.Errorf("missing generated %q", s)
		}
	}
	if strings.Index(content, "DOMAIN,pay.game.example,") >= strings.Index(content, "DOMAIN-SUFFIX,game.example,") {
		t.Fatal("child lost first match")
	}
	if strings.Contains(content, "tpl-") || strings.Contains(content, "DOMAIN,,") {
		t.Fatal("disabled template leaked")
	}
	saved := b.ok("intent_get", policyMap{})["intent"].(policyMap)
	if strings.Contains(js(t, saved), "fingerprint") || strings.Contains(js(t, saved), "business_review") {
		t.Fatal("approval persisted")
	}
	for _, tc := range []struct{ name, id, exit, dns, source string }{
		{"pay.game.example", "payment", "pool:fixed", "DIRECT", "independent"},
		{"api.game.example", "main", "exit:game", "exit:game", "follow"},
		{"dl.game.example", "files", "PROXY", "pool:fixed", "standalone"},
		{"deny.game.example", "deny", "REJECT", "", "follow"},
		{"chat.example", "chat", "PROXY", "PROXY", "follow"},
	} {
		t.Run(tc.id, func(t *testing.T) {
			got := b.ok("network_review", policyMap{"query": tc.name})
			q := got["preview"].(policyMap)
			meta, ok := q["business"].(policyMap)
			dns, _ := q["dns"].(string)
			if !ok || meta["first"] != tc.id || q["partial"] != true || q["target"] != tc.exit || dns != tc.dns || meta["dns_source"] != tc.source || meta["dns_allowed"] != (tc.dns != "") || strings.Contains(js(t, got), tc.name) {
				t.Fatal("wrong or unsafe preview", q)
			}
			if tc.id == "payment" {
				path := meta["path"].(policyMap)
				if path["front"] != "node:n1" || path["landing"] != "node:n2" || meta["owner"] != "game" {
					t.Fatal(meta)
				}
			}
		})
	}
	// Disabled template remains inactive until a concrete declaration is confirmed.
	voice := rules[2].(policyMap)
	voice["enabled"], voice["confirmed"], voice["domain"] = true, true, "voice.example"
	p = policyDraft(d, 1)
	savePolicy(t, b, p)
	if !strings.Contains(stagePolicy(t, b), "DOMAIN,voice.example,🛡️ 自建-fixed") {
		t.Fatal("call not projected")
	}
}

func TestBusinessProductGuardedTemplatesAndConflicts(t *testing.T) {
	b, d, rules := policySetup(t)
	p := policyDraft(d, 0)
	call := rules[2].(policyMap)
	call["enabled"], call["confirmed"] = true, true
	before := dirDigest(t, b.etc)
	for _, s := range []string{"", "tpl-voice.example", "X.TPL-VOICE.EXAMPLE."} {
		call["domain"] = s
		b.fail("intent_set", js(t, p), codeValidation)
	}
	call["domain"], call["enabled"], call["confirmed"] = "", false, false
	pay := rules[1].(policyMap)
	pay["priority"] = 30
	b.fail("intent_set", js(t, p), codeValidation)
	pay["priority"] = 40
	if !hasBusinessFinding(previewBusiness(t, b, p), "SUBGROUP_SHADOWED", "payment", "main") {
		t.Fatal("hidden child not reported")
	}
	rules[0].(policyMap)["exclude"] = []any{"pay.game.example"}
	// Excluding a suffix requires an explicit delegate for all descendants.
	pay["match"] = "suffix"
	if hasBusinessFinding(previewBusiness(t, b, p), "SUBGROUP_SHADOWED", "payment", "main") {
		t.Fatal("allowed exclusion flagged")
	}
	pay["exit"] = "pool:wide"
	b.fail("intent_set", js(t, p), codeValidation)
	pay["exit"], pay["dns"] = "pool:fixed", "REJECT"
	b.fail("intent_set", js(t, p), codeValidation)
	if before != dirDigest(t, b.etc) {
		t.Fatal("invalid changes touched files")
	}
}

func TestBusinessProductPermissionAndReplay(t *testing.T) {
	b, d, rules := policySetup(t)
	savePolicy(t, b, policyDraft(d, 0))
	base := rules[5].(policyMap)
	base["dedicated_exit"] = "pool:wide"
	p := policyDraft(d, 1)
	r := previewBusiness(t, b, p)
	if r["requires_permission"] != true || len(r["changes"].([]any)) != 0 {
		t.Fatal("inactive expansion was not isolated")
	}
	before := dirDigest(t, b.etc)
	requirePolicyCode(t, b.fail("intent_set", js(t, p), codeValidation), business.ErrPermission.Error())
	p["business_review"].(policyMap)["permission"] = true
	base["name"] = "Different"
	b.fail("intent_set", js(t, p), codeConflict)
	if before != dirDigest(t, b.etc) {
		t.Fatal("blocked proposal changed files")
	}
	delete(base, "name")
	b.ok("intent_set", p)
	b.fail("intent_set", js(t, p), codeConflict)
	// Same landing, but removing the first hop is still a distinct authorization.
	node := d["self_nodes"].([]any)[1].(policyMap)
	node["via"], node["mode"] = nil, "direct"
	p = policyDraft(d, 2)
	r = previewBusiness(t, b, p)
	if r["requires_permission"] != true {
		t.Fatal("bypass invisible")
	}
	requirePolicyCode(t, b.fail("intent_set", js(t, p), codeValidation), business.ErrPermission.Error())
	p["business_review"].(policyMap)["permission"] = true
	b.ok("intent_set", p)
	if got := b.ok("network_review", policyMap{"query": "pay.game.example"})["preview"].(policyMap)["business"].(policyMap); got["action"] != "proxy" || got["path"].(policyMap)["front"] != nil || got["path"].(policyMap)["landing"] != "node:n2" {
		t.Fatal("no front must not mean local direct")
	}
}

func TestBusinessProductSiblingsAndUnknownSource(t *testing.T) {
	b, d, rules := policySetup(t)
	savePolicy(t, b, policyDraft(d, 0))
	before := dirDigest(t, b.etc)
	for _, tc := range []struct{ kind, exit, code string }{{"ad", "REJECT", "NEW_AD_BLOCK"}, {"download", "pool:fixed", "UPSTREAM_TAKEOVER"}, {"accelerator", "DIRECT", "UPSTREAM_TAKEOVER"}} {
		source := localRule("incoming", tc.kind, "chat.example", tc.exit, 1)
		source["owner"], source["match"], source["exclude"] = "upstream", "suffix", []any{"one.chat.example", "nested.two.chat.example"}
		d["business"].(policyMap)["rules"] = append(rules, source)
		p := policyDraft(d, 1)
		report := previewBusiness(t, b, p)
		found := false
		for _, row := range report["issues"].([]any) {
			i := row.(policyMap)
			probe, _ := i["probe"].(string)
			if i["code"] == tc.code && i["target"] == "chat" && strings.HasSuffix(probe, ".chat.example") && probe != "one.chat.example" && probe != "nested.two.chat.example" {
				found = true
			}
		}
		if !found || report["blocked"] != true || !hasBusinessFinding(report, "PROVIDER_COVERAGE_UNKNOWN", "", "") {
			t.Fatal("unproved sibling", report["issues"])
		}
		p["business_review"].(policyMap)["permission"] = true
		requirePolicyCode(t, b.fail("intent_set", js(t, p), codeValidation), business.ErrBlocked.Error())
	}
	if before != dirDigest(t, b.etc) {
		t.Fatal("provider update changed baseline")
	}
}

func TestBusinessProductDefaultAndDedicated(t *testing.T) {
	b := newCfgBox(t)
	b.seed()
	d := minimalIntent()
	b.ok("intent_set", policyMap{"intent": d, "base_revision": 0})
	saved := b.ok("intent_get", policyMap{})["intent"].(policyMap)
	if saved["business"].(policyMap)["preset"] != "balanced" {
		t.Fatal("wrong default")
	}
	base := stagePolicy(t, b)
	for _, entry := range []string{"RULE-SET,telegram_domain,Proxies", "RULE-SET,sk_download,成本优化", "RULE-SET,openai_domain,REJECT", "#HomeNet-DNS-Block"} {
		if !strings.Contains(base, entry) {
			t.Fatal("missing preset binding", entry)
		}
	}
	d["business"] = policyMap{"preset": "dedicated", "rules": []any{}}
	p := policyDraft(d, 1)
	p["business_review"] = policyMap{"mode": "preview"}
	preview := b.ok("intent_set", p)
	if assigned := preview["defaults_assigned"].(policyMap); assigned["telegram"] != "HQ_IP" || assigned["openai"] != "AI" {
		t.Fatal("missing original assignments before empty-pool refusal")
	}
	if preview["defaults_before"].(policyMap)["telegram"] != "PROXY" || preview["defaults_after"].(policyMap)["telegram"] != "REJECT" {
		t.Fatal("wrong preset change")
	}
	savePolicy(t, b, p)
	if rendered := stagePolicy(t, b); !strings.Contains(rendered, "RULE-SET,telegram_domain,REJECT") || !strings.Contains(rendered, "RULE-SET,telegram_ip,REJECT,no-resolve") {
		t.Fatal("empty dedicated exit leaked")
	}
	d["service_routes"] = policyMap{"telegram": "PROXY"}
	p = policyDraft(d, 2)
	if previewBusiness(t, b, p)["requires_permission"] != true {
		t.Fatal("failed to detect explicit bypass of rejection")
	}
	requirePolicyCode(t, b.fail("intent_set", js(t, p), codeValidation), business.ErrPermission.Error())
	p["business_review"].(policyMap)["permission"] = true
	b.ok("intent_set", p)
	if rendered := stagePolicy(t, b); !strings.Contains(rendered, "RULE-SET,telegram_domain,Proxies") || !strings.Contains(rendered, "RULE-SET,telegram_ip,Proxies,no-resolve") {
		t.Fatal("preset defeated an explicit choice")
	}
	d["business"].(policyMap)["preset"] = "blank"
	p = policyDraft(d, 3)
	b.fail("intent_set", js(t, p), codeValidation)
	delete(d, "service_routes")
	savePolicy(t, b, p)
	if rendered := stagePolicy(t, b); strings.Contains(rendered, "RULE-SET,telegram_domain,") || strings.Contains(rendered, "RULE-SET,sk_download,") {
		t.Fatal("blank contains preset sources")
	}
}

func TestBusinessProductBatchSnapshot(t *testing.T) {
	b := newCfgBox(t)
	d := minimalIntent()
	delete(d, "self_nodes")
	delete(d, "nezha")
	r := localRule("chat", "personal", "chat.example", "PROXY", 10)
	d["business"] = policyMap{"preset": "balanced", "rules": []any{r}}
	item := policyMap{"type": "url", "ref": "sub_a", "value": cfgCanaryURL}
	p := policyMap{"items": []any{item}, "initial": d, "business_review": policyMap{"mode": "preview"}}
	got := b.ok("secret_batch", p)["business_review"].(policyMap)
	if _, err := os.Stat(b.etc); !os.IsNotExist(err) {
		t.Fatal("preview initialized an empty installation")
	}
	p["business_review"] = policyMap{"mode": "confirm", "fingerprint": got["fingerprint"], "changes": true}
	item["value"] = "https://other.example/CANARY"
	b.fail("secret_batch", js(t, p), codeConflict)
	for _, file := range []string{"intent.json", "secrets.yaml"} {
		if _, err := os.Stat(filepath.Join(b.etc, file)); !os.IsNotExist(err) {
			t.Fatal("stale approval wrote part of a pair")
		}
	}
	item["value"] = cfgCanaryURL
	b.ok("secret_batch", p)
	b.fail("secret_batch", js(t, p), codeConflict)
	if !strings.Contains(stagePolicy(t, b), "DOMAIN,chat.example,Proxies") {
		t.Fatal("initial declaration not staged")
	}
	r["exit"] = "DIRECT"
	p = policyDraft(d, 1)
	previewBusiness(t, b, p)
	p["business_review"].(policyMap)["permission"] = true
	b.ok("secret_set", policyMap{"type": "token", "ref": "pat", "value": cfgCanaryToken})
	b.fail("intent_set", js(t, p), codeConflict)
	if b.ok("intent_get", policyMap{})["revision"] != float64(1) {
		t.Fatal("stale review persisted")
	}
}

func TestBusinessProductReviewFence(t *testing.T) {
	b := newCfgBox(t)
	b.seed()
	d := minimalIntent()
	b.ok("intent_set", policyDraft(d, 0))
	r := localRule("ad", "ad", "msg.example", "REJECT", 1)
	d["business"] = policyMap{"preset": "balanced", "rules": []any{r}}
	p := policyDraft(d, 1)
	// No declarations represent the external provider, and the new ad rule
	// is locally disjoint. A successful comparison must not clear it.
	report := previewBusiness(t, b, p)
	if !hasBusinessFinding(report, "PROVIDER_COVERAGE_UNKNOWN", "", "") || report["blocked"] != true {
		t.Fatal("unproved provider")
	}
	p["business_review"].(policyMap)["permission"] = true
	requirePolicyCode(t, b.fail("intent_set", js(t, p), codeValidation), business.ErrBlocked.Error())
	rules := []any{}
	for i := 0; i < 22; i++ {
		id := "s" + strconv.Itoa(i)
		rules = append(rules, localRule(id, "personal", id+".example", "PROXY", i))
	}
	d["business"].(policyMap)["rules"] = rules
	p["business_review"] = policyMap{"mode": "preview"}
	page1 := b.ok("intent_set", p)
	p["business_review"].(policyMap)["offset"] = 16
	page2 := b.ok("intent_set", p)
	a, c := page1["business_review"].(policyMap), page2["business_review"].(policyMap)
	if page1["change_count"] != float64(22) || len(a["changes"].([]any)) != 16 || len(c["changes"].([]any)) != 6 || a["fingerprint"] != c["fingerprint"] {
		t.Fatal("incorrect review window")
	}
	for _, bad := range []policyMap{{"mode": "preview", "permission": true}, {"mode": "preview", "offset": -1}, {"mode": "confirm", "permission": true}, {"mode": "accept"}} {
		p["business_review"] = bad
		b.fail("intent_set", js(t, p), codeInvalidParam)
	}
	if b.ok("intent_get", policyMap{})["revision"] != float64(1) {
		t.Fatal("preview wrote configuration")
	}
}

func TestBusinessProductDownloadConsent(t *testing.T) {
	for _, combined := range []bool{false, true} {
		name := "plain"
		if combined {
			name = "with_personal"
		}
		t.Run(name, func(t *testing.T) {
			b, d, rules := policySetup(t)
			if !combined {
				delete(d, "business")
			}
			savePolicy(t, b, policyDraft(d, 0))
			before := stagePolicy(t, b)
			d["general"] = policyMap{"business_parts": policyMap{"downloads": "DIRECT"}}
			if combined {
				rules[1].(policyMap)["name"] = "Updated"
			}
			p := policyDraft(d, 1)
			p["business_review"] = policyMap{"mode": "preview"}
			out := b.ok("intent_set", p)
			r := out["business_review"].(policyMap)
			if r["requires_permission"] != true || r["blocked"] != false {
				t.Fatal("missing independent check")
			}
			for _, k := range []string{"downloads", "downloads_extra"} {
				key := "part:" + k
				if out["defaults_before"].(policyMap)[key] != "LOW_COST" || out["defaults_after"].(policyMap)[key] != "DIRECT" || !hasBusinessFinding(r, "PERMISSION_EXPANDED", key, "DIRECT") {
					t.Fatal("missed inherited part", k)
				}
			}
			delete(p, "business_review")
			b.fail("intent_set", js(t, p), codeValidation)
			p["business_review"] = policyMap{"mode": "confirm", "fingerprint": r["fingerprint"], "changes": true}
			requirePolicyCode(t, b.fail("intent_set", js(t, p), codeValidation), business.ErrPermission.Error())
			p["business_review"].(policyMap)["permission"] = true
			b.ok("intent_set", p)
			after := stagePolicy(t, b)
			for _, id := range []string{"sk_download", "sk_download_extra"} {
				if !strings.Contains(before, "RULE-SET,"+id+",成本优化") || !strings.Contains(after, "RULE-SET,"+id+",DIRECT") {
					t.Fatal("mismatched download target", id)
				}
			}
		})
	}
}

func TestBusinessProductReferenceChangesInvalidateReview(t *testing.T) {
	for _, ref := range []string{"node_a", "node_b", "sub_a"} {
		t.Run(ref, func(t *testing.T) {
			b, d, rules := policySetup(t)
			savePolicy(t, b, policyDraft(d, 0))
			rules[1].(policyMap)["name"] = "reviewed"
			p := policyDraft(d, 1)
			previewBusiness(t, b, p)
			p["business_review"].(policyMap)["permission"] = true
			if ref == "sub_a" {
				b.ok("secret_set", policyMap{"ref": ref, "type": "url", "value": "https://changed.example/CANARY", "fields": b.subGuard()})
			} else {
				b.ok("secret_set", policyMap{"ref": ref, "type": "node", "fields": policyMap{"protocol": "vless-reality", "server": "198.51.100.99", "port": "443", "uuid": cfgCanaryUUID, "public_key": strings.Repeat("A", 43)}})
			}
			before := dirDigest(t, b.etc)
			b.fail("intent_set", js(t, p), codeConflict)
			if dirDigest(t, b.etc) != before {
				t.Fatal("stale review changed intent")
			}
			savePolicy(t, b, p)
			if b.ok("intent_get", policyMap{})["revision"] != float64(2) {
				t.Fatal("fresh confirmation failed")
			}
		})
	}
}

func TestBusinessProductReorder(t *testing.T) {
	b, d, _ := policySetup(t)
	delete(d, "business")
	d["sensitive"] = policyMap{"hq_ip": policyMap{"pools": []any{"wide"}, "fail_closed": true}}
	b.ok("intent_set", policyDraft(d, 0))
	d["self_pools"].([]any)[1].(policyMap)["members"] = []any{"n1", "n2"}
	p := policyDraft(d, 1)
	requirePolicyCode(t, b.fail("intent_set", js(t, p), codeValidation), business.ErrConfirmation.Error())
	review := previewBusiness(t, b, p)
	if review["requires_permission"] != false || review["blocked"] != false || !hasBusinessFinding(review, "DEFAULT_SELECTION_CHANGED", "paypal", "HQ_IP") {
		t.Fatal("preference moved, permission set did not", review["issues"])
	}
	b.ok("intent_set", p)
	if b.ok("intent_get", policyMap{})["revision"] != float64(2) {
		t.Fatal("ordinary consent did not save")
	}
	stagePolicy(t, b)
}
func TestBusinessProductLocalDenial(t *testing.T) {
	for _, typ := range []string{"DOMAIN", "DOMAIN-SUFFIX", "DOMAIN-KEYWORD"} {
		t.Run(typ, func(t *testing.T) {
			b := newCfgBox(t)
			b.seed()
			d := minimalIntent()
			rule := policyMap{"type": typ, "value": "deny.game.example", "target": "REJECT", "priority": "force"}
			if typ == "DOMAIN-KEYWORD" {
				rule["value"] = "deny"
			}
			d["custom_rules"] = []any{rule}
			b.ok("intent_set", policyDraft(d, 0))
			r := localRule("main", "personal", "game.example", "PROXY", 0)
			r["match"] = "suffix"
			d["business"] = policyMap{"preset": "balanced", "rules": []any{r}}
			p := policyDraft(d, 1)
			p["business_review"] = policyMap{"mode": "preview"}
			requirePolicyCode(t, b.fail("intent_set", js(t, p), codeValidation), business.ErrForcedDeny.Error())
			if q := b.ok("network_review", policyMap{"query": "deny.game.example"})["preview"].(policyMap); q["target"] != "REJECT" || q["dns"] != nil {
				t.Fatal("refusal lost", q)
			}
			r["domain"], r["match"] = "other.example", "exact"
			savePolicy(t, b, p)
			stagePolicy(t, b)
		})
	}
}

func TestPersonalGroupRPC(t *testing.T) {
	b, doc, rules := policySetup(t)
	group := policyMap{"id": "game", "name": "游戏 (A)", "icon": "game", "exit": "exit:game"}
	doc["business"].(policyMap)["groups"] = []any{group}
	main, files := rules[0].(policyMap), rules[4].(policyMap)
	main["inherit"], main["dns"] = true, "pool:fixed"
	files["exit"], files["inherit"] = group["exit"], false
	savePolicy(t, b, policyDraft(doc, 0))

	before := dirDigest(t, b.etc)
	group["exit"] = "DIRECT"
	p := policyDraft(doc, 1)
	b.fail("intent_set", js(t, p), codeValidation)
	main["exit"] = group["exit"]
	review := previewBusiness(t, b, p)
	if !hasBusinessFinding(review, "PERMISSION_EXPANDED", "main", "DIRECT") {
		t.Fatal("missing inherited expansion", review["issues"])
	}
	requirePolicyCode(t, b.fail("intent_set", js(t, p), codeValidation), business.ErrPermission.Error())
	p["business_review"].(policyMap)["permission"] = true
	group["icon"] = "globe"
	b.fail("intent_set", js(t, p), codeConflict)
	if before != dirDigest(t, b.etc) {
		t.Fatal("invalid edit touched saved settings")
	}
	savePolicy(t, b, p)
	saved := b.ok("intent_get", policyMap{})["intent"].(policyMap)["business"].(policyMap)
	if saved["groups"].([]any)[0].(policyMap)["icon"] != "globe" || saved["rules"].([]any)[0].(policyMap)["inherit"] != true {
		t.Fatal("group or binding missing")
	}
	for _, tc := range []struct{ name, target, source string }{
		{"api.game.example", "DIRECT", "independent"},
		{"dl.game.example", "exit:game", "standalone"},
	} {
		q := b.ok("network_review", policyMap{"query": tc.name})["preview"].(policyMap)
		if q["target"] != tc.target || q["dns"] != "pool:fixed" || q["business"].(policyMap)["dns_source"] != tc.source {
			t.Fatal("unexpected route after parent edit", q)
		}
	}
}

func TestPauseGroupRPC(t *testing.T) {
	b, doc, rules := policySetup(t)
	group := policyMap{"id": "game", "name": "游戏 (A)", "icon": "game", "exit": "exit:game"}
	doc["business"].(policyMap)["groups"] = []any{group}
	rules[0].(policyMap)["inherit"] = true
	savePolicy(t, b, policyDraft(doc, 0))
	before := stagePolicy(t, b)
	orig := b.ok("intent_get", policyMap{})["intent"].(policyMap)["business"].(policyMap)
	group["disabled"] = true
	p := policyDraft(doc, 1)
	cur := compiler.DetectMode(b.etc).Intent
	tx := cfgTx{recipe: &compiler.PublicRecipe{Cuts: []compiler.PublicException{{Owner: "rule:payment"}}}}
	candidate := b.ok("intent_get", policyMap{})["intent"].(policyMap)
	candidate["business"].(policyMap)["groups"].([]any)[0].(policyMap)["disabled"] = true
	out := tx.checkBusinessChange(cur, candidate, policyMap{"business_review": policyMap{"mode": "preview"}})
	if check, ok := out["business_review"].(business.ReviewResult); !ok || !check.Blocked || !strings.Contains(js(t, out), "WITHDRAWAL_REQUIRED") {
		t.Fatal("registered owner must be withdrawn first", out)
	}
	requirePolicyCode(t, tx.checkBusinessChange(cur, candidate, policyMap{}), business.ErrBlocked.Error())
	v := previewBusiness(t, b, p)
	if v["blocked"] != false || !hasBusinessFinding(v, "PERMISSION_EXPANDED", "payment", "") {
		t.Fatal("missing fixed-payment review", v["issues"])
	}
	requirePolicyCode(t, b.fail("intent_set", js(t, p), codeValidation), business.ErrPermission.Error())
	p["business_review"].(policyMap)["permission"] = true
	delete(group, "disabled")
	b.fail("intent_set", js(t, p), codeConflict)
	group["disabled"] = true
	b.ok("intent_set", p)
	saved := b.ok("intent_get", policyMap{})["intent"].(policyMap)["business"].(policyMap)
	if saved["groups"].([]any)[0].(policyMap)["disabled"] != true || js(t, orig["rules"]) != js(t, saved["rules"]) ||
		js(t, orig["standalone"]) != js(t, saved["standalone"]) {
		t.Fatal("group pause damaged declarations")
	}
	if content := stagePolicy(t, b); strings.Contains(content, "game.example") || !strings.Contains(content, "chat.example") {
		t.Fatal("incorrect staged traffic or DNS")
	}
	for _, q := range []string{"pay.game.example", "dl.game.example", "chat.example"} {
		res := b.ok("network_review", policyMap{"query": q})["preview"].(policyMap)
		if (res["business"] != nil) != (q == "chat.example") {
			t.Fatal("wrong saved projection", q, res)
		}
	}
	a := map[string]string{"telegram_domain": "tg.example"}
	name := "pay.game.example"
	stagePublic(t, b, a, map[string]string{"telegram_domain": "tg.example", "ads_domain": name})
	result := inspectPublic(t, b, name, policyMap{}, "reviewable")
	query := result["comparison"].(policyMap)["query"].(policyMap)
	after := query["after"].(policyMap)
	if after["traffic"].(policyMap)["source"] != "ads_domain" || after["dns"].(policyMap)["target"] != "BLOCK" || strings.Contains(js(t, query), "rule:payment") {
		t.Fatal("paused service still owned a public conflict", query)
	}
	delete(group, "disabled")
	savePolicy(t, b, policyDraft(doc, 2))
	if content := stagePolicy(t, b); content != before {
		t.Fatal("unpaused YAML changed")
	}
	result = inspectPublic(t, b, name, policyMap{}, "blocked")
	query = result["comparison"].(policyMap)["query"].(policyMap)
	if !strings.Contains(js(t, query), "rule:payment") || !strings.Contains(js(t, query), "DNS_BUSINESS_HIDDEN") {
		t.Fatal("resumed service did not require fresh public review", query)
	}
}
