// SPDX-License-Identifier: GPL-3.0-or-later
//go:build linux

package txn

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/nbsean/HomeNet/internal/compiler"
	"github.com/nbsean/HomeNet/internal/platform"
)

func TestProjectionIndexCapacity(t *testing.T) {
	root := t.TempDir()
	e := &Engine{EtcDir: root}
	id := strings.Repeat("c", 64)
	ledger := &PublicLedger{Owned: map[string]string{}}
	dir := filepath.Join(root, proofDir)
	sum := platform.SHA256Hex([]byte("abcdefgh"))
	probe := func(receipt string, n int64, want int64, code string) {
		t.Helper()
		if cost, why := e.previewProof(ledger, receipt, sum, n); cost != want || code != why {
			t.Fatal(cost, why, want, code)
		}
	}
	probe(id, 8, 8, "")
	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		t.Fatal("created store")
	}
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	data := []byte("abcdefgh")

	name := filepath.Join(dir, sum)
	if os.WriteFile(name, data, 0600) != nil {
		t.Fatal("store")
	}
	st, err := os.Stat(name)
	if err != nil {
		t.Fatal(err)
	}
	probe(id, 8, 0, "index_unavailable")
	ledger.Owned[sum] = proofTicket(id, st)
	candidate := sum
	sum = strings.Repeat("e", 64)
	probe("other", compiler.PublicIndexBytes-8, compiler.PublicIndexBytes-8, "")
	probe("other", compiler.PublicIndexBytes-7, 0, "index_capacity")
	for i := 0; i < 3; i++ {
		if os.WriteFile(filepath.Join(dir, fmt.Sprintf("%064x", i)), data, 0600) != nil {
			t.Fatal(i)
		}
	}
	probe("other", 8, 0, "index_capacity")
	sum = candidate
	probe(id, 8, 0, "")
	probe("other", 8, 0, "index_unavailable")
	if os.Rename(name, filepath.Join(root, "outside")) != nil || os.WriteFile(name, data, 0600) != nil {
		t.Fatal("replace")
	}
	probe(id, 8, 0, "index_unavailable")
	list, _ := os.ReadDir(dir)
	if len(list) != 4 || len(ledger.Owned) != 1 {
		t.Fatal("evicted an entry")
	}
}

func TestProjectionPrivateTotal(t *testing.T) {
	root := t.TempDir()
	f, err := os.Create(filepath.Join(root, "source"))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if f.Truncate(8<<20) != nil {
		t.Fatal("size")
	}
	if !inventoryFiles(root, "", map[string]string{"source": ""}, 8<<20) {
		t.Fatal("exact 16 MiB")
	}
	if f.Truncate(8<<20+1) != nil || inventoryFiles(root, "", map[string]string{"source": ""}, 8<<20) {
		t.Fatal("16 MiB + 1")
	}
}

func TestProjectionExpiresWithEngineLock(t *testing.T) {
	dir := t.TempDir()
	e, _ := newEngine(t, dir)
	defer e.Close()
	if !e.AcquireLock() {
		t.Fatal("acquire")
	}
	files := 0
	old := new(projectionView)
	clear := e.holdProjection(old, func() { files++ })
	e.fallback = new(projectionView)
	e.Close()
	if e.sealed != nil || e.fallback != nil || files != 1 {
		t.Fatal("view outlived the transaction")
	}
	b, _ := newEngine(t, dir)
	defer b.Close()
	if !b.AcquireLock() || e.AcquireLock() {
		t.Fatal("lock reuse after close")
	}
	b.Close()
	if !e.PublicReadLock() || e.sealed != nil {
		t.Fatal("revived view")
	}
	newer := new(projectionView)
	done := e.holdProjection(newer, func() { files++ })
	target := &projectionView{}
	target.source = PublicGeneration{ID: "previous", Seal: "bound"}
	newer.target = target.source
	e.fallback = target
	clear()
	if e.sealed != newer || !e.predecessorTarget(&target.source) || files != 1 {
		t.Fatal("old release touched new view")
	}
	wrong := target.source
	wrong.ID = "same-index"
	if e.predecessorTarget(&wrong) || e.projectionFor(&wrong) != nil {
		t.Fatal("identity borrowed from retained view")
	}
	done()
	if e.fallback != nil || e.projectionFor(&target.source) != nil {
		t.Fatal("retained view outlived its edge")
	}
	e.Close()
	done()
	if files != 2 || e.sealed != nil {
		t.Fatal("cleanup must be once per view")
	}
}

func TestPendingReinstatementBindsBothSeals(t *testing.T) {
	e, _ := newEngine(t, t.TempDir())
	defer e.Close()
	if !e.AcquireLock() {
		t.Fatal("lock")
	}
	p := PublicPoint{Barrier: true, Snapshot: "openclash-backup-approval.tar.gz", Archive: strings.Repeat("d", 64)}
	p.Before = PublicGeneration{Index: "same", Seal: strings.Repeat("a", 64)}
	after := PublicGeneration{Index: "same", Seal: strings.Repeat("b", 64)}
	path := e.backup("pending")
	put := func(s string) {
		t.Helper()
		if err := writeMarker(path, s); err != nil {
			t.Fatal(err)
		}
	}
	put(p.Snapshot)
	if e.resumingReinstatement(&p, &after) {
		t.Fatal("plain last authorized restore")
	}
	put(renewedMarker(&p, &after))
	if markerRef(path) != p.Snapshot || !e.resumingReinstatement(&p, &after) {
		t.Fatal("authorized retry unavailable")
	}
	for _, f := range []string{"source", "target", "archive", "name"} {
		other, from := p, after
		switch f {
		case "source":
			from.Seal = p.Before.Seal
		case "target":
			other.Before.Seal = after.Seal
		case "archive":
			other.Archive = "different"
		case "name":
			other.Snapshot = "openclash-backup-different.tar.gz"
		}
		if e.resumingReinstatement(&other, &from) {
			t.Fatal(f)
		}
	}
	put(p.Snapshot + "\nreinstate fake")
	if markerRef(path) != "" || e.resumingReinstatement(&p, &after) {
		t.Fatal("truncated")
	}
}
