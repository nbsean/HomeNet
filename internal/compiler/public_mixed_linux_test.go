// SPDX-License-Identifier: GPL-3.0-or-later
//go:build linux

package compiler

import (
	"bytes"
	"encoding/json"
	"maps"
	"slices"
	"strings"
	"testing"

	"github.com/nbsean/HomeNet/internal/policy"
)

// One suffix group, a different provider's two exact claims (default
// service and personal), an unrelated ad and a superseded draft keep.
func mixedCase(t *testing.T) (Mode, [2]PublicFile, map[string]string, []PublicException, PublicException) {
	t.Helper()
	d, move := subgroupCase()
	move.Source = "sk_download_extra"
	voice := businessRule("G.call", "personal", "suffix", "voice.game.example", "PROXY", "DIRECT")
	voice["owner"], voice["layer"], voice["priority"] = "G", 9, 30
	cfg := asMap(d["business"])
	cfg["rules"] = append(asList(cfg["rules"]), voice)
	call := PublicException{"call.voice.game.example", "sk_download", "rule:G.call"}
	cfg["standalone"] = []any{map[string]any{"domain": call.Domain, "exit": "pool:main"}}
	md := mustV4(t, d)
	d = md.Intent.Doc
	chat := PublicException{"chat.msg.example", call.Source, "telegram_domain"}
	ad := PublicException{"pay.example", "ads_domain", "paypal_domain"}
	rows := map[string]string{chat.Owner: "+.msg.example", ad.Owner: ad.Domain, ad.Source: "deny.example", call.Source: "other.example", move.Source: "+.patch.steam.example"}
	a, _ := downloadIndex(t, d, "a", "ip", rows)
	rows[ad.Source] += "\t" + ad.Domain
	rows[call.Source] = call.Domain + "\t" + chat.Domain + "\t" + rows[call.Source]
	rows[move.Source] = "+." + move.Domain + "\t" + rows[move.Source]
	b, _ := downloadIndex(t, d, "b", "ip", rows)
	return md, [2]PublicFile{a, b}, rows, []PublicException{chat, ad, call}, move
}

// Only compiler algorithm tests model an endorsement. The I/O tests
// establish it by checking a real private ledger and all retained files.
func attestFixture(t *testing.T, c *PublicClaim) {
	t.Helper()
	if _, ok := c.Recipe(&c.Next); ok {
		t.Fatal("unverified recipe")
	}
	c.Next.Seal = sha256Hex([]byte("fixture"))
	c.Next.verified = c.Next.identity()
}

func mixedClaim(t *testing.T, r *PublicReport) *PublicRecipe {
	t.Helper()
	p := r.Recipe()
	if !r.DownloadPreview() || !r.Permission || p == nil || p.registered != "" || !hexID(p.Scope, 64) || !hexID(p.DownloadOwners, 64) {
		t.Fatalf("no guarded recipe %s %s", r.State, r.DownloadStatus)
	}
	c := PublicClaim{Next: PublicGeneration{Index: p.Receipt, Modified: true, Fix: p.Key(), Effect: p.Scope}}
	c.Remember(p)
	stored, err := json.Marshal(c)
	if err != nil {
		t.Fatal(err)
	}
	var back PublicClaim
	if err = json.Unmarshal(stored, &back); err != nil {
		t.Fatal(err)
	}
	attestFixture(t, &back)
	fix, ok := back.Recipe(&back.Next)
	if !ok || !fix.registeredKeeps() || fix.Key() != p.Key() {
		t.Fatal("registration lost")
	}
	return fix
}

