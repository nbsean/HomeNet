// SPDX-License-Identifier: GPL-3.0-or-later
package txn

import (
	"context"
	"encoding/csv"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/nbsean/HomeNet/internal/compiler"
	"github.com/nbsean/HomeNet/internal/platform"
	"github.com/nbsean/HomeNet/internal/policy"
)

// Only the optional, sanitized numeric traces are needed. No device access.
func TestPrecheckReplay(t *testing.T) {
	dir := os.Getenv("HOMENET_TEST_JD_MEMORY")
	if dir == "" {
		t.Skip("set HOMENET_TEST_JD_MEMORY to the offline trace directory")
	}
	rows := func(file string) [][]string {
		f, err := os.Open(filepath.Join(dir, file+".csv"))
		if err != nil {
			t.Fatal(err)
		}
		defer f.Close()
		data, err := csv.NewReader(f).ReadAll()
		if err != nil || len(data) == 0 {
			t.Fatalf("bad trace %s", file)
		}
		return data[1:]
	}
	num := func(v string) int {
		x, err := strconv.Atoi(v)
		if err != nil {
			t.Fatal("non-numeric measurement")
		}
		return x
	}
	for i, want := range []struct{ n, peak, when, seen, low int }{
		{208, 54340, 64827, 3, 10}, {270, 49452, 66288, 3, 204}, {222, 49956, 66866, 5, 62},
	} {
		var got struct{ n, peak, when, seen, low int }
		for _, r := range rows("sample0" + strconv.Itoa(i+1)) {
			if len(r) != 18 {
				t.Fatal("missing counters")
			}
			m := memorySample{num(r[1]), num(r[2]), 188412}
			low, critical := m.pressure()
			if critical || num(r[6]) != 0 {
				t.Fatal("unexpected critical event")
			}
			if low {
				got.low++
			}
			if num(r[0]) == 66285 && m.margin() != 6 {
				t.Fatal("lost boundary sample")
			}
			got.n++
			child := num(r[9]) + num(r[10])
			if child > 0 {
				got.seen++
			}
			if child > got.peak {
				got.peak, got.when = child, num(r[0])
			}
		}
		if got != want {
			t.Fatalf("trace %d: %+v want %+v", i+1, got, want)
		}
		t.Logf("trace %d: %+v", i+1, got)
	}
	stops := rows("public-stops")
	if len(stops) != 3 {
		t.Fatal("missing stops")
	}
	for _, r := range stops {
		if len(r) != 4 {
			t.Fatal("bad stop")
		}
		m := memorySample{num(r[1]), num(r[2]), num(r[3])}
		if _, critical := m.pressure(); !critical {
			t.Fatal("missed stop")
		}
	}
}

func TestPrecheckStableAdmission(t *testing.T) {
	good := memorySample{available: 80 << 10}
	low := memorySample{available: 31 << 10}
	edge := memorySample{39864, 111692, 188412}
	for _, tc := range []struct {
		samples []memorySample
		wait    int
	}{
		{[]memorySample{good}, 0}, {[]memorySample{edge, edge}, 1},
		{[]memorySample{edge, low, edge, edge}, 3},
		{[]memorySample{low, low, edge, good}, 3},
		{[]memorySample{{available: 32768}, {available: 32768}}, 1},
	} {
		budget, tick := 135, 0
		e := Engine{Log: func(string) {}, Warn: func(string) {}, Sleep: func(_ context.Context, n int) { tick += n }}
		if !e.waitForHeadroom(context.Background(), func() (memorySample, bool) {
			return tc.samples[min(tick, len(tc.samples)-1)], true
		}, nil, &budget) || tick != tc.wait || tick+budget != 135 {
			t.Fatalf("wait %d, budget %d", tick, budget)
		}
		if e.waitForHeadroom(context.Background(), func() (memorySample, bool) { return good, false }, nil, &budget) {
			t.Fatal("unreadable counters admitted")
		}
	}
}

