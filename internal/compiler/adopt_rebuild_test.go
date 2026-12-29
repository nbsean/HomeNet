// SPDX-License-Identifier: GPL-3.0-or-later
package compiler

import (
	"encoding/json"
	"fmt"
	"os"
	"runtime"
	"strconv"
	"strings"
	"testing"

	"github.com/nbsean/HomeNet/internal/intent"
	"github.com/nbsean/HomeNet/internal/policy"
)

// The public shapes are synthetic. A range only abbreviates consecutive
// numbered .invalid records with the same type, flags and exit.
func templateInput(t *testing.T, key string) AdoptInput {
	t.Helper()
	data, err := os.ReadFile("testdata/adopt/" + key + ".case")
	if err != nil {
		t.Fatal(err)
	}
	var s strings.Builder
	for _, row := range strings.Split(strings.TrimSuffix(strings.ReplaceAll(string(data), "\r", ""), "\n"), "\n") {
		if !strings.HasPrefix(row, "@") {
			s.WriteString(strings.ReplaceAll(row, "@CANARY_UUID@", canaryUUID()) + "\n")
			continue
		}
		span, body, _ := strings.Cut(row, " ")
		var first, last int
		if _, err := fmt.Sscanf(span, "@%d-%d", &first, &last); err != nil || last < first || last > 20000 {
			t.Fatal("invalid fixture range")
		}
		for i := first; i <= last; i++ {
			s.WriteString(strings.Replace(body, "%d", strconv.Itoa(i), 1) + "\n")
		}
	}
	return AdoptInput{Config: []byte(s.String()), UCI: genericUCI(), Subscriptions: map[string]string{"airport": "https://source.invalid/sub"}}
}

// Count warm operations separately from retained memory. Never retain a
// generation, credentials, provider reader or YAML tree between iterations.
func TestAdoptCompileAuditRetention(t *testing.T) {
	p, md := reportPaths(t)
	skel := skeleton(t)
	in := templateInput(t, "3loyal")
	in.Running = in.Config
	work := func() {
		if ad := Adopt(in); len(ad.Errors) > 0 || ad.Report["blockers"] != float64(0) {
			t.Fatal("preview failed")
		}
		if _, err := Compile(md, skel); err != nil {
			t.Fatal(err)
		}
		if Audit(p)["pass"] != true {
			t.Fatal("audit failed")
		}
	}
	sample := func() (int64, int, int) {
		runtime.GC()
		runtime.GC()
		var m runtime.MemStats
		runtime.ReadMemStats(&m)
		fd, _ := os.ReadDir("/proc/self/fd")
		return int64(m.HeapAlloc), runtime.NumGoroutine(), len(fd)
	}
	if n := testing.AllocsPerRun(3, work); n > 75000 {
		t.Fatalf("combined allocations: %.0f", n)
	}
	h, g, f := sample()
	for range 4 {
		for range 50 {
			work()
		}
		h1, g1, f1 := sample()
		t.Log("heap, goroutines, fds", h1-h, g1-g, f1-f)
		if h1-h > 2<<20 || g1-g > 2 || f1-f > 2 {
			t.Fatal("growth after preview, compilation and audit")
		}
	}
}

func TestAdoptBuiltinConsentAndGuardedDefault(t *testing.T) {
	base, _, _ := strings.Cut(genericPlain, "\nrules:")
	run := func(rules string) Adoption {
		return Adopt(AdoptInput{Config: []byte(base + "\nrules:\n  - " + rules + "\n"), UCI: genericUCI()})
	}
	for _, rule := range []string{"GEOIP,CN,DIRECT", "GEOSITE,private,DIRECT", "IP-CIDR,192.168.0.0/16,DIRECT"} {
		a := run(rule + "\n  - MATCH,PROXY")
		if !strings.Contains(strings.Join(toStrings(a.Report["signoff"]), ","), "service_rebuild") {
			t.Fatal("missing DNS/coverage review")
		}
	}
	if run("MATCH,REJECT").Report["blockers"] == float64(0) {
		t.Fatal("default reject weakened")
	}
}

