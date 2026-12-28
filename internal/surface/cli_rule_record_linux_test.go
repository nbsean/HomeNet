// SPDX-License-Identifier: GPL-3.0-or-later
//go:build linux

package surface

import (
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/nbsean/HomeNet/internal/compiler"
	"github.com/nbsean/HomeNet/internal/intent"
	"github.com/nbsean/HomeNet/internal/platform"
	"github.com/nbsean/HomeNet/internal/txn"
)

func putEvidence(t *testing.T, path string, data []byte) {
	t.Helper()
	if os.MkdirAll(filepath.Dir(path), 0700) != nil || os.WriteFile(path, data, 0600) != nil {
		t.Fatal("write", path)
	}
}

func projectionEvidence(t *testing.T, e *txn.Engine, md compiler.Mode, ab [2]compiler.PublicFile, terms map[string]string, r *compiler.PublicReport, p *compiler.FrozenProjections) (compiler.PublicInputs, []string, func() string) {
	t.Helper()
	root, etc, id := e.Env.OpenClashDir, e.EtcDir, ab[1].Receipt
	put := func(path string, data []byte) { t.Helper(); putEvidence(t, path, data) }
	// Supply every unowned dependency, not just the two download caches.
	v := p.Inputs()
	set := map[string]string{}
	for _, s := range terms {
		set[platform.SHA256Hex([]byte(s))] = s
	}
	for _, s := range []string{"ipcn_ip", "iptelegram_ip"} {
		set[platform.SHA256Hex([]byte(s))] = s
	}
	for i := 0; i < 64; i++ {
		s := fmt.Sprintf("s%d.example", i)
		set[platform.SHA256Hex([]byte(s))] = s
	}
	var changes []string
	for name, sum := range v.Assets {
		if strings.HasPrefix(name, "rule_provider/hn5-") {
			continue
		}
		data := "synthetic"
		if sum != "" {
			data = set[sum]
			if data == "" {
				t.Fatal("missing fixture", name)
			}
			if name == "rule_provider/sk_microsoft.txt" || name == "rule_provider/sk_apple.txt" {
				changes = append(changes, filepath.Join(root, name))
			}
		} else {
			v.Assets[name] = platform.SHA256Hex([]byte(data))
			changes = append(changes, filepath.Join(root, name))
		}
		put(filepath.Join(root, name), []byte(data))
	}
	if len(changes) < 4 {
		t.Fatal("no live dependency")
	}
	// Use the production review key for the same two immutable input slots.
	e.Env.ConfigDir, e.Env.StagingDir = t.TempDir(), t.TempDir()
	e.Env.CoreBin = filepath.Join(etc, "core")
	put(e.Env.CoreBin, []byte("synthetic"))
	if err := os.Chmod(e.Env.CoreBin, 0700); err != nil {
		t.Fatal(err)
	}
	doc, _ := json.Marshal(md.Intent.Doc)
	put(intent.Path(etc), doc)
	for i, b := range ab {
		data := make([]byte, b.Size)
		if _, err := b.Reader.ReadAt(data, 0); err != nil {
			t.Fatal(err)
		}
		put(filepath.Join(etc, publicSlots[i]), data)
	}
	put(filepath.Join(etc, publicReceipt), []byte(ab[0].Receipt+"\n"+id+"\n"))
	for src, sum := range compiler.RuleInputs(ab[0]) {
		data := terms[src]
		if src == "ads_domain" {
			data = "other.example"
		}
		put(filepath.Join(filepath.Join(e.Env.RuleDir, "hn5-"+ab[0].Receipt), src+"-"+sum+".mrs"), []byte(data))
	}
	basis := func() string {
		batch := platform.ProjectionBudget{Files: p.ProjectionFiles(), Keep: 8, Intent: intent.MaxFileBytes, Ledger: 16384, YAML: v.YAMLBytes, Proof: v.IndexBytes, ProofDir: filepath.Join(etc, compiler.ProofDir)}
		for name := range v.Assets {
			st, err := os.Lstat(filepath.Join(root, name))
			if err != nil {
				t.Fatal(err)
			}
			batch.Scratch = append(batch.Scratch, int(st.Size()))
		}
		if why := batch.Check(root, etc, os.TempDir()); why != "" {
			t.Fatal(why)
		}
		key := publicBasis(e, etc, r, ab[0].Receipt, v.Assets, v.Sum)
		if key == "" {
			t.Fatal("no local basis")
		}
		return key
	}

	return v, changes, basis
}

