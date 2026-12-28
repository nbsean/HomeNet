// SPDX-License-Identifier: GPL-3.0-or-later
//go:build linux

package compiler

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/nbsean/HomeNet/tests/indexfixture"
)

// Inject synthetic no-resolve evidence into an otherwise complete domain
// index. The domains themselves double as deterministic synthetic asset bytes.
func previewIndex(t *testing.T, d map[string]any, rev, ip string, ad ...string) (PublicFile, map[string]string) {
	return downloadIndex(t, d, rev, ip, nil, ad...)
}
func downloadIndex(t *testing.T, d map[string]any, rev, ip string, extra map[string]string, ad ...string) (PublicFile, map[string]string) {
	o, ok := publicSequence(d)
	if !ok {
		t.Fatal("plan")
	}
	values := map[string]string{}
	for id := range o.active {
		values[id] = strings.ReplaceAll(strings.ReplaceAll(id, "_", "-"), ":", "-") + ".example"
	}
	values["GEOSITE:paypal@cn"] = "runtime.example"
	if len(ad) != 0 {
		values["ads_domain"] = ad[0]
	}
	for id, v := range extra {
		values[id] = v
	}
	raw := testIndex(t, d, rev, values)
	return memoryFile(indexfixture.WithIP(t, raw, ip)), values
}

func TestPublicPreviewBinding(t *testing.T) {
	d := publicDoc("balanced")
	md := mustV4(t, d)
	f, _ := previewIndex(t, md.Intent.Doc, "a", "ip")
	g, _ := previewIndex(t, md.Intent.Doc, "b", "ip")
	pair := [2]PublicFile{f, g}
	review := ReviewPublicFiles(md.Intent.Doc, pair, "", PublicException{}, 0, false)
	check := func(label string, m Mode, r PublicReport, receipt string, ok bool) {
		t.Helper()
		_, err := CompilePublic(m, skeleton(t), Env{}, receipt, r)
		if (err == nil) != ok {
			t.Fatalf("%s: %v %s", label, err, r.State)
		}
	}
	check("valid", md, review, g.Receipt, true)
	check("old receipt", md, review, f.Receipt, false)
	d["service_routes"] = map[string]any{"telegram": "LOW_COST"}
	check("changed configuration", mustV4(t, d), review, g.Receipt, false)
	md.Intent.Doc["service_routes"] = d["service_routes"]
	check("stale cached intent hash", md, review, g.Receipt, false)
	md = mustV4(t, publicDoc("balanced"))
	for i := range pair {
		r := ReviewPublicFiles(md.Intent.Doc, pair, "", PublicException{}, 0, false)
		r.Evidence[i].Converter = strings.Repeat("1", 64)
		check("mutated evidence", md, r, g.Receipt, false)
	}
	h, _ := previewIndex(t, md.Intent.Doc, "a", "another")
	changed := ReviewPublicFiles(md.Intent.Doc, [2]PublicFile{f, h}, "", PublicException{}, 0, false)
	if changed.State != "reviewable" {
		t.Fatal("IP-only gap should not change domain analysis")
	}
	check("IP blob changed in same revision", md, changed, h.Receipt, false)
}

func TestPublicPreviewFileReadback(t *testing.T) {
	md := mustV4(t, publicDoc("balanced"))
	f, values := previewIndex(t, md.Intent.Doc, "a", "ip")
	review := ReviewPublicFiles(md.Intent.Doc, [2]PublicFile{f, f}, "", PublicException{}, 0, false)
	out, err := CompilePublic(md, skeleton(t), Env{}, f.Receipt, review)
	if err != nil {
		t.Fatal(err, review.State)
	}
	plain := mustCompile(t, md)
	for _, part := range []string{"\nrule-providers:", "\nrules:"} {
		before, after := string(plain.text), string(out.YAML)
		a, b, found := strings.Cut(before, part)
		c, d, ok := strings.Cut(after, part)
		if !found || !ok || part == "\nrules:" && b != d || part != "\nrules:" && a != c {
			t.Fatal("rules or DNS drift")
		}
	}
	root := t.TempDir()
	write := func(path string, b []byte) {
		t.Helper()
		if os.MkdirAll(filepath.Dir(path), 0700) != nil || os.WriteFile(path, b, 0600) != nil {
			t.Fatal("fixture")
		}
	}
	file, actual := filepath.Join(root, "expected"), filepath.Join(root, "readback")
	write(file, out.YAML)
	write(actual, out.YAML)
	count := 0
	sample := ""
	for rel, sum := range out.Assets {
		if !strings.HasPrefix(rel, "rule_provider/hn5-") {
			continue
		}
		count++
		base := filepath.Base(rel)
		id := strings.TrimSuffix(base, "-"+sum+".mrs")
		blob := []byte(values[id])
		if sha256Hex(blob) != sum {
			t.Fatal("identity", id)
		}
		sample = filepath.Join(root, rel)
		write(sample, blob)
	}
	if count == 0 || count != bytes.Count(out.YAML, []byte("    type: file\n")) {
		t.Fatal("no controlled files")
	}
	drift := func() bool { return hasFail(VerifyRuntime(file, actual, md, false, root)) }
	if drift() {
		t.Fatal("initial readback")
	}
	for _, pair := range [][2]string{{f.Receipt, strings.Repeat("1", 64)}, {"type: file", "type: http"}, {"type: file", "type: file\n    interval: 30"}, {"type: file", "type: file\n    url: \"https://invalid.example\""}, {"type: file\n    behavior: domain", "type: file\n    behavior: ipcidr"}, {"type: file\n    behavior: domain\n    format: mrs", "type: file\n    behavior: domain\n    format: text"}} {
		write(actual, bytes.Replace(out.YAML, []byte(pair[0]), []byte(pair[1]), 1))
		if !drift() {
			t.Error("accepted", pair[1])
		}
	}
	write(actual, out.YAML)
	good, _ := os.ReadFile(sample)
	write(sample, bytes.Repeat([]byte{'x'}, len(good)))
	if !drift() {
		t.Error("same length")
	}
	write(sample, good)
	if drift() {
		t.Error("retry")
	}
	if err := os.Chmod(filepath.Dir(sample), 0770); err != nil || !drift() {
		t.Fatal("writable generation")
	}
}

