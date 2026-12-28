// SPDX-License-Identifier: GPL-3.0-or-later
//go:build linux

package compiler

import (
	"bytes"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

// Capture the very bytes entering the private preview hashes. No production
// API accepts a destination, exposes the text or authorizes this layout.
func projectTrial(t *testing.T, md Mode, files [2]PublicFile, src string) (PublicReport, map[string]*bytes.Buffer) {
	t.Helper()
	x := PublicException{"call.msg.example", src, "telegram_domain"}
	var r preparedReview
	r.prepare(md.Intent.Doc, files, x.Domain, []PublicException{x}, PublicException{}, 0, false, reviewBase{})
	if r.plan == nil {
		t.Fatal(r.out.State, r.out.Missing, r.out.DownloadStatus)
	}
	bufs := map[string]*bytes.Buffer{}
	for _, w := range r.plan.downloads {
		b := new(bytes.Buffer)
		bufs[w.Source] = b
		w.dst = io.MultiWriter(w.dst, b)
	}
	start := r.b.evidence.Read
	r.finish(walkSweeps(r.a, r.b, time.Now().Add(5*time.Second), r.plan))
	v := r.out
	if !v.DownloadPreview() || len(bufs) == 0 || !v.Evidence[1].Complete || v.Query.Before != v.Query.After || v.Query.Raw.Traffic.Source != src || v.Query.Raw.DNS.Source != src {
		t.Fatal(v.State, v.DownloadStatus, v.Missing, v.Query)
	}
	if reads := r.b.evidence.Read - start; reads > r.b.evidence.Pages {
		t.Fatal("repeated scan", reads)
	}
	assets, hash, reserve := PublicInventory(md, skeleton(t), Env{}, files[1].Receipt, &v)
	if hash == "" {
		t.Fatal("no private layout")
	}
	all := make([]byte, files[1].Size)
	if _, err := files[1].Reader.ReadAt(all, 0); err != nil || v.indexSum != sha256Hex(all) {
		t.Fatal("whole proof identity")
	}
	p, err := publicLayout(md, skeleton(t), Env{}, files[1].Receipt, &v)
	if err != nil {
		t.Fatal(err)
	}
	if pages, ok := emitTrial(t, p, -1); !ok || pages != v.Evidence[1].Pages {
		t.Fatal("private replay", pages)
	}
	for _, s := range v.Evidence[1].Sources {
		if !downloadSource(s.ID) {
			continue
		}
		b := bufs[s.ID]
		if !s.Active {
			if b != nil || s.TextSHA != "" || s.TextBytes != 0 {
				t.Fatal("inactive source")
			}
			continue
		}
		if b == nil || s.TextSHA != sha256Hex(b.Bytes()) || s.TextBytes != b.Len() || bytes.Count(b.Bytes(), []byte("\n")) != s.Count || assets["rule_provider/"+s.ID+".txt"] != s.Digest {
			t.Fatal("identity or size", s)
		}
		reserve -= b.Len()
	}
	if reserve != 0 {
		t.Fatal("reservation", reserve)
	}
	return v, bufs
}

func TestPublicDownloadBothMasks(t *testing.T) {
	for _, off := range []string{"", "downloads", "downloads_extra"} {
		d := publicDoc("balanced")
		src := "sk_download"
		if off != "" {
			asMap(d["general"])["disabled_rules"] = map[string]any{"@" + off: true}
		}
		if off == "downloads" {
			src = "sk_download_extra"
		}
		md := mustV4(t, d)
		terms := map[string]string{"telegram_domain": "+.msg.example", "sk_download": "+.dual.example\tdual.example", "sk_download_extra": "+.dual.example\tdual.example"}
		a, _ := downloadIndex(t, md.Intent.Doc, "a", "ip", terms)
		terms[src] = "+.dual.example\tcall.msg.example\tdual.example"
		b, _ := downloadIndex(t, md.Intent.Doc, "b", "ip", terms)
		r, bufs := projectTrial(t, md, [2]PublicFile{a, b}, src)
		if off == "" && len(bufs) != 2 || off != "" && len(bufs) != 1 {
			t.Fatal(off, len(bufs))
		}
		f, err := r.LocalProjections(md, skeleton(t), Env{}, b.Receipt)
		if err != nil {
			t.Fatal(err)
		}
		inputs := f.Inputs()
		a1, work := f.Retained()
		if a1.Proof != inputs.IndexSum || a1.Index != b.Receipt || len(inputs.Batch) != len(bufs) || a1.Cut != "" {
			t.Fatal("retained descriptor")
		}
		for _, file := range inputs.Batch {
			name := cachePath(file.Source)
			if inputs.Assets[name] == "" || work[name] != "" || work[file.Rel] != sha256Hex(bufs[file.Source].Bytes()) || inputs.Assets[file.Rel] != "" {
				t.Fatal("cache vs retained", file.Source)
			}
		}
		// Filling an unknown digest or editing a returned descriptor must
		// never mutate a later inventory, generation or active source set.
		if inputs.Sum != sha256Hex(f.preview.YAML) || inputs.IndexBytes != f.IndexBytes() || len(a1.Files) == 0 {
			t.Fatal("frozen inventory")
		}
		rel := inputs.Batch[0].Rel
		inputs.Batch[0].Rel = ""
		inputs.Assets[rel] = "not a cache"
		a1.Files[0] = "unrelated"
		delete(work, rel)
		fresh := f.Inputs()
		a2, held := f.Retained()
		if fresh.Batch[0].Rel != rel || fresh.Assets[rel] != "" || a2.Files[0] == "unrelated" || held[rel] != fresh.Batch[0].Digest || a2.Sum != fresh.Sum {
			t.Fatal("shared mutable inventory")
		}
		for id, buf := range bufs {
			pair := "dual.example\n+.dual.example\n"
			if id == "sk_download_extra" {
				pair = "DOMAIN,dual.example\nDOMAIN-SUFFIX,dual.example\n"
			}
			if !strings.Contains(buf.String(), pair) {
				t.Fatal("lost mask", id)
			}
		}
		for i, s := range r.Evidence[1].Sources {
			if s.ID == src {
				r.Evidence[1].Sources[i].TextSHA = strings.Repeat("0", 64)
			}
		}
		if _, h, _ := PublicInventory(md, skeleton(t), Env{}, b.Receipt, &r); h != "" {
			t.Fatal("accepted modified projection")
		}
	}
}

func TestPublicDownloadSharedBudget(t *testing.T) {
	g := &generation{bits: map[string]uint64{"sk_download": 1, "sk_download_extra": 2}, evidence: &IndexEvidence{Complete: true}}
	p := &sweepPlan{}
	total := 0
	for id := range g.bits {
		w := new(correctionWriter)
		w.Source = id
		w.start(g, nil)
		w.row(predicate{key: "example.dual.", exact: 3, suffix: 3})
		p.downloads = append(p.downloads, w)
		total += w.Bytes
		g.evidence.Sources = append(g.evidence.Sources, SourceEvidence{ID: id, Status: "FLOATING_REFERENCE", Count: 2})
	}
	ad := &PublicCorrection{Bytes: (8 << 20) - total + 1}
	if p.finishDownloads(g.evidence, ad) != "budget" || g.evidence.Sources[0].TextSHA != "" {
		t.Fatal("partial guard")
	}
	ad.Bytes--
	if why := p.finishDownloads(g.evidence, ad); why != "" {
		t.Fatal(why)
	}
	w := p.downloads[0]
	w.Bytes = 8 << 20
	w.line("", "more.example")
	if w.Form != "budget" {
		t.Fatal("oversize text")
	}
}

// Run via tests/download_projection.py. The Python side constructs real
// HND2 directories and an independently serialized and re-parsed oracle.
func TestPublicDownloadPython(t *testing.T) {
	dir := os.Getenv("HN_TEST_DOWNLOAD_FIXTURE")
	if dir == "" {
		t.Skip("run tests/download_projection.py")
	}
	read := func(path string) []byte {
		data, err := os.ReadFile(filepath.Join(dir, path))
		if err != nil {
			t.Fatal(err)
		}
		return data
	}
	md := mustV4(t, publicDoc("balanced"))
	a := memoryFile(read("old"))
	const src = "sk_download"
	x := PublicException{"call.msg.example", src, "telegram_domain"}
	var orig SourceEvidence
	for _, key := range []string{"new", "variant"} {
		files := [2]PublicFile{a, memoryFile(read(key))}
		r, bufs := projectTrial(t, md, files, src)
		if len(bufs) != 2 || r.Evidence[1].Pages < 5 {
			t.Fatal("incomplete")
		}
		for _, s := range r.Evidence[1].Sources {
			if buf := bufs[s.ID]; buf != nil {
				if s.Digest != sha256Hex(read(key+s.ID)) || !bytes.Equal(buf.Bytes(), read("expected"+s.ID)) {
					t.Fatal("predicate mismatch", s.ID)
				}
				if s.ID == src {
					if key == "variant" && (s.Digest == orig.Digest || s.TextSHA != orig.TextSHA || s.Projection != orig.Projection) {
						t.Fatal("mixed up identities")
					}
					orig = s
				}
				t.Log(key, s.ID, s.Count, s.TextBytes, s.Digest, s.Projection, s.TextSHA)
			}
		}
		for host, want := range map[string]string{"dual.example": src, "a.dual.example": src, "a.call.msg.example": x.Owner, "other.msg.example": x.Owner, "tail.example": "sk_download_extra", "x.tail.example": "sk_download_extra"} {
			q := ReviewPublicBatch(md.Intent.Doc, files, host, []PublicException{x}, PublicException{}, 0, false)
			if !q.DownloadPreview() || q.Query.After.Traffic.Source != want || q.Query.After.DNS.Source != want {
				t.Fatal(host, q.Query)
			}
		}
	}
	broken := read("new")
	broken[len(broken)-2] ^= 1
	for key, data := range map[string][]byte{"late": broken, "truncated": broken[:len(broken)-1], "gap": read("gap"), "invalid": read("invalid")} {
		r := ReviewPublicBatch(md.Intent.Doc, [2]PublicFile{a, memoryFile(data)}, x.Domain, []PublicException{x}, PublicException{}, 0, false)
		if r.DownloadPreview() || r.State == "reviewable" || r.PermitPlan(true, true, true) || r.Evidence[1] != nil && r.Evidence[1].Complete {
			t.Fatal(key, r.State)
		}
		t.Log(key, r.State, r.Missing)
	}
	// A failed S row preceding the extra provider still occupies a bit.
	d := publicDoc("balanced")
	asMap(d["general"])["disabled_rules"] = map[string]any{"@downloads": true}
	_, bufs := projectTrial(t, mustV4(t, d), [2]PublicFile{a, memoryFile(read("single"))}, "sk_download_extra")
	if len(bufs) != 1 || !bytes.Equal(bufs["sk_download_extra"].Bytes(), read("expectedSingle")) {
		t.Fatal("inactive gap shifted the mask")
	}
}

func TestFrozenRecoveryPools(t *testing.T) {
	md, ab, _, items, move := mixedCase(t)
	doc := md.Intent.Doc
	doc["exit_groups"] = []any{pathMap{"id": "hard", "members": []any{"pool:main"}, "fail_closed": true}}
	md = mustV4(t, doc)
	r := ReviewPublicBatch(md.Intent.Doc, ab, "", items, move, 0, false)
	f, err := r.LocalProjections(md, skeleton(t), Env{}, ab[1].Receipt)
	if err != nil {
		t.Fatal(err)
	}
	raw := f.preview.YAML
	if p, g := RecoveryPools(raw); p != nil || g != nil {
		t.Fatal("ordinary parser accepted a sealed input")
	}
	plain := mustCompile(t, md).text
	wantPools, wantGroups := RecoveryPools(plain)
	p, g := f.RecoveryPools(raw)
	if !slices.Contains(g, "Exit-hard") || !slices.Contains(p, poolGroupPrefix+"main") ||
		!slices.Equal(p, wantPools) || !slices.Equal(g, wantGroups) {
		t.Fatal("lost recovery bindings", p, g, wantPools, wantGroups)
	}
	for _, changed := range [][]byte{plain, bytes.Replace(raw, []byte("Exit-hard"), []byte("Exit-fake"), 1),
		bytes.Replace(raw, []byte(f.preview.batch[0].Rel), []byte("wrong"), 1)} {
		if p, g := f.RecoveryPools(changed); p != nil || g != nil {
			t.Fatal("different source")
		}
	}
}

func TestFrozenCopies(t *testing.T) {
	md, ab, _, items, move := mixedCase(t)
	x := items[2]
	r := ReviewPublicBatch(md.Intent.Doc, ab, x.Domain, items, move, 0, false)
	f, err := r.LocalProjections(md, skeleton(t), Env{}, ab[1].Receipt)
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	rendered, run := filepath.Join(dir, "rendered"), filepath.Join(dir, "live")
	put := func(name string, raw []byte) {
		t.Helper()
		if err := os.WriteFile(name, raw, 0600); err != nil {
			t.Fatal(err)
		}
	}
	raw := f.preview.YAML
	put(rendered, raw)
	put(run, append([]byte("# runtime comment\n"), raw...))
	if !f.VerifyCopies(rendered, run, md, false) || len(VerifyRuntime(rendered, run, md, false, dir)) == 0 {
		t.Fatal("private vs ordinary", verifyRuntime(rendered, run, md, false, f))
	}
	injected := mrsCopy(t, string(raw))
	put(run, []byte(injected))
	if !f.VerifyCopies(rendered, run, md, false) || len(VerifyRuntime(rendered, run, md, false, dir)) == 0 {
		t.Fatal("frozen MRS pair or ordinary boundary")
	}
	put(run, []byte(strings.Replace(injected, mrsFilter, "", 1)))
	if f.VerifyCopies(rendered, run, md, false) {
		t.Fatal("missing MRS filter")
	}
	// A simultaneous rewrite of the two copies is not a new baseline.
	for _, file := range f.ProjectionFiles() {
		changed := bytes.Replace(raw, []byte(file.Rel), []byte(strings.Replace(file.Rel, file.Digest, strings.Repeat("0", 64), 1)), 1)
		if bytes.Equal(raw, changed) {
			t.Fatal("provider path missing", file.Source)
		}
		put(run, changed)
		if f.VerifyCopies(rendered, run, md, false) {
			t.Fatal("changed layout", file.Source)
		}
	}
	seen := 0
	for _, line := range bytes.Split(raw, []byte("\n")) {
		if !bytes.Contains(line, []byte(x.Domain)) {
			continue
		}
		changed := bytes.Replace(raw, line, bytes.ReplaceAll(line, []byte(x.Domain), []byte("drift.example")), 1)
		put(run, changed)
		if f.VerifyCopies(rendered, run, md, false) {
			t.Fatalf("drift %s", line)
		}
		put(rendered, changed)
		if f.VerifyCopies(rendered, run, md, false) {
			t.Fatal("paired drift")
		}
		put(rendered, raw)
		seen++
	}
	if seen < 2 {
		t.Fatal("missing independent DNS or traffic", seen)
	}
}

func TestFrozenOmitAndScope(t *testing.T) {
	d := publicDoc("balanced")
	md := mustV4(t, d)
	rows := map[string]string{"telegram_domain": "+.msg.example", "paypal_domain": "pay.example", "ads_domain": "pay.example", "sk_download": "call.msg.example\tstable.example"}
	a, _ := downloadIndex(t, md.Intent.Doc, "a", "ip", map[string]string{"telegram_domain": "+.msg.example", "paypal_domain": "pay.example", "ads_domain": "other.example", "sk_download": "stable.example"})
	keep := PublicException{"call.msg.example", "sk_download", "telegram_domain"}
	ad := PublicException{"pay.example", "ads_domain", "paypal_domain"}
	var prev string
	for _, rev := range []string{"b", "c"} {
		b, _ := downloadIndex(t, md.Intent.Doc, rev, "ip", rows)
		r := ReviewPublicBatch(md.Intent.Doc, [2]PublicFile{a, b}, keep.Domain, []PublicException{keep, ad}, PublicException{}, 0, false)
		f, err := r.LocalProjections(md, skeleton(t), Env{}, b.Receipt)
		if err != nil || r.Correction == nil || r.Correction.Form != "omit_empty" {
			t.Fatal(err, r.State, r.DownloadStatus)
		}
		rec, files := f.Retained()
		if rec.Cut != "" || len(f.ProjectionFiles()) != 2 || bytes.Contains(f.preview.YAML, []byte("RULE-SET,ads_domain")) {
			t.Fatal("empty ad retained")
		}
		for _, p := range f.ProjectionFiles() {
			if !strings.Contains(p.Rel, b.Receipt) || files[p.Rel] != p.Digest || prev != "" && strings.Contains(p.Rel, prev) {
				t.Fatal("receipt collision")
			}
		}
		prev = b.Receipt
	}
	ordinary := ReviewPublicBatch(md.Intent.Doc, [2]PublicFile{a, a}, "", nil, PublicException{}, 0, false)
	if _, err := ordinary.LocalProjections(md, skeleton(t), Env{}, a.Receipt); err == nil {
		t.Fatal("plain HTTP enrolled")
	}
}

// Unlike a standalone host override, DNS inherited from a subgroup is
// expanded to a new exact binding only in the protected rendering.
func TestFrozenInheritedExactDNS(t *testing.T) {
	md, ab, _, cuts, move := mixedCase(t)
	delete(asMap(md.Intent.Doc["business"]), "standalone")
	md = mustV4(t, md.Intent.Doc)
	call := cuts[2]
	r := ReviewPublicBatch(md.Intent.Doc, ab, call.Domain, cuts, move, 0, false)
	f, err := r.LocalProjections(md, skeleton(t), Env{}, ab[1].Receipt)
	if err != nil || r.Query == nil || r.Query.Raw == nil || r.Query.Raw.DNS.Source != call.Source || r.Query.After.DNS.Target != "DIRECT" || r.Query.After.Traffic.Target != "PROXY" {
		t.Fatal(err, r.Query)
	}
	dir := t.TempDir()
	render, run := filepath.Join(dir, "render"), filepath.Join(dir, "run")
	if f.WriteConfig(render) != nil || f.WriteConfig(run) != nil || !f.VerifyCopies(render, run, md, false) {
		t.Fatal("valid exact binding")
	}
	other := md
	other.IntentSHA256 = strings.Repeat("f", 64)
	if f.VerifyCopies(render, run, other, false) || f.VerifyCopies(render, run, Mode{}, false) {
		t.Fatal("unbound intent")
	}
	changed := bytes.Replace(f.preview.YAML, []byte(`"call.voice.game.example"`), []byte(`"moved.voice.game.example"`), 1)
	if bytes.Equal(changed, f.preview.YAML) || os.WriteFile(run, changed, 0600) != nil || f.VerifyCopies(render, run, md, false) {
		t.Fatal("runtime DNS drift")
	}
	if _, err := f.preview.StageChecked(dir, f.inputs.Sum); err == nil {
		t.Fatal("ordinary staging")
	}
}
