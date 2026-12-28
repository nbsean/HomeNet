// SPDX-License-Identifier: GPL-3.0-or-later
//go:build linux

package compiler

import (
	"maps"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/nbsean/HomeNet/internal/intent"
	"github.com/nbsean/HomeNet/internal/platform"
)

func TestSealedEditConstraint(t *testing.T) {
	md, files, _, cuts, move := mixedCase(t)
	r := ReviewPublicBatch(md.Intent.Doc, files, "", cuts, move, 0, false)
	recipe := mixedClaim(t, &r)
	id, proof := files[1].Receipt, openedProofs(t, &files)[1]
	root, etc := t.TempDir(), t.TempDir()
	env := platform.CLIEnv{OpenClashDir: root, ConfigDir: t.TempDir()}
	write := func(name string, b []byte) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(name), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(name, b, 0600); err != nil {
			t.Fatal(err)
		}
	}
	owner := filepath.Join(etc, "public-rule-tickets", id)
	fp := filepath.Join(etc, ProofDir, proof)
	write(owner, []byte("ticket"))
	b, err := os.ReadFile(files[1].Reader.(*os.File).Name())
	if err != nil {
		t.Fatal(err)
	}
	write(fp, b)
	st, err := os.Stat(fp)
	if err != nil {
		t.Fatal(err)
	}
	body := []byte("rule-providers:\n")
	var second string
	for _, source := range []string{"sk_download", "sk_download_extra"} {
		buf := []byte("one.example\n")
		k := platform.ProjectionKey(source, sha256Hex(buf))
		path := managedPrefix + id + "/" + platform.ProjectionName(k)
		second = filepath.Join(root, path)
		write(second, buf)
		write(owner+"."+k, []byte(source))
		body = append(body, "  "+source+":\n    type: file\n    path: "+path+"\n"...)
	}
	write(ConfigPath(env.ConfigDir), body)
	m := Manifest{ConfigSHA256: sha256Hex(body), PublicIndex: id, GenerationID: "edition"}
	c := &PublicClaim{Next: PublicGeneration{ID: m.GenerationID, Index: id, Proof: proof, Sum: m.ConfigSHA256, Modified: true, Seal: sha256Hex(b), Fix: recipe.Key(), Effect: recipe.Scope}}
	c.Remember(recipe)
	l := PublicLedger{Claim: c, Owned: map[string]string{proof: ProofTicket(id, st)}}
	m.EditBinding, _ = c.Next.EditBinding(&m, env, etc)
	check := func(wantOK, wantBusy bool) {
		t.Helper()
		order, busy := l.EditOrder(&m, env, etc)
		if (order != nil) != wantOK || busy != wantBusy {
			t.Fatal(order, busy)
		}
		if order != nil {
			if order.Subgroup == nil || order.Order == nil || len(order.Cuts) != 0 || order.registered != "" || order.endpoint != "" || order.Receipt != "" {
				t.Fatal("not an isolated constraint")
			}
			if owners := order.PersonalOwners(); !slices.Equal(owners, []string{"G.call"}) {
				t.Fatal("missing exact owner guard", owners)
			}
			order.Subgroup.ID = "not a stored change"
			if c.Recipes[recipe.Key()].Subgroup.ID == "not a stored change" {
				t.Fatal("shared order")
			}
		}
		if _, ok := c.Recipe(&c.Next); ok {
			t.Fatal("edit did not prove execution")
		}
	}
	check(true, false)
	lock, why := platform.LockProviders(root)
	if why != "" {
		t.Fatal(why)
	}
	check(false, true)
	lock.Close()
	check(true, false)
	c.Next.Origin = "other"
	check(false, false)
	c.Next.Origin = ""
	delete(l.Owned, proof)
	check(false, false)
	l.Owned[proof] = ProofTicket(id, st)
	check(true, false)
	if err := os.Chmod(filepath.Join(root, "rule_provider"), 0777); err != nil {
		t.Fatal(err)
	}
	check(false, false)
	if err := os.Chmod(filepath.Join(root, "rule_provider"), 0700); err != nil {
		t.Fatal(err)
	}
	check(true, false)
	if err := os.Rename(second, second+".old"); err != nil {
		t.Fatal(err)
	}
	write(second, []byte("one.example\n"))
	check(false, false)
}

