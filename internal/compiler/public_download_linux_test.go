// SPDX-License-Identifier: GPL-3.0-or-later
//go:build linux

package compiler

import (
	"bytes"
	"fmt"
	"os"
	"reflect"
	"strings"
	"testing"

	"github.com/nbsean/HomeNet/internal/policy"
)

func TestPublicDownloadProof(t *testing.T) {
	for _, src := range []string{"sk_download", "sk_download_extra"} {
		for _, mode := range []string{"default", "fixed", "follow", "independent", "standalone"} {
			t.Run(src+"/"+mode, func(t *testing.T) {
				d := publicDoc("balanced")
				name := "call.game.example"
				service := "telegram_domain"
				before := map[string]string{service: "+.game.example"}
				x := PublicException{name, src, service}
				switch mode {
				case "fixed":
					d["service_routes"] = map[string]any{"telegram": "pool:main"}
				case "follow", "independent", "standalone":
					before = nil
					x.Owner = "rule:G.call"
					dns := "DIRECT"
					if mode == "follow" {
						dns = "follow"
					}
					r := businessRule("G.call", "personal", "suffix", "game.example", "PROXY", dns)
					r["owner"], r["layer"], r["priority"] = "G", 9, 20
					asMap(d["business"])["rules"] = []any{r}
					if mode == "standalone" {
						asMap(d["business"])["standalone"] = []any{map[string]any{"domain": name, "exit": "pool:main"}}
					}
				}
				md := mustV4(t, d)
				d = md.Intent.Doc
				a, _ := downloadIndex(t, d, "a", "ip", before)
				after := map[string]string{src: "+.patch.steam.example\t" + name}
				for k, v := range before {
					after[k] = v
				}
				b, _ := downloadIndex(t, d, "b", "ip", after)
				trial := func(n string) PublicReport {
					return ReviewPublicBatch(d, [2]PublicFile{a, b}, n, []PublicException{x}, PublicException{}, 0, false)
				}
				r := trial(name)
				if !r.DownloadPreview() || !r.Permission || r.PermitCorrection(true, true) || r.Recipe() == nil || r.Recipe().Scope == "" || len(r.Downloads) != 1 {
					t.Fatalf("%s %s %+v %+v", r.State, r.DownloadStatus, r.Query, r.Changes)
				}
				q := r.Query
				if q.Before != q.After || q.Raw.Traffic.Source != src || q.Raw.DNS.Source != src || q.After.Traffic.Source != x.Owner || q.After.DNS.Source != x.Owner {
					t.Fatalf("%+v", q)
				}
				if before == nil && q.After.DNS.DNSMode != mode {
					t.Fatal(q.After)
				}
				if mode == "standalone" && q.After.DNS.Target != "pool:main" {
					t.Fatal(q.After)
				}
				if _, err := CompilePublic(md, skeleton(t), Env{}, b.Receipt, r); err == nil {
					t.Fatal("released preview")
				}
				p, err := publicLayout(md, skeleton(t), Env{}, b.Receipt, &r)
				if err != nil {
					t.Fatal(err)
				}
				if _, err := p.StageChecked(t.TempDir(), sha256Hex(p.YAML)); err == nil {
					t.Fatal("staged")
				}
				root, err := policy.ParseBoundedYAML(p.YAML, policy.MaxRuntimePolicyBytes, 0)
				if err != nil {
					t.Fatal(err)
				}
				if _, ok := modelFromYAML(root); ok {
					t.Fatal("trial accepted by runtime parser")
				}
				// Without a verified registration even a correct private layout
				// remains invalid, whether or not an applied manifest exists.
				path := ConfigPath(t.TempDir())
				if err := os.WriteFile(path, p.YAML, 0600); err != nil {
					t.Fatal(err)
				}
				applied := Manifest{ConfigSHA256: sha256Hex(p.YAML), PublicIndex: b.Receipt}
				for _, has := range []bool{false, true} {
					fs := liveFindings(path, applied, has, md, auditParse{})
					if !hasFail(fs) || len(fs) != 1 || fs[0].Code != "config_unparsable" {
						t.Fatalf("passive audit, manifest %t: %+v", has, fs)
					}
				}
				m, ok := modelWithTrial(root, trialPaths(r, b.Receipt))
				if !ok {
					t.Fatal("trial readback")
				}
				for _, id := range []string{"sk_download", "sk_download_extra"} {
					shape := m.ruleShapes[id]
					if !trialFile(trialPaths(r, b.Receipt), id, shape) || shape.urlSum != "" || shape.interval != "" {
						t.Fatal("unlocked projection", id)
					}
				}
				seen := false
				for i, line := range m.rules {
					if strings.HasPrefix(line, "RULE-SET,"+src+",") {
						seen = i > 0 && m.rules[i-1] == "DOMAIN,"+name+","+resolveRuleTarget(q.Before.Traffic.Target)
					}
				}
				if !seen {
					t.Fatal("traffic anchor")
				}
				dns := false
				for _, run := range publicDNS(t, m) {
					for _, id := range run.Sources {
						if id == src && !dns {
							t.Fatal("late DNS")
						}
						if id == "inline:"+name && !dns {
							dns = run.Target == q.Before.DNS.Target
						}
					}
				}
				if !dns {
					t.Fatal("DNS target")
				}
				again := trial(name)
				repeat, err := publicLayout(md, skeleton(t), Env{}, b.Receipt, &again)
				if err != nil || !bytes.Equal(p.YAML, repeat.YAML) {
					t.Fatal("unstable")
				}
				for _, n := range []string{"other.game.example", "child." + name, "patch.steam.example"} {
					other := trial(n)
					if other.Query.After != *other.Query.Raw {
						t.Fatal("other routes", n)
					}
				}
				r.Downloads[0].Before.DNS.Target = "REJECT"
				if _, hash, _ := PublicInventory(md, skeleton(t), Env{}, b.Receipt, &r); hash != "" {
					t.Fatal("altered proof")
				}
			})
		}
	}
}