func TestProjectionRecord(t *testing.T) {
	md, skel, ab, hook, k, _, terms, rawB := compiledBatch(t, true)
	root, etc := filepath.Dir(k.parent), filepath.Dir(k.state)
	e := txn.Engine{EtcDir: etc, Env: platform.CLIEnv{OpenClashDir: root, RuleDir: k.parent, BackupDir: t.TempDir(), MinFreeMiB: 8}}
	var l txn.PublicLedger
	keep := compiler.PublicException{Domain: "call.msg.example", Source: "sk_download", Owner: "telegram_domain"}
	ad := compiler.PublicException{Domain: "pay.example", Source: "ads_domain", Owner: "paypal_domain"}
	r := compiler.ReviewPublicBatch(md.Intent.Doc, ab, keep.Domain, []compiler.PublicException{keep, ad}, compiler.PublicException{}, 0, false)
	id := ab[1].Receipt
	p, err := r.LocalProjections(md, skel, compiler.Env{}, id)
	if err != nil || len(p.ProjectionFiles()) != 3 || r.PermitPlan(true, true, true) {
		t.Fatal(err, r.State, r.DownloadStatus, r.Missing, r.Changes)
	}
	put := func(path string, data []byte) { t.Helper(); putEvidence(t, path, data) }
	v, changes, basis := projectionEvidence(t, &e, md, ab, terms, &r, p)
	scope := basis()
	approve := func(assets map[string]string, yaml string) bool {
		return yaml == v.Sum && maps.Equal(assets, v.Assets) && publicBasis(&e, etc, &r, ab[0].Receipt, assets, yaml) == scope
	}
	store := func(ok bool) *txn.ProjectionRecord {
		t.Helper()
		rec, why := e.StoreProjections(p, &l, approve, projectionOwner)
		if (rec != nil) != ok || (why == "") != ok {
			t.Fatal("storage", ok, why)
		}
		return rec
	}
	if rec, _ := e.StoreProjections(p, &l, nil, projectionOwner); rec != nil {
		t.Fatal("missing binding")
	}
	good := v.Sum
	v.Sum = "obsolete"
	store(false)
	v.Sum = good
	lock, err := os.Open(k.parent)
	if err != nil || !platform.LockRuleDirectory(lock) {
		t.Fatal("provider lock")
	}
	store(false)
	lock.Close()
	// Even a matcher that only checks the approved digests must not see
	// the original map as proof of a second, never-performed read.
	drift := func(path string) {
		t.Helper()
		orig, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		hook.once = func() { corruptProjection(t, path) }
		rec, why := e.StoreProjections(p, &l, func(m map[string]string, sum string) bool {
			return sum == v.Sum && maps.Equal(m, v.Assets)
		}, projectionOwner)
		if hook.once != nil || rec != nil || why == "" {
			t.Fatal("stale after stream", filepath.Base(path), why)
		}
		put(path, orig)
	}
	for _, path := range changes {
		drift(path)
	}
	scope = basis()
	second := filepath.Join(k.parent, "sk_download_extra.txt")
	hook.once = func() {
		put(second+".new", []byte(terms["sk_download_extra"]))
		if os.Rename(second+".new", second) != nil {
			t.Fatal("replace cache")
		}
	}
	store(false)
	if hook.once != nil {
		t.Fatal("did not stream")
	}
	for _, f := range v.Batch {
		if !ruleAbsent(filepath.Join(root, f.Rel)) {
			t.Fatal("stale publication")
		}
	}
	store(false) // replacing the second cache invalidated the original review
	scope = basis()
	if os.WriteFile(filepath.Join(e.Env.BackupDir, "pending"), []byte("pending"), 0600) != nil {
		t.Fatal("pending fixture")
	}
	store(false)
	if os.Remove(filepath.Join(e.Env.BackupDir, "pending")) != nil {
		t.Fatal("clear fixture")
	}
	e.Env.MinFreeMiB = 1 << 25
	store(false)
	e.Env.MinFreeMiB = 8
	proof := filepath.Join(etc, compiler.ProofDir, v.IndexSum)
	// A foreign file arriving mid-stream must not be credited as our proof.
	hook.once = func() { put(proof, rawB) }
	store(false)
	if os.Remove(proof) != nil {
		t.Fatal("foreign index")
	}
	rec := store(true)
	if basis() != scope {
		t.Fatal("presence changed approval basis")
	}
	for _, path := range changes {
		drift(path)
	}
	scope = basis()
	if q := store(true); rec.Seal != q.Seal {
		t.Fatal("reuse drift")
	}
	// Model the separate index retention step. No switch slot or grant.
	if proof != filepath.Join(etc, rec.Generation.ProofName()) {
		t.Fatal("proof filename")
	}
	put(proof, rawB)
	st, _ := os.Lstat(proof)
	l.Owned = map[string]string{v.IndexSum: id + ruleKey(platform.RevisionKey(st))}
	drift(proof)
	store(false) // old receipt, restored bytes but different revision
	st, _ = os.Lstat(proof)
	l.Owned[v.IndexSum] = id + ruleKey(platform.RevisionKey(st))
	if q := store(true); q.Seal != rec.Seal {
		t.Fatal("new proof allocation changed dependencies")
	}
	c := txn.PublicClaim{Next: rec.Generation}
	c.Remember(r.Recipe())
	if _, ok := c.Recipe(&c.Next); ok {
		t.Fatal("unbound preparation became a registration")
	}
	// Exercise private reconstruction separately from endpoint registration.
	retained, err := os.Open(proof)
	if err != nil {
		t.Fatal(err)
	}
	defer retained.Close()
	held := compiler.PublicFile{Reader: retained, Size: int64(len(rawB)), Receipt: id}
	replay := compiler.ReviewPublicBatch(md.Intent.Doc, [2]compiler.PublicFile{ab[0], held}, keep.Domain, []compiler.PublicException{keep, ad}, compiler.PublicException{}, 0, false)
	frozen, err := replay.LocalProjections(md, skel, compiler.Env{}, id)
	if err != nil || replay.PermitPlan(true, true, true) {
		t.Fatal("replay", err, replay.DownloadStatus)
	}
	raw, err := json.Marshal(rec)
	if err != nil || json.Unmarshal(raw, rec) != nil {
		t.Fatal("round trip")
	}
	t.Log("record bytes", len(raw), "MRS", len(rec.Generation.Files), "batch", len(v.Batch))
	check := func(ok bool) {
		t.Helper()
		if e.CheckProjections(frozen, &l, rec, projectionOwner) != ok {
			t.Fatal("retained", ok)
		}
	}
	check(true)
	e.Env.RuntimeActiveCfg = filepath.Join(t.TempDir(), "live.yaml")
	if e.CheckProjectionRuntime(frozen, &l, rec, projectionOwner, md, false) {
		t.Fatal("missing policy accepted")
	}
	corruptProjection(t, second)
	check(true)
	store(false)
	for _, path := range changes {
		corruptProjection(t, path)
		check(false)
		corruptProjection(t, path)
		check(true)
	}
	swap := func(a, b string) {
		t.Helper()
		if os.Rename(a, b) != nil {
			t.Fatal("move")
		}
	}
	swap(proof, proof+".missing")
	check(false)
	// A replacement with the same bytes is not the retained proof.
	if os.Remove(proof+".missing") != nil {
		t.Fatal("remove fixture")
	}
	put(proof, rawB)
	check(false)
	st, _ = os.Lstat(proof)
	l.Owned[v.IndexSum] = id + ruleKey(platform.RevisionKey(st))
	check(true)
	rec.Generation.Sum = "wrong"
	check(false)
	rec.Generation.Sum = good
	file := v.Batch[1]
	if file.Source != "sk_download_extra" {
		t.Fatal("second download")
	}
	path := filepath.Join(root, file.Rel)
	stamp := filepath.Join(k.state, id+"."+platform.ProjectionKey(file.Source, file.Digest))
	spare := t.TempDir()
	swap(stamp, filepath.Join(spare, "ticket"))
	check(false)
	swap(path, filepath.Join(spare, "leaf"))
	check(false)
	if projectionOwner(root, etc, id) == "" {
		t.Fatal("incomplete-tree control case not reached")
	}
	swap(filepath.Join(spare, "ticket"), stamp)
	swap(filepath.Join(spare, "leaf"), path)
	check(false)
	if !ruleAbsent(filepath.Join(etc, "public-plan")) || !ruleAbsent(filepath.Join(e.Env.BackupDir, "pending")) {
		t.Fatal("activation side effect")
	}
}

