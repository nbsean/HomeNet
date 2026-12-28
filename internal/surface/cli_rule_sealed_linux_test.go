// SPDX-License-Identifier: GPL-3.0-or-later
//go:build linux

package surface

import (
	"bytes"
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"testing"

	"github.com/nbsean/HomeNet/internal/compiler"
	"github.com/nbsean/HomeNet/internal/intent"
	"github.com/nbsean/HomeNet/internal/platform"
	"github.com/nbsean/HomeNet/internal/txn"
	"github.com/nbsean/HomeNet/internal/vault"
	"github.com/nbsean/HomeNet/tests/indexfixture"
)

type sealedTest struct {
	e     *txn.Engine
	md    compiler.Mode
	skel  []byte
	k     *ruleKeeper
	pair  [2]compiler.PublicFile
	terms map[string]string
	l     txn.PublicLedger
	h     txn.PublicHistory
	head  string
}

func newSealedTest(t *testing.T) *sealedTest {
	md, skel, pair, _, k, _, terms, _ := compiledBatch(t, true)
	etc := filepath.Dir(k.state)
	e := &txn.Engine{EtcDir: etc, Env: platform.CLIEnv{OpenClashDir: filepath.Dir(k.parent), RuleDir: k.parent, BackupDir: t.TempDir(), MinFreeMiB: 8}}
	raw, err := intent.Encode(md.Intent.Doc, md.Intent.Revision)
	if err != nil {
		t.Fatal(err)
	}
	keys, err := md.Vault.Encode()
	if err != nil {
		t.Fatal(err)
	}
	putEvidence(t, vault.Path(etc), keys)
	putEvidence(t, filepath.Join(etc, "public-history-2"), raw)
	if platform.SHA256Hex(raw) != md.IntentSHA256 || platform.SHA256Hex(keys) != md.SecretsSHA256 {
		t.Fatal("fixture digest")
	}
	s := &sealedTest{e: e, md: md, skel: skel, k: k, pair: pair, terms: terms, head: "empty"}
	s.l.Owned = map[string]string{}
	s.l.Claim = &txn.PublicClaim{Last: &txn.PublicPoint{}}
	s.h.Docs = map[string]txn.HistoryDoc{}
	return s
}

func (s *sealedTest) publish(t *testing.T) {
	t.Helper()
	raw, _ := json.Marshal(s.h)
	putEvidence(t, filepath.Join(s.e.EtcDir, "public-history-0"), raw)
	s.l.History = "0" + platform.SHA256Hex(raw)
	s.head = s.l.Commit(filepath.Join(s.e.EtcDir, "public-plan"), s.head)
	if s.head == "" {
		t.Fatal("ledger")
	}
}

