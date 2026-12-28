// SPDX-License-Identifier: GPL-3.0-or-later
//go:build linux

package compiler

import (
	"bytes"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/nbsean/HomeNet/internal/platform"
)

// No activation path. The independent readback fixture is
// freshly created below t.TempDir, never a cache or the working rule tree.
func emitTrial(t *testing.T, v PublicPreview, failAt int) (int, bool) {
	t.Helper()
	if len(v.batch) < 1 || len(v.batch) > 3 || v.receipt != "" {
		return 0, false
	}
	root := t.TempDir()
	var dst []io.Writer
	var handles []*os.File
	for i, file := range v.batch {
		if !filepath.IsLocal(file.Rel) || filepath.Dir(file.Rel) != "rule_provider/hn5-"+v.index.Receipt || !bytes.Contains(v.YAML, []byte("./"+file.Rel)) {
			t.Fatal("not compiled")
		}
		path := filepath.Join(root, file.Rel)
		if os.MkdirAll(filepath.Dir(path), 0700) != nil {
			t.Fatal("mkdir")
		}
		f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
		if err != nil {
			t.Fatal(err)
		}
		handles = append(handles, f)
		t.Cleanup(func() { f.Close() })
		if i == failAt {
			f.Close()
		}
		dst = append(dst, f)
	}
	pages, ok := v.WriteProjections(dst)
	if !ok {
		return 0, false
	}
	for i, file := range v.batch {
		if handles[i].Close() != nil {
			return 0, false
		}
		digest, n := platform.AssetDigest(root, file.Rel, "", file.Bytes)
		if digest != file.Digest || n != file.Bytes {
			return 0, false
		}
	}
	g, why := readIndex(v.index)
	if why != "" || pages != g.evidence.Pages {
		t.Fatal("more than one pass", g.evidence)
	}
	return pages, true
}

func TestDownloadProjectionReplay(t *testing.T) {
	md := mustV4(t, publicDoc("balanced"))
	x := PublicException{"call.msg.example", "sk_download", "telegram_domain"}
	y := PublicException{"game.msg.example", "sk_download_extra", x.Owner}
	ad := PublicException{"pay.example", "ads_domain", "paypal_domain"}
	old := map[string]string{x.Owner: "+.msg.example", ad.Owner: ad.Domain}
	a, _ := downloadIndex(t, md.Intent.Doc, "a", "ip", old)
	trial := func(rev string) PublicPreview {
		terms := map[string]string{x.Source: x.Domain, y.Source: y.Domain, x.Owner: "+.msg.example", ad.Owner: ad.Domain, ad.Source: "other.example\tpay.example"}
		b, _ := downloadIndex(t, md.Intent.Doc, rev, "ip", terms)
		r := ReviewPublicBatch(md.Intent.Doc, [2]PublicFile{a, b}, x.Domain, []PublicException{y, ad, x}, PublicException{}, 0, false)
		p, err := publicLayout(md, skeleton(t), Env{}, b.Receipt, &r)
		if err != nil || len(p.batch) != 3 || !r.DownloadPreview() || r.PermitPlan(true, true, true) {
			t.Fatal(r.State, r.DownloadStatus, err)
		}
		info := r.Inventory(md, skeleton(t), Env{}, b.Receipt)
		if !reflect.DeepEqual(info.Batch, p.batch) || info.IndexBytes != b.Size || info.Sum != sha256Hex(p.YAML) {
			t.Fatal("mismatched inventory")
		}
		if _, ok := emitTrial(t, p, -1); !ok || p.WriteDerived(io.Discard) {
			t.Fatal("partial admission")
		}
		if _, ok := emitTrial(t, p, 1); ok {
			t.Fatal("failed writer")
		}
		for _, v := range p.batch {
			if v.Source == ad.Source && v.Digest != sha256Hex([]byte("other.example\n")) {
				t.Fatal("ad")
			}
			if strings.Contains(v.Rel, "..") {
				t.Fatal("path")
			}
		}
		return p
	}
	p, q := trial("b"), trial("c")
	for i, v := range p.batch {
		if v.Rel == q.batch[i].Rel || v.Digest != q.batch[i].Digest {
			t.Fatal("generation scope")
		}
	}
	raw := make([]byte, p.index.Size)
	if _, err := p.index.Reader.ReadAt(raw, 0); err != nil {
		t.Fatal(err)
	}
	p.index.Reader = bytes.NewReader(raw)
	for _, at := range []int{11, len(raw) - 2} {
		raw[at] ^= 1
		if _, ok := emitTrial(t, p, -1); ok {
			t.Fatal("changed index")
		}
		raw[at] ^= 1
	}
	p.batch[1].Bytes++
	if _, ok := emitTrial(t, p, -1); ok {
		t.Fatal("bad manifest")
	}
}

func TestDownloadSharedProjection(t *testing.T) {
	const src = "sk_download"
	d := mustV4(t, publicDoc("balanced")).Intent.Doc
	a, _ := downloadIndex(t, d, "a", "ip", map[string]string{src: "stable.example"})
	b, _ := downloadIndex(t, d, "b", "ip", map[string]string{src: "call.msg.example\tgame.msg.example\tstable.example"})
	var prev PublicInputs
	for i, name := range []string{"call.msg.example", "game.msg.example"} {
		doc := publicDoc("balanced")
		rule := businessRule("call", "personal", "exact", name, "PROXY", "DIRECT")
		rule["owner"], rule["layer"], rule["priority"] = "G", 9, 20
		asMap(doc["business"])["rules"] = []any{rule}
		md := mustV4(t, doc)
		x := PublicException{name, src, "rule:call"}
		r := ReviewPublicBatch(md.Intent.Doc, [2]PublicFile{a, b}, name, []PublicException{x}, PublicException{}, 0, false)
		inv := r.Inventory(md, skeleton(t), Env{}, b.Receipt)
		if len(inv.Batch) != 2 || !r.DownloadPreview() {
			t.Fatal(r.State, r.DownloadStatus, r.Missing)
		}
		if i > 0 && (!reflect.DeepEqual(inv.Batch, prev.Batch) || inv.Sum == prev.Sum) {
			t.Fatal("same predicates should share files, not routing")
		}
		prev = inv
	}
}
