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
)

func mixedRemoval(items []PublicException, move PublicException, bits int) *Withdrawal {
	w := &Withdrawal{}
	for i, x := range items {
		if bits&(1<<i) != 0 {
			w.Cuts = append(w.Cuts, x)
		}
	}
	if bits&8 != 0 {
		w.Order = move
	}
	return w
}

func TestPauseGroupWithdrawal(t *testing.T) {
	md, ab, _, items, move := mixedCase(t)
	cfg := asMap(md.Intent.Doc["business"])
	r := businessRule("X.other", "personal", "exact", "other.local.example", "PROXY", "DIRECT")
	r["owner"] = "X"
	cfg["rules"] = append(asList(cfg["rules"]), r)
	for _, id := range []string{"G", "X"} {
		cfg["groups"] = append(asList(cfg["groups"]), map[string]any{"id": id, "name": "Game", "icon": "game", "exit": "PROXY"})
	}
	md = mustV4(t, md.Intent.Doc)
	d, b := md.Intent.Doc, ab[1]
	pause := func(index int) map[string]any {
		doc, edit := maps.Clone(d), maps.Clone(asMap(d["business"]))
		groups := slices.Clone(asList(edit["groups"]))
		group := maps.Clone(asMap(groups[index]))
		group["disabled"], groups[index] = true, group
		edit["groups"], doc["business"] = groups, edit
		return doc
	}
	call := items[2]
	original := ReviewPublicBatch(d, ab, call.Domain, items, move, 0, false)
	active, _ := registerTrial(t, md, b, &original)
	paused := pause(0)
	if CheckBusiness(paused) != nil || active.CheckSubgroup(paused) != "unsupported_order" {
		t.Fatal("paused group was eligible for registered ordering")
	}
	same := [2]PublicFile{b, b}
	if bad := ReplayPublic(paused, same, call.Domain, active, 0); bad.DownloadPreview() || bad.Recipe() != nil {
		t.Fatal("an inactive owner retained its protections")
	}
	released := ReviewWithdrawal(d, same, call.Domain, active, 0, mixedRemoval(items, move, 12))
	remaining, _ := registerTrial(t, md, b, &released)
	// The old certificate alone cannot vouch for a changed overlap.
	if failed := ReplayPublic(paused, same, call.Domain, remaining, 0); failed.State != "overlap_recheck_required" || failed.DownloadPreview() {
		t.Fatal("isolated replay approved a new scope", failed.State)
	}
	p := remaining
	for _, docs := range [][2]map[string]any{{d, paused}, {paused, d}} {
		old, next, delta := CompareSaved(docs, b, p, call.Domain, 0)
		if delta.State != "compared" || !next.DownloadPreview() || !next.ScopeChanged || next.Recipe().Key() != remaining.Key() ||
			next.Overlap != remaining.Overlap || delta.Query.After.Traffic.Source != call.Source || delta.Query.After.DNS.Source != call.Source {
			t.Fatal("pause not independently reviewable", old.State, next.State, next.ScopeChanged, delta.State, delta.Changes)
		}
		p, _ = registerTrial(t, mustV4(t, docs[1]), b, &next)
		if check := ReplayPublic(docs[1], same, call.Domain, p, 0); !check.DownloadPreview() || check.ScopeChanged || check.Query.After != delta.Query.After {
			t.Fatal("restart lost the approved endpoint", check.State)
		}
		if p.Scope == remaining.Scope {
			continue
		}
		for _, change := range []string{"rename", "pause"} {
			t.Run("unrelated-"+change, func(t *testing.T) {
				edit := pause(1)
				groups := asList(asMap(edit["business"])["groups"])
				groups[0] = asList(asMap(paused["business"])["groups"])[0]
				if change == "rename" {
					delete(asMap(groups[1]), "disabled")
					asMap(groups[1])["name"] = "Other"
				}
				_, after, comparison := CompareSaved([2]map[string]any{paused, edit}, b, p, call.Domain, 0)
				if !after.DownloadPreview() || after.ScopeChanged || comparison.State != "compared" || comparison.Query.After != delta.Query.After {
					t.Fatal("unrelated group invalidated a verified suspension", after.State, comparison.State)
				}
			})
		}
	}
	// A different group (even with the same name) can be paused and
	// resumed. Neither operation authorizes any withdrawn protection.
	other := pause(1)
	for _, docs := range [][2]map[string]any{{d, other}, {other, d}} {
		old, next, delta := CompareSaved(docs, b, remaining, call.Domain, 0)
		if delta.State != "compared" || !next.DownloadPreview() || len(next.Recipe().Cuts) != 2 || next.Recipe().Order != nil {
			t.Fatal("withdrawal no longer replayable", old.State, next.State, delta.State, next.DownloadStatus)
		}
		if got := delta.Query.After; got.Traffic.Source != call.Source || got.DNS.Source != call.Source {
			t.Fatal("personal grant revived", got)
		}
	}
}