func TestAdoptPublicShapes(t *testing.T) {
	for i, k := range []string{"1online", "1full", "1mini", "2sub", "3loyal", "4mrs", "5simple", "6smart"} {
		t.Run(k, func(t *testing.T) {
			in := templateInput(t, k)
			ad := Adopt(in)
			bill := asMap(ad.Report["rebuild"])
			if len(ad.Errors) > 0 || bill == nil {
				t.Fatal("preview failed")
			}
			if i < 4 {
				if ad.Report["blockers"] != float64(1) || bill["clean_available"] != true || dropCodes(ad.Report)["custom_rules"] != "blocker:too_many_rules" {
					t.Fatal("expected bounded refusal", dropCodes(ad.Report))
				}
				prev := ad.Report["confirm"]
				in.Clean = true
				ad = Adopt(in)
				bill = asMap(ad.Report["rebuild"])
				if ad.Report["confirm"] == prev || bill["clean"] != true || bill["discarded"] != bill["expanded"] || len(listField(ad.Doc, "custom_rules"))+len(listField(ad.Doc, "rule_sets")) != 0 || !strings.Contains(strings.Join(toStrings(ad.Report["signoff"]), ","), "discard_expanded") {
					t.Fatal("clean must be explicit and complete")
				}
			}
			raw, _ := json.Marshal(ad.Report)
			t.Logf("source %.0f expanded %.0f duplicates %.0f discard %.0f absorbed %.0f dropped %.0f sets %d preview %d", bill["source"], bill["expanded"], bill["duplicates"], bill["discarded"], bill["absorbed"], bill["dropped"], len(listField(ad.Doc, "rule_sets")), len(raw))
			if len(raw) > 48*1024 || strings.Contains(string(raw), ".invalid") || strings.Contains(string(raw), "://") || strings.Contains(string(raw), canaryUUID()) {
				t.Fatal("report size/privacy")
			}
			if k == "6smart" {
				if ad.Report["blockers"] == float64(0) || !strings.Contains(string(raw), "inline_smart_unsupported") {
					t.Fatal("non-equivalent Smart must block", dropCodes(ad.Report))
				}
				return
			}
			if ad.Report["blockers"] != float64(0) {
				t.Fatal("blocked", dropCodes(ad.Report))
			}
			if k == "4mrs" && bill["dropped"] != float64(0) {
				t.Fatal("direct alias dropped")
			}
			text := compileAdopted(t, ad)
			if strings.Contains(text, "sub_sub_") || strings.Contains(text, "自建-pool_") {
				t.Fatal("doubled prefix")
			}
		})
	}
}

func TestAdoptRuleThresholdAndPreviewBinding(t *testing.T) {
	base, _, _ := strings.Cut(genericPlain, "\nrules:")
	var buf strings.Builder
	buf.WriteString(base + "\nrules:\n")
	line := func(s string) { buf.WriteString("  - DOMAIN," + s + ".invalid,DIRECT\n") }
	for i := 0; i < intent.MaxRules; i++ {
		line(strconv.Itoa(i))
	}
	line("0")
	in := AdoptInput{Config: []byte(buf.String() + "  - MATCH,PROXY\n"), UCI: genericUCI()}
	a := Adopt(in)
	if len(listField(a.Doc, "custom_rules")) != 256 || a.Report["blockers"] != float64(0) {
		t.Fatal("256 plus duplicate")
	}
	in.Clean = true
	if Adopt(in).Report["blockers"] == float64(0) {
		t.Fatal("arbitrary clean request")
	}
	line("exception")
	in.Config = []byte(buf.String() + "  - MATCH,PROXY\n")
	ad := Adopt(in)
	if ad.Report["blockers"] != float64(0) {
		t.Fatal("257 opt in", dropCodes(ad.Report))
	}
	in.Config = []byte(strings.Replace(string(in.Config), "exception", "different", 1))
	if Adopt(in).Report["confirm"] == ad.Report["confirm"] {
		t.Fatal("masked source change did not expire approval")
	}
	in.Clean = false
	if Adopt(in).Report["blockers"] == float64(0) {
		t.Fatal("silent clean")
	}
}