// Exercise real private copies, the heavy lock, the child runner and cache.
// The memory source and sleeps are simulated. A successful promotion is
// represented only by the matching applied manifest and target in t.TempDir.
func TestPrecheck256MiB(t *testing.T) {
	for _, swap := range []int{0, 128 << 10} {
		t.Run("swapKiB="+strconv.Itoa(swap), func(t *testing.T) {
			e := cacheFixture(t)
			e.Log, e.Warn = func(string) {}, func(string) {}
			e.EtcDir = e.Env.OpenClashDir
			temp := t.TempDir()
			t.Setenv("TMPDIR", temp)
			t.Setenv("HOMENET_FORCE_PRECHECK", "")
			ledger := filepath.Join(e.EtcDir, "calls")
			t.Setenv("CHECK_LOG", ledger)
			put := func(path, stringData string) {
				if err := os.WriteFile(path, []byte(stringData), 0700); err != nil {
					t.Fatal(err)
				}
			}
			put(e.Env.CoreBin, "#!/bin/sh\nset -eu\n[ \"$1\" = -d ] && [ \"$3\" = -t ] && [ \"$4\" = -f ] && [ -s \"$5\" ] && [ -s \"$2/rule_provider/a.mrs\" ] || exit 2\nprintf x >> \"$CHECK_LOG\"\n")
			put(filepath.Join(e.Env.RuleDir, "a.mrs"), "synthetic")
			pending := compiler.PendingDir(e.v4Staging())
			cfg := filepath.Join(pending, "draft")
			content := func(v string) string { return "# " + v + "\n    path: \"./rule_provider/a.mrs\"\n" }
			apply := func(v string) {
				put(e.v4Target(), v)
				sum := policy.SHA256Bytes([]byte(v))
				m := compiler.Manifest{SchemaVersion: compiler.GenerationSchema, CompilerVersion: compiler.Version, GenerationID: "g4-20261212T010101Z-abcdef01", ConfigSHA256: sum, IntentSHA256: sum}
				if err := compiler.MarkApplied(e.v4Staging(), compiler.Staged{Manifest: m}); err != nil {
					t.Fatal(err)
				}
			}
			check := func(path, want string) {
				b, err := os.ReadFile(path)
				if err != nil || string(b) != want {
					t.Fatal("unexpected file contents")
				}
				files, err := os.ReadDir(temp)
				if err != nil || len(files) != 0 || len(e.temps.dirs) != 0 {
					t.Fatal("private workspace leaked")
				}
			}
			good := memorySample{96 << 10, swap, swap}
			low := memorySample{8 << 10, swap / 16, swap}
			ctx := context.Background()
			ticks, calls := 0, 0
			e.Sleep = func(_ context.Context, n int) { ticks += n }
			run := func(v string, ok bool, read func() (memorySample, bool)) {
				put(cfg, v)
				ticks = 0
				if e.checkCandidate(ctx, cfg, pending, read) != ok {
					t.Fatalf("unexpected outcome after %d ticks, calls=%d", ticks, calls)
				}
				check(cfg, v)
				check(ledger, strings.Repeat("x", calls))
			}
			ready := func() (memorySample, bool) { return good, true }
			for round := 0; round < 20; round++ {
				for _, name := range []string{"A", "B", "A"} {
					v := content(name)
					calls++
					run(v, true, ready)
					apply(v)
				}
				run(content("A"), true, func() (memorySample, bool) { t.Fatal("same applied draft reran"); return low, false })
				// Wait 70 s before copy. Lose headroom after copy, with
				// just 65 s left. No child or application is allowed.
				run(content("B"), false, func() (memorySample, bool) {
					if ticks == 70 && len(e.temps.dirs) == 0 {
						return good, true
					}
					return low, true
				})
				if ticks != 135 {
					t.Fatalf("aggregate wait=%d", ticks)
				}
				check(e.v4Target(), content("A"))
				m, err := compiler.Applied(e.v4Staging())
				if err != nil || m.ConfigSHA256 != policy.SHA256Bytes([]byte(content("A"))) {
					t.Fatal("applied state changed")
				}
			}
			t.Logf("20 rounds: %d full checks, 20 hits, 20 pressure stops", calls)
			// Refill the record, then prove force/adoption bypass it.
			calls++
			run(content("A"), true, ready)
			t.Setenv("HOMENET_FORCE_PRECHECK", "1")
			calls++
			run(content("A"), true, ready)
			t.Setenv("HOMENET_FORCE_PRECHECK", "")
			e.adoptSeeds = map[string]string{}
			calls++
			run(content("A"), true, ready)
			e.adoptSeeds = nil
			lock, err := platform.LockHeavy(e.EtcDir)
			if err != nil {
				t.Fatal(err)
			}
			defer lock.Close()
			run(content("B"), false, ready)
			if ticks != 8 {
				t.Fatalf("competing heavy worker: %d", ticks)
			}
		})
	}
}

func TestPrecheckCancelChild(t *testing.T) {
	parent, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	n := 0
	ctx, stop := watchPrecheck(parent, func() error {
		n++
		if n == 2 {
			return memorySample{16388, 46816, 188412}
		}
		return nil
	})
	defer stop()
	_, _, code, err := (platform.ExecRunner{}).Run(ctx, "sleep", []string{"10"}, nil)
	if code != -1 || err != context.Canceled || pressureDetail(ctx) == "" || parent.Err() != nil {
		t.Fatalf("child not reaped: %d %v", code, err)
	}
}