func TestPauseGroupSingleChange(t *testing.T) {
	// Use the same normalized shape as both sides of a saved comparison.
	makeDoc := func() map[string]any {
		return map[string]any{
			"business": map[string]any{
				"preset":     "balanced",
				"groups":     []any{map[string]any{"id": "G"}, map[string]any{"id": "X"}},
				"rules":      []any{map[string]any{"id": "G.call", "owner": "G", "dns": "DIRECT", "exit": "PROXY"}},
				"standalone": []any{map[string]any{"domain": "voice.example", "exit": "DIRECT"}},
			},
		}
	}
	for _, change := range []string{"revision", "group", "second-switch", "binding", "exit", "dns", "exact-dns", "preset", "resource", "invalid"} {
		t.Run(change, func(t *testing.T) {
			a, b := makeDoc(), makeDoc()
			b["revision"] = 7
			cfg := asMap(b["business"])
			groups := asList(cfg["groups"])
			group := asMap(groups[0])
			group["disabled"] = true
			rule := asMap(asList(cfg["rules"])[0])
			switch change {
			case "group":
				group["id"] = "Y"
			case "second-switch":
				asMap(groups[1])["disabled"] = true
			case "binding":
				rule["owner"] = "X"
			case "exit":
				rule["exit"] = "DIRECT"
			case "dns":
				rule["dns"] = "PROXY"
			case "exact-dns":
				asMap(asList(cfg["standalone"])[0])["exit"] = "PROXY"
			case "preset":
				cfg["preset"] = "blank"
			case "resource":
				b["pools"] = []any{}
			case "invalid":
				a["unknown"], b["unknown"] = make(chan int), make(chan int)
			}
			for i, docs := range [][2]map[string]any{{a, b}, {b, a}} {
				p := singlePause(docs)
				if change == "revision" {
					if p == nil || p.owner != "G" || p.resume != (i == 1) {
						t.Fatal("lost single parent transition", p)
					}
				} else if p != nil {
					t.Fatal("additional edit accepted", change)
				}
			}
			if group["disabled"] != true || b["revision"] != 7 || a["revision"] != nil {
				t.Fatal("edited signed input")
			}
		})
	}
}

