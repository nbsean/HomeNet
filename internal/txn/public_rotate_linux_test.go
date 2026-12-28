// SPDX-License-Identifier: GPL-3.0-or-later
//go:build linux

package txn

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/nbsean/HomeNet/internal/compiler"
	"github.com/nbsean/HomeNet/internal/platform"
)

func TestPublicProofRotation(t *testing.T) {
	for _, which := range []string{"success", "failed-copy", "replaced", "edited", "unowned", "linked", "draft", "grant", "last", "pending", "tx-state.json", ".tx-active-snapshot", "snapshot", "invalid-record", "reserve", "broken-directory"} {
		t.Run(which, func(t *testing.T) {
			dir := t.TempDir()
			e := &Engine{EtcDir: dir, public: &publicSwitch{claim: &PublicClaim{}}}
			e.Env.BackupDir = t.TempDir()
			src := filepath.Join(dir, "incoming")
			put := func(path string, data string) {
				t.Helper()
				if err := os.WriteFile(path, []byte(data), 0600); err != nil {
					t.Fatal(err)
				}
			}
			name := func(i int) string { return strings.Repeat(string(rune('a'+i)), 64) }
			var l PublicLedger
			var gens []PublicGeneration
			next := &e.public.claim.Next
			for i := 0; i < 4; i++ {
				next.Index = name(i)
				put(src, next.Index)
				if code := e.retainIndex(&l, src, platform.Statfs); code != "" {
					t.Fatal(code)
				}
				gens = append(gens, *next)
			}
			key := l.Commit(e.ledgerPath(), "empty")
			if key == "" {
				t.Fatal("no ticket")
			}
			l, _ = ReadLedger(e.ledgerPath())
			l.Claim = &PublicClaim{Next: gens[3], PublicPoint: PublicPoint{Before: gens[2]}, Last: &PublicPoint{Before: gens[1]}}
			e.public.claim.Before = gens[3]
			next.Index = name(4)
			put(src, next.Index)
			old := filepath.Join(dir, gens[0].ProofName())
			want := "E_INDEX_PINNED"
			stat := platform.Statfs
			switch which {
			case "success":
				want = ""
			case "failed-copy":
				stat = func(d string) (platform.FsSpace, error) {
					if err := os.Remove(src); err != nil {
						t.Fatal(err)
					}
					return platform.Statfs(d)
				}
				want = "E_INDEX_STORE"
			case "unowned":
				delete(l.Owned, gens[0].Proof)
			case "edited":
				put(old, name(5))
			case "replaced":
				put(src+".copy", name(0))
				if os.Rename(src+".copy", old) != nil {
					t.Fatal("replace")
				}
			case "linked":
				if os.Link(old, src+".link") != nil {
					t.Fatal("link")
				}
			case "draft":
				l.Draft = &PublicProposal{Current: name(0)}
			case "grant":
				l.Grant = &PublicProposal{Candidate: name(0)}
			case "last", "pending", "tx-state.json", ".tx-active-snapshot":
				put(e.backup(which), "openclash-backup-pending.tar.gz")
				want = "E_INDEX_REFERENCES"
			case "snapshot", "invalid-record":
				archive := e.backup("openclash-backup-retained.tar.gz")
				put(archive, "test")
				m := compiler.Manifest{GenerationID: "g4-20261201T030405Z-1234abcd", PublicIndex: name(0), SchemaVersion: compiler.GenerationSchema, CompilerVersion: compiler.Version, ConfigSHA256: name(1), IntentSHA256: name(2)}
				b, _ := json.Marshal(m)
				if which == "invalid-record" {
					b = nil
					want = "E_INDEX_REFERENCES"
				}
				put(archive+".applied.json", string(b)+"\n")
			case "reserve":
				stat = func(d string) (platform.FsSpace, error) {
					return platform.FsSpace{BlockSize: 4096, AvailableBytes: 2 << 20}, nil
				}
				want = "E_INDEX_SPACE"
			case "broken-directory":
				if os.Chmod(filepath.Dir(old), 0770) != nil {
					t.Fatal("chmod")
				}
				want = "E_INDEX_STORE"
			}
			if code := e.retainIndex(&l, src, stat); code != want {
				t.Fatalf("got %q want %q", code, want)
			}
			if which == "broken-directory" {
				return
			}
			if which == "failed-copy" {
				// A retry starts with the last committed ownership inventory.
				prior, _ := ReadLedger(e.ledgerPath())
				l.Owned = prior.Owned
				put(src, name(4))
				if code := e.retainIndex(&l, src, platform.Statfs); code != "" {
					t.Fatal(code)
				}
				want = ""
			}
			for i := 1; i < 4; i++ {
				if !e.proofIntact(&gens[i]) {
					t.Fatal("lost protected proof")
				}
			}
			if _, err := os.Lstat(old); os.IsNotExist(err) != (want == "") {
				t.Fatal("wrong eviction")
			}
			if e.proofIntact(next) != (want == "") {
				t.Fatal("unexpected candidate")
			}
		})
	}
}

func TestPublicProofBytes(t *testing.T) {
	dir := t.TempDir()
	e := &Engine{EtcDir: dir, public: &publicSwitch{claim: &PublicClaim{}}}
	e.Env.BackupDir = t.TempDir()
	var l PublicLedger
	next := &e.public.claim.Next
	src := filepath.Join(dir, "test")
	stat := func(string) (platform.FsSpace, error) {
		return platform.FsSpace{BlockSize: 4096, AvailableBytes: 64 << 20}, nil
	}
	put := func(id string, n int64, want string) {
		t.Helper()
		if os.WriteFile(src, []byte(id), 0600) != nil || os.Truncate(src, n) != nil {
			t.Fatal("prepare")
		}
		next.Index = strings.Repeat(id, 64)
		if code := e.retainIndex(&l, src, stat); code != want {
			t.Fatalf("got %s want %s", code, want)
		}
	}
	var saved []PublicGeneration
	for _, id := range []string{"a", "b", "c", "d"} {
		put(id, 3<<20, "")
		saved = append(saved, *next)
	}
	e.public.claim.Before = saved[2]
	l.Grant = &PublicProposal{Current: saved[3].Index}
	put("e", 10<<20+1, "E_INDEX_PINNED")
	for i := range saved {
		if !e.proofIntact(&saved[i]) {
			t.Fatal("partial reclamation")
		}
	}
	put("e", 10<<20, "")
	if len(l.Owned) != 3 || !e.proofIntact(next) {
		t.Fatal("aggregate exact fit")
	}
	for i := range saved {
		if e.proofIntact(&saved[i]) != (i >= 2) {
			t.Fatal("wrong retained set")
		}
	}
}