func TestAdoptProvidersBoundary(t *testing.T) {
	base, _, _ := strings.Cut(genericPlain, "\nrules:")
	for _, n := range []int{64, 65} {
		var sets, rules strings.Builder
		for i := 0; i < n; i++ {
			fmt.Fprintf(&sets, "  set%d: {type: http, behavior: domain, format: mrs, url: https://rules.invalid/%d.mrs}\n", i, i)
			fmt.Fprintf(&rules, "  - RULE-SET,set%d,PROXY\n", i)
		}
		in := AdoptInput{Config: []byte(base + "\nrule-providers:\n" + sets.String() + "rules:\n" + rules.String() + "  - MATCH,PROXY\n"), UCI: genericUCI()}
		ad := Adopt(in)
		if (ad.Report["blockers"] == float64(0)) != (n == 64) || len(listField(ad.Doc, "rule_sets")) != n {
			t.Fatal("set limit", n, dropCodes(ad.Report))
		}
		if n == 64 {
			compileAdopted(t, ad)
		}
	}
}

func TestAdoptSourceProof(t *testing.T) {
	for _, same := range []bool{true, false} {
		base, _, _ := strings.Cut(genericPlain, "\nrules:")
		url := ruleProviderBase + "geosite/netflix.mrs"
		if !same {
			url = "https://mirror.invalid/unknown.mrs"
		}
		in := AdoptInput{Config: []byte(base + "\nrule-providers:\n  netflix: {type: http, behavior: domain, format: mrs, url: " + url + "}\nrules:\n  - DOMAIN,private.invalid,DIRECT\n  - RULE-SET,netflix,PROXY\n  - MATCH,PROXY\n"), UCI: genericUCI()}
		ad := Adopt(in)
		if (len(listField(ad.Doc, "rule_sets")) == 0) != same || (asMap(ad.Doc["service_routes"])["netflix"] == "PROXY") != same || len(listField(ad.Doc, "custom_rules")) < 1 {
			t.Fatal("provider provenance")
		}
		compileAdopted(t, ad)
	}
}

func TestAdoptFullBudget(t *testing.T) {
	in := templateInput(t, "1full")
	in.Running = in.Config
	runtime.GC()
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	ad := Adopt(in)
	runtime.ReadMemStats(&after)
	if asMap(ad.Report["rebuild"])["clean_available"] != true || after.TotalAlloc-before.TotalAlloc > 45<<20 || after.Mallocs-before.Mallocs > 350000 {
		t.Fatalf("expanded table allocations: %d bytes, %d objects", after.TotalAlloc-before.TotalAlloc, after.Mallocs-before.Mallocs)
	}
}

func TestAdoptOrderEvidence(t *testing.T) {
	base, _, _ := strings.Cut(genericPlain, "\nrules:")
	in := AdoptInput{Config: []byte(base + "\nrules:\n  - DOMAIN,probe.invalid,DIRECT\n  - GEOSITE,netflix,PROXY\n  - MATCH,PROXY\n"), UCI: genericUCI(), ReadCache: func(path string) []byte {
		if strings.HasSuffix(path, "netflix_domain.mrs") {
			return []byte("probe.invalid\n")
		}
		return nil
	}}
	ad := Adopt(in)
	risks := listField(asMap(ad.Report["rebuild"]), "shadowed")
	if len(risks) != 1 || asMap(risks[0])["layer"] != float64(11) || asMap(risks[0])["pos"] != float64(1) || !strings.Contains(strings.Join(toStrings(ad.Report["signoff"]), ","), "rule_order_review") {
		t.Fatal("ranked service evidence", risks)
	}
	in.ReadCache = nil
	if ad.Report["confirm"] == Adopt(in).Report["confirm"] {
		t.Fatal("changed evidence reused")
	}
}

func TestAdoptNamesRepeatable(t *testing.T) {
	in := templateInput(t, "5simple")
	ad := Adopt(in)
	for i := 0; i < 100; i++ {
		next := Adopt(in)
		if next.Report["confirm"] != ad.Report["confirm"] || mustJSON(t, next.Doc) != mustJSON(t, ad.Doc) {
			t.Fatal("unstable import")
		}
	}
}

