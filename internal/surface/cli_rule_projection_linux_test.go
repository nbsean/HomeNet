// SPDX-License-Identifier: GPL-3.0-or-later
//go:build linux

package surface

import (
	"bytes"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/nbsean/HomeNet/internal/compiler"
	"github.com/nbsean/HomeNet/internal/platform"
	"github.com/nbsean/HomeNet/tests/indexfixture"
)

type localText struct {
	files []platform.Projection
	data  []string
}

func (v localText) ProjectionFiles() []platform.Projection { return v.files }
func (v localText) WriteProjections(_ string, out []io.Writer) (int, bool) {
	for i, s := range v.data {
		if n, err := io.WriteString(out[i], s); err != nil || n != len(s) {
			return 0, false
		}
	}
	return 1, true
}
func texts(id string, data ...string) localText {
	v := localText{data: data}
	for i, s := range data {
		src := []string{"sk_download", "sk_download_extra", "ads_domain"}[i]
		sum := platform.SHA256Hex([]byte(s))
		v.files = append(v.files, platform.Projection{Source: src, Rel: "rule_provider/hn5-" + id + "/" + platform.ProjectionName(platform.ProjectionKey(src, sum)), Digest: sum, Bytes: len(s), Terms: 1})
	}
	return v
}

func projectionRoot(t *testing.T) (*ruleKeeper, string, string) {
	root, etc := t.TempDir(), t.TempDir()
	k := &ruleKeeper{parent: filepath.Join(root, "rule_provider"), state: filepath.Join(etc, "public-rule-tickets")}
	for _, p := range []string{k.parent, k.state} {
		if err := os.Mkdir(p, 0700); err != nil {
			t.Fatal(err)
		}
	}
	st, _ := os.Lstat(k.parent)
	k.parentID = ruleIdentity(st)
	return k, root, etc
}
func tinyBatch(id string) ruleBatch {
	sum := platform.SHA256Hex([]byte("seed"))
	return ruleBatch{ID: id, Files: []rulePart{{"ads_domain-" + sum + ".mrs", sum, 4}}, Bytes: 4}
}
func stageSmall(t *testing.T, k *ruleKeeper, i int) ruleBatch {
	b := tinyBatch(fmt.Sprintf("%064x", i))
	if code := k.stage(b, strings.NewReader("seed")); code != "STAGED" {
		t.Fatal(code)
	}
	return b
}
func saveTexts(t *testing.T, k *ruleKeeper, v platform.ProjectionPlan) string {
	return (platform.ProjectionBudget{Keep: 8, Ledger: 16384, Intent: 49152}).Store(filepath.Dir(k.parent), filepath.Dir(k.state), t.TempDir(), v, k.projectionOwner)
}
func mustStore(t *testing.T, k *ruleKeeper, v platform.ProjectionPlan) {
	t.Helper()
	if code := saveTexts(t, k, v); code != "" {
		t.Fatal(code)
	}
}
func TestProjectionStorageCycle(t *testing.T) {
	k, root, etc := projectionRoot(t)
	t.Setenv("HOMENET_ETC", etc)
	pins := map[string]bool{}
	for i := 1; i <= 16; i++ {
		b := stageSmall(t, k, i)
		pins[b.ID] = true
		// Add both cuts first through the existing ad-only path.
		for _, cut := range []string{"one", "two"} {
			tmp := t.TempDir()
			sum := platform.SHA256Hex([]byte(cut))
			rel := "rule_provider/hn5-" + b.ID + "/" + cutName(sum)
			path := filepath.Join(tmp, rel)
			if os.MkdirAll(filepath.Dir(path), 0700) != nil || os.WriteFile(path, []byte(cut), 0600) != nil || !platform.InstallDerived(root, tmp, rel, sum, 8) {
				t.Fatal("ad", i)
			}
		}
		v := texts(b.ID, "same", "same")
		mustStore(t, k, v)
		if k.reuse(b) != "REUSED" || k.projectionOwner(b.ID) == "" {
			t.Fatal("reuse", i)
		}
		if saveTexts(t, k, texts(b.ID, "changed", "same")) == "" || saveTexts(t, k, texts(b.ID, "same", "same", "third")) == "" {
			t.Fatal("slot")
		}
		if platform.InstallDerived(root, root, v.files[0].Rel, v.files[0].Digest, 8) {
			t.Fatal("ad-only bypass")
		}
	}
	if rows, ok := ruleNames(k.state, 80); !ok || len(rows) != 80 {
		t.Fatal("16 x 5", len(rows))
	}
	next := tinyBatch(fmt.Sprintf("%064x", 17))
	if code := k.plan(next, pins, new(ruleResult)); code != "E_PINNED" {
		t.Fatal(code)
	}
	first := fmt.Sprintf("%064x", 1)
	delete(pins, first)
	r := new(ruleResult)
	if code := k.plan(next, pins, r); code != "" || r.Retired != 1 || !ruleAbsent(k.tree(first)) {
		t.Fatal("reclaim", code, r)
	}
	b := stageSmall(t, k, 17)
	mustStore(t, k, texts(b.ID, "main", "extra", "ad"))
	if _, code := retirement(k, false); code != "" {
		t.Fatal(code)
	}
	t.Log("before 16 roots / 80 entries; retired", r.Retired, "logical", r.Bytes, "allocated", r.Allocated, "files", r.Files)
}
func TestProjectionStorageIdentity(t *testing.T) {
	for _, kind := range []string{"leaf", "stamp", "root", "missing", "swap", "hardlink", "manual", "foreign", "ticket", "mode", "dropping", "retiring", "bogus"} {
		t.Run(kind, func(t *testing.T) {
			k, root, _ := projectionRoot(t)
			b := stageSmall(t, k, 1)
			v := texts(b.ID, "both", "both", "ad")
			mustStore(t, k, v)
			leaf := filepath.Join(root, v.files[1].Rel)
			stamp := k.owner(b.ID) + "." + platform.ProjectionKey(v.files[1].Source, v.files[1].Digest)
			must := func(e error) {
				if e != nil {
					t.Fatal(e)
				}
			}
			replace := func(path string) {
				data, e := os.ReadFile(path)
				must(e)
				must(os.Rename(path, path+".old"))
				must(os.WriteFile(path, data, 0600))
				must(os.Remove(path + ".old"))
			}
			switch kind {
			case "leaf":
				replace(leaf)
			case "stamp":
				replace(stamp)
			case "root":
				replace(k.owner(b.ID))
			case "missing":
				must(os.Remove(stamp))
			case "ticket":
				must(os.Remove(k.owner(b.ID)))
			case "manual":
				must(os.WriteFile(filepath.Join(k.tree(b.ID), "manual"), []byte("private"), 0600))
			case "foreign":
				must(os.WriteFile(leaf, []byte("else"), 0600))
			case "hardlink":
				must(os.Link(leaf, filepath.Join(root, "outside")))
			case "mode":
				must(os.Chmod(leaf, 0644))
			case "swap":
				data, e := os.ReadFile(k.owner(b.ID) + "." + platform.ProjectionKey(v.files[0].Source, v.files[0].Digest))
				must(e)
				must(os.WriteFile(stamp, data, 0600))
			case "dropping", "retiring":
				must(os.Rename(stamp, stamp+"."+kind))
			case "bogus":
				must(os.WriteFile(stamp, []byte("torn"), 0600))
			}
			if saveTexts(t, k, v) == "" || retireRuleTree(k, b.ID, false) || ruleAbsent(leaf) || ruleAbsent(filepath.Join(k.tree(b.ID), b.Files[0].Name)) {
				t.Fatal("unproven ownership")
			}
		})
	}
}
func TestProjectionStorageRetirement(t *testing.T) {
	for stop := 0; stop < 7; stop++ {
		k, _, _ := projectionRoot(t)
		b := stageSmall(t, k, 1)
		mustStore(t, k, texts(b.ID, "a", "b", "c"))
		k.afterRemove = func(i int) bool { return i == stop }
		if retireRuleTree(k, b.ID, false) {
			t.Fatal("missed interruption", stop)
		}
		k.afterRemove = nil
		if k.resume(map[string]bool{b.ID: true}, new(ruleResult)) != "E_RECOVERY" || ruleAbsent(k.owner(b.ID)+".retiring") {
			t.Fatal("new reference", stop)
		}
		if code := k.resume(map[string]bool{}, new(ruleResult)); code != "" || !ruleAbsent(k.tree(b.ID)) {
			t.Fatal("resume", stop, code)
		}
		if names, _ := ruleNames(k.state, 80); len(names) != 0 {
			t.Fatal(names)
		}
	}
}