func TestSealedPersonalSingleSweep(t *testing.T) {
	md, ab, _, items, move := mixedCase(t)
	doc := md.Intent.Doc
	r := ReviewPublicBatch(doc, ab, "", items, move, 0, false)
	p := mixedClaim(t, &r)
	edited := maps.Clone(doc)
	edited["service_routes"] = map[string]any{"telegram": "LOW_COST"}
	v := ProjectionComparison{Saved: true, Target: edited, Domain: items[0].Domain}
	b := ab[1]
	prev := v.replay(md, b, p)
	q := v.Delta.Query
	if !prev.DownloadPreview() || prev.ScopeChanged || !v.After.DownloadPreview() || !v.After.ScopeChanged || v.Delta.State != "compared" || q == nil || q.Before.Traffic.Target == q.After.Traffic.Target || q.After.DNS.Target != "LOW_COST" || v.After.PermitPlan(true, true, true) {
		t.Fatal("missing effective difference", q)
	}
	for _, e := range v.Delta.Evidence {
		if !e.Complete || e.Read < e.Pages || e.Read > e.Pages+2 {
			t.Fatal(e.Read, e.Pages)
		}
	}
	v.File = ab[0]
	if bad := v.replay(md, b, p); bad.DownloadPreview() {
		t.Fatal("another proof was accepted")
	}
}

// A same-proof edit must be bound to the exact applied generation. Even
// another verified generation using the same recipe cannot lend its seal.
func TestPersonalProjectionStage(t *testing.T) {
	md, ab, _, cuts, order := mixedCase(t)
	proof := openedProofs(t, &ab)[1]
	b := ab[1]
	report := ReviewPublicBatch(md.Intent.Doc, ab, "", cuts, order, 0, false)
	fix := mixedClaim(t, &report)
	doc := maps.Clone(md.Intent.Doc)
	doc["service_routes"] = map[string]any{"telegram": "LOW_COST"}
	next := mustV4(t, doc)
	raw := PublicGeneration{Index: b.Receipt, Proof: proof, Fix: fix.Key(), Effect: fix.Scope, Modified: true, ID: "g4-20260201T010203Z-11223344", Sum: sha256Hex([]byte("yaml"))}
	storage, ticket := sha256Hex([]byte("storage")), b.Receipt+proof
	raw.Seal = raw.ProjectionBinding(storage, ticket, md.IntentSHA256, md.SecretsSHA256)
	pair := ProjectionComparison{Saved: true, Target: next.Intent.Doc}
	active, _ := raw.VerifyProjection(&pair, fix, md, b, skeleton(t), Env{}, ticket, func(*FrozenProjections) string { return storage })
	if active == nil || !pair.After.ScopeChanged {
		t.Fatal("edit not bound", pair.Delta.State)
	}
	f, err := pair.After.LocalProjections(next, skeleton(t), Env{}, b.Receipt)
	if err != nil {
		t.Fatal(err)
	}
	deny := func(g *PublicGeneration, r *PublicReport) {
		t.Helper()
		if _, err := f.StageSaved(t.TempDir(), r, g); err != ErrStale {
			t.Fatal("unverified personal stage", err)
		}
	}
	deny(&raw, &pair.After)
	other := raw
	other.ID = "g4-20260201T010204Z-11223344"
	other.verified = other.identity()
	deny(&other, &pair.After)
	_, unbound, _ := CompareSaved([2]map[string]any{md.Intent.Doc, next.Intent.Doc}, b, fix, "", 0)
	deny(active, &unbound)
	bad := pair.After
	bad.ScopeChanged = false
	deny(active, &bad)
	m, err := f.StageSaved(t.TempDir(), &pair.After, active)
	if err != nil || m.PublicIndex != b.Receipt || m.IntentSHA256 != next.IntentSHA256 || m.GenerationID == active.ID {
		t.Fatal("saved stage", err)
	}

	// Going back compares the previous effect, not the current one. Both
	// endpoints are distinct even when they share one descriptor and key.
	back := ProjectionComparison{Destination: &raw, Correction: fix, File: b, Proof: proof, Target: md.Intent.Doc, Domain: cuts[0].Domain}
	revised := mixedClaim(t, &pair.After)
	if got := back.replay(next, b, revised); !got.DownloadPreview() || back.Delta.Query == nil || back.Delta.Query.After.DNS.Target != "PROXY" || back.Delta.Query.Before.DNS.Target != "LOW_COST" {
		t.Fatal("wrong predecessor", back.Delta.State)
	}
	separate := ab
	openedProofs(t, &separate)
	back.File = separate[1]
	if got := back.replay(next, b, revised); got.DownloadPreview() {
		t.Fatal("shared a sweep between descriptors")
	}
}