func TestPublicMixedRoundTrip(t *testing.T) {
	md, ab, rows, items, move := mixedCase(t)
	d, b := md.Intent.Doc, ab[1]
	chat, ad, call := items[0], items[1], items[2]
	draft := PublicException{"img." + move.Domain, move.Source, move.Owner}
	first := ReviewPublicBatch(d, ab, call.Domain, append(slices.Clone(items), draft), move, 0, false)
	fix := mixedClaim(t, &first)
	if len(fix.Cuts) != 3 || *fix.Order != move || fix.Subgroup == nil || first.Preserve.Replaced != draft.Domain || first.Preserve.Restored < 2 || exactAt(fix.Cuts, draft.Domain) != (PublicException{}) {
		t.Fatal("incorrect draft absorption", fix, first.Preserve)
	}
	check := func(r PublicReport) []byte {
		t.Helper()
		if !r.DownloadPreview() || r.PermitPlan(true, true, true) || r.PermitUpdate(true, true, true, false) || len(r.Downloads) != 2 || r.Correction == nil || r.Correction.PublicException != ad || len(r.Correction.Additional) != 0 || r.Correction.Digest != sha256Hex([]byte("deny.example\n")) {
			t.Fatal(r.State, r.DownloadStatus, r.Correction)
		}
		if _, err := CompilePublic(md, skeleton(t), Env{}, b.Receipt, r); err == nil {
			t.Fatal("activation escaped guard")
		}
		v, err := publicLayout(md, skeleton(t), Env{}, b.Receipt, &r)
		if err != nil {
			t.Fatal(err)
		}
		root, err := policy.ParseBoundedYAML(v.YAML, policy.MaxRuntimePolicyBytes, 0)
		if err != nil {
			t.Fatal(err)
		}
		m, ok := modelWithTrial(root, trialPaths(r, b.Receipt))
		if !ok {
			t.Fatal("cannot read trial configuration")
		}
		for _, q := range r.Downloads {
			traffic, dns := false, false
			for _, line := range m.rules {
				if strings.HasPrefix(line, "RULE-SET,"+call.Source+",") {
					break
				}
				if line == "DOMAIN,"+q.Domain+","+resolveRuleTarget(q.Before.Traffic.Target) {
					traffic = true
				}
			}
			for _, run := range publicDNS(t, m) {
				for _, id := range run.Sources {
					if id == call.Source && !dns {
						t.Fatal("late DNS", q.Domain)
					}
					if id == "inline:"+q.Domain && !dns {
						dns = run.Target == q.Before.DNS.Target
					}
				}
			}
			if !traffic || !dns {
				t.Fatal("not preserved in emitted rows", q.Domain)
			}
		}
		return v.YAML
	}
	yaml := check(first)
	bb := [2]PublicFile{b, b}
	for _, x := range []PublicException{chat, ad, call, move, {"sibling." + move.Domain, move.Source, move.Owner}} {
		v := ReplayPublic(d, bb, x.Domain, fix, 0)
		if v.ScopeChanged || v.Recipe().Key() != fix.Key() || !bytes.Equal(check(v), yaml) {
			t.Fatal("replay drift", x)
		}
		q := v.Query
		if q.Before != q.After || q.Raw == nil || q.Raw.Traffic.Source != x.Source || q.Raw.DNS.Source != x.Source || q.After.Traffic.Source != x.Owner || q.After.DNS.Source != x.Owner {
			t.Fatal(x, q)
		}
		if x == call && (q.After.DNS.DNSMode != "standalone" || q.After.DNS.Target != "pool:main") || x.Owner == move.Owner && q.After.DNS.Target != "DIRECT" {
			t.Fatal("incorrect DNS", q)
		}
	}
	if q := ReplayPublic(d, bb, "patch.steam.example", fix, 0).Query; q.After.Traffic.Source != move.Source || q.After.DNS.Source != move.Source {
		t.Fatal("unrelated download lost", q)
	}
	rows[chat.Source] += "\tupdates.other.example"
	c, _ := downloadIndex(t, d, "c", "ip", rows)
	bc := [2]PublicFile{b, c}
	next := ReviewPublicUpdate(d, bc, chat.Domain, items, move, 0, false, fix)
	follow := mixedClaim(t, &next)
	if len(next.Continuity) != 4 || follow.Key() == fix.Key() || next.fileBinding == first.fileBinding || next.ScopeChanged || next.PermitPlan(true, true, true) {
		t.Fatal("incorrect renewal", next.Continuity)
	}
	for i := range items {
		r := ReviewPublicUpdate(d, bc, chat.Domain, slices.Delete(slices.Clone(items), i, i+1), move, 0, false, fix)
		if r.State != "correction_recheck_required" || r.Recipe() != nil {
			t.Fatal("silent loss", i, r.State)
		}
	}
	for _, change := range []map[string]string{
		{chat.Source: "+.msg.example\t" + rows[chat.Source]},
		{move.Source: rows[move.Source] + "\t" + chat.Domain},
		{ad.Source: call.Domain + "\t" + rows[ad.Source]},
		{chat.Owner: "other.msg.example"},
		{chat.Source: call.Domain},
	} {
		mut := maps.Clone(rows)
		maps.Copy(mut, change)
		bad, _ := downloadIndex(t, d, "d", "ip", mut)
		r := ReviewPublicUpdate(d, [2]PublicFile{b, bad}, chat.Domain, items, move, 0, false, fix)
		if r.State == "invalid_index" || r.State == "integrity" || r.Recipe() != nil || r.DownloadPreview() || r.State == "reviewable" {
			t.Fatal("accepted changed witness", change)
		}
	}
}