// Mutate a floating input after admission, during the actual HND2 replay.
type projectionReadHook struct {
	io.ReaderAt
	once func()
}

func (r *projectionReadHook) ReadAt(p []byte, off int64) (int, error) {
	if r.once != nil {
		r.once()
		r.once = nil
	}
	return r.ReaderAt.ReadAt(p, off)
}

func corruptProjection(t *testing.T, path string) {
	t.Helper()
	st, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(path)
	if err != nil || len(data) == 0 {
		t.Fatal("empty input", err)
	}
	data[0] ^= 1
	if err := os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(path, st.ModTime(), st.ModTime()); err != nil {
		t.Fatal(err)
	}
}

func compiledBatch(t *testing.T, single bool) (compiler.Mode, []byte, [2]compiler.PublicFile, *projectionReadHook, *ruleKeeper, *ruleKeeper, map[string]string, []byte) {
	t.Helper()
	c, d, _ := policySetup(t)
	savePolicy(t, c, policyDraft(d, 0))
	md := compiler.DetectMode(c.etc)
	skel, err := compiler.LoadSkeleton(filepath.Join("..", "..", "openclash", compiler.SkeletonName))
	if err != nil {
		t.Fatal(err)
	}
	before := map[string]string{"telegram_domain": "+.msg.example", "paypal_domain": "pay.example", "ads_domain": "other.example", "sk_download": "stable.example", "sk_download_extra": "other.dl.example"}
	for _, src := range ruleSources() {
		if before[src] == "" {
			before[src] = strings.ReplaceAll(src, "_", "-") + ".example"
		}
	}
	rawA := indexfixture.WithIP(t, publicFixture(t, "a", before), "ip")
	before["sk_download"] = "call.msg.example\tgame.msg.example\tstable.example"
	if single {
		before["sk_download"] = "call.msg.example\tstable.example"
	}
	before["ads_domain"] = "other.example\tpay.example"
	rawB := indexfixture.WithIP(t, publicFixture(t, "b", before), "ip")
	file := func(raw []byte) compiler.PublicFile {
		return compiler.PublicFile{Reader: bytes.NewReader(raw), Size: int64(len(raw)), Receipt: indexfixture.Receipt(raw)}
	}
	pair := [2]compiler.PublicFile{file(rawA), file(rawB)}
	hook := &projectionReadHook{ReaderAt: pair[1].Reader}
	pair[1].Reader = hook
	k, _, _ := projectionRoot(t)
	b, data := sealedBatch(file(rawB), before)
	otherRoot, _, _ := projectionRoot(t)
	if otherRoot.stage(b, bytes.NewReader(data.Bytes())) != "STAGED" {
		t.Fatal("second root")
	}
	if k.stage(b, &data) != "STAGED" {
		t.Fatal("stage")
	}
	for _, src := range []string{"sk_download", "sk_download_extra"} {
		if err := os.WriteFile(filepath.Join(k.parent, src+".txt"), []byte(before[src]), 0600); err != nil {
			t.Fatal(err)
		}
	}
	return md, skel, pair, hook, k, otherRoot, before, rawB
}