func TestPauseGroupRetainedProof(t *testing.T) {
	for _, nextOwner := range []string{"", "X", "dormant"} {
		t.Run("receiver-"+nextOwner, func(t *testing.T) {
			d, _ := subgroupCase()
			cfg := asMap(d["business"])
			for _, id := range []string{"G", nextOwner} {
				if id != "" {
					cfg["groups"] = append(asList(cfg["groups"]), map[string]any{"id": id, "name": "Same", "icon": "game", "exit": "PROXY"})
				}
			}
			var rules []any
			items := []PublicException{
				{"call.voice.example", "sk_download", "rule:G.call"},
				{"pay.wallet.example", "sk_download", "rule:G.pay"},
			}
			for i, x := range items {
				row := businessRule(x.Owner[5:], "personal", "exact", x.Domain, "PROXY", "DIRECT")
				row["owner"], row["layer"], row["priority"] = "G", 9, i+1
				rules = append(rules, row)
			}
			if nextOwner != "" {
				row := businessRule("X.call", "personal", "exact", items[0].Domain, "DIRECT", "PROXY")
				row["owner"], row["layer"], row["priority"] = nextOwner, 9, 5
				rules = append(rules, row)
				if nextOwner == "dormant" {
					asMap(asList(cfg["groups"])[1])["disabled"] = true
				}
			}
			cfg["rules"] = rules
			cfg["standalone"] = []any{map[string]any{"domain": items[1].Domain, "exit": "pool:main"}}
			md := mustV4(t, d)
			d = md.Intent.Doc
			a, _ := downloadIndex(t, d, "a", "ip", map[string]string{"sk_download": "other.example"})
			b, _ := downloadIndex(t, d, "b", "ip", map[string]string{"sk_download": items[0].Domain + "\tother.example\t" + items[1].Domain})
			files := [2]PublicFile{a, b}
			proof := openedProofs(t, &files)[1]
			b = files[1]
			query := items[1].Domain
			r := ReviewPublicBatch(d, files, query, items, PublicException{}, 0, false)
			approved, _ := registerTrial(t, md, b, &r)
			files[0] = b
			w := ReviewWithdrawal(d, files, query, approved, 0, &Withdrawal{Cuts: items})
			fix, _ := registerTrial(t, md, b, &w)
			if fix.Adjusted() || fix.Overlap == "" {
				t.Fatal("missing evidence of withdrawal")
			}
			paused := mustV4(t, d)
			asMap(asList(asMap(paused.Intent.Doc["business"])["groups"])[0])["disabled"] = true
			paused = mustV4(t, paused.Intent.Doc)
			pair := ProjectionComparison{Saved: true, Target: paused.Intent.Doc, Domain: query}
			raw := PublicGeneration{ID: "g4-20260201T010203Z-11223344", Index: b.Receipt, Proof: proof, Effect: fix.Scope, Fix: fix.Key(), Sum: sha256Hex([]byte("yaml"))}
			storage, ticket := sha256Hex([]byte("storage")), b.Receipt+proof
			raw.Seal = raw.ProjectionBinding(storage, ticket, md.IntentSHA256, md.SecretsSHA256)
			active, _ := raw.VerifyProjection(&pair, fix, md, b, skeleton(t), Env{}, ticket, func(*FrozenProjections) string { return storage })
			if active == nil || pair.Before.Acknowledged != 2 {
				t.Fatal("missing active proof", pair.Before.State)
			}
			if nextOwner == "X" {
				// The queried payment safely loses its owner but voice changes
				// to a different group with the same name and a new DNS.
				if pair.After.State != "overlap_recheck_required" || pair.Delta.State != "" || pair.After.DownloadPreview() || pair.After.savedFrom != "" {
					t.Fatal("a safe point masked a takeover")
				}
				return
			}
			if pair.Delta.State != "compared" || !pair.After.ScopeChanged || pair.After.Acknowledged != 0 || pair.After.Overlap != fix.Overlap || pair.After.Recipe().Key() != fix.Key() {
				t.Fatal("pause failed", pair.Delta.State, pair.After.State)
			}
			f, err := pair.After.LocalProjections(paused, skeleton(t), Env{}, b.Receipt)
			if err != nil {
				t.Fatal(err)
			}
			bad := pair.After
			bad.ScopeChanged = false
			if _, err := f.StageSaved(t.TempDir(), &bad, active); err != ErrStale {
				t.Fatal("missing confirmation")
			}
			if _, err := f.StageSaved(t.TempDir(), &pair.After, active); err != nil {
				t.Fatal(err)
			}
			rest, _ := registerTrial(t, paused, b, &pair.After)
			if nextOwner == "dormant" {
				// Both endpoints are reduced. Activating a new receiver
				// still changes the signed set even on a safe point query.
				changed := mustV4(t, paused.Intent.Doc).Intent.Doc
				delete(asMap(asList(asMap(changed["business"])["groups"])[1]), "disabled")
				_, failed, delta := CompareSaved([2]map[string]any{paused.Intent.Doc, changed}, b, rest, query, 0)
				if failed.State != "overlap_recheck_required" || failed.DownloadPreview() || delta.State != "" {
					t.Fatal("a second group took over an already suspended domain", failed.State)
				}
			}
			for _, test := range []struct {
				doc, edit Mode
				recipe    *PublicRecipe
			}{{md, paused, fix}, {paused, md, rest}} {
				changed := mustV4(t, test.edit.Intent.Doc).Intent.Doc
				asMap(asList(asMap(changed["business"])["standalone"])[0])["exit"] = "PROXY"
				_, failed, delta := CompareSaved([2]map[string]any{test.doc.Intent.Doc, changed}, b, test.recipe, query, 0)
				if failed.DownloadPreview() || failed.Recipe() != nil || delta.State != "" {
					t.Fatal("a DNS change shared consent with a switch")
				}
			}
		})
	}
}

