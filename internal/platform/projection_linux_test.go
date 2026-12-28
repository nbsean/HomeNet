// SPDX-License-Identifier: GPL-3.0-or-later
//go:build linux

package platform

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func projectionSet() ProjectionBudget {
	b := ProjectionBudget{Scratch: []int{4097, 1}, Keep: 8, Ledger: 16384, Intent: 49152, YAML: 17, Proof: 4096 * 32}
	for i, src := range []string{"sk_download", "sk_download_extra", "ads_domain"} {
		data := strings.Repeat("z", i+1)
		sum := SHA256Hex([]byte(data))
		sep := "-local-"
		if i == 2 {
			sep = "-cut-"
		}
		b.Files = append(b.Files, Projection{Source: src, Rel: "rule_provider/hn5-" + strings.Repeat("b", 64) + "/" + src + sep + sum + ".txt", Digest: sum, Bytes: len(data)})
	}
	return b
}

func TestProjectionVolumes(t *testing.T) {
	b := projectionSet()
	const block = 4096
	const free = 8 << 20
	// Blocks: 3 new files plus overhead (27), 24 journal reserve,
	// switch YAML + metadata (9), scratch (9 + 3 inputs + 3 projected)
	// and post-check proof (32 + 12 + 8 + 12) are not all concurrent.
	fresh := []int{1, 2, 3}
	for _, tc := range []struct {
		dev   [3]uint64
		costs [3]uint64
	}{
		{[3]uint64{1, 2, 3}, [3]uint64{27, 88, 24}},
		{[3]uint64{1, 1, 1}, [3]uint64{124, 124, 124}},
		{[3]uint64{1, 2, 1}, [3]uint64{51, 88, 51}},
		{[3]uint64{1, 2, 2}, [3]uint64{27, 97, 97}},
		{[3]uint64{1, 1, 2}, [3]uint64{115, 115, 24}},
	} {
		var vs [3]volumeLoad
		for i, d := range tc.dev {
			vs[i] = volumeLoad{device: d, FsSpace: FsSpace{block, free + tc.costs[i]*block}}
		}
		if why := b.fits(vs, fresh); why != "" {
			t.Fatal("equal", tc, why)
		}
		for i := range vs {
			vs[i].AvailableBytes--
			if b.fits(vs, fresh) == "" {
				t.Fatal("short", tc, i)
			}
			vs[i].AvailableBytes++
		}
	}
	// With an intact proof, the check phase is larger on the shared device.
	b.Proof = 0
	b.Scratch = []int{18 * 4096, 3 * 4096}
	var vs [3]volumeLoad
	for i := range vs {
		vs[i].FsSpace = FsSpace{block, free + 42*block}
	}
	if b.fits(vs, nil) != "" {
		t.Fatal("reused inputs billed twice")
	}
	vs[0].AvailableBytes--
	if b.fits(vs, nil) == "" {
		t.Fatal("temporary copy not billed")
	}
}

func TestProjectionHistoryReserve(t *testing.T) {
	b := projectionSet()
	b.Proof = 0
	var vols [3]volumeLoad
	for i := range vols {
		vols[i] = volumeLoad{device: uint64(i), FsSpace: FsSpace{4096, 64 << 20}}
	}
	vols[1].AvailableBytes = (8 << 20) + (48 << 10)
	if got := b.fits(vols, nil); got != "local_space" {
		t.Fatal("missed history journal", got)
	}
}

func TestProjectionProofVolume(t *testing.T) {
	root := t.TempDir()
	dir, err := os.MkdirTemp("/dev/shm", "projection-")
	if err != nil {
		t.Skip("separate tmpfs unavailable")
	}
	defer os.Remove(dir)
	for _, p := range []string{root, dir} {
		if err := os.Chmod(p, 0700); err != nil {
			t.Fatal(err)
		}
	}
	st, _ := os.Stat(root)
	other, _ := os.Stat(dir)
	a, _, _ := RuleStorage(st)
	z, _, _ := RuleStorage(other)
	if a == z {
		t.Skip("test and tmpfs on same volume")
	}
	b := projectionSet()
	b.ProofDir = dir
	if got := b.volumes(root, root, root, nil); got != "index_volume" {
		t.Fatal("proof volume", got)
	}
}