func (s *sealedTest) prepare(t *testing.T, rev string, n int, withdraw *compiler.PublicRecipe) (txn.PublicGeneration, *compiler.PublicRecipe, *compiler.FrozenProjections) {
	t.Helper()
	rows := maps.Clone(s.terms)
	if rev != "b" {
		for _, src := range []string{"sk_download", "sk_download_extra"} {
			rows[src] += "\tz" + rev + ".more.example"
		}
	}
	data := indexfixture.WithIP(t, publicFixture(t, rev, rows), "ip")
	id := indexfixture.Receipt(data)
	file := compiler.PublicFile{Reader: bytes.NewReader(data), Size: int64(len(data)), Receipt: id}
	if withdraw == nil && rev != "b" {
		batch, raw := sealedBatch(file, rows)
		if why := s.k.stage(batch, &raw); why != "STAGED" {
			t.Fatal(why)
		}
	}
	ab := [2]compiler.PublicFile{s.pair[0], file}
	items := []compiler.PublicException{{Domain: "call.msg.example", Source: "sk_download", Owner: "telegram_domain"}, {Domain: "pay.example", Source: "ads_domain", Owner: "paypal_domain"}}
	var r compiler.PublicReport
	if withdraw == nil {
		r = compiler.ReviewPublicBatch(s.md.Intent.Doc, ab, "", items, compiler.PublicException{}, 0, false)
	} else {
		r = compiler.ReviewWithdrawal(s.md.Intent.Doc, [2]compiler.PublicFile{file, file}, "", withdraw, 0, &compiler.Withdrawal{Cuts: items})
	}
	p, err := r.LocalProjections(s.md, s.skel, compiler.Env{}, id)
	if err != nil || !r.DownloadPreview() || r.PermitPlan(true, true, true) {
		t.Fatal("compile", rev, r.State, r.DownloadStatus, err)
	}
	v, _, _ := projectionEvidence(t, s.e, s.md, ab, rows, &r, p)
	rec, why := s.e.StoreProjections(p, &s.l, func(a map[string]string, d string) bool { return maps.Equal(v.Assets, a) && v.Sum == d }, projectionOwner)
	if why != "" {
		t.Fatal(why)
	}
	dir := s.e.EtcDir
	path := filepath.Join(dir, rec.Generation.ProofName())
	if _, ok := s.l.Owned[v.IndexSum]; !ok {
		putEvidence(t, path, data)
		st, _ := os.Lstat(path)
		s.l.Owned[v.IndexSum] = id + ruleKey(platform.RevisionKey(st))
	}
	m := compiler.Manifest{GenerationID: fmt.Sprintf("g4-20261201T100000Z-%08x", n), SchemaVersion: compiler.GenerationSchema, CompilerVersion: compiler.Version, ConfigSHA256: v.Sum, PublicIndex: id, IntentSHA256: s.md.IntentSHA256, SecretsSHA256: s.md.SecretsSHA256}
	var decoded txn.ProjectionRecord
	encoded, _ := json.Marshal(rec)
	if json.Unmarshal(encoded, &decoded) != nil || decoded.Endpoint(m, "", &s.l) != nil {
		t.Fatal("wire preparation")
	}
	changed := *rec
	changed.Generation.ID = m.GenerationID
	if changed.Endpoint(m, "", &s.l) != nil {
		t.Fatal("retagged storage")
	}
	origin := ""
	if n == 4 {
		origin = "g4-20261201T100000Z-00000002"
	}
	copied := *rec
	g := rec.Endpoint(m, origin, &s.l)
	if g == nil || len(g.Files) != 0 || len(g.Seal) != 64 || copied.Endpoint(m, "", &s.l) != nil {
		t.Fatal("no sealed endpoint")
	}
	s.h.Docs[g.ID] = txn.HistoryDoc{Slot: 2, Intent: m.IntentSHA256, Secrets: m.SecretsSHA256}
	return *g, r.Recipe(), p
}

// Construct a fresh engine and read the durable head and catalog on every
// call, without access to any in-process approval, frozen layout or claim.
func (s *sealedTest) read(t *testing.T, id string, role txn.ProjectionRole, want string) *compiler.PublicRecipe {
	t.Helper()
	e := txn.Engine{Env: s.e.Env, EtcDir: s.e.EtcDir}
	g, r, state := e.ReadProjection(s.head, id, role, s.skel, compiler.Env{}, projectionOwner)
	if state != want || (g != nil) != (want == "verified") || (r != nil) != (g != nil) {
		t.Fatal("read", id, role, state, "want", want)
	}
	if g != nil {
		l, _ := txn.ReadLedger(filepath.Join(e.EtcDir, "public-plan"))
		if g.ID != id || g.Fix != r.Key() || g.Effect != r.Scope {
			t.Fatal("wrong endpoint")
		}
		if role != txn.ProjectionBranch {
			again, ok := l.Claim.Recipe(g)
			if !ok || again.Key() != r.Key() {
				t.Fatal("missing verification")
			}
		}
		raw, _ := json.Marshal(g)
		var stripped txn.PublicGeneration
		if json.Unmarshal(raw, &stripped) != nil {
			t.Fatal("encode")
		}
		if _, ok := l.Claim.Recipe(&stripped); ok {
			t.Fatal("JSON registration")
		}
		g.Origin = g.ID
		if _, ok := l.Claim.Recipe(g); ok {
			t.Fatal("registration mutation")
		}
	}
	return r
}