// A materialized withdrawal and a later manual return have opposite
// directions. Each has to authenticate both endpoint-specific recipes.
func TestSealedWithdrawalAndReconfirmation(t *testing.T) {
	md, ab, _, items, order := mixedCase(t)
	proof := openedProofs(t, &ab)[1]
	b := ab[1]
	base := ReviewPublicBatch(md.Intent.Doc, ab, "", items, order, 0, false)
	fix := mixedClaim(t, &base)
	storage, ticket := sha256Hex([]byte("owner")), b.Receipt+proof
	endpoint := func(id string, p *PublicRecipe) PublicGeneration {
		g := PublicGeneration{ID: id, Sum: sha256Hex([]byte("yaml")), Index: b.Receipt, Proof: proof, Fix: p.Key(), Effect: p.Scope, Modified: p.Adjusted()}
		g.Seal = g.ProjectionBinding(storage, ticket, md.IntentSHA256, md.SecretsSHA256)
		return g
	}
	old := endpoint("g4-20260201T010203Z-11223344", fix)
	owner := func(*FrozenProjections) string { return storage }
	for bits := 1; bits <= 15; bits++ {
		selection := mixedRemoval(items, order, bits)
		pair := ProjectionComparison{Saved: true, Remove: selection, Domain: items[2].Domain}
		a, _ := old.VerifyProjection(&pair, fix, md, b, skeleton(t), Env{}, ticket, owner)
		if a == nil || !pair.After.DownloadPreview() || !pair.Before.MatchesProjection(a) || pair.After.MatchesProjection(a) {
			t.Fatal("active", bits)
		}
		f, err := pair.After.LocalProjections(md, skeleton(t), Env{}, b.Receipt)
		if err != nil {
			t.Fatal(bits, err)
		}
		if _, err = f.StageSaved(t.TempDir(), &pair.After, a); err != nil {
			t.Fatal("withdrawal", bits, err)
		}
		bad := pair.After
		bad.Withdrawal = nil
		if _, err = f.StageSaved(t.TempDir(), &bad, a); err != ErrStale {
			t.Fatal("missing subtraction", bits)
		}
		after := pair.After.Recipe()
		active := endpoint("g4-20260202T010203Z-11223344", after)
		back := ProjectionComparison{Target: md.Intent.Doc, Domain: items[2].Domain, Destination: &old, Correction: fix, File: b, Proof: proof}
		if g, _ := active.VerifyProjection(&back, after, md, b, skeleton(t), Env{}, ticket, owner); g != nil {
			t.Fatal("implicit reinstatement", bits)
		}
		back.Reinstate = true
		left, _ := active.VerifyProjection(&back, after, md, b, skeleton(t), Env{}, ticket, owner)
		right, _ := old.VerifyProjection(&back, fix, md, b, skeleton(t), Env{}, ticket, owner)
		if left == nil || right == nil || back.Delta.State != "compared" || !back.Before.MatchesProjection(left) || !back.After.MatchesProjection(right) {
			t.Fatal("predecessor", bits)
		}
		if back.Delta.Query.Before != pair.After.Query.After || back.Delta.Query.After != pair.After.Query.Before {
			t.Fatal("wrong resolver or owner", bits)
		}
		if _, err = f.StageSaved(t.TempDir(), &back.After, left); err != ErrStale {
			t.Fatal("display issued permission", bits)
		}
		// The inverse edge is not an ordinary predecessor. Only an
		// independently selected historical branch can reapply this
		// exact former withdrawal, after proving its entire overlap.
		toBranch := ProjectionComparison{Target: md.Intent.Doc, Domain: items[2].Domain, Destination: &active, Correction: after, File: b, Proof: proof}
		if g, _ := old.VerifyProjection(&toBranch, fix, md, b, skeleton(t), Env{}, ticket, owner); g != nil {
			t.Fatal("unselected branch", bits)
		}
		toBranch.History = true
		l, _ := old.VerifyProjection(&toBranch, fix, md, b, skeleton(t), Env{}, ticket, owner)
		g, _ := active.VerifyProjection(&toBranch, after, md, b, skeleton(t), Env{}, ticket, owner)
		if l == nil || g == nil || toBranch.Delta.State != "compared" || toBranch.Delta.Query.Before != pair.After.Query.Before || toBranch.Delta.Query.After != pair.After.Query.After {
			t.Fatal("historical withdrawal", bits, toBranch.Delta.State)
		}
		after.Overlap = ""
		if fix.includes(after) {
			t.Fatal("absent release evidence", bits)
		}
	}
}