func TestPublicDownloadRefusesUnproven(t *testing.T) {
	d := publicDoc("balanced")
	name := "one.msg.example"
	x := PublicException{name, "sk_download", "telegram_domain"}
	old := map[string]string{x.Owner: "+.msg.example"}
	a, _ := downloadIndex(t, d, "a", "ip", old)
	for _, tc := range []struct{ label, source, overlap, terms, reason string }{
		{"same root", x.Source, "", "+.one.msg.example\tone.msg.example", "suffix_coverage"},
		{"suffix only", x.Source, "", "+.one.msg.example", "suffix_coverage"},
		{"ancestor", x.Source, "", "+.msg.example\tone.msg.example", "suffix_coverage"},
		{"second", x.Source, "sk_download_extra", name, "other_claim"},
		{"ad", x.Source, "ads_domain", name, "invalid_exception"},
		{"provider change", "sk_download_extra", "", name, "invalid_exception"},
		{"remove", x.Source, "", "other.example", "invalid_exception"},
		{"missing", x.Source, "", "", "incomplete"},
		{"different owner", x.Source, "paypal_domain", name, "invalid_exception"},
	} {
		t.Run(tc.label, func(t *testing.T) {
			entries := map[string]string{x.Owner: old[x.Owner], tc.source: tc.terms}
			if tc.overlap != "" {
				entries[tc.overlap] = name
			}
			if tc.label == "different owner" {
				delete(entries, x.Owner)
			}
			b, _ := downloadIndex(t, d, "b", "ip", entries)
			r := ReviewPublicFiles(d, [2]PublicFile{a, b}, name, x, 0, false)
			if tc.reason == "suffix_coverage" || tc.reason == "other_claim" {
				if r.Query == nil || r.Query.Raw == nil || r.Query.After != *r.Query.Raw || len(r.Downloads) != 0 || r.Correction != nil || len(r.Changes) == 0 {
					t.Fatal("unproved keep hid the real takeover", r.Query, r.Changes)
				}
				raw := ReviewPublicFiles(d, [2]PublicFile{a, b}, name, PublicException{}, 0, false)
				if !reflect.DeepEqual(raw.Changes, r.Changes) || raw.Total != r.Total || raw.Query.After != r.Query.After {
					t.Fatal("invalid trial changed the batch", tc.label)
				}
			}
			if (r.State != tc.reason && r.DownloadStatus != tc.reason) || r.DownloadPreview() || r.PermitCorrection(true, true) || r.State == "reviewable" || r.Recipe() != nil {
				t.Fatalf("%s %s", r.State, r.DownloadStatus)
			}
		})
	}
	fake := &PublicRecipe{Receipt: a.Receipt, Cuts: []PublicException{x}, Scope: "fake"}
	if r := ReplayPublic(d, [2]PublicFile{a, a}, name, fake, 0); r.State != "invalid_replay" {
		t.Fatal(r.State)
	}
}