// Exercise the actual private compilation and the same claim boundary used
// by a retained endpoint. No live authorization is created by this helper.
func registerTrial(t *testing.T, md Mode, b PublicFile, r *PublicReport) (*PublicRecipe, []byte) {
	t.Helper()
	if !r.DownloadPreview() || r.PermitPlan(true, true, true) || r.PermitWithdrawal(true, r.Permission, r.Preserve != nil, true, true) {
		t.Fatal("guard", r.State, r.DownloadStatus, r.Changes)
	}
	p := r.Recipe()
	if p == nil || p.registered != "" || !p.downloads() {
		t.Fatal("lost dependencies")
	}
	if _, err := r.Compile(md, skeleton(t), Env{}, b.Receipt); err == nil {
		t.Fatal("executable")
	}
	f, err := r.LocalProjections(md, skeleton(t), Env{}, b.Receipt)
	if err != nil {
		t.Fatal(err)
	}
	gen, assets := f.Retained()
	found := 0
	for _, file := range f.ProjectionFiles() {
		if downloadSource(file.Source) {
			found++
			if assets[file.Rel] != file.Digest || assets[cachePath(file.Source)] != "" || !bytes.Contains(f.preview.YAML, []byte(file.Rel)) {
				t.Fatal("not sealed", file)
			}
		}
	}
	if found != 2 || gen.Modified != p.Adjusted() || gen.Effect != p.Scope || gen.Fix != p.Key() {
		t.Fatal("retained", found, gen)
	}
	c := PublicClaim{Next: gen}
	c.Remember(p)
	raw, _ := json.Marshal(c)
	var back PublicClaim
	if json.Unmarshal(raw, &back) != nil {
		t.Fatal("claim")
	}
	attestFixture(t, &back)
	out, ok := back.Recipe(&back.Next)
	if !ok || !out.registeredKeeps() {
		t.Fatal("registration", gen)
	}
	return out, f.preview.YAML
}

