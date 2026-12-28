// SPDX-License-Identifier: GPL-3.0-or-later
package compiler

import (
	"bytes"
	"fmt"
	"os"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/nbsean/HomeNet/tests/indexfixture"
)

// Every active source gets a disjoint synthetic control, including
// classical and runtime GeoSite. Missing is not represented as empty.
func testIndex(t *testing.T, d map[string]any, revision string, terms map[string]string) []byte {
	t.Helper()
	o, ok := publicSequence(d)
	if !ok {
		t.Fatal("unsupported projection")
	}
	paths := map[string]string{}
	for id := range o.active {
		paths[id] = indexPath(id)
	}
	return indexfixture.Build(paths, terms, revision, PublicCatalog)
}

func memoryFile(data []byte) PublicFile {
	return PublicFile{bytes.NewReader(data), int64(len(data)), indexfixture.Receipt(data)}
}

func ReviewPublic(d map[string]any, a, b []byte, name string, x PublicException) PublicReport {
	return ReviewPublicFiles(d, [2]PublicFile{memoryFile(a), memoryFile(b)}, name, x, 0, false)
}

func TestPublicOrderProfiles(t *testing.T) {
	for _, preset := range []string{"balanced", "dedicated", "blank", "minimal", "no_adblock", "fixed", "mix"} {
		t.Run(preset, func(t *testing.T) {
			d := publicDoc(preset)
			g := asMap(d["general"])
			switch preset {
			case "minimal", "no_adblock", "fixed", "mix":
				asMap(d["business"])["preset"] = "balanced"
				switch preset {
				case "fixed":
					d["service_routes"] = map[string]any{"telegram": "LOW_COST"}
				case "mix":
					g["sukka_reject"] = true
				default:
					g["rule_profile"] = preset
				}
			}
			a := testIndex(t, d, "a", map[string]string{"telegram_domain": "tg.example"})
			r := ReviewPublic(d, a, a, "tg.example", PublicException{})
			if r.State != "reviewable" || r.Checked < 1 || len(r.Changes) != 0 {
				t.Fatal(r.State, r.Missing, r.Changes)
			}
			got := r.Query.After
			switch preset {
			case "balanced", "fixed", "mix", "no_adblock":
				target := "PROXY"
				if preset == "fixed" {
					target = "LOW_COST"
					if got.Traffic.Kind != "fixed" {
						t.Fatal(got)
					}
				}
				if got.Traffic.Source != "telegram_domain" || got.Traffic.Target != target || got.DNS.Target != target {
					t.Fatal(got)
				}
			case "blank":
				if got.Traffic.Source == "telegram_domain" {
					t.Fatal(got)
				}
			}
		})
	}
}

func TestPublicF04F07(t *testing.T) {
	d := publicDoc("balanced")
	a := testIndex(t, d, "a", map[string]string{"telegram_domain": "+.tg.example"})
	x := PublicException{"tg.example", "ads_domain", "telegram_domain"}
	for _, id := range []string{"ads_domain", "sk_download", "sk_apple"} {
		b := testIndex(t, d, "b", map[string]string{"telegram_domain": "+.tg.example", id: "+.tg.example"})
		r := ReviewPublic(d, a, b, "tg.example", PublicException{})
		if r.State != "blocked" || r.Query.After.Traffic.Source != id || r.Query.After.DNS.Source != id || len(r.Query.Risks) < 2 {
			t.Fatal(id, r.State, r.Query)
		}
		if id == "ads_domain" && (r.Query.After.Traffic.Target != "REJECT" || r.Query.After.DNS.Target != "BLOCK") {
			t.Fatal(r.Query)
		}
		x.Source = id
		r = ReviewPublic(d, a, b, "tg.example", x)
		want := r.Query.Before
		if id == "sk_download" {
			want = *r.Query.Raw
			if r.DownloadStatus != "suffix_coverage" || want.Traffic.Source != id || want.DNS.Source != id {
				t.Fatal("broad download keep changed the query", r.DownloadStatus, r.Query)
			}
		}
		if r.State != "blocked" || r.Query.After != want {
			t.Fatal(r.State, r.Query)
		}
		found := false
		for _, c := range r.Changes {
			if strings.HasSuffix(c.Domain, ".tg.example") && c.After.Traffic.Source == id {
				found = true
			}
		}
		if !found {
			t.Fatal("sibling uncovered")
		}
	}
}