func TestPublicDownloadMixed(t *testing.T) {
	md := mustV4(t, publicDoc("balanced"))
	d := md.Intent.Doc
	x := PublicException{"one.msg.example", "sk_download", "telegram_domain"}
	y := PublicException{"pay.example", "ads_domain", "paypal_domain"}
	base := map[string]string{x.Owner: "+.msg.example", y.Owner: y.Domain}
	a, _ := downloadIndex(t, d, "a", "ip", base)
	base[x.Source] = x.Domain
	base[y.Source] = "other.example\tpay.example"
	b, _ := downloadIndex(t, d, "b", "ip", base)
	review := func(file PublicFile, cuts []PublicException, move PublicException) PublicReport {
		return ReviewPublicBatch(d, [2]PublicFile{a, file}, x.Domain, cuts, move, 0, false)
	}
	both := review(b, []PublicException{x, y}, PublicException{})
	if !both.DownloadPreview() || both.Correction == nil || both.Correction.PublicException != y || len(both.Correction.Additional) != 0 || both.PermitPlan(true, true, false) {
		t.Fatal(both.State, both.Correction, both.DownloadStatus)
	}
	expected := len("other.example\n")
	if both.Correction.Digest != sha256Hex([]byte("other.example\n")) {
		t.Fatal("ad correction changed")
	}
	for _, s := range both.Evidence[1].Sources {
		expected += s.TextBytes
	}
	if _, hash, allocated := PublicInventory(md, skeleton(t), Env{}, b.Receipt, &both); hash == "" || allocated != expected {
		t.Fatal("inventory")
	}
	base[x.Source] = "+.one.msg.example\tone.msg.example"
	broad, _ := downloadIndex(t, d, "d", "ip", base)
	mixed := review(broad, []PublicException{x, y}, PublicException{})
	if mixed.State != "blocked" || mixed.DownloadStatus != "suffix_coverage" || mixed.Correction == nil || mixed.Correction.PublicException != y || mixed.Query.After != *mixed.Query.Raw || mixed.Query.After.DNS.Source != x.Source {
		t.Fatal("rejected download should not affect the independent ad trial", mixed.State, mixed.DownloadStatus)
	}
	without := review(b, []PublicException{y}, PublicException{})
	if without.State != "blocked" || without.Query.After.Traffic.Source != x.Source || without.Correction == nil || without.Correction.PublicException != y || without.DownloadStatus != "" {
		t.Fatal("mixed trial lost ad")
	}
	// An independent suffix witness can absorb the exact keep. No ad
	// authorization is transferred and a full new approval is required.
	move := PublicException{"docs.msg.example", x.Source, x.Owner}
	if r := review(b, []PublicException{x, y}, x); r.State != "invalid_order" {
		t.Fatal("exact is not a group witness")
	}
	base[x.Source] = "+.docs.msg.example\tone.msg.example"
	next, _ := downloadIndex(t, d, "c", "ip", base)
	r := review(next, []PublicException{x, y}, move)
	if r.State != "reviewable" || r.Preserve.Replaced != x.Domain || r.Correction.PublicException != y || len(r.Downloads) != 0 || r.PermitPlan(true, true, false) || !r.PermitPlan(true, true, true) {
		t.Fatal(r.State, r.Preserve, r.Correction)
	}
	if _, err := CompilePublic(md, skeleton(t), Env{}, next.Receipt, r); err != nil {
		t.Fatal(err)
	}
}

func TestPublicDownloadEight(t *testing.T) {
	d := publicDoc("balanced")
	data := map[string]string{"telegram_domain": "+.msg.example"}
	a, _ := downloadIndex(t, d, "a", "ip", data)
	var terms []string
	var cuts []PublicException
	for i := 0; i <= PublicMaxExceptions; i++ {
		name := fmt.Sprintf("chat%d.msg.example", i)
		terms = append(terms, name)
		cuts = append(cuts, PublicException{name, "sk_download", "telegram_domain"})
		if len(cuts) < PublicMaxExceptions {
			continue
		}
		data["sk_download"] = strings.Join(terms, "\t")
		b, _ := downloadIndex(t, d, "b", "ip", data)
		r := ReviewPublicBatch(d, [2]PublicFile{a, b}, name, cuts, PublicException{}, 0, false)
		if len(cuts) == PublicMaxExceptions {
			if !r.DownloadPreview() || len(r.Downloads) != 8 || r.State != "blocked" {
				t.Fatal(r.State, r.DownloadStatus)
			}
		} else if r.State != "invalid_exception" {
			t.Fatal(r.State)
		}
	}
}

func trialPaths(r PublicReport, receipt string) map[string]string {
	paths := map[string]string{}
	for _, src := range r.Evidence[1].Sources {
		if src.TextSHA != "" {
			paths[src.ID] = managedPrefix + receipt + "/" + src.ID + "-local-" + src.TextSHA + ".txt"
		}
	}
	return paths
}