func TestPublicMixedWithdrawAllSubsets(t *testing.T) {
	md, ab, rows, items, move := mixedCase(t)
	d, b := md.Intent.Doc, ab[1]
	same := [2]PublicFile{b, b}
	orig, _ := json.Marshal(d)
	first := ReviewPublicBatch(d, ab, "", items, move, 0, false)
	old, _ := registerTrial(t, md, b, &first)
	seen := map[string]bool{}
	for bits := 1; bits < 16; bits++ {
		w := mixedRemoval(items, move, bits)
		ads, dl := w.RestoreFlags()
		if ads != (bits&2 != 0) || dl != (bits&13 != 0) {
			t.Fatal("flags", bits, ads, dl)
		}
		r := ReviewWithdrawal(d, same, items[2].Domain, old, 0, w)
		if !r.DownloadPreview() || r.Overlap == "" || !r.ScopeChanged || r.Withdrawal == nil || r.Preserve != nil != (bits&8 == 0) || r.Correction != nil != (bits&2 == 0) {
			t.Fatalf("mask %d: %s %s %+v", bits, r.State, r.DownloadStatus, r.Changes)
		}
		if seen[r.fileBinding] {
			t.Fatal("reused proof", bits)
		}
		seen[r.fileBinding] = true
		if bits != 15 && !r.Permission {
			t.Fatal("remaining exceptions/order need permission")
		}
		if r.Query.Before.Traffic.Source != items[2].Owner || r.Query.Before.DNS.Target != "pool:main" || r.Query.Raw.DNS.Source != items[2].Source {
			t.Fatal("personal resolver", bits, r.Query)
		}
		got := map[string]bool{}
		for _, c := range r.Changes {
			if !c.restored {
				continue
			}
			x := exactAt(w.Cuts, c.Domain)
			if x.Domain == "" {
				x = w.Order
			}
			if x.Domain == "" || c.Before.Traffic.Source != x.Owner || c.Before.DNS.Source != x.Owner || c.After.Traffic.Source != x.Source || c.After.DNS.Source != x.Source || c.After.Traffic.Hidden != x.Owner || c.After.DNS.Hidden != x.Owner {
				t.Fatal("wrong pair", bits, c)
			}
			if x.Source == "ads_domain" {
				if c.After.Traffic.Target != "REJECT" || c.After.DNS.Target != "BLOCK" || !slices.Contains(c.Risks, "RESTORE_REJECT_BLOCK") {
					t.Fatal("deny", bits, c)
				}
			} else if !slices.Contains(c.Risks, "RESTORE_DOWNLOAD") {
				t.Fatal("download", bits, c)
			}
			got[c.Domain] = true
		}
		for _, x := range w.Cuts {
			if !got[x.Domain] {
				t.Fatal("missed exact", bits, x)
			}
		}
		if bits&8 != 0 && (!got[move.Domain] || len(got) < len(w.Cuts)+2) {
			t.Fatal("suffix boundary", bits, move, got)
		}
		remaining, y := registerTrial(t, md, b, &r)
		if remaining.Adjusted() != (bits != 15) || len(remaining.Cuts)+len(w.Cuts) != len(items) {
			t.Fatal("remaining", bits, remaining)
		}
		replay := ReplayPublic(d, same, items[2].Domain, remaining, 0)
		if !replay.DownloadPreview() || replay.ScopeChanged || replay.Overlap != r.Overlap || replay.Acknowledged != len(got) || replay.Query.After != r.Query.After {
			t.Fatal("replay", bits, replay.State, replay.ScopeChanged, replay.Acknowledged, len(got))
		}
		next, z := registerTrial(t, md, b, &replay)
		if !bytes.Equal(y, z) || next.Key() != remaining.Key() || next.Scope != remaining.Scope {
			t.Fatal("different replay", bits)
		}
		for i, x := range append(slices.Clone(items), move) {
			for _, host := range []string{x.Domain, "other." + x.Domain} {
				probe := ReplayPublic(d, same, host, remaining, 0)
				want := x.Owner
				if bits&(1<<i) != 0 {
					want = x.Source
				}
				if i != 3 && host != x.Domain {
					if probe.Query.After.Traffic.Source == x.Source {
						t.Fatal("escaped point", bits, x)
					}
				} else if probe.Query.After.Traffic.Source != want || probe.Query.After.DNS.Source != want {
					t.Fatal("winner", bits, x, probe.Query)
				}
			}
		}
		// A sealed update keeps both complete files even when no
		// corrections remain. The old grant and raw recipe are unusable.
		newRows := maps.Clone(rows)
		newRows[move.Source] += "\tnew.example"
		c, _ := downloadIndex(t, d, "c", "ip", newRows)
		bc := [2]PublicFile{b, c}
		kept := PublicException{}
		if remaining.Order != nil {
			kept = *remaining.Order
		}
		renew := ReviewPublicUpdate(d, bc, items[2].Domain, remaining.Cuts, kept, 0, false, remaining)
		if !renew.DownloadPreview() || renew.ScopeChanged || renew.Overlap != r.Overlap ||
			renew.Acknowledged != replay.Acknowledged || renew.Query.Before != replay.Query.After || renew.Query.After != renew.Query.Before {
			t.Fatal("renew", bits, renew.State, renew.DownloadStatus, renew.Changes)
		}
		renewed, _ := registerTrial(t, md, c, &renew)
		again := ReplayPublic(d, [2]PublicFile{c, c}, items[2].Domain, renewed, 0)
		if !again.DownloadPreview() || again.ScopeChanged || again.Query.After != renew.Query.After ||
			renewed.Key() == remaining.Key() || renewed.Adjusted() != remaining.Adjusted() {
			t.Fatal("reopen", bits, again.State)
		}
		if stale := ReviewPublicUpdate(d, bc, "", items, move, 0, false, remaining); stale.DownloadPreview() || stale.Recipe() != nil || stale.State == "reviewable" {
			t.Fatal("reinstated withdrawn items", bits)
		}
		if bits == 15 {
			if remaining.Adjusted() || !remaining.downloads() || replay.Permission || replay.PermitPlan(true, false, false) {
				t.Fatal("empty overlay")
			}
			// The additional download in C broadens the route. Renewing
			// just the same predicates under a new receipt must not.
			if !renew.Permission || len(renew.Downloads) != 0 || renewed.DownloadOwners == "" {
				t.Fatal("empty renewal")
			}
			unchanged, _ := downloadIndex(t, d, "c", "ip", rows)
			quiet := ReviewPublicUpdate(d, [2]PublicFile{b, unchanged}, "", nil, PublicException{}, 0, false, remaining)
			if !quiet.DownloadPreview() || quiet.Permission || quiet.ScopeChanged || quiet.Total != 0 || quiet.Overlap != r.Overlap {
				t.Fatal("unchanged predicates", quiet.State, quiet.Changes)
			}
			detached := *remaining
			detached.endpoint = ""
			if got := ReviewPublicUpdate(d, bc, "", nil, PublicException{}, 0, false, &detached); got.State != "runtime_guard_required" || got.Recipe() != nil {
				t.Fatal("missing endpoint", got.State)
			}
			if got := ReviewPublicUpdate(d, bc, "", nil, PublicException{}, 0, false, replay.Recipe()); got.State != "invalid_replay" {
				t.Fatal("unregistered", got.State)
			}
		}
		if after, _ := json.Marshal(d); !bytes.Equal(after, orig) {
			t.Fatal("changed intent")
		}
	}
}