func TestPublicScopedException(t *testing.T) {
	d := publicDoc("balanced")
	asMap(d["general"])["sukka_reject"] = true
	orig := map[string]string{"telegram_domain": "tg.example"}
	a := testIndex(t, d, "a", orig)
	orig["sk_reject"] = "tg.example"
	x := PublicException{"tg.example", "sk_reject", "telegram_domain"}
	check := func() PublicReport { return ReviewPublic(d, a, testIndex(t, d, "b", orig), "tg.example", x) }
	// Keep the complete hypothetical comparison even though we cannot
	// durably correct a floating source.
	if r := check(); r.State != "blocked" || r.Correction == nil || r.Correction.Form != "unsupported_source" || !r.Permission || r.Query.Before != r.Query.After {
		t.Fatal(r.State, r.Query)
	}
	for _, other := range []string{"sk_download", "ads_domain"} {
		orig[other] = "tg.example"
		r := check()
		if r.State != "blocked" || r.Query.After.Traffic.Source != other || r.Query.After.DNS.Source != other {
			t.Fatal(r.State, r.Query)
		}
		delete(orig, other)
	}
	x.Owner = "paypal_domain"
	if check().State != "invalid_exception" {
		t.Fatal("wrong owner")
	}
	x.Owner = "telegram_domain"
	orig["private_domain"] = "tg.example"
	if check().State != "invalid_exception" {
		t.Fatal("superseded exception accepted")
	}
	delete(orig, "private_domain")
	delete(orig, "telegram_domain")
	if check().State != "invalid_exception" {
		t.Fatal("owner disappeared")
	}
}

func TestPublicSeparateDNSAndPermission(t *testing.T) {
	d := publicDoc("balanced")
	a := testIndex(t, d, "a", map[string]string{"paypal_domain": "pay.example", "ads_domain": "deny.example"})
	b := testIndex(t, d, "b", map[string]string{"paypal_domain": "pay.example", "GEOSITE:paypal@cn": "pay.example"})
	r := ReviewPublic(d, a, b, "pay.example", PublicException{})
	if r.State != "reviewable" || !r.Permission || r.Query.After.Traffic.Target != "DIRECT" || r.Query.After.DNS.Source != "paypal_domain" || r.Query.After.Traffic.Source != "GEOSITE:paypal@cn" {
		t.Fatal(r.State, r.Query)
	}
	r = ReviewPublic(d, a, b, "deny.example", PublicException{})
	if strings.Join(r.Query.Risks, ",") != "RELEASE,DNS_RELEASE" {
		t.Fatal(r.Query)
	}
}

func TestPublicPartialAndBudget(t *testing.T) {
	d := publicDoc("balanced")
	a := testIndex(t, d, "a", map[string]string{"ads_domain": "deny.example"})
	for _, id := range []string{"private_domain", "telegram_domain"} {
		b := testIndex(t, d, "b", map[string]string{"ads_domain": "deny.example", id: ""})
		r := ReviewPublic(d, a, b, "deny.example", PublicException{})
		if r.State != "incomplete" || len(r.Missing) != 1 || r.Missing[0] != id {
			t.Fatal(r)
		}
		for _, hit := range []PublicHit{r.Query.After.Traffic, r.Query.After.DNS} {
			if id == "private_domain" && hit.Unknown != id || id == "telegram_domain" && hit.Source != "ads_domain" {
				t.Fatal(id, hit)
			}
		}
	}
	var names []string
	for i := 0; i < 260; i++ {
		names = append(names, fmt.Sprintf("a%03d.example", i))
	}
	b := testIndex(t, d, "b", map[string]string{"ads_domain": strings.Join(names, "\t")})
	if r := ReviewPublic(d, a, b, "", PublicException{}); r.State != "reviewable" || r.Total != 261 || len(r.Changes) != PublicPage {
		t.Fatal(r.State)
	}
	for _, bad := range []string{"INVALID", "*.example", "a.example\ta.example", "z.example\ta.example", "bad.example\t"} {
		b := testIndex(t, d, "b", map[string]string{"ads_domain": bad})
		if r := ReviewPublic(d, a, b, "", PublicException{}); r.State != "invalid_index" && r.State != "integrity" {
			t.Fatal(bad, r.State)
		}
	}
}