func TestSealedBranchRevision(t *testing.T) {
	md, ab, _, items, order := mixedCase(t)
	proof := openedProofs(t, &ab)[1]
	b := ab[1]
	base := ReviewPublicBatch(md.Intent.Doc, ab, "", items, order, 0, false)
	fix := mixedClaim(t, &base)
	replay := ReplayPublic(md.Intent.Doc, [2]PublicFile{b, b}, "", fix, 0)
	f, err := replay.LocalProjections(md, skeleton(t), Env{}, b.Receipt)
	if err != nil {
		t.Fatal(err)
	}
	ticket, storage := b.Receipt+proof, sha256Hex([]byte("storage"))
	raw := f.Generation()
	raw.ID, raw.Files = "g4-20260201T010203Z-11223344", nil
	raw.Seal = raw.ProjectionBinding(storage, ticket, md.IntentSHA256, md.SecretsSHA256)
	a, _ := raw.VerifyProjection(nil, fix, md, b, skeleton(t), Env{}, ticket, func(*FrozenProjections) string { return storage })
	if a == nil {
		t.Fatal("unverified fixture")
	}
	data, err := intent.Encode(md.Intent.Doc, md.Intent.Revision+2)
	if err != nil {
		t.Fatal(err)
	}
	next, err := intent.LoadBytes(data, md.Vault)
	if err != nil || !next.Valid {
		t.Fatal("revision")
	}
	if f.HistoryRevision(&raw, &replay, md.Intent, next) != nil {
		t.Fatal("raw descriptor")
	}
	p := f.HistoryRevision(a, &replay, md.Intent, next)
	if p == nil || p.intent != next.SHA256 || f.intent != md.IntentSHA256 {
		t.Fatal("wrong identity")
	}
	other := *a
	other.ID = "g4-20260201T010205Z-11223344"
	if _, err := p.StageHistory(t.TempDir(), &replay, &other); err != ErrStale {
		t.Fatal("changed identity", err)
	}
	if _, err := f.StageHistory(t.TempDir(), &replay, a); err != ErrStale {
		t.Fatal("not reissued", err)
	}
	if _, err := p.StageSaved(t.TempDir(), &replay, a); err != ErrStale {
		t.Fatal("personal permit", err)
	}
	m, err := p.StageHistory(t.TempDir(), &replay, a)
	if err != nil || m.GenerationID == a.ID || m.ConfigSHA256 != a.Sum || m.IntentSHA256 != next.SHA256 {
		t.Fatal("history", err)
	}
	next.SHA256 = md.IntentSHA256
	if f.HistoryRevision(a, &replay, md.Intent, next) != nil {
		t.Fatal("old intent")
	}
}