func TestPublicCutBoundToActualOutput(t *testing.T) {
	for _, mode := range []string{"default", "fixed", "singleton", "closed"} {
		t.Run(mode, func(t *testing.T) {
			d := publicDoc("balanced")
			if mode == "fixed" {
				d["service_routes"] = map[string]any{"telegram": "LOW_COST"}
			}
			if mode == "closed" {
				asMap(d["business"])["preset"] = "dedicated"
				asMap(d["sensitive"])["hq_ip"] = map[string]any{"pools": []any{}, "fail_closed": true}
			}
			md := mustV4(t, d)
			doc := md.Intent.Doc
			const host = "telegram-domain.example"
			x := PublicException{host, "ads_domain", "telegram_domain"}
			terms := "+.tail.example\tother.example\ttail.example\t" + host
			if mode == "singleton" {
				terms = host
			}
			a, _ := previewIndex(t, doc, "a", "ip")
			b, _ := previewIndex(t, doc, "b", "ip", terms)
			pair := [2]PublicFile{a, b}
			r := ReviewPublicFiles(doc, pair, host, x, 0, false)
			if r.State != "reviewable" || r.Correction == nil || !r.Permission || r.Query.After != r.Query.Before {
				t.Fatal(r.State, r.Query, r.Correction)
			}
			if mode == "closed" && (r.Query.After.Traffic.Target != "REJECT" || r.Query.After.DNS.Target != "BLOCK") {
				t.Fatal(r.Query)
			}
			compile := func() (PublicPreview, error) { return CompilePublic(md, skeleton(t), Env{}, b.Receipt, r) }
			if r.PermitCorrection(false, true) || r.PermitCorrection(true, false) {
				t.Fatal("combined consent")
			}
			if _, e := compile(); e == nil {
				t.Fatal("preview without both consents")
			}
			if !r.PermitCorrection(true, true) {
				t.Fatalf("consent %v", r.Correction)
			}
			out, e := compile()
			if e != nil {
				t.Fatal("compile", e)
			}
			orig := "rule_provider/hn5-" + b.Receipt + "/ads_domain-" + sha256Hex([]byte(terms)) + ".mrs"
			if out.Assets[orig] == "" || bytes.Contains(out.YAML, []byte(orig)) {
				t.Fatal("raw asset no longer checked or used unchanged")
			}
			rel, sum, n := out.Derived()
			if mode == "singleton" {
				if rel != "" || bytes.Contains(out.YAML, []byte("ads_domain")) || r.Correction.Form != "omit_empty" {
					t.Fatal("empty reference")
				}
			} else {
				var dst bytes.Buffer
				if !out.WriteDerived(&dst) || n != dst.Len() || sum != sha256Hex(dst.Bytes()) || dst.String() != "other.example\ntail.example\n+.tail.example\n" {
					t.Fatal(dst.String(), sum, n)
				}
				if !bytes.Contains(out.YAML, []byte("format: text\n    path: \"./"+rel+"\"")) {
					t.Fatal("format/path")
				}
				normal := mustCompile(t, md)
				for _, key := range []string{"\nrule-providers:", "\nrules:"} {
					before, after, _ := strings.Cut(string(normal.text), key)
					a, b, _ := strings.Cut(string(out.YAML), key)
					if key == "\nrules:" && b != after || key != "\nrules:" && a != before {
						t.Fatal("rules/DNS ordering drift")
					}
				}
				raw := make([]byte, b.Size)
				b.Reader.ReadAt(raw, 0)
				raw[len(raw)-2] ^= 1
				out.index.Reader = bytes.NewReader(raw)
				if out.WriteDerived(&dst) {
					t.Fatal("index changed after review")
				}
			}
			r.Correction.Owner = "new-owner"
			if _, e := compile(); e == nil {
				t.Fatal("forged cut")
			}
		})
	}
}