func TestPublicOwnershipAndResolverSafety(t *testing.T) {
	for _, fixed := range []bool{true, false} {
		d := publicDoc("balanced")
		if fixed {
			d["service_routes"] = map[string]any{"telegram": "LOW_COST"}
		}
		host := "transfer.example"
		a := testIndex(t, d, "a", map[string]string{"telegram_domain": host})
		for _, terms := range []map[string]string{
			{"telegram_domain": "other.example"},
			{"ads_domain": host},
			{"telegram_domain": host, "paypal_domain": host},
		} {
			r := ReviewPublic(d, a, testIndex(t, d, "b", terms), host, PublicException{})
			risks := strings.Join(r.Query.Risks, ",")
			if r.State != "blocked" || !strings.Contains(risks, "DNS_OWNER_LOST") || !strings.HasPrefix(risks, "OWNER_LOST") && !strings.Contains(risks, ",OWNER_LOST") {
				t.Fatal(fixed, r.State, r.Query)
			}
		}
		x := PublicException{host, "ads_domain", "telegram_domain"}
		terms := map[string]string{"ads_domain": host, "telegram_domain": host, "paypal_domain": host}
		r := ReviewPublic(d, a, testIndex(t, d, "b", terms), host, x)
		if r.State != "blocked" || r.Query.After.Traffic.Source != "paypal_domain" || !strings.Contains(strings.Join(r.Query.Risks, ","), "EXCEPTION_DESTINATION") {
			t.Fatal(r.State, r.Query)
		}
		terms["private_domain"] = ""
		r = ReviewPublic(d, a, testIndex(t, d, "b", terms), host, x)
		if r.State != "incomplete" || strings.Join(r.Missing, ",") != "private_domain" {
			t.Fatal(r.State, r.Missing)
		}
	}
	d := publicDoc("balanced")
	geo := map[string]string{"GEOSITE:paypal@cn": "china.example"}
	a := testIndex(t, d, "a", geo)
	geo["ads_domain"] = "china.example"
	r := ReviewPublic(d, a, testIndex(t, d, "b", geo), "china.example", PublicException{})
	if r.State != "blocked" || r.Query.Before.Traffic != r.Query.After.Traffic || !strings.Contains(strings.Join(r.Query.Risks, ","), "DNS_BLOCKS_TRAFFIC") {
		t.Fatal(r.State, r.Query)
	}
}

func TestPublicPinnedProvider(t *testing.T) {
	d := publicDoc("balanced")
	d["service_routes"] = map[string]any{"microsoft": "pool:main", "onedrive": "pool:main"}
	a := testIndex(t, d, "a", nil)
	b := testIndex(t, d, "b", map[string]string{"microsoft_domain": "s.example"})
	r := ReviewPublic(d, a, b, "s.example", PublicException{})
	if r.State != "incomplete" || !strings.Contains(strings.Join(r.UnprovenPins, ","), "microsoft_domain") {
		t.Fatal(r.State, r.UnprovenPins)
	}
	same := []byte(strings.Replace(string(a), "\t"+strings.Repeat("a", 40)+"\t", "\t"+strings.TrimSpace(serviceRevision)+"\t", 1))
	if r = ReviewPublic(d, same, same, "", PublicException{}); r.State != "reviewable" {
		t.Fatal(r.State)
	}
}

func TestPublicUnknownAndIndexDrift(t *testing.T) {
	d := publicDoc("balanced")
	a := testIndex(t, d, "a", nil)
	for _, mutant := range []string{
		strings.Replace(string(a), PublicCatalog, strings.Repeat("0", 64), 1),
		strings.Replace(string(a), indexPath("telegram_domain"), indexPath("ads_domain"), 1),
		strings.Replace(string(a), "example.s0.", "example.sx.", 1),
		string(a) + strings.Split(string(a), "\n")[1] + "\n",
	} {
		if r := ReviewPublic(d, a, []byte(mutant), "", PublicException{}); r.State != "invalid_index" && r.State != "integrity" {
			t.Fatal(r.State)
		}
	}
	d["personal_ref"] = "unresolved"
	if r := ReviewPublic(d, a, a, "", PublicException{}); r.State != "unsupported" {
		t.Fatal(r.State)
	}
	delete(d, "personal_ref")
	b := testIndex(t, d, "b", map[string]string{"ads_domain": ""})
	asMap(d["general"])["rule_profile"] = "no_adblock"
	if r := ReviewPublic(d, a, b, "", PublicException{}); r.State != "reviewable" {
		t.Fatal(r.State, r.Missing)
	}
}

func TestPublicFixedRejection(t *testing.T) {
	d := publicDoc("dedicated")
	asMap(d["sensitive"])["hq_ip"] = map[string]any{"pools": []any{}, "fail_closed": true}
	a := testIndex(t, d, "a", map[string]string{"telegram_domain": "+.t.example"})
	r := ReviewPublic(d, a, a, "voice.t.example", PublicException{})
	if r.State != "reviewable" || r.Query.After.Traffic.Target != "REJECT" || r.Query.After.DNS.Target != "BLOCK" {
		t.Fatal(r.State, r.Query)
	}
}