func TestSealedEndpoints(t *testing.T) {
	s := newSealedTest(t)
	a, pa, _ := s.prepare(t, "c", 1, nil)
	b, pb, fb := s.prepare(t, "b", 2, nil)
	c, pc, _ := s.prepare(t, "d", 3, nil)
	l := s.l.Claim
	l.Last.Before, l.Before, l.Next = a, b, c
	for _, p := range []*compiler.PublicRecipe{pa, pb, pc} {
		l.Remember(p)
	}
	s.publish(t)
	for _, g := range []*txn.PublicGeneration{&a, &b, &c} {
		if _, ok := l.Recipe(g); ok || s.e.HistoryIntact(g) {
			t.Fatal("MRS-only bypass")
		}
		s.read(t, g.ID, txn.ProjectionClaim, "verified")
	}
	s.read(t, c.ID, txn.ProjectionActive, "projection_unverified")
	// Move B outside the authoritative transition, remove its table entry.
	s.h.Branch, s.h.Recipe = &b, pb
	l.Before = a
	l.Last = nil
	delete(l.Recipes, b.Fix)
	s.publish(t)
	s.read(t, b.ID, txn.ProjectionClaim, "projection_unverified")
	s.read(t, b.ID, txn.ProjectionBranch, "verified")
	for _, src := range []string{"sk_download", "sk_download_extra"} {
		corruptProjection(t, filepath.Join(s.k.parent, src+".txt"))
	}
	s.read(t, b.ID, txn.ProjectionBranch, "verified")
	s.h.RecordOnly = true
	s.publish(t)
	s.read(t, b.ID, txn.ProjectionBranch, "record_only")
	s.h.RecordOnly = false
	for _, mutate := range []func(*txn.PublicGeneration){
		func(g *txn.PublicGeneration) { g.Seal = c.Seal },
		func(g *txn.PublicGeneration) { g.Origin = c.ID },
		func(g *txn.PublicGeneration) { g.Proof = c.Proof },
		func(g *txn.PublicGeneration) { g.Sum = c.Sum },
		func(g *txn.PublicGeneration) { g.Cut = "" },
	} {
		other := b
		mutate(&other)
		s.h.Branch = &other
		s.publish(t)
		s.read(t, b.ID, txn.ProjectionBranch, "projection_unverified")
	}
	s.h.Branch = &b
	s.publish(t)
	live := filepath.Join(s.k.parent, "sk_apple.txt")
	corruptProjection(t, live)
	s.read(t, b.ID, txn.ProjectionBranch, "projection_unverified")
	corruptProjection(t, live)
	s.read(t, b.ID, txn.ProjectionBranch, "verified")
	file := fb.ProjectionFiles()[1]
	corruptProjection(t, filepath.Join(s.e.Env.OpenClashDir, file.Rel))
	s.read(t, b.ID, txn.ProjectionBranch, "projection_unverified")
	s.read(t, c.ID, txn.ProjectionClaim, "verified")
}

func TestSealedWithdrawal(t *testing.T) {
	s := newSealedTest(t)
	b, p, _ := s.prepare(t, "b", 2, nil)
	s.l.Claim.Next = b
	s.l.Claim.Remember(p)
	s.publish(t)
	old := s.read(t, b.ID, txn.ProjectionClaim, "verified")
	w, pw, _ := s.prepare(t, "b", 3, old)
	if w.Modified || w.Cut != "" || pw.Overlap == "" || w.Seal == "" {
		t.Fatal("release")
	}
	c := s.l.Claim
	c.Before, c.Next, c.Barrier = b, w, true
	c.Remember(pw)
	c.Snapshot = "prior.tar.gz"
	putEvidence(t, filepath.Join(s.e.Env.BackupDir, "last"), []byte(c.Snapshot))
	s.publish(t)
	if _, state := s.e.Predecessor(&s.l, &s.h, &c.Next); state != "withdrawal_barrier" {
		t.Fatal(state)
	}
	// A later failed attempt must not erase the barrier on Last.
	interrupted := txn.PublicClaim{Last: &c.PublicPoint, PublicPoint: txn.PublicPoint{Before: w}}
	if _, state := s.e.Predecessor(&txn.PublicLedger{Claim: &interrupted}, &s.h, &interrupted.Before); state != "withdrawal_barrier" {
		t.Fatal("lost barrier", state)
	}
	released := s.read(t, w.ID, txn.ProjectionClaim, "verified")
	if released.Adjusted() || released.Overlap != pw.Overlap {
		t.Fatal("lost overlap")
	}
	putEvidence(t, filepath.Join(s.e.Env.BackupDir, "pending"), []byte("interrupted"))
	s.read(t, w.ID, txn.ProjectionClaim, "recovery_required")
}