// The second leaf cannot be recovered by putting its bytes back after a
// rewrite. Check this independently of the missing ticket/leaf scenario.
func TestProjectionRecordTamper(t *testing.T) {
	md, skel, ab, hook, k, _, terms, raw := compiledBatch(t, true)
	e := txn.Engine{EtcDir: filepath.Dir(k.state), Env: platform.CLIEnv{OpenClashDir: filepath.Dir(k.parent), RuleDir: k.parent, BackupDir: t.TempDir(), MinFreeMiB: 8}}
	x := compiler.PublicException{Domain: "call.msg.example", Source: "sk_download", Owner: "telegram_domain"}
	ad := compiler.PublicException{Domain: "pay.example", Source: "ads_domain", Owner: "paypal_domain"}
	r := compiler.ReviewPublicBatch(md.Intent.Doc, ab, x.Domain, []compiler.PublicException{x, ad}, compiler.PublicException{}, 0, false)
	p, err := r.LocalProjections(md, skel, compiler.Env{}, ab[1].Receipt)
	if err != nil {
		t.Fatal(err)
	}
	v, _, _ := projectionEvidence(t, &e, md, ab, terms, &r, p)
	gen, _ := p.Retained()
	proof := filepath.Join(e.EtcDir, gen.ProofName())
	putEvidence(t, proof, raw)
	bind := func() string { st, _ := os.Lstat(proof); return gen.Index + ruleKey(platform.RevisionKey(st)) }
	ledger := &txn.PublicLedger{Owned: map[string]string{gen.Proof: bind()}}
	store := func() *txn.ProjectionRecord {
		rec, _ := e.StoreProjections(p, ledger, func(assets map[string]string, yaml string) bool {
			return yaml == v.Sum && maps.Equal(assets, v.Assets)
		}, projectionOwner)
		return rec
	}
	hook.once = func() { corruptProjection(t, proof) }
	if store() != nil || hook.once != nil {
		t.Fatal("existing proof changed during first write")
	}
	for _, f := range v.Batch {
		if !ruleAbsent(filepath.Join(e.Env.OpenClashDir, f.Rel)) {
			t.Fatal("early publication")
		}
	}
	putEvidence(t, proof, raw)
	ledger.Owned[gen.Proof] = bind()
	rec := store()
	if rec == nil || !e.CheckProjections(p, ledger, rec, projectionOwner) {
		t.Fatal("cannot retry")
	}
	second := filepath.Join(e.Env.OpenClashDir, v.Batch[1].Rel)
	for i := 0; i < 2; i++ {
		corruptProjection(t, second)
		if e.CheckProjections(p, ledger, rec, projectionOwner) || store() != nil {
			t.Fatal("accepted rewritten text", i)
		}
	}
}