func TestProjectionStorageCompiler(t *testing.T) {
	md, skel, pair, hook, k, otherRoot, terms, rawB := compiledBatch(t, false)
	root, id := filepath.Dir(k.parent), pair[1].Receipt
	var original os.FileInfo
	for _, domain := range []string{"call.msg.example", "game.msg.example"} {
		other := "game.msg.example"
		if domain == other {
			other = "call.msg.example"
		}
		entries := []compiler.PublicException{{Domain: other, Source: "sk_download", Owner: "telegram_domain"}, {Domain: domain, Source: "sk_download", Owner: "telegram_domain"}, {Domain: "pay.example", Source: "ads_domain", Owner: "paypal_domain"}}
		r := compiler.ReviewPublicBatch(md.Intent.Doc, pair, domain, entries, compiler.PublicException{}, 0, false)
		plan, err := r.LocalProjections(md, skel, compiler.Env{}, id)
		if err != nil || len(plan.ProjectionFiles()) != 3 || r.PermitPlan(true, true, true) {
			t.Fatal("trial only", r.State, r.DownloadStatus, r.Missing, r.UnprovenPins, r.Changes, err)
		}
		if saveTexts(t, otherRoot, plan) != "projection_invalid" {
			t.Fatal("cross-root caches")
		}
		if names, ok := ruleNames(otherRoot.tree(id), len(ruleSources())); !ok || len(names) != len(ruleSources()) {
			t.Fatal("cross-root publication")
		}
		mustStore(t, k, plan)
		for _, p := range plan.ProjectionFiles() {
			if sum, n := platform.AssetDigest(root, p.Rel, "", p.Bytes); sum != p.Digest || n != p.Bytes {
				t.Fatal("readback", p.Source)
			}
			if p.Source == "sk_download" {
				fi, e := os.Lstat(filepath.Join(root, p.Rel))
				if e != nil || original != nil && !platform.SameRevision(original, fi) {
					t.Fatal("replaced")
				}
				original = fi
			}
		}
		cache := filepath.Join(k.parent, "sk_download_extra.txt")
		if os.WriteFile(cache, []byte("different"), 0600) != nil || saveTexts(t, k, plan) == "" || os.WriteFile(cache, []byte(terms["sk_download_extra"]), 0600) != nil {
			t.Fatal("changed second cache")
		}
		hook.once = func() { corruptProjection(t, cache) }
		if saveTexts(t, k, plan) != "projection_invalid" || hook.once != nil {
			t.Fatal("accepted same-size cache drift during reuse")
		}
		corruptProjection(t, cache) // undo the bit flip
		mustStore(t, k, plan)
		rawB[len(rawB)-1] ^= 1
		if saveTexts(t, k, plan) == "" {
			t.Fatal("blind replay")
		}
		rawB[len(rawB)-1] ^= 1
	}
}

