// SPDX-License-Identifier: GPL-3.0-or-later
package txn

import (
	"bytes"
	"compress/gzip"
	"encoding/json"
	"math/rand"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/nbsean/HomeNet/internal/compiler"
	"github.com/nbsean/HomeNet/internal/intent"
	"github.com/nbsean/HomeNet/internal/platform"
)

func TestPublicRecipeLedgerBound(t *testing.T) {
	// Eight maximal exact domains + a separate order witness, each present
	// in the active fix, unspent proposal and independent draft.
	name := strings.Repeat(strings.Repeat("a", 62)+".", 3) + strings.Repeat("b", 63)
	hash := strings.Repeat("d", 64)
	recipe := &compiler.PublicRecipe{Receipt: hash, Scope: hash, Order: &compiler.PublicException{Domain: "o" + name, Source: "sk_download_extra", Owner: "telegram_domain"}}
	for i := 0; i < compiler.PublicMaxExceptions; i++ {
		recipe.Cuts = append(recipe.Cuts, compiler.PublicException{Domain: string(rune('a'+i)) + name, Source: "ads_domain", Owner: "telegram_domain"})
	}
	p := &PublicProposal{Current: hash, Candidate: hash, Scope: hash, Fingerprint: hash, Options: map[string]any{"preserve": recipe.Order, "exceptions": recipe.Cuts}, Sequence: 1, Reorder: true, Permission: true}
	payload, err := json.Marshal(p.Options)
	if err != nil {
		t.Fatal(err)
	}
	p.Options = nil
	if json.Unmarshal(payload, &p.Options) != nil {
		t.Fatal("wire format")
	}
	g := PublicGeneration{ID: strings.Repeat("g", 64), Index: hash, Sum: hash, Proof: hash, Files: strings.Fields(compiler.PublicMetaDomains), Modified: true, Cut: hash, Effect: hash, Fix: recipe.Key()}
	pt := PublicPoint{Before: g, Snapshot: strings.Repeat("s", 96), Archive: hash}
	claim := &PublicClaim{PublicPoint: pt, Next: g, Last: &pt, Scope: hash}
	claim.Remember(recipe)
	l := PublicLedger{Owned: map[string]string{}, Last: "personal", Claim: claim, Grant: p, Draft: p}
	for _, d := range "1234" {
		l.Owned[hash[:63]+string(d)] = hash + hash
	}
	dir := filepath.Join(t.TempDir(), "public-plan")
	head := l.Commit(dir, "empty")
	data, _ := json.Marshal(l)
	t.Log("ledger bytes", len(data), "limit", ledgerLimit)
	if head == "" || len(data) > ledgerLimit {
		t.Fatal("capacity")
	}
	got, h := ReadLedger(dir)
	if h != head || len(got.Claim.Recipes) != 1 {
		t.Fatal("lost recipe")
	}
	for _, v := range []*PublicGeneration{&got.Claim.Next, &got.Claim.Before, &got.Claim.Last.Before} {
		r, ok := got.Claim.Recipe(v)
		if !ok || r.Scope != hash || r.Key() != g.Fix || len(r.Cuts) != 8 {
			t.Fatal("restore")
		}
		// An edited read must not mutate the record. Actual damage to the
		// stored entry must still fail the original key check.
		r.Cuts[0].Source = "other"
		if fresh, ok := got.Claim.Recipe(v); !ok || fresh.Key() != g.Fix || fresh.Cuts[0].Source != "ads_domain" {
			t.Fatal("read mutated the ledger")
		}
		stored := got.Claim.Recipes[v.Fix]
		stored.Cuts[0].Source = "other"
		if _, ok := got.Claim.Recipe(v); ok {
			t.Fatal("bad recipe")
		}
		stored.Cuts[0].Source = "ads_domain"
	}
}

// Exercise the long-record representation with unrelated, poorly
// compressible domains at all three recovery points and both slots.
func TestPublicDistinctRecipesBound(t *testing.T) {
	t.Run("ads", func(t *testing.T) { distinctRecipesBound(t, false) })
	t.Run("mixed", func(t *testing.T) { distinctRecipesBound(t, true) })
}