func TestPublicMixedWithdrawChain(t *testing.T) {
	md, ab, _, items, move := mixedCase(t)
	d, b := md.Intent.Doc, ab[1]
	same := [2]PublicFile{b, b}
	first := ReviewPublicBatch(d, ab, "", items, move, 0, false)
	old, _ := registerTrial(t, md, b, &first)
	for _, seq := range [][]int{{1, 4, 8, 2}, {8, 2, 4, 1}, {2, 1, 4, 8}, {4, 8, 2, 1}} {
		p := old
		mask := 0
		for _, one := range seq {
			mask |= one
			a := ReviewWithdrawal(d, same, move.Domain, p, 0, mixedRemoval(items, move, one))
			q, y := registerTrial(t, md, b, &a)
			combined := ReviewWithdrawal(d, same, move.Domain, old, 0, mixedRemoval(items, move, mask))
			all, z := registerTrial(t, md, b, &combined)
			if !bytes.Equal(y, z) || q.Key() != all.Key() || q.Scope != all.Scope || q.Overlap != all.Overlap || (mask != one && a.fileBinding == combined.fileBinding) {
				t.Fatal("different chain", seq, mask, q, all)
			}
			if duplicate := ReviewWithdrawal(d, same, "", q, 0, mixedRemoval(items, move, one)); duplicate.Recipe() != nil || duplicate.DownloadPreview() {
				t.Fatal("duplicate removal", one)
			}
			p = q
		}
	}
}

func TestPublicMixedWithdrawBound(t *testing.T) {
	md, ab, _, items, move := mixedCase(t)
	d, b := md.Intent.Doc, ab[1]
	same := [2]PublicFile{b, b}
	chat, ad, call := items[0], items[1], items[2]
	first := ReviewPublicBatch(d, ab, "", items, move, 0, false)
	p, _ := registerTrial(t, md, b, &first)
	reject := func(t *testing.T, d map[string]any, p *PublicRecipe, w *Withdrawal) {
		t.Helper()
		v := ReviewWithdrawal(d, same, "", p, 0, w)
		if v.DownloadPreview() || v.Recipe() != nil || v.State == "reviewable" || v.PermitWithdrawal(true, true, true, true, true) {
			t.Fatal("unexpected withdrawal", v.State, w)
		}
	}
	for _, bad := range []Withdrawal{
		{}, {Cuts: []PublicException{ad, ad}}, {Cuts: []PublicException{chat, call, call}},
		{Order: chat}, {Cuts: []PublicException{move}}, {Order: PublicException{"x." + move.Domain, move.Source, move.Owner}},
		{Cuts: []PublicException{{chat.Domain, ad.Source, chat.Owner}}},
		{Cuts: []PublicException{{chat.Domain, move.Source, chat.Owner}}},
		{Cuts: []PublicException{{chat.Domain, chat.Source, call.Owner}}},
		{Cuts: []PublicException{{"x." + call.Domain, call.Source, call.Owner}}, Order: move},
	} {
		reject(t, d, p, &bad)
	}
	all := mixedRemoval(items, move, 15)
	reject(t, d, first.Recipe(), all)
	// Registering an altered scope alone cannot prove it from the retained file.
	altered := *p
	altered.Scope = strings.Repeat("c", 64)
	altered.registered = altered.Key() + altered.Scope
	reject(t, d, &altered, all)
	cut := ReviewWithdrawal(d, same, "", p, 0, mixedRemoval(items, move, 4))
	partial, _ := registerTrial(t, md, b, &cut)
	for _, change := range []string{"owner", "resolver", "target", "sibling", "download_target"} {
		t.Run(change, func(t *testing.T) {
			data, _ := json.Marshal(d)
			var edit map[string]any
			dec := json.NewDecoder(bytes.NewReader(data))
			dec.UseNumber()
			if err := dec.Decode(&edit); err != nil {
				t.Fatal(err)
			}
			business := asMap(edit["business"])
			switch change {
			case "owner":
				asMap(asList(business["rules"])[1])["owner"] = "new"
			case "resolver":
				asMap(asList(business["standalone"])[0])["exit"] = "DIRECT"
			case "target":
				edit["service_routes"] = map[string]any{"telegram": "LOW_COST"}
			case "sibling":
				extra := businessRule("G.extra", "personal", "exact", "unseen."+move.Domain, "DIRECT", "follow")
				extra["owner"], extra["layer"], extra["priority"] = "G", 9, 15
				business["rules"] = append(asList(business["rules"]), extra)
			case "download_target":
				g := maps.Clone(asMap(edit["general"]))
				if g == nil {
					g = map[string]any{}
				}
				g["business_parts"] = map[string]any{"downloads": "DIRECT"}
				edit["general"] = g
			}
			if err := CheckBusiness(edit); err != nil {
				t.Fatal("invalid fixture", err)
			}
			reject(t, edit, p, all)
			reject(t, edit, partial, mixedRemoval(items, move, 2))
		})
	}
	other := *partial
	other.Overlap = strings.Repeat("d", 64)
	other.registered = other.Key() + other.Scope
	reject(t, d, &other, mixedRemoval(items, move, 1))
	// Mutating a caller-owned selection cannot change a completed proof.
	sel := mixedRemoval(items, move, 1)
	r := ReviewWithdrawal(d, same, chat.Domain, p, 0, sel)
	sel.Cuts[0] = ad
	if r.Withdrawal.Cuts[0] != chat || !r.DownloadPreview() {
		t.Fatal("aliased request")
	}
	r.Withdrawal.Cuts[0] = ad
	if _, err := r.LocalProjections(md, skeleton(t), Env{}, b.Receipt); err == nil {
		t.Fatal("rewritten witness")
	}
}