func TestProjectionPrefixRetry(t *testing.T) {
	for _, at := range []int{1, 2} {
		t.Run(fmt.Sprint(at), func(t *testing.T) {
			k, root, etc := projectionRoot(t)
			b := stageSmall(t, k, 1)
			v := texts(b.ID, "primary", "another", "ad")
			original := v.data[at]
			v.data[at] = strings.Repeat("?", len(original))
			if code := saveTexts(t, k, v); code != "projection_store" {
				t.Fatal(code)
			}
			fi, err := os.Lstat(filepath.Join(root, v.files[0].Rel))
			if err != nil || k.projectionOwner(b.ID) == "" {
				t.Fatal("unsealed prefix", err)
			}
			for i, p := range v.files {
				if (i >= at) != ruleAbsent(filepath.Join(root, p.Rel)) {
					t.Fatal("partial", i)
				}
			}
			v.data[at] = original
			mustStore(t, k, v)
			now, err := os.Lstat(filepath.Join(root, v.files[0].Rel))
			if err != nil || !platform.SameRevision(fi, now) {
				t.Fatal("prefix replaced")
			}
			// Simulate power loss after a successful publication but before its
			// receipt became durable. No retry may adopt that leaf or delete it.
			p := v.files[at]
			if os.Remove(filepath.Join(etc, "public-rule-tickets", b.ID+"."+platform.ProjectionKey(p.Source, p.Digest))) != nil {
				t.Fatal("stamp")
			}
			if saveTexts(t, k, v) == "" || retireRuleTree(k, b.ID, false) || ruleAbsent(filepath.Join(root, p.Rel)) {
				t.Fatal("orphan was adopted or removed")
			}
		})
	}
}