func TestSealedReplacements(t *testing.T) {
	for _, which := range []string{"proof", "reticket", "first", "second", "ticket", "remove", "catalog", "vault", "dynamic", "provider", "lock", "stale", "pending", "unknown"} {
		t.Run(which, func(t *testing.T) {
			s := newSealedTest(t)
			b, fix, p := s.prepare(t, "b", 2, nil)
			s.l.Claim.Next = b
			s.l.Claim.Remember(fix)
			s.h.Branch, s.h.Recipe = &b, fix
			s.publish(t)
			s.read(t, b.ID, txn.ProjectionBranch, "verified")
			want := "projection_unverified"
			root := s.e.Env.OpenClashDir
			path := func(f string) string { return filepath.Join(root, f) }
			replace := func(f string) {
				data, err := os.ReadFile(f)
				if err != nil {
					t.Fatal(err)
				}
				putEvidence(t, f+".other", data)
				if os.Rename(f+".other", f) != nil {
					t.Fatal("replace")
				}
			}
			file := p.ProjectionFiles()[1]
			switch which {
			case "proof":
				corruptProjection(t, filepath.Join(s.e.EtcDir, b.ProofName()))
			case "reticket":
				name := filepath.Join(s.e.EtcDir, b.ProofName())
				replace(name)
				st, _ := os.Lstat(name)
				s.l.Owned[b.Proof] = b.Index + ruleKey(platform.RevisionKey(st))
				s.publish(t)
			case "first":
				replace(path(p.ProjectionFiles()[0].Rel))
			case "second":
				replace(path(file.Rel))
			case "ticket":
				replace(filepath.Join(s.k.state, b.Index+"."+platform.ProjectionKey(file.Source, file.Digest)))
			case "remove":
				if os.Remove(path(file.Rel)) != nil {
					t.Fatal("unlink fixture")
				}
			case "catalog":
				corruptProjection(t, filepath.Join(s.e.EtcDir, "public-history-0"))
			case "vault":
				corruptProjection(t, vault.Path(s.e.EtcDir))
			case "dynamic":
				corruptProjection(t, path("GeoSite.dat"))
			case "provider":
				corruptProjection(t, path("proxy_provider/sub_s1.yaml"))
			case "lock":
				lock, err := platform.LockProviders(root)
				if err != "" {
					t.Fatal(err)
				}
				defer lock.Close()
			case "stale":
				s.head = "empty"
			case "pending":
				putEvidence(t, filepath.Join(s.e.Env.BackupDir, "pending"), []byte("recovery"))
				want = "recovery_required"
			case "unknown":
				delete(s.l.Owned, b.Proof)
				s.publish(t)
			}
			s.read(t, b.ID, txn.ProjectionClaim, want)
			s.read(t, b.ID, txn.ProjectionBranch, want)
		})
	}
}

func TestSealedOrigin(t *testing.T) {
	s := newSealedTest(t)
	b, recipe, _ := s.prepare(t, "b", 2, nil)
	event, _, _ := s.prepare(t, "b", 4, nil)
	if b.Sum != event.Sum || b.Index != event.Index || b.Seal == event.Seal || event.Origin != b.ID {
		t.Fatal("identity")
	}
	c := s.l.Claim
	c.Before, c.Next = b, event
	c.Remember(recipe)
	s.publish(t)
	s.read(t, b.ID, txn.ProjectionClaim, "verified")
	s.read(t, event.ID, txn.ProjectionClaim, "verified")
	c.Next.Origin = ""
	s.publish(t)
	s.read(t, event.ID, txn.ProjectionClaim, "projection_unverified")
	c.Next = event
	c.Next.ID = b.ID
	s.publish(t)
	s.read(t, b.ID, txn.ProjectionClaim, "projection_unverified")
}

