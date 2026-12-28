//go:build linux

// SPDX-License-Identifier: GPL-3.0-or-later
package txn

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/nbsean/HomeNet/internal/compiler"
	"github.com/nbsean/HomeNet/internal/intent"
	"github.com/nbsean/HomeNet/internal/platform"
	"github.com/nbsean/HomeNet/internal/policy"
)

func TestPublicHistoryStorage(t *testing.T) {
	e := &Engine{EtcDir: t.TempDir()}
	var l PublicLedger
	var last *PublicClaim
	head := "empty"
	for i := 0; i < 14; i++ {
		letter := string(rune('a' + i))
		g := PublicGeneration{ID: letter, Sum: "yaml", Index: "unchanged"}
		c := &PublicClaim{Next: g}
		if last != nil {
			c.Before = last.Next
			c.Last = &last.PublicPoint
		}
		data := []byte(strings.Repeat(letter, intent.MaxFileBytes))
		if i == 1 {
			data = []byte(strings.Repeat("a", intent.MaxFileBytes))
		}
		if err := platform.WritePrivateFile(intent.Path(e.EtcDir), data); err != nil {
			t.Fatal(err)
		}
		m := compiler.Manifest{GenerationID: g.ID, ConfigSHA256: g.Sum, PublicIndex: g.Index, IntentSHA256: platform.SHA256Hex(data)}
		old := l
		if err := e.captureIntent(&l, c, m); err != "" {
			t.Fatal(i, err)
		}
		if e.History(&old) == nil {
			t.Fatal("old catalog lost before publish")
		}
		l.Claim = c
		head = l.Commit(e.ledgerPath(), head)
		if head == "" {
			t.Fatal(i)
		}
		last = c
		h := e.History(&l)
		if h == nil || len(h.Docs) > 3 {
			t.Fatal("lost catalog")
		}
		if i == 1 && h.Docs["a"].Slot != h.Docs["b"].Slot {
			t.Fatal("duplicate")
		}
	}
	slots, _ := filepath.Glob(e.historyPath(0)[:len(e.historyPath(0))-1] + "*")
	if len(slots) > 7 {
		t.Fatal(slots)
	}
	p := e.historyPath(int(l.History[0] - '0'))
	if os.Chmod(p, 0644) != nil || e.History(&l) != nil {
		t.Fatal("unsafe metadata")
	}
	if os.Chmod(p, 0600) != nil || platform.WritePrivateFile(p, []byte("{}")) != nil || e.History(&l) != nil {
		t.Fatal("changed metadata")
	}
}

// The pending archive is immutable. Re-entry after either the saved intent
// or the new catalog landed must converge to the same new revision.
func TestPublicHistoryRollbackCutPoints(t *testing.T) {
	for _, stop := range []string{"before", "published", "revised", "draft", "collision", "unrelated", "older"} {
		t.Run(stop, func(t *testing.T) {
			e := &Engine{EtcDir: t.TempDir(), Warn: func(s string) { t.Log(s) }}
			raw, err := intent.LoadBytes([]byte(`{"schema_version":5,"revision":1,"airports":[{"id":"s1","role":"standard","priority":1,"subscription_ref":"sub_a"}]}`), nil)
			if err != nil || !raw.Valid {
				t.Fatal(err, raw.Errors)
			}
			doc := func(n int, value string) []byte {
				raw.Doc["service_routes"] = map[string]any{"telegram": value}
				data, err := intent.Encode(raw.Doc, n)
				if err != nil {
					t.Fatal(err)
				}
				return data
			}
			source, target := doc(7, "LOW_COST"), doc(8, "PROXY")
			revised := doc(9, "LOW_COST")
			from := compiler.Manifest{GenerationID: "p", IntentSHA256: platform.SHA256Hex(source)}
			to := compiler.Manifest{GenerationID: "b-new", IntentSHA256: platform.SHA256Hex(target)}
			c := &PublicClaim{Next: PublicGeneration{ID: to.GenerationID, Origin: "b", Index: "b"}}
			c.Before = PublicGeneration{ID: from.GenerationID, Index: "a"}
			l := PublicLedger{Claim: c}
			h := &PublicHistory{Docs: map[string]HistoryDoc{}}
			if e.keepDoc(h, from, source) != "" || e.keepDoc(h, to, target) != "" || e.storeHistory(&l, h, c) != "" || l.Commit(e.ledgerPath(), "empty") == "" {
				t.Fatal("setup")
			}
			saved, want, digest := target, revised, platform.SHA256Hex(revised)
			switch stop {
			case "before":
				saved, want, digest = source, source, from.IntentSHA256
			case "revised":
				saved = revised
			case "collision":
				saved = doc(8, "DIRECT")
				want, digest = saved, from.IntentSHA256
			case "unrelated":
				raw.Doc["service_routes"] = map[string]any{"paypal": "LOW_COST"}
				saved, err = intent.Encode(raw.Doc, 8)
				if err != nil {
					t.Fatal(err)
				}
				want, digest = saved, from.IntentSHA256
			case "older":
				saved = doc(7, "DIRECT")
			case "draft":
				saved = doc(9, "DIRECT")
				want, digest = saved, from.IntentSHA256
			}
			if platform.WritePrivateFile(intent.Path(e.EtcDir), saved) != nil {
				t.Fatal("saved")
			}
			var plan eventRollback
			if plan.prepare(e, h, &c.Next, from) != (stop != "older") || !platform.MatchesPrivateFile(intent.Path(e.EtcDir), saved) {
				t.Fatal("wrong preflight or saved intent changed")
			}
			for i := 0; i < 2; i++ {
				got, ok := e.rollbackIntent("p.tgz", from)
				if stop == "older" {
					if ok || !platform.MatchesPrivateFile(intent.Path(e.EtcDir), saved) {
						t.Fatal("accepted or replaced stale intent")
					}
					continue
				}
				if !ok || got != digest || !platform.MatchesPrivateFile(intent.Path(e.EtcDir), want) {
					t.Fatal(i, ok, got)
				}
				check, _ := ReadLedger(e.ledgerPath())
				actual := e.History(&check)
				if actual == nil || actual.Docs["p"].Intent != digest {
					t.Fatal("catalog mismatch")
				}
			}
		})
	}
}