func TestProjectionFiles(t *testing.T) {
	b := projectionSet()
	root := t.TempDir()
	etc := t.TempDir()
	t.Setenv("HOMENET_ETC", etc)
	target := filepath.Join(root, filepath.Dir(b.Files[0].Rel))
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(os.MkdirAll(target, 0700))
	parent := filepath.Dir(target)
	for i := 0; i < 15; i++ {
		must(os.Mkdir(filepath.Join(parent, fmt.Sprintf("hn5-%064x", i)), 0700))
	}
	pinned := filepath.Join(parent, fmt.Sprintf("hn5-%064x", 1), "history.mrs")
	must(os.WriteFile(pinned, []byte("pinned"), 0600))
	check := func(want string) {
		t.Helper()
		if got := b.Check(root, etc, root); got != want {
			t.Fatalf("got %q want %q", got, want)
		}
	}
	// Separate writes fit. Together they are one byte too big.
	const cap = 64 << 20
	must(os.Truncate(pinned, cap-5))
	files := b.Files
	for _, v := range files {
		b.Files = []Projection{v}
		check("")
	}
	b.Files = files
	check("rule_capacity_unproven")
	must(os.Truncate(pinned, cap-6))
	check("")
	file := filepath.Join(root, b.Files[1].Rel)
	must(os.WriteFile(file, []byte("zz"), 0600))
	check("")
	must(os.WriteFile(file, []byte("zy"), 0600))
	check(projectionUnavailable)
	must(os.WriteFile(file, []byte("zz"), 0600))
	must(os.Chmod(file, 0644))
	check(projectionUnavailable)
	must(os.Chmod(file, 0600))
	link := filepath.Join(root, "link")
	must(os.Link(file, link))
	check(projectionUnavailable)
	must(os.Remove(link))
	must(os.Rename(file, link))
	must(os.Symlink(link, file))
	check(projectionUnavailable)
	must(os.Remove(file))
	must(os.Rename(link, file))
	if os.Geteuid() == 0 {
		must(os.Chown(file, 1, 1))
		check(projectionUnavailable)
		must(os.Chown(file, 0, 0))
	}
	must(os.Chmod(target, 0770))
	check(projectionUnavailable)
	must(os.Chmod(target, 0700))
	check("")
	lock, err := os.Open(parent)
	must(err)
	if !LockRuleDirectory(lock) {
		t.Fatal("lock")
	}
	check("provider_busy")
	must(lock.Close())
	must(os.Mkdir(filepath.Join(parent, ".hn5-interrupted"), 0700))
	check("rule_capacity_unproven")
	must(os.Remove(filepath.Join(parent, ".hn5-interrupted")))
	for i := 0; i < 124; i++ {
		must(os.WriteFile(filepath.Join(target, fmt.Sprint(i)), nil, 0600))
	}
	check("")
	extra := filepath.Join(target, "124")
	must(os.WriteFile(extra, nil, 0600))
	check("rule_capacity_unproven")
	must(os.Remove(extra))
	for i := 0; i < 2; i++ {
		must(os.Remove(filepath.Join(target, fmt.Sprint(i))))
		must(os.WriteFile(filepath.Join(target, fmt.Sprint("ads_domain-cut-", i)), nil, 0600))
	}
	check("rule_capacity_unproven")
	if info, err := os.Stat(pinned); err != nil || info.Size() != cap-6 {
		t.Fatal("changed history")
	}
	if _, err := os.Lstat(filepath.Join(root, b.Files[0].Rel)); !os.IsNotExist(err) {
		t.Fatal("preview installed file")
	}
}

func TestProjectionTicketRoot(t *testing.T) {
	b := projectionSet()
	root, clean, busy := t.TempDir(), t.TempDir(), t.TempDir()
	dir := filepath.Join(root, filepath.Dir(b.Files[0].Rel))
	tickets := filepath.Join(busy, "public-rule-tickets")
	if os.MkdirAll(dir, 0700) != nil || os.Mkdir(tickets, 0700) != nil {
		t.Fatal("fixture")
	}
	for _, ext := range []string{".retiring", ".dropping"} {
		file := filepath.Join(tickets, strings.Repeat("c", 64)+ext)
		if os.WriteFile(file, []byte("test"), 0600) != nil {
			t.Fatal("marker")
		}
		t.Setenv("HOMENET_ETC", clean)
		if got := b.Check(root, busy, root); got != "correction_unavailable" {
			t.Fatal("ignored explicit root", ext, got)
		}
		t.Setenv("HOMENET_ETC", busy)
		if got := b.Check(root, clean, root); got != "" {
			t.Fatal("used ambient root", ext, got)
		}
		if os.Remove(file) != nil {
			t.Fatal("marker cleanup")
		}
	}
}
