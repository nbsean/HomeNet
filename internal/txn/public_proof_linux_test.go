// SPDX-License-Identifier: GPL-3.0-or-later
//go:build linux

package txn

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/nbsean/HomeNet/internal/compiler"
	"github.com/nbsean/HomeNet/internal/platform"
)

func TestPublicProofBudget(t *testing.T) {
	dir := t.TempDir()
	e := &Engine{EtcDir: dir, public: &publicSwitch{claim: &PublicClaim{}}}
	a := &e.public.claim.Next
	a.Index = "index"
	src := filepath.Join(dir, "input")
	put := func(v byte) {
		t.Helper()
		if err := os.WriteFile(src, []byte{v}, 0600); err != nil {
			t.Fatal(err)
		}
	}
	put(1)
	const charge = 8*4096 + ledgerLimit
	free := uint64(2<<20) + charge
	stat := func(string) (platform.FsSpace, error) {
		return platform.FsSpace{AvailableBytes: free, BlockSize: 4096}, nil
	}
	check := func(want string) {
		t.Helper()
		if got := e.retainIndex(&PublicLedger{}, src, stat); got != want {
			t.Fatalf("got %q want %q", got, want)
		}
	}
	check("E_INDEX_SPACE")
	location := filepath.Join(dir, proofDir)
	entries, _ := os.ReadDir(location)
	if len(entries) != 0 {
		t.Fatal("wrote despite reserve")
	}
	for _, keep := range []int{0, 8, 13} {
		e.Env.MinFreeMiB = keep
		free = uint64(max(keep, 2))<<20 + charge
		check("E_INDEX_SPACE")
		free++
		fs, _ := stat(dir)
		if !e.fitsProof(0, 1, fs) {
			t.Fatal("rejected exact fit")
		}
	}
	check("")
	saved := *a
	path := filepath.Join(dir, saved.ProofName())
	before, _ := os.Stat(path)
	free = 0
	check("")
	after, _ := os.Stat(path)
	if !platform.SameRevision(before, after) {
		t.Fatal("rewrote identical proof")
	}
	free = 32 << 20
	for i := 2; i <= proofSlots; i++ {
		put(byte(i))
		check("")
	}
	put(5)
	check("E_INDEX_REFERENCES")
	if !e.proofIntact(&saved) {
		t.Fatal("lost old proof")
	}
	fs, _ := stat(dir)
	if !e.fitsProof(compiler.PublicIndexBytes-1, 1, fs) || e.fitsProof(compiler.PublicIndexBytes-1, 2, fs) {
		t.Fatal("aggregate budget")
	}
	put(1)
	if err := os.Link(path, filepath.Join(dir, "alias")); err != nil {
		t.Fatal(err)
	}
	check("E_INDEX_STORE")
	if e.proofIntact(&saved) {
		t.Fatal("linked proof accepted")
	}
}
func TestPublicProofOwnership(t *testing.T) {
	d := t.TempDir()
	e := &Engine{EtcDir: d, public: &publicSwitch{claim: &PublicClaim{}}}
	dir := filepath.Join(d, proofDir)
	src := filepath.Join(d, "input")
	if os.Mkdir(dir, 0755) != nil || os.Chmod(dir, 0755) != nil || os.WriteFile(src, []byte("test"), 0600) != nil {
		t.Fatal("setup")
	}
	if e.retainIndex(&PublicLedger{}, src, platform.Statfs) != "E_INDEX_STORE" {
		t.Fatal("insecure existing directory")
	}
	if st, _ := os.Stat(dir); st.Mode().Perm() == 0700 {
		t.Fatal("changed unrelated mode")
	}
	if os.Chmod(dir, 0700) != nil || os.Symlink(src, filepath.Join(dir, "foreign")) != nil {
		t.Fatal("setup link")
	}
	if e.retainIndex(&PublicLedger{}, src, platform.Statfs) != "E_INDEX_STORE" {
		t.Fatal("foreign link accepted")
	}
	if b, _ := os.ReadFile(src); string(b) != "test" {
		t.Fatal("changed source")
	}
}