func TestPublicHistoryRevisionLimit(t *testing.T) {
	e := &Engine{EtcDir: t.TempDir()}
	doc := map[string]any{"schema_version": 5, "airports": []any{map[string]any{"id": "s1", "role": "standard", "priority": 1, "subscription_ref": "sub_a"}}}
	h := &PublicHistory{Docs: map[string]HistoryDoc{}}
	var target compiler.Manifest
	for n, id := range []string{"previous", "event"} {
		raw, err := intent.Encode(doc, intent.MaxRevision-1+n)
		if err != nil {
			t.Fatal(err)
		}
		m := compiler.Manifest{GenerationID: id, IntentSHA256: platform.SHA256Hex(raw)}
		if e.keepDoc(h, m, raw) != "" {
			t.Fatal("store")
		}
		if n == 0 {
			target = m
		} else if platform.WritePrivateFile(intent.Path(e.EtcDir), raw) != nil {
			t.Fatal("publish")
		}
	}
	var plan eventRollback
	if plan.prepare(e, h, &PublicGeneration{ID: "event"}, target) {
		t.Fatal("unrepresentable revision")
	}
	for _, n := range []int{-1, intent.MaxRevision + 1} {
		if _, err := intent.Encode(doc, n); err == nil {
			t.Fatal("accepted invalid final revision")
		}
	}
}

func TestPublicConflictingRollbackJournals(t *testing.T) {
	e := &Engine{EtcDir: t.TempDir()}
	e.Env.BackupDir = t.TempDir()
	ref := "openclash-backup-new.tar.gz"
	snap := e.backup(ref)
	sum := strings.Repeat("a", 64)
	m := compiler.Manifest{SchemaVersion: compiler.GenerationSchema, CompilerVersion: compiler.Version, GenerationID: "g4-20260101T000000Z-12345678", ConfigSHA256: sum, IntentSHA256: sum}
	record, err := json.Marshal(m)
	if err != nil {
		t.Fatal(err)
	}
	write := func(name, value string) {
		t.Helper()
		if err := writeMarker(e.backup(name), value); err != nil {
			t.Fatal(err)
		}
	}
	write(ref+".applied.json", string(record))
	write(ref+".sha256", sum)
	write("pending", ref)
	write("last", "openclash-backup-prior.tar.gz")
	a := PublicGeneration{ID: m.GenerationID, Sum: sum}
	b := PublicGeneration{ID: "g4-20260102T000000Z-87654321", Seal: sum}
	l := PublicLedger{Claim: &PublicClaim{Next: b, PublicPoint: PublicPoint{Before: a, Snapshot: ref, Archive: sum}}}
	if l.Commit(e.ledgerPath(), "empty") == "" {
		t.Fatal("ledger")
	}
	state := e.backup("tx-state.json")
	if policy.TxWriteState(state, ref, b.ID, "RECOVERY_FAILED", "").Code != 0 || !e.restoreAllowed(snap) {
		t.Fatal("failed activation needs its own pending snapshot")
	}
	write("last", ref)
	if e.restoreAllowed(snap) || markerRef(e.backup("pending")) != ref || e.txStateSnapshot() != ref {
		t.Fatal("contradictory markers must stop before restoration")
	}
	if err := os.Remove(state); err != nil || !e.restoreAllowed(snap) {
		t.Fatal("ordinary interrupted departure must remain recoverable", err)
	}
}