// Named branches span dozens of pages. The only uncovered branch is
// AFTER a long run of explicit children. Query cannot certify the batch.
func TestPublicStreamSiblingAndPoint(t *testing.T) {
	d := publicDoc("balanced")
	root := "tail.example"
	var hosts []string
	for i := 0; i < 12000; i++ {
		hosts = append(hosts, fmt.Sprintf("%06d.%s", i, root))
	}
	version := map[string]string{"telegram_domain": "+." + root + "\t" + strings.Join(hosts, "\t")}
	a := testIndex(t, d, "a", version)
	version["ads_domain"] = "+." + root
	b := testIndex(t, d, "b", version)
	files := [2]PublicFile{memoryFile(a), memoryFile(b)}
	x := PublicException{root, "ads_domain", "telegram_domain"}
	last := ReviewPublicFiles(d, files, root, x, 12000, false)
	if last.State != "blocked" || last.Total != 12002 || last.Query.After != last.Query.Before || !last.Evidence[1].Complete {
		t.Fatal(last.State, last.Total, last.Query)
	}
	// One old ad is withdrawn and 12000 named children plus a sibling are blocked.
	sibling := last.Changes[len(last.Changes)-1]
	if sibling.Domain != "00000a."+root || sibling.After.Traffic.Target != "REJECT" || sibling.After.DNS.Target != "BLOCK" {
		t.Fatal(sibling)
	}
	for _, host := range []string{hosts[0], hosts[11999], "unlisted." + root, root, "nottail.example"} {
		r := ReviewPublicFiles(d, files, host, x, 0, true)
		if r.State != "lookup" || r.Checked != 0 || r.Evidence[1].Complete || r.Evidence[1].Read > 5 || r.Evidence[1].Pages <= 10 {
			t.Fatal(host, r.State, r.Evidence[1].Read)
		}
		want := host != root && strings.HasSuffix(host, "."+root)
		if (r.Query.After.Traffic.Target == "REJECT") != want || (r.Query.After.DNS.Target == "BLOCK") != want {
			t.Fatal(r.Query)
		}
	}
}

func TestPublicEndConflictMatchesSmall(t *testing.T) {
	var many []string
	for i := 0; i < 10020; i++ {
		many = append(many, fmt.Sprintf("aaa%05d.example", i))
	}
	padding := strings.Join(many, "\t")
	for _, fixed := range []bool{false, true} {
		d := publicDoc("balanced")
		asMap(d["general"])["sukka_reject"] = true
		if fixed {
			d["service_routes"] = map[string]any{"telegram": "LOW_COST"}
		}
		host := "zzz.example"
		for _, source := range []string{"sk_apple", "sk_download", "ads_domain", "sk_reject", "dns"} {
			x := PublicException{}
			old := map[string]string{"telegram_domain": host}
			next := map[string]string{"telegram_domain": host, source: host}
			if source == "sk_reject" {
				next["ads_domain"] = host
				x = PublicException{host, "sk_reject", "telegram_domain"}
			}
			if source == "dns" {
				old = map[string]string{"GEOSITE:paypal@cn": host}
				next = map[string]string{"GEOSITE:paypal@cn": host, "ads_domain": host}
			}
			small := ReviewPublic(d, testIndex(t, d, "a", old), testIndex(t, d, "b", next), host, x)
			old["github_domain"], next["github_domain"] = padding, padding
			a, b := testIndex(t, d, "a", old), testIndex(t, d, "b", next)
			r := ReviewPublic(d, a, b, host, x)
			if r.State != "blocked" || small.State != r.State || !reflect.DeepEqual(r.Query, small.Query) || r.Checked < 10000 || r.Total != small.Total {
				t.Fatal(fixed, source, r.State, r.Query, small.Query)
			}
			if source == "sk_reject" && r.Query.After.Traffic.Source != "ads_domain" {
				t.Fatal(r.Query)
			}
			if source == "dns" && !strings.Contains(strings.Join(r.Query.Risks, ","), "DNS_BLOCKS_TRAFFIC") {
				t.Fatal(r.Query)
			}
		}
	}
}