func TestPublicMixedWithdrawPermission(t *testing.T) {
	d := publicDoc("balanced")
	x := PublicException{"chat.msg.example", "sk_download", "telegram_domain"}
	d["service_routes"] = map[string]any{"telegram": "DIRECT"}
	rows := map[string]string{x.Owner: x.Domain, x.Source: "stable.example"}
	a, _ := downloadIndex(t, d, "a", "ip", rows)
	rows[x.Source] = x.Domain + "\t" + rows[x.Source]
	b, _ := downloadIndex(t, d, "b", "ip", rows)
	r := ReviewPublicBatch(d, [2]PublicFile{a, b}, x.Domain, []PublicException{x}, PublicException{}, 0, false)
	p := mixedClaim(t, &r)
	same := [2]PublicFile{b, b}
	w := &Withdrawal{Cuts: []PublicException{x}}
	got := ReviewWithdrawal(d, same, x.Domain, p, 0, w)
	if !got.DownloadPreview() || !got.Permission || !slices.Contains(got.Query.Risks, "EXPAND") || !slices.Contains(got.Query.Risks, "RESTORE_DOWNLOAD") {
		t.Fatal(got.State, got.Query, got.Permission)
	}
	if ads, dl := w.RestoreFlags(); ads || !dl || got.PermitWithdrawal(true, true, false, false, true) {
		t.Fatal("scope")
	}
}