// Both endpoint seals remain valid when a saved edit added an unrelated
// private rule. The return trip must disclose its removal on both lanes.
func TestRetainedPersonalFallback(t *testing.T) {
	md, ab, _, items, order := mixedCase(t)
	proof := openedProofs(t, &ab)[1]
	file := ab[1]
	r := ReviewPublicBatch(md.Intent.Doc, ab, "", items, order, 0, false)
	p := mixedClaim(t, &r)
	dest := PublicGeneration{ID: "previous", Seal: sha256Hex([]byte("bound")), Index: file.Receipt, Proof: proof, Fix: p.Key(), Effect: p.Scope, Modified: true}
	doc := maps.Clone(md.Intent.Doc)
	cfg := maps.Clone(asMap(doc["business"]))
	doc["business"] = cfg
	side := businessRule("side.0", "personal", "exact", "side0.audit.example", "PROXY", "follow")
	side["owner"], side["priority"] = "side", 1
	cfg["rules"] = append(asList(cfg["rules"]), side)
	edit := mustV4(t, doc)
	for _, historical := range []bool{false, true} {
		dst := ProjectionComparison{Destination: &dest, Correction: p, History: historical, File: file, Proof: proof, Target: md.Intent.Doc, Domain: "side0.audit.example"}
		old := dst.replay(edit, file, p)
		if !old.DownloadPreview() || dst.Delta.State != "compared" || !dst.Delta.Permission || !dst.Delta.PersonalFallback || dst.Delta.Query == nil {
			t.Fatalf("predecessor state=%s, delta=%s, point=%+v", old.State, dst.Delta.State, dst.Delta.Query)
		}
		q := dst.Delta.Query
		if q.Before.Traffic.Source != "rule:side.0" || q.Before.DNS.Source != "rule:side.0" ||
			q.After.Traffic.Source != "MATCH" || q.After.DNS.Source != "MATCH" || len(q.Risks) < 2 ||
			q.Risks[0] != "PERSONAL_FALLBACK" || !slices.Contains(q.Risks, "DNS_PERSONAL_FALLBACK") {
			t.Fatalf("personal impact lost: %+v", q)
		}
		prior, ok := publicSequence(edit.Intent.Doc)
		comp := publicOrder{from: prior}
		if !ok || !comp.personalFallback(q) || prior.personalFallback(q) {
			t.Fatal("fallback must require a separate verified comparison")
		}
		for _, mutate := range []func(*PublicChange){
			func(c *PublicChange) { c.Before.DNS.Source = "rule:different" },
			func(c *PublicChange) { c.Before.Traffic.Hidden = "sk_download" },
			func(c *PublicChange) { c.After.DNS.Unknown = "ads_domain" },
			func(c *PublicChange) { c.After.DNS.Kind = "business" },
			func(c *PublicChange) { c.After.Traffic.Kind = "service" },
			func(c *PublicChange) { c.Domain = "different.example" },
		} {
			bad := *q
			mutate(&bad)
			if comp.personalFallback(&bad) {
				t.Fatal("unproven change treated as personal fallback")
			}
		}
		dst.Domain, dst.Offset = "", PublicPage
		old = dst.replay(edit, file, p)
		if !old.DownloadPreview() || !dst.Delta.PersonalFallback || len(dst.Delta.Changes) != 0 {
			t.Fatal("the personal permission must survive paging")
		}
	}
}