func TestPublicCutRefusesBroadOrUncontrolled(t *testing.T) {
	d := publicDoc("balanced")
	a := testIndex(t, d, "a", map[string]string{"telegram_domain": "tg.example"})
	x := PublicException{"tg.example", "ads_domain", "telegram_domain"}
	for _, v := range []string{"+.tg.example", "+.tg.example\ttg.example"} {
		b := testIndex(t, d, "b", map[string]string{"telegram_domain": x.Domain, x.Source: v})
		r := ReviewPublic(d, a, b, x.Domain, x)
		if r.State != "blocked" || r.Correction == nil || r.Correction.Form != "suffix_coverage" || r.PermitCorrection(true, true) {
			t.Fatal(r.State, r.Correction)
		}
	}
	b := testIndex(t, d, "b", map[string]string{"telegram_domain": x.Domain, x.Source: x.Domain, "sk_download": x.Domain})
	r := ReviewPublic(d, a, b, x.Domain, x)
	if r.State != "blocked" || r.Query.After.DNS.Source != "sk_download" || r.Query.After.Traffic.Source != "sk_download" || r.PermitCorrection(true, true) {
		t.Fatal("next source", r.State, r.Query)
	}
	x.Source = "sk_download"
	b = testIndex(t, d, "b", map[string]string{"telegram_domain": x.Domain, x.Source: x.Domain})
	r = ReviewPublic(d, a, b, x.Domain, x)
	if r.State != "blocked" || r.Correction != nil || r.DownloadStatus != "runtime_guard_required" || r.PermitCorrection(true, true) {
		t.Fatal("floating", r.State, r.DownloadStatus, r.Query)
	}
}

func TestPublicCutWriterBudget(t *testing.T) {
	g := &generation{bits: map[string]uint64{"ads_domain": 1}, evidence: &IndexEvidence{Sources: []SourceEvidence{{ID: "ads_domain", Status: "META", Count: 2}}}}
	w := newCorrection(g, PublicException{"tg.example", "ads_domain", "telegram_domain"}, nil)
	w.row(predicate{"example.tg.", 1, 0})
	w.Bytes = (8 << 20) - 1
	w.row(predicate{"example.other.", 1, 0})
	if w.result().Form != "budget" || w.result().Digest != "" {
		t.Fatal("budget")
	}
}

func TestPublicBatchPreview(t *testing.T) {
	md := mustV4(t, publicDoc("balanced"))
	d := md.Intent.Doc
	a, values := previewIndex(t, d, "a", "ip")
	one := PublicException{values["telegram_domain"], "ads_domain", "telegram_domain"}
	two := PublicException{values["paypal_domain"], "ads_domain", "paypal_domain"}
	for _, tail := range []string{"", "\t+.retained.example"} {
		b, _ := previewIndex(t, d, "b", "ip", strings.TrimPrefix(tail+"\t"+two.Domain+"\t"+one.Domain, "\t"))
		r := ReviewPublicBatch(d, [2]PublicFile{a, b}, two.Domain, []PublicException{one, two}, PublicException{}, 0, false)
		if r.State != "reviewable" || r.Query.After != r.Query.Before || r.Correction == nil || len(r.Correction.Additional) != 1 {
			t.Fatal(r.State, r.Query, r.Correction)
		}
		build := func() (PublicPreview, error) { return CompilePublic(md, skeleton(t), Env{}, b.Receipt, r) }
		if _, err := build(); err == nil || !r.PermitCorrection(true, true) {
			t.Fatal("missing consent")
		}
		out, err := build()
		if err != nil {
			t.Fatal(err)
		}
		r.Correction.Additional[0].Owner = one.Owner
		if _, err := build(); err == nil {
			t.Fatal("second item mutated")
		}
		var buf bytes.Buffer
		if tail == "" {
			if r.Correction.Form != "omit_empty" || bytes.Contains(out.YAML, []byte("ads_domain")) || out.WriteDerived(&buf) {
				t.Fatal("empty removal")
			}
		} else if !out.WriteDerived(&buf) || buf.String() != "+.retained.example\n" {
			t.Fatal("altered materialization")
		}
	}
}