func TestAdoptSensitiveDefault(t *testing.T) {
	base, _, _ := strings.Cut(genericPlain, "\nrules:")
	in := AdoptInput{Config: []byte(base + "\nrules:\n  - GEOSITE,openai,PROXY\n  - GEOSITE,paypal,PROXY\n  - MATCH,PROXY\n"), UCI: genericUCI()}
	a := Adopt(in)
	for _, key := range []string{"ai", "hq_ip"} {
		s := asMap(asMap(a.Doc["sensitive"])[key])
		if s["fail_closed"] != true || s["fallback"] != "REJECT" || len(listField(s, "pools")) != 0 {
			t.Fatal("weakened fail-closed")
		}
	}
	text := compileAdopted(t, a)
	for _, key := range []string{"openai", "paypal"} {
		if !strings.Contains(text, "RULE-SET,"+key+"_domain,REJECT") {
			t.Fatal("unguarded service", key)
		}
	}
}

func TestAdoptRejectsUnsafeGraphAndDedupesPrivateSets(t *testing.T) {
	for _, bad := range []string{"[DIRECT, PROXY]", "[DIRECT, missing]"} {
		src := strings.Replace(genericPlain, "[Auto, Fallback, DIRECT]", bad, 1)
		if adoptGeneric(t, src, genericUCI(), nil).Report["blockers"] == float64(0) {
			t.Fatal("invalid edge")
		}
	}
	base, _, _ := strings.Cut(genericPlain, "\nrules:")
	const spec = ": {type: http, behavior: domain, format: mrs, url: 'https://unknown.invalid/own.mrs?token=fake'}\n"
	src := base + "\nrule-providers:\n  alpha" + spec + "  beta" + spec + "rules:\n  - RULE-SET,alpha,PROXY\n  - RULE-SET,beta,REJECT\n  - MATCH,PROXY\n"
	a := adoptGeneric(t, src, genericUCI(), nil)
	if len(listField(a.Doc, "rule_sets")) != 1 || len(listField(a.Doc, "custom_rules")) != 2 || len(a.Creds) != 2 || strings.Contains(mustJSON(t, a.Report), "token=") {
		t.Fatal("provider identity or redaction")
	}
	compileAdopted(t, a)
}

func TestAdoptProviderFootprint(t *testing.T) {
	for _, mode := range []string{"base", "balanced", "dedicated", "disabled", "empty", "blank"} {
		d := fixtureDoc()
		preset := mode
		if mode == "disabled" || mode == "empty" {
			preset = "dedicated"
			asMap(d["general"])["disabled_rules"] = map[string]any{"google": true}
		}
		if mode == "empty" {
			asMap(d["sensitive"])["hq_ip"] = map[string]any{"pools": []any{}, "fail_closed": true}
		}
		if mode != "base" {
			d["business"] = map[string]any{"preset": preset, "rules": []any{}}
		}
		v := mustCompile(t, mustV4(t, d))
		root, err := policy.ParseBoundedYAML(v.text, policy.MaxRuntimePolicyBytes, 0)
		if err != nil {
			t.Fatal(err)
		}
		rp := get(root, "rule-providers")
		m := reparseText(t, string(v.text))
		used, urls := map[string]bool{}, map[string]bool{}
		refs := func(rules []string) {
			for _, s := range rules {
				if n, _, ok := ruleSetRef(s); ok {
					used[n] = true
				}
			}
		}
		refs(m.rules)
		for _, ss := range m.subRules {
			refs(ss)
		}
		count := 0
		for _, name := range rp.Keys() {
			p := get(rp, name)
			if scalar(get(p, "format")) != "mrs" {
				continue
			}
			url := scalar(get(p, "url"))
			if !used[name] || url != "" && urls[url] || name == "google_domain" && (mode == "disabled" || mode == "empty") {
				t.Fatal("unused, disabled or duplicate MRS", mode)
			}
			urls[url] = true
			count++
		}
		t.Log(mode, count)
	}
}