func TestPublicMixedIsolation(t *testing.T) {
	md, ab, _, items, move := mixedCase(t)
	d, b := md.Intent.Doc, ab[1]
	r := ReviewPublicBatch(d, ab, "", items, move, 0, false)
	p := mixedClaim(t, &r)
	same := [2]PublicFile{b, b}
	c := PublicClaim{Next: PublicGeneration{Index: b.Receipt, Modified: true, Fix: p.Key(), Effect: p.Scope}}
	c.Remember(p)
	attestFixture(t, &c)
	other := c.Next
	other.Effect = sha256Hex([]byte("unregistered"))
	if _, ok := c.Recipe(&other); ok {
		t.Fatal("unregistered effect accepted")
	}
	if c.Recipes[p.Key()].registered != "" {
		t.Fatal("stored replay capability")
	}
	for _, dst := range []*PublicRecipe{p, r.Recipe()} {
		dst.Cuts[0].Domain = "impostor.example"
		dst.Order.Owner = "rule:another"
		dst.Subgroup.From.Layer = 2
	}
	q, ok := c.Recipe(&c.Next)
	if !ok || q.Key() != r.Recipe().Key() {
		t.Fatal("recipe aliased input")
	}
	q.Cuts[0].Owner = "rule:other"
	q.Order.Domain = "fake.example"
	q.Subgroup.Business = "another"
	p, ok = c.Recipe(&c.Next)
	if !ok || !p.registeredKeeps() || q.registeredKeeps() {
		t.Fatal("recipe aliased output")
	}
	if !ProveCuts(b, r.Correction.Digest, p, nil) {
		t.Fatal("valid advertising proof lost")
	}
	stripped := *p
	stripped.DownloadOwners = ""
	stripped.Cuts = []PublicException{items[1]}
	badScope := *p
	badScope.Scope = sha256Hex([]byte("other"))
	for _, bad := range []*PublicRecipe{r.Recipe(), q, &stripped, &badScope} {
		if got := ReplayPublic(d, same, "", bad, 0); got.State != "invalid_replay" || got.Recipe() != nil {
			t.Fatal(got.State)
		}
		if ProveCuts(b, r.Correction.Digest, bad, nil) {
			t.Fatal("unregistered ad reconstruction")
		}
		h := CompareHistory([2]map[string]any{d, d}, same, [2]*PublicRecipe{bad, bad}, "", 0)
		if h.State != "runtime_guard_required" {
			t.Fatal(h.State)
		}
	}
	w := &Withdrawal{Cuts: []PublicException{items[1]}}
	if got := ReviewWithdrawal(d, same, "", p, 0, w); !got.DownloadPreview() || got.PermitWithdrawal(true, true, true, true, false) {
		t.Fatal(got.State)
	}
	r.State = "reviewable"
	r.Withdrawal = w
	if r.PermitWithdrawal(true, true, true, true, false) {
		t.Fatal("unexpected withdrawal grant")
	}
}

func TestPublicMixedSavedScope(t *testing.T) {
	md, ab, _, items, move := mixedCase(t)
	d, b := md.Intent.Doc, ab[1]
	r := ReviewPublicBatch(d, ab, "", items, move, 0, false)
	p := mixedClaim(t, &r)
	edit := maps.Clone(d)
	edit["service_routes"] = map[string]any{"telegram": "LOW_COST"}
	docs := [2]map[string]any{d, edit}
	old, next, delta := CompareSaved(docs, b, p, items[0].Domain, 0)
	if !old.DownloadPreview() || !next.DownloadPreview() || old.ScopeChanged || !next.ScopeChanged || delta.State != "compared" || next.Recipe().Key() != p.Key() {
		t.Fatal(old.State, next.State, next.DownloadStatus, delta.State, old.ScopeChanged, next.ScopeChanged)
	}
	q := delta.Query
	if q == nil || q.Raw == nil || q.Raw.Traffic.Source != items[0].Source || q.Before.Traffic.Target != "PROXY" || q.Before.DNS.Target != "PROXY" || q.After.Traffic.Target != "LOW_COST" || q.After.DNS.Target != "LOW_COST" {
		t.Fatal(q)
	}
	for i, v := range []*PublicReport{&old, &next} {
		if v.binding(docs[i], b.Receipt) != v.fileBinding || v.PermitPlan(true, true, true) {
			t.Fatal("unbound or released", i)
		}
		other := *v
		other.priorProof = "other"
		if other.binding(docs[i], b.Receipt) == v.fileBinding {
			t.Fatal("old scope not bound")
		}
	}
	// A different saved intent can be reviewed, but cannot silently
	// substitute for the registered left endpoint.
	if _, _, v := CompareSaved([2]map[string]any{edit, d}, b, p, "", 0); v.State == "compared" {
		t.Fatal("accepted changed left scope")
	}
	// The personal rule ID alone does not identify its owning business.
	asMap(asList(asMap(d["business"])["rules"])[1])["owner"] = "another"
	if v := ReplayPublic(d, [2]PublicFile{b, b}, "", p, 0); v.State != "invalid_replay" || v.Recipe() != nil {
		t.Fatal(v.State)
	}
}