func TestProjectionAdmission(t *testing.T) {
	k, root, etc := projectionRoot(t)
	b := stageSmall(t, k, 1)
	v := texts(b.ID, "a", "b", "c")
	tmp := t.TempDir()
	store := func(budget platform.ProjectionBudget) string {
		return budget.Store(root, etc, tmp, v, k.projectionOwner)
	}
	if store(platform.ProjectionBudget{Files: v.files[:1]}) == "" {
		t.Fatal("inventory mismatch")
	}
	lock, e := os.Open(k.parent)
	if e != nil || !platform.LockRuleDirectory(lock) || store(platform.ProjectionBudget{}) != "provider_busy" || lock.Close() != nil {
		t.Fatal("provider lock")
	}
	if store(platform.ProjectionBudget{Keep: 1 << 30}) == "" || store(platform.ProjectionBudget{Scratch: []int{8 << 20, (8 << 20) - 2}}) == "" {
		t.Fatal("reserve or aggregate")
	}
	v.files[0].Bytes = 8 << 20
	if store(platform.ProjectionBudget{}) == "" {
		t.Fatal("derived budget")
	}
	v.files[0].Bytes = 1
	v.data[1] = "long"
	if store(platform.ProjectionBudget{}) != "projection_invalid" {
		t.Fatal("overflow")
	}
	v.data[1] = "b"
	for _, bad := range []string{"../escape", v.files[1].Rel, "rule_provider/hn5-" + strings.Repeat("f", 64) + "/" + filepath.Base(v.files[0].Rel)} {
		path := v.files[0].Rel
		v.files[0].Rel = bad
		if store(platform.ProjectionBudget{}) == "" {
			t.Fatal("path")
		}
		v.files[0].Rel = path
	}
	if names, ok := ruleNames(k.tree(b.ID), 1); !ok || len(names) != 1 {
		t.Fatal("wrote despite failed admission")
	}
	if names, ok := ruleNames(tmp, 0); !ok || len(names) != 0 {
		t.Fatal("scratch leak")
	}
	victim := filepath.Join(k.parent, "hn5-foreign")
	if os.Mkdir(victim, 0700) != nil {
		t.Fatal("dir")
	}
	pad, e := os.Create(filepath.Join(victim, "pin.mrs"))
	if e != nil {
		t.Fatal(e)
	}
	defer pad.Close()
	limit := int64(64<<20) - b.Bytes - 3
	if pad.Truncate(limit+1) != nil || store(platform.ProjectionBudget{}) != "rule_capacity_unproven" {
		t.Fatal("shared total")
	}
	if pad.Truncate(limit) != nil || store(platform.ProjectionBudget{Scratch: []int{8 << 20, (8 << 20) - 3}}) != "" {
		t.Fatal("exact")
	}
	if st, e := pad.Stat(); e != nil || st.Size() != limit {
		t.Fatal("altered pin")
	}
}

func TestProjectionAdRotationSlots(t *testing.T) {
	k, _, _ := projectionRoot(t)
	b := stageSmall(t, k, 1)
	v := texts(b.ID, "1", "2", "3")
	mustStore(t, k, v)
	names, _ := ruleNames(k.tree(b.ID), 127)
	if !adRoom(names) {
		t.Fatal("downloads counted as cuts")
	}
	key := k.owner(b.ID) + "." + v.files[2].Digest
	if os.Rename(key, key+".dropping") != nil {
		t.Fatal("marker")
	}
	if _, code := retirement(k, false); code != "E_RECOVERY" {
		t.Fatal("ignored drop", code)
	}
	if drop, code := retirement(k, true); code != "" || drop != filepath.Base(key) {
		t.Fatal("ad resume", code, drop)
	}
	if saveTexts(t, k, v) == "" {
		t.Fatal("during rotation")
	}
	if os.Rename(key+".dropping", key) != nil {
		t.Fatal("resume")
	}
	dx := k.owner(b.ID) + "." + platform.ProjectionKey(v.files[0].Source, v.files[0].Digest)
	if os.Rename(dx, dx+".dropping") != nil {
		t.Fatal("invalid marker")
	}
	if _, code := retirement(k, true); code == "" {
		t.Fatal("rotated download as ad")
	}
}