func distinctRecipesBound(t *testing.T, mixed bool) {
	t.Helper()
	rng := rand.New(rand.NewSource(912))
	makeText := func(n int, chars string) string {
		buf := make([]byte, n)
		for i := range buf {
			buf[i] = chars[rng.Intn(len(chars))]
		}
		return string(buf)
	}
	hash := func() string { return makeText(64, "0123456789abcdef") }
	name := func() string {
		f := func(n int) string { return makeText(n, "abcdefghijklmnopqrstuvwxyz0123456789") }
		return f(63) + "." + f(63) + "." + f(63) + "." + f(61)
	}
	claim := &PublicClaim{Last: &PublicPoint{}, Scope: hash()}
	makeFix := func() *compiler.PublicRecipe {
		r := &compiler.PublicRecipe{Receipt: hash(), Scope: hash(), Order: &compiler.PublicException{Domain: name(), Source: "sk_download_extra", Owner: "telegram_domain"}}
		for i := 0; i < compiler.PublicMaxExceptions; i++ {
			r.Cuts = append(r.Cuts, compiler.PublicException{Domain: name(), Owner: "telegram_domain", Source: "ads_domain"})
		}
		if mixed {
			r.DownloadOwners = hash()
			for i := 1; i < len(r.Cuts); i++ {
				r.Cuts[i].Source = "sk_download"
			}
		}
		return r
	}
	for _, g := range []*PublicGeneration{&claim.Before, &claim.Next, &claim.Last.Before} {
		r := makeFix()
		*g = PublicGeneration{ID: hash(), Index: r.Receipt, Sum: hash(), Proof: hash(), Files: strings.Fields(compiler.PublicMetaDomains), Modified: true, Cut: hash(), Effect: r.Scope, Fix: r.Key()}
		if mixed {
			g.Seal = hash()
			g.Files = nil
		}
		claim.Remember(r)
	}
	for _, pt := range []*PublicPoint{&claim.PublicPoint, claim.Last} {
		pt.Snapshot = hash() + ".tar.gz"
		pt.Archive = hash()
	}
	proposal := func() *PublicProposal {
		r := makeFix()
		b, _ := json.Marshal(map[string]any{"preserve": r.Order, "exceptions": r.Cuts})
		p := &PublicProposal{Current: hash(), Candidate: hash(), Sequence: 20, Scope: hash(), Fingerprint: hash(), Permission: true, Reorder: true, ScopeChange: true}
		if json.Unmarshal(b, &p.Options) != nil {
			t.Fatal("fixture")
		}
		return p
	}
	l := PublicLedger{Sequence: 21, Claim: claim, Owned: map[string]string{}, Grant: proposal(), Draft: proposal()}
	for i := 0; i < 4; i++ {
		l.Owned[hash()] = hash() + hash()
	}
	e := &Engine{EtcDir: t.TempDir()}
	var branch *PublicGeneration
	if mixed {
		// The independent branch lives in the bounded history catalog.
		// Only its catalog reference belongs in the ledger, not a fourth
		// live recipe or a replay authorization.
		r := makeFix()
		branch = &PublicGeneration{ID: hash(), Index: r.Receipt, Sum: hash(), Proof: hash(), Files: strings.Fields(compiler.PublicMetaDomains), Modified: true, Cut: hash(), Effect: r.Scope, Fix: r.Key()}
		branch.Seal = hash()
		branch.Files = nil
		h := &PublicHistory{Branch: branch, Recipe: r, Docs: map[string]HistoryDoc{}}
		doc := map[string]any{"schema_version": 5, "airports": []any{map[string]any{"id": "s1", "role": "standard", "priority": 1, "subscription_ref": "sub_a"}}}
		for n, g := range []*PublicGeneration{&claim.Before, &claim.Next, &claim.Last.Before, branch} {
			raw, err := intent.Encode(doc, n+1)
			if err != nil {
				t.Fatal(err)
			}
			m := compiler.Manifest{GenerationID: g.ID, IntentSHA256: platform.SHA256Hex(raw), SecretsSHA256: hash()}
			if code := e.keepDoc(h, m, raw); code != "" {
				t.Fatal(code)
			}
		}
		if code := e.storeHistory(&l, h, claim); code != "" {
			t.Fatal(code)
		}
	}
	dir := e.ledgerPath()
	head := l.Commit(dir, "empty")
	data, _ := json.Marshal(l)
	stored, err := os.ReadFile(filepath.Join(dir, head))
	got, key := ReadLedger(dir)
	actual, _ := json.Marshal(got)
	if head == "" || err != nil || len(stored) > ledgerLimit || len(data) <= ledgerLimit || head != key || !bytes.Equal(data, actual) {
		t.Fatal("full ledger", err, len(stored), len(data))
	}
	t.Log("three recipes + grant + draft", len(data), "JSON bytes", len(stored), "stored bytes")
	l.Last = strings.Repeat("x", 33<<10)
	if l.Commit(dir, key) != "" {
		t.Fatal("no decode limit")
	}
	kept, retained := ReadLedger(dir)
	if retained != head {
		t.Fatal("oversize replaced record")
	}
	if mixed {
		catalog, err := os.ReadFile(e.historyPath(0))
		h := e.History(&kept)
		if err != nil || len(catalog) > ledgerLimit || h == nil || h.Branch == nil || h.Branch.ID != branch.ID || h.Recipe.Key() != branch.Fix || h.Recipe.Scope != branch.Effect || len(h.Docs) != 4 {
			t.Fatal("lost independent history", err)
		}
		if _, ok := kept.Claim.Recipe(h.Branch); ok {
			t.Fatal("history became a registered correction")
		}
		for _, g := range []*PublicGeneration{&kept.Claim.Before, &kept.Claim.Next, &kept.Claim.Last.Before} {
			if _, ok := kept.Claim.Recipe(g); ok {
				t.Fatal("JSON grants registration")
			}
			if fix := kept.Claim.Recipes[g.Fix]; fix == nil || fix.Key() != g.Fix || len(fix.Cuts) != compiler.PublicMaxExceptions || len(g.Seal) != 64 {
				t.Fatal("mixed endpoint lost")
			}
		}
		t.Log("independent history", len(catalog), "bytes, four private documents")
	}
	l.Last = "saved"
	l.Claim = nil
	if h := l.Commit(dir, key); h == "" || h == key {
		t.Fatal("return to small record")
	}
}

func TestPublicBoundedLedgerCorruption(t *testing.T) {
	pack := func(n int) []byte {
		var b bytes.Buffer
		z := gzip.NewWriter(&b)
		raw, err := json.Marshal(PublicLedger{Nonce: strings.Repeat("a", 32), Sequence: 1, Last: strings.Repeat("x", n)})
		if err != nil {
			t.Fatal(err)
		}
		z.Write(raw)
		z.Close()
		return b.Bytes()
	}
	single := pack(18000)
	for i, b := range [][]byte{single, single[:len(single)-1], append(bytes.Clone(single), 0), append(bytes.Clone(single), single...), pack(33 << 10)} {
		dir := t.TempDir()
		if err := os.Chmod(dir, 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, platform.SHA256Hex(b)), b, 0600); err != nil {
			t.Fatal(err)
		}
		if _, head := ReadLedger(dir); (head != "") != (i == 0) {
			t.Fatal("ledger frame", i)
		}
	}
}