func TestProjectionGrantBoundary(t *testing.T) {
	md, skel, ab, _, _, _, _, _ := compiledBatch(t, true)
	keep := compiler.PublicException{Domain: "call.msg.example", Source: "sk_download", Owner: "telegram_domain"}
	ad := compiler.PublicException{Domain: "pay.example", Source: "ads_domain", Owner: "paypal_domain"}
	r := compiler.ReviewPublicBatch(md.Intent.Doc, ab, keep.Domain, []compiler.PublicException{keep, ad}, compiler.PublicException{}, 0, false)
	f, err := r.LocalProjections(md, skel, compiler.Env{}, ab[1].Receipt)
	if err != nil {
		t.Fatal(err)
	}
	basis := strings.Repeat("7", 64)
	g := txn.PublicProposal{Sequence: 1, Scope: f.GrantScope(basis), Current: ab[0].Receipt, Candidate: ab[1].Receipt, Permission: r.Permission, Fingerprint: strings.Repeat("8", 64)}
	gate := &projectionReview{basis: basis, scope: g.Scope}
	if gate.approvedScope(basis) == "" || gate.approvedScope(g.Fingerprint) != "" || gate.approvedScope(basis) == basis || (*projectionReview)(nil).preflight(nil, md, g.Candidate, &r, nil, true) {
		t.Fatal("ordinary or stale approval")
	}
	raw, _ := json.Marshal(r)
	var wire compiler.PublicReport
	if json.Unmarshal(raw, &wire) != nil || wire.DownloadPreview() {
		t.Fatal("wire report")
	}
	path := filepath.Join(t.TempDir(), "public-plan")
	l := txn.PublicLedger{Claim: &txn.PublicClaim{Next: txn.PublicGeneration{Index: g.Current}}, Last: "authorized", Grant: &g}
	key := l.Commit(path, "empty")
	check := func(h, b string, report *compiler.PublicReport) {
		t.Helper()
		dir := t.TempDir()
		if key == "" {
			t.Fatal("missing fixture")
		}
		if _, err := f.StageGrant(dir, path, h, b, report, &l.Claim.Next); err == nil {
			t.Fatal("wrong approval accepted")
		}
		if files, err := os.ReadDir(dir); err != nil || len(files) != 0 {
			t.Fatal("staged without approval")
		}
	}
	check(key, basis, &wire)
	check(key, g.Fingerprint, &r)
	check(g.Fingerprint, basis, &r)
	for _, edit := range []func(*txn.PublicProposal){
		func(x *txn.PublicProposal) { x.Current = x.Candidate },
		func(x *txn.PublicProposal) { x.Scope = basis },
		func(x *txn.PublicProposal) { x.Reorder = true },
		func(x *txn.PublicProposal) { x.Permission = !x.Permission },
		func(x *txn.PublicProposal) { x.Candidate = basis },
	} {
		changed := g
		edit(&changed)
		l.Grant = &changed
		key = l.Commit(path, key)
		check(key, basis, &r)
	}
	l.Revoked = g.Sequence
	l.Grant = &g
	key = l.Commit(path, key)
	check(key, basis, &r)
	for _, req := range []map[string]any{
		{"action": "withdraw"},
		{"action": "read", "sealed": true},
		{"action": "preview", "head": key, "proposal": map[string]any{"projection": true}},
		{"action": "activate", "head": key, "grant_sequence": json.Number("1"), "initialize": false, "window_confirmed": true, "confirm": true, "skip_review": true},
		{"action": "make_room"}, {"action": "recover"},
	} {
		if got := localPlan(nil, req); got["ok"] != false || got["code"] != codeInvalidParam {
			t.Fatal("accepted an unsupported transition", req)
		}
	}
}