func TestPublicMixedRenewalBinding(t *testing.T) {
	md, ab, rows, items, move := mixedCase(t)
	d := md.Intent.Doc
	first := ReviewPublicBatch(d, ab, "", items, move, 0, false)
	fix := mixedClaim(t, &first)
	b := PublicGeneration{ID: "original", Index: ab[1].Receipt, Proof: first.indexSum,
		Modified: true, Fix: fix.Key(), Effect: fix.Scope}
	claim := PublicClaim{Next: b}
	claim.Remember(fix)
	attestFixture(t, &claim)
	b = claim.Next
	fix, ok := claim.Recipe(&b)
	if !ok {
		t.Fatal("verified B required")
	}
	rows[items[0].Source] += "\tsecond.msg.example"
	c, _ := downloadIndex(t, d, "c", "ip", rows)
	next := append(slices.Clone(items), PublicException{"second.msg.example", items[0].Source, items[0].Owner})
	compare := func(p *PublicRecipe) PublicReport {
		return ReviewPublicUpdate(d, [2]PublicFile{ab[1], c}, items[2].Domain, next, move, 0, false, p)
	}
	r := compare(fix)
	if !r.RenewsProjection(&b) || len(r.Continuity) != 4 || !r.ScopeChanged || r.Query.Before != r.Query.After || r.Query.After.DNS.Target != "pool:main" || r.PermitPlan(true, true, true) {
		t.Fatal("renewal lost a witness or acquired execution rights", r.State, r.Continuity)
	}
	plan, err := r.LocalProjections(md, skeleton(t), Env{}, c.Receipt)
	if err != nil {
		t.Fatal(err)
	}
	basis := sha256Hex([]byte("review"))
	grant := PublicProposal{Sequence: 2, Current: b.Index, Candidate: c.Receipt, Scope: plan.GrantScope(basis), Permission: true, Reorder: true, ScopeChange: true, Fingerprint: sha256Hex([]byte("fingerprint"))}
	ledger := PublicLedger{Claim: &claim, Grant: &grant, Sequence: 2}
	valid := func() bool { return plan.ValidGrant(&ledger, basis, &r, &b) }
	if !valid() {
		t.Fatal("missing approval")
	}
	grant.ScopeChange = false
	if valid() {
		t.Fatal("unconfirmed expansion")
	}
	grant.ScopeChange = true
	ledger.Revoked = 2
	if valid() {
		t.Fatal("revoked grant")
	}
	ledger.Revoked = 0
	for _, mutate := range []func(*PublicGeneration){
		func(g *PublicGeneration) { g.ID = "new" },
		func(g *PublicGeneration) { g.Origin = "another" },
		func(g *PublicGeneration) { g.Seal = sha256Hex([]byte("other")) },
		func(g *PublicGeneration) { g.Proof = sha256Hex([]byte("different file")) },
		func(g *PublicGeneration) { g.Effect = sha256Hex([]byte("different scope")) },
	} {
		other := b
		mutate(&other)
		other.verified = other.identity()
		if r.RenewsProjection(&other) || plan.ValidGrant(&ledger, basis, &r, &other) {
			t.Fatal("proof reused across endpoints")
		}
	}
	claim.Next.ID = "subsequent"
	claim.Next.verified = claim.Next.identity()
	other, ok := claim.Recipe(&claim.Next)
	if !ok {
		t.Fatal("second endpoint")
	}
	second := compare(other)
	if valid() || second.RenewsProjection(&b) || !second.RenewsProjection(&claim.Next) || r.fileBinding == second.fileBinding {
		t.Fatal("same receipt and actions reused an approval")
	}
	raw, _ := json.Marshal(b)
	var decoded PublicGeneration
	if json.Unmarshal(raw, &decoded) != nil || r.RenewsProjection(&decoded) || claim.Recipes[b.Fix].endpoint != "" {
		t.Fatal("serialized registration")
	}
	raw, _ = json.Marshal(r)
	var reply PublicReport
	if json.Unmarshal(raw, &reply) != nil || reply.RenewsProjection(&b) {
		t.Fatal("serialized reply")
	}
}