func TestPublicMixedWithdrawSuffixAndRegistration(t *testing.T) {
	md, ab, rows, items, move := mixedCase(t)
	d := md.Intent.Doc
	child := "patch." + move.Domain
	// Name an explicit branch within the group and keep the other
	// download source, the exact host and its neighbours distinct.
	rows[move.Source] += "\t" + child
	b, _ := downloadIndex(t, d, "c", "ip", rows)
	first := ReviewPublicBatch(d, [2]PublicFile{ab[0], b}, "", items, move, 0, false)
	p, _ := registerTrial(t, md, b, &first)
	same := [2]PublicFile{b, b}
	w := mixedRemoval(items, move, 9)
	r := ReviewWithdrawal(d, same, child, p, 0, w)
	if !r.DownloadPreview() || r.Query.Before.DNS.Target != "DIRECT" || r.Query.After.DNS.Source != move.Source {
		t.Fatal(r.State, r.DownloadStatus, r.Query)
	}
	explicit, unnamed := map[string]bool{}, false
	for _, c := range r.Changes {
		if !c.restored {
			continue
		}
		if c.Example && strings.HasSuffix(c.Domain, "."+move.Domain) {
			unnamed = true
		}
		if !c.Example {
			explicit[c.Domain] = true
		}
	}
	if !explicit[move.Domain] || !explicit[child] || !explicit[items[0].Domain] || !unnamed {
		t.Fatal(explicit, unnamed)
	}
	// The suffix witness cannot be borrowed for a missing exact point.
	for i := range r.Changes {
		c := &r.Changes[i]
		if c.Domain == items[0].Domain && (&Withdrawal{Order: move}).restores(c) {
			t.Fatal("borrowed order")
		}
		if c.Domain == child && (&Withdrawal{Cuts: w.Cuts}).restores(c) {
			t.Fatal("borrowed exact")
		}
	}
	q, _ := registerTrial(t, md, b, &r)
	mutated := *q
	mutated.DownloadOwners = ""
	if got := ReviewWithdrawal(d, same, "", &mutated, 0, &Withdrawal{Cuts: items[1:2]}); got.State != "invalid_replay" {
		t.Fatal("stripped dependency", got.State)
	}
	b2 := b
	data := make([]byte, b.Size)
	if _, err := b.Reader.ReadAt(data, 0); err != nil {
		t.Fatal(err)
	}
	data[len(data)-2] ^= 1
	b2.Reader = bytes.NewReader(data)
	for _, pair := range [][2]PublicFile{{b, b2}, {b2, b}} {
		if bad := ReviewWithdrawal(d, pair, "", p, 0, w); bad.Recipe() != nil || bad.DownloadPreview() || bad.State == "reviewable" {
			t.Fatal("bad file", bad.State)
		}
	}
}

func TestSealedOverlapChanges(t *testing.T) {
	md, ab, rows, items, move := mixedCase(t)
	d := md.Intent.Doc
	chat, ad, call := items[0], items[1], items[2]
	child := "patch." + move.Domain
	rows[move.Source] += "\t" + child
	b, _ := downloadIndex(t, d, "b", "ip", rows)
	first := ReviewPublicBatch(d, [2]PublicFile{ab[0], b}, "", items, move, 0, false)
	fix, _ := registerTrial(t, md, b, &first)
	w := ReviewWithdrawal(d, [2]PublicFile{b, b}, "", fix, 0, mixedRemoval(items, move, 15))
	empty, _ := registerTrial(t, md, b, &w)
	for _, tt := range []struct{ name, source, terms, domain string }{
		{"ad_gone", ad.Source, "deny.example", ad.Domain},
		{"wider_ad", ad.Source, "deny.example\t+." + ad.Domain, ad.Domain},
		{"hidden_owner_gone", ad.Owner, "other.pay.example", ad.Domain},
		{"chat_gone", chat.Source, "other.example\t" + call.Domain, chat.Domain},
		{"second_claim", chat.Source, rows[chat.Source] + "\t" + ad.Domain, ad.Domain},
		{"extra_sibling", move.Source, rows[move.Source] + "\tphoto." + move.Domain, "photo." + move.Domain},
		{"explicit_child_gone", move.Source, strings.TrimSuffix(rows[move.Source], "\t"+child), child},
		{"sibling_suffix", move.Source, rows[move.Source] + "\t+.new." + move.Domain, "new." + move.Domain},
		{"new_impact", chat.Source, rows[chat.Source] + "\tnew.msg.example", "new.msg.example"},
		{"changed_claim", ad.Source, rows[ad.Source] + "\t" + call.Domain, call.Domain},
	} {
		t.Run(tt.name, func(t *testing.T) {
			m := maps.Clone(rows)
			terms := strings.Split(tt.terms, "\t")
			slices.Sort(terms)
			m[tt.source] = strings.Join(terms, "\t")
			next, _ := downloadIndex(t, d, "c", "ip", m)
			r := ReviewPublicUpdate(d, [2]PublicFile{b, next}, tt.domain, nil, PublicException{}, 0, false, empty)
			if r.DownloadPreview() || r.Recipe() != nil || r.fileBinding != "" || r.Query == nil ||
				len(r.Query.Risks) == 0 || r.Total == 0 || r.State != "overlap_recheck_required" && r.State != "blocked" {
				t.Fatal(r.State, r.Query, r.Changes)
			}
			if _, err := r.LocalProjections(md, skeleton(t), Env{}, next.Receipt); err == nil {
				t.Fatal("unverified projection")
			}
		})
	}
}