type changingProjection struct {
	localText
	calls int
	after func()
}

func (v *changingProjection) WriteProjections(root string, dst []io.Writer) (int, bool) {
	v.calls++
	n, ok := v.localText.WriteProjections(root, dst)
	if v.after != nil {
		v.after()
	}
	return n, ok
}

func TestProjectionVerificationPhases(t *testing.T) {
	k, root, etc := projectionRoot(t)
	b := stageSmall(t, k, 1)
	budget := platform.ProjectionBudget{Keep: 8, Ledger: 16384, Intent: 49152}
	for _, test := range []struct {
		mode string
		plan localText
		want string
	}{
		{"first", texts(b.ID, "x", "y"), "before,ready,sealed"},
		{"partial", texts(b.ID, "x", "y", "ad"), "before,ready,sealed"},
		{"reuse", texts(b.ID, "x", "y", "ad"), "before,sealed"},
	} {
		p := &changingProjection{localText: test.plan}
		last := filepath.Join(root, p.files[len(p.files)-1].Rel)
		var phases []string
		why := budget.Store(root, etc, t.TempDir(), p, func(id string) string {
			switch {
			case p.calls == 0:
				phases = append(phases, "before")
			case ruleAbsent(last):
				phases = append(phases, "ready")
			default:
				phases = append(phases, "sealed")
			}
			return k.projectionOwner(id)
		})
		if why != "" || p.calls != 1 || strings.Join(phases, ",") != test.want {
			t.Fatal(test.mode, why, p.calls, phases)
		}
	}
}

func TestProjectionDriftDuringReuse(t *testing.T) {
	for _, kind := range []string{"raw", "partial", "download", "ad", "stamp", "owner", "unlink", "hardlink", "permissions"} {
		t.Run(kind, func(t *testing.T) {
			k, root, _ := projectionRoot(t)
			b := stageSmall(t, k, 1)
			p := &changingProjection{localText: texts(b.ID, "x", "y", "ad")}
			if kind == "partial" {
				mustStore(t, k, texts(b.ID, "x", "y"))
			} else {
				mustStore(t, k, p.localText)
			}
			leaf := filepath.Join(root, p.files[1].Rel)
			ad := filepath.Join(root, p.files[2].Rel)
			mark := k.owner(b.ID) + "." + platform.ProjectionKey(p.files[1].Source, p.files[1].Digest)
			p.after = func() {
				var err error
				switch kind {
				case "raw", "partial":
					corruptProjection(t, filepath.Join(k.tree(b.ID), b.Files[0].Name))
				case "download":
					corruptProjection(t, leaf)
				case "ad":
					corruptProjection(t, ad)
				case "stamp":
					corruptProjection(t, mark)
				case "owner":
					corruptProjection(t, k.owner(b.ID))
				case "unlink":
					err = os.Remove(mark)
				case "hardlink":
					err = os.Link(leaf, filepath.Join(root, "linked"))
				case "permissions":
					err = os.Chmod(k.state, 0755)
				}
				if err != nil {
					t.Fatal(err)
				}
			}
			if saveTexts(t, k, p) == "" || p.calls != 1 || ruleAbsent(leaf) {
				t.Fatal("drift accepted or reused file removed")
			}
			if kind == "partial" && (!ruleAbsent(ad) || !ruleAbsent(k.owner(b.ID)+"."+p.files[2].Digest)) {
				t.Fatal("published after drift")
			}
		})
	}
}