// Only the independent catalog mentions B. Four occupied proof slots and
// three other live pins must block collection even for a record-only B.
func TestSealedBranchRetention(t *testing.T) {
	e := &Engine{EtcDir: t.TempDir(), public: &publicSwitch{claim: &PublicClaim{}}}
	e.Env.BackupDir = t.TempDir()
	var l PublicLedger
	src := filepath.Join(e.EtcDir, "incoming")
	add := func(s string) string {
		e.public.claim.Next = PublicGeneration{ID: s, Index: strings.Repeat(s, 64)}
		if err := platform.WritePrivateFile(src, []byte(s)); err != nil {
			t.Fatal(err)
		}
		return e.retainIndex(&l, src, platform.Statfs)
	}
	var g []PublicGeneration
	for _, s := range []string{"a", "b", "c", "d"} {
		if code := add(s); code != "" {
			t.Fatal(code)
		}
		g = append(g, e.public.claim.Next)
	}
	b := &g[1]
	b.Seal = strings.Repeat("1", 64)
	l.Claim = &PublicClaim{Next: g[2], PublicPoint: PublicPoint{Before: g[0]}}
	l.Draft = &PublicProposal{Current: g[0].Index, Candidate: g[3].Index}
	doc := []byte("private")
	if err := platform.WritePrivateFile(e.historyPath(2), doc); err != nil {
		t.Fatal(err)
	}
	h := &PublicHistory{Branch: b, Docs: map[string]HistoryDoc{}}
	for _, a := range g {
		h.Docs[a.ID] = HistoryDoc{Slot: 2, Intent: platform.SHA256Hex(doc)}
	}
	path := filepath.Join(e.EtcDir, b.ProofName())
	for _, record := range []bool{true, false} {
		h.RecordOnly = record
		if code := e.storeHistory(&l, h, l.Claim); code != "" {
			t.Fatal(code)
		}
		if e.BranchReady(h) || !e.proofPins(&l)[b.Index] || add("e") != "E_INDEX_PINNED" || !e.proofIntact(b) {
			t.Fatal("reference protection must be independent of permission", record)
		}
	}
	// Only a verified, matching witness in this switch can pass capture.
	e.public.branch = &projectionIdentity{source: *b, pins: []txFile{pinFile(path)}}
	if !e.BranchReady(h) || e.intact(b) {
		t.Fatal("branch confused with live endpoint")
	}
	h.RecordOnly = true
	if e.BranchReady(h) {
		t.Fatal("record only")
	}
	h.RecordOnly = false
	b.Origin = "other"
	if e.BranchReady(h) {
		t.Fatal("transplanted endpoint")
	}
	b.Origin = ""
	if err := platform.WritePrivateFile(path, []byte("b")); err != nil || e.BranchReady(h) {
		t.Fatal("same bytes at another revision", err)
	}
}

func TestSealedRuntimeInputs(t *testing.T) {
	b := newBox(t)
	e, _ := b.engine(true)
	defer e.Close()
	md := compiler.DetectMode(b.etc)
	cfg, err := os.ReadFile(filepath.Join(compiler.StagingDir(b.staging), "generations", b.gen, compiler.ConfigName))
	if err != nil {
		t.Fatal(err)
	}
	run := filepath.Join(b.oc, compiler.ConfigName)
	e.Env.RuntimeActiveCfg = run
	if err := platform.WritePrivateFile(b.liveCfg, cfg); err != nil {
		t.Fatal(err)
	}
	// OpenClash can render a different but equivalent copy.
	data := append(cfg, []byte("\n# generated locally\n")...)
	for _, same := range []bool{false, true} {
		if err := platform.WritePrivateFile(run, data); err != nil {
			t.Fatal(err)
		}
		pins := e.runtimeInputs(context.Background(), &PublicGeneration{Sum: b.genSHA}, md)
		if len(pins) != 2 || pins[1].path != run || !stableInputs(pins) {
			t.Fatal("expected the rendered pair")
		}
		if same {
			err = platform.WritePrivateFile(run, data)
		} else {
			err = os.WriteFile(run, []byte("rules: []\n"), 0600)
		}
		if err != nil || stableInputs(pins) {
			t.Fatal("stale runtime accepted", same, err)
		}
	}
}