func TestPublicExistingSeparateAndIntegrity(t *testing.T) {
	d := publicDoc("balanced")
	var terms []string
	for i := 0; i < 10010; i++ {
		terms = append(terms, fmt.Sprintf("aaa%05d.example", i))
	}
	text := strings.Join(terms, "\t")
	a := testIndex(t, d, "a", map[string]string{"ads_domain": text, "telegram_domain": text, "paypal_domain": "zzpay.example"})
	b := testIndex(t, d, "b", map[string]string{"ads_domain": text + "\tzzpay.example", "telegram_domain": text, "paypal_domain": "zzpay.example"})
	files := [2]PublicFile{memoryFile(a), memoryFile(b)}
	r := ReviewPublicFiles(d, files, "zzpay.example", PublicException{}, 0, false)
	if r.State != "blocked" || r.Existing != 10010 || r.Total != 1 || r.Changes[0].Domain != "zzpay.example" {
		t.Fatal(r.State, r.Existing, r.Total)
	}
	// Damaging an untouched page cannot make a partial lookup certify the set.
	b[len(b)-2] ^= 1
	p := ReviewPublicFiles(d, files, terms[0], PublicException{}, 0, true)
	if p.State != "lookup" || p.Query.After.DNS.Target != "BLOCK" || p.Evidence[1].Complete {
		t.Fatal(p.State)
	}
	for _, only := range []bool{false, true} {
		q := ReviewPublicFiles(d, files, "zzpay.example", PublicException{}, 0, only)
		if q.State != "integrity" && q.State != "invalid_index" || q.Query != nil {
			t.Fatal(q.State)
		}
	}
	if q := ReviewPublicFiles(d, files, "", PublicException{}, 0, false); q.State != "integrity" || q.Total != 0 {
		t.Fatal(q.State)
	}
}

func TestPublicProofBounds(t *testing.T) {
	d := publicDoc("balanced")
	a := testIndex(t, d, "a", nil)
	g, state := readIndex(memoryFile(a))
	if state != "" {
		t.Fatal(state)
	}
	o, _ := publicSequence(d)
	var result PublicReport
	if reason := o.sweep(g, g, nil, 0, &result, time.Now().Add(-time.Second)); reason != "budget" || result.Checked != 0 {
		t.Fatal("deadline")
	}
	// Re-pinning an internally inconsistent directory must not turn an
	// inaccurate count or a forged normalized digest into a complete proof.
	s := g.order[0]
	for _, pair := range [][2]string{
		{"\t1\t" + s.Projection, "\t2\t" + s.Projection},
		{s.Projection, strings.Repeat("a", 64)},
	} {
		broken := []byte(strings.Replace(string(a), pair[0], pair[1], 1))
		if r := ReviewPublic(d, broken, broken, "", PublicException{}); r.State != "integrity" {
			t.Fatal(r.State)
		}
	}
	bad := testIndex(t, d, "b", map[string]string{"ads_domain": strings.Repeat("x.", 48) + "deep.example"})
	if r := ReviewPublic(d, a, bad, "", PublicException{}); r.State != "integrity" && r.State != "invalid_index" {
		t.Fatal("public depth cap removed")
	}
}

func TestPublicGapVocabulary(t *testing.T) {
	for _, code := range strings.Fields(publicGapCodes) {
		if _, ok := sourceInfo([]string{"I", "cn_ip", "geo/geoip/cn.mrs", "-", code}); !ok {
			t.Fatal(code)
		}
		if _, ok := sourceInfo([]string{"S", "telegram_domain", indexPath("telegram_domain"), "-", code, "0", "-"}); !ok {
			t.Fatal(code)
		}
	}
	if _, ok := sourceInfo([]string{"I", "cn_ip", "geo/geoip/cn.mrs", "-", "OTHER_FAILURE"}); ok {
		t.Fatal("unrecognized code")
	}
}

func TestPublicReplaySharedHandleOnly(t *testing.T) {
	doc := publicDoc("balanced")
	b := testIndex(t, doc, "a", map[string]string{"telegram_domain": "msg.example"})
	f := memoryFile(b)
	open := func(data []byte) PublicFile {
		dst, err := os.CreateTemp(t.TempDir(), "index")
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { dst.Close() })
		if _, err = dst.Write(data); err != nil {
			t.Fatal(err)
		}
		return PublicFile{dst, f.Size, f.Receipt}
	}
	a := open(b)
	pair := [2]PublicFile{a, a}
	var prepared preparedReview
	prepared.prepare(doc, pair, "", nil, PublicException{}, 0, false, reviewBase{})
	if prepared.a == nil || prepared.a != prepared.b {
		t.Fatal("did not share one handle")
	}
	check := func(second PublicFile) PublicReport {
		return ReplayPublic(doc, [2]PublicFile{a, second}, "msg.example", nil, 0)
	}
	r := check(a)
	s := check(open(b))
	if r.State != "reviewable" || s.State != r.State || !reflect.DeepEqual(r.Query, s.Query) {
		t.Fatal(r.State, s.State)
	}
	bad := bytes.Clone(b)
	bad[len(bad)-2] ^= 1
	if check(open(bad)).State == "reviewable" {
		t.Fatal("trusted receipt instead of reading second input")
	}
}