func TestProjectionRecount(t *testing.T) {
	for _, kind := range []string{"bytes", "roots", "entries"} {
		t.Run(kind, func(t *testing.T) {
			k, root, _ := projectionRoot(t)
			b := stageSmall(t, k, 1)
			must := func(e error) {
				if e != nil {
					t.Fatal(e)
				}
			}
			for i := 2; i <= 16; i++ {
				must(os.Mkdir(k.tree(fmt.Sprintf("%064x", i)), 0700))
			}
			other := k.tree(fmt.Sprintf("%064x", 2))
			f := filepath.Join(other, "foreign")
			must(os.WriteFile(f, []byte("retain"), 0600))
			end := int64(64<<20) - b.Bytes - 2
			must(os.Truncate(f, end))
			p := &changingProjection{localText: texts(b.ID, "x", "y")}
			next := k.tree(fmt.Sprintf("%064x", 17))
			if kind == "entries" {
				for i := 1; i < 127; i++ {
					must(os.WriteFile(filepath.Join(other, fmt.Sprint(i)), nil, 0600))
				}
				next = filepath.Join(other, "over")
			}
			p.after = func() {
				switch kind {
				case "bytes":
					must(os.Truncate(f, end+1))
				case "roots":
					must(os.Mkdir(next, 0700))
				case "entries":
					must(os.WriteFile(next, nil, 0600))
				}
			}
			if why := saveTexts(t, k, p); why != "rule_capacity_unproven" || p.calls != 1 {
				t.Fatal("late capacity", why, p.calls)
			}
			for _, v := range p.files {
				if !ruleAbsent(filepath.Join(root, v.Rel)) {
					t.Fatal("partial publication")
				}
			}
			restoreCapacity := func() {
				if kind == "bytes" {
					if st, e := os.Stat(f); e != nil || st.Size() != end+1 {
						t.Fatal("foreign file modified")
					}
					must(os.Truncate(f, end))
				} else {
					must(os.Remove(next))
				}
			}
			restoreCapacity()
			drift := p.after
			p.after = nil
			mustStore(t, k, p)
			if p.calls != 2 || k.projectionOwner(b.ID) == "" {
				t.Fatal("retry")
			}
			// Full reuse must still catch growth in a different generation.
			p.after = drift
			if why := saveTexts(t, k, p); why != "rule_capacity_unproven" || p.calls != 3 {
				t.Fatal("reuse capacity", why, p.calls)
			}
			restoreCapacity()
			p.after = nil
			mustStore(t, k, p)
		})
	}
}

func TestProjectionTicketDirectory(t *testing.T) {
	for _, kind := range []string{"shared", "replaced", "linked", "changed-back"} {
		t.Run(kind, func(t *testing.T) {
			k, _, _ := projectionRoot(t)
			b := stageSmall(t, k, 1)
			p := &changingProjection{localText: texts(b.ID, "left", "right")}
			must := func(e error) {
				if e != nil {
					t.Fatal(e)
				}
			}
			backup := k.state + "-previous"
			p.after = func() {
				if kind == "shared" || kind == "changed-back" {
					must(os.Chmod(k.state, 0755))
					if kind == "changed-back" {
						must(os.Chmod(k.state, 0700))
					}
					return
				}
				must(os.Rename(k.state, backup))
				if kind == "linked" {
					must(os.Symlink(backup, k.state))
					return
				}
				must(os.Mkdir(k.state, 0700))
				must(os.Rename(filepath.Join(backup, b.ID), k.owner(b.ID)))
			}
			if saveTexts(t, k, p) == "" || p.calls != 1 {
				t.Fatal("stale ticket directory")
			}
			if kind == "linked" || kind == "replaced" {
				if kind == "replaced" {
					must(os.Rename(k.owner(b.ID), filepath.Join(backup, b.ID)))
				}
				must(os.Remove(k.state))
				must(os.Rename(backup, k.state))
			}
			must(os.Chmod(k.state, 0700))
			if names, ok := ruleNames(k.state, 1); !ok || len(names) != 1 {
				t.Fatal("extra stamps")
			}
			if names, ok := ruleNames(k.tree(b.ID), 1); !ok || len(names) != 1 {
				t.Fatal("published")
			}
			p.after = nil
			mustStore(t, k, p)
		})
	}
}

func sealedBatch(file compiler.PublicFile, before map[string]string) (ruleBatch, bytes.Buffer) {
	id := file.Receipt
	b := ruleBatch{ID: id}
	sums := compiler.RuleInputs(file)
	var data bytes.Buffer
	for _, src := range ruleSources() {
		text, sum := before[src], sums[src]
		size := int64(len(text))
		b.Files = append(b.Files, rulePart{src + "-" + sum + ".mrs", sum, size})
		b.Bytes += size
		data.WriteString(text)
	}
	return b, data
}