// No in-memory approval or manifest shortcut. Use the rendered files,
// registration and actual ownership records on a fresh reader.
func TestSealedReadOnlyActive(t *testing.T) {
	s := newSealedTest(t)
	g, fix, f := s.prepare(t, "b", 2, nil)
	s.l.Claim.Next = g
	s.l.Claim.Remember(fix)
	s.publish(t)
	env := s.e.Env
	env.RuntimeActiveCfg = filepath.Join(t.TempDir(), "running.yaml")
	for _, path := range []string{compiler.ConfigPath(env.ConfigDir), env.RuntimeActiveCfg} {
		if err := f.WriteConfig(path); err != nil {
			t.Fatal(err)
		}
	}
	m := compiler.Manifest{GenerationID: g.ID, SchemaVersion: compiler.GenerationSchema, CompilerVersion: compiler.Version, ConfigSHA256: g.Sum, PublicIndex: g.Index, IntentSHA256: s.md.IntentSHA256, SecretsSHA256: s.md.SecretsSHA256}
	m.EditBinding, _ = g.EditBinding(&m, env, s.e.EtcDir)
	if m.EditBinding == "" {
		t.Fatal("missing edit receipt")
	}
	record := filepath.Join(compiler.StagingDir(env.StagingDir), "applied.json")
	write := func(m compiler.Manifest) {
		data, err := json.Marshal(m)
		if err != nil {
			t.Fatal(err)
		}
		putEvidence(t, record, append(data, '\n'))
	}
	write(m)
	p := compiler.Paths{Etc: s.e.EtcDir, OpenClashDir: env.OpenClashDir, Staging: filepath.Dir(record), ConfigDir: env.ConfigDir, Share: t.TempDir()}
	raw, err := intent.Encode(s.md.Intent.Doc, s.md.Intent.Revision)
	if err != nil {
		t.Fatal(err)
	}
	putEvidence(t, intent.Path(p.Etc), raw)
	putEvidence(t, filepath.Join(p.Share, "openclash", compiler.SkeletonName), s.skel)
	audit := func(code string) {
		t.Helper()
		result := compiler.Audit(p)
		f := result["findings"].([]compiler.Finding)
		if result["pass"] != false || result["plan_mode"] != "controlled" || len(f) != 1 || f[0].Code != code {
			t.Fatal(result)
		}
	}
	audit("projection_unverified")
	p.OpenClashDir = t.TempDir()
	audit("projection_invalid")
	p.OpenClashDir = env.OpenClashDir
	e := txn.Engine{Env: env, EtcDir: s.e.EtcDir}
	defer e.Close()
	if e.PublicReadLock() {
		t.Fatal("read created lock")
	}
	putEvidence(t, filepath.Join(env.BackupDir, ".homenet.lock"), nil)
	if !e.PublicReadLock() {
		t.Fatal("read lock")
	}
	read := func(ok bool, owner func(string, string, string) string) {
		t.Helper()
		a, r, state := e.ReadProjection(s.head, g.ID, txn.ProjectionActive, s.skel, compiler.Env{}, owner)
		if (state == "verified") != ok || (a != nil) != ok || (r != nil) != ok {
			t.Fatal(state)
		}
	}
	read(true, projectionOwner)
	if a, why := e.PublicBase(s.l.Claim); a != nil || why != "runtime_guard_required" {
		t.Fatal("unbound read leaked", why)
	}
	other := m
	for _, invalid := range []string{"", m.ConfigSHA256} {
		other.EditBinding = invalid
		write(other)
		audit("projection_invalid")
		read(false, projectionOwner)
	}
	other = m
	write(m)
	other.GenerationID = "g4-20261201T100000Z-000000ff"
	read(false, func(root, etc, id string) string { write(other); write(m); return projectionOwner(root, etc, id) })
	read(true, projectionOwner)
	for _, src := range []string{"sk_download", "sk_download_extra"} {
		corruptProjection(t, filepath.Join(s.k.parent, src+".txt"))
	}
	read(true, projectionOwner)
	lock, why := platform.LockProviders(env.OpenClashDir)
	if why != "" {
		t.Fatal(why)
	}
	audit("projection_invalid")
	if e.RulePins() != nil {
		t.Fatal("unsafe collection")
	}
	lock.Close()
	putEvidence(t, filepath.Join(env.BackupDir, "pending"), []byte("another.tar.gz\n"))
	read(false, projectionOwner)
	if e.RulePins() != nil {
		t.Fatal("pending must retain all")
	}
}
