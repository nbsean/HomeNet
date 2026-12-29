// SPDX-License-Identifier: GPL-3.0-or-later
package txn

import (
	"context"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/nbsean/HomeNet/internal/compiler"
	"github.com/nbsean/HomeNet/internal/platform"
)

func TestPrecheckThresholdsAndRecovery100(t *testing.T) {
	e := cacheFixture(t)
	e.EtcDir = e.Env.OpenClashDir
	e.Log, e.Warn = func(string) {}, func(string) {}
	tmp := t.TempDir()
	t.Setenv("TMPDIR", tmp)
	t.Setenv("HOMENET_FORCE_PRECHECK", "")
	pending := compiler.PendingDir(e.v4Staging())
	cfg := filepath.Join(pending, "candidate")
	cache := filepath.Join(pending, "precheck.sha256")
	calls := filepath.Join(e.EtcDir, "calls")
	t.Setenv("CHECK_LEDGER", calls)
	put := func(path, data string) {
		if err := os.WriteFile(path, []byte(data), 0700); err != nil {
			t.Fatal(err)
		}
	}
	put(e.Env.CoreBin, `#!/bin/sh
set -eu
[ "$1" = -d ] && [ "$3" = -t ] && [ "$4" = -f ] && [ -s "$5" ] && [ -s "$2/rule_provider/a.mrs" ] || exit 2
printf x >> "$CHECK_LEDGER"
[ "$CHECK_RESULT" = pass ] || exit 11
`)
	put(filepath.Join(e.Env.RuleDir, "a.mrs"), "synthetic")
	put(e.v4Target(), "live")
	put(cfg, "    path: \"./rule_provider/a.mrs\"\n")
	ticks, checks := 0, 0
	for i := range 100 {
		edge, critical := memorySample{32 << 10, 0, 0}, memorySample{14 << 10, 0, 0}
		if i/4%2 == 1 {
			// 128 MiB compressed swap. Admission at available+free=120 MiB,
			// stop at available+free<48 MiB or both individual counters <32 MiB.
			edge = memorySample{48 << 10, 72 << 10, 128 << 10}
			critical = memorySample{16 << 10, 32 << 10, 128 << 10}
			if i/8%2 == 1 {
				edge = memorySample{80 << 10, 0, 128 << 10}
				critical = memorySample{32 << 10, 24 << 10, 128 << 10}
			}
		}
		shifted := func(m memorySample, n int) memorySample { m.available += n; return m }
		for _, delta := range []int{-1, 0, 1} {
			low, _ := shifted(edge, delta).pressure()
			if low != (delta < 0) || (shifted(critical, delta).critical() != nil) != (delta < 0) {
				t.Fatalf("threshold round %d delta %d", i, delta)
			}
		}
		for _, delta := range []int{4095, 4096, 4097} {
			ticks = 0
			e.Sleep = func(_ context.Context, n int) { ticks += n }
			budget := 135
			if !e.waitForHeadroom(context.Background(), func() (memorySample, bool) { return shifted(edge, delta), true }, nil, &budget) || ticks > 1 || (ticks == 1) != (delta < 4096) {
				t.Fatalf("stability band round %d", i)
			}
		}
		ticks = 0
		mode := i % 4
		ctx, cancel := context.WithCancel(context.Background())
		e.Sleep = func(_ context.Context, n int) {
			ticks += n
			if mode == 2 {
				cancel()
			}
		}
		result := "pass"
		if mode == 3 {
			result = "fail"
		}
		t.Setenv("CHECK_RESULT", result)
		ok := e.checkCandidate(ctx, cfg, pending, func() (memorySample, bool) {
			switch mode {
			case 0:
				if ticks == 0 {
					return shifted(edge, -1), true
				}
				return edge, true
			case 1:
				if ticks == 70 && len(e.temps.dirs) == 0 {
					return shifted(edge, 4096), true
				}
				return shifted(edge, -1), true
			case 2:
				return shifted(edge, 4095), true
			}
			return shifted(edge, 4096), true
		})
		cancel()
		if mode == 0 || mode == 3 {
			checks++
		}
		if ok != (mode == 0) || ticks != []int{3, 135, 1, 0}[mode] {
			t.Fatalf("round %d result=%t ticks=%d", i, ok, ticks)
		}
		record, err := os.Stat(cache)
		if ok && (err != nil || record.Size() != 64) || !ok && !os.IsNotExist(err) {
			t.Fatal("invalid cache proof")
		}
		live, _ := os.ReadFile(e.v4Target())
		ledger, _ := os.ReadFile(calls)
		files, err := os.ReadDir(tmp)
		if string(live) != "live" || len(ledger) != checks || err != nil || len(files) != 0 || len(e.temps.dirs) != 0 {
			t.Fatalf("round %d: unexpected publish, reuse or temp retention", i)
		}
	}
	t.Log("100 rounds: 25 recovered, 25 stopped at combined 135 seconds, 25 cancelled, 25 child failures; 50 explicit -t checks")
}

func TestPrecheckDiagnosticsAndRSS(t *testing.T) {
	e := cacheFixture(t)
	log := ""
	e.Log = func(s string) { log += s + "\n" }
	e.Warn = e.Log
	e.Out = func(string) { t.Fatal("raw stdout") }
	e.RawErr = func(string) { t.Fatal("raw stderr") }
	// Exercise both child streams and an ordinary failure status. No
	// captured byte, diagnostic or file name may enter the task log.
	writeExec(t, e.Env.CoreBin, `#!/bin/sh
set -eu
printf 'private-source'
printf 'private-diagnostic' >&2
dd if=/dev/zero bs=65536 count=32 2>/dev/null
dd if=/dev/zero bs=65536 count=32 >&2 2>/dev/null
sleep 0.22
exit 19
`)
	if e.executeCheck(context.Background(), "private-config", e.Env.OpenClashDir, true, false) {
		t.Fatal("unexpected success")
	}
	if strings.Contains(log, "private-") || len(log) > 512 || !strings.Contains(log, "precheck_failure=exit_19") {
		t.Fatal("unbounded diagnostic or missing code")
	}
	fields := map[string]int{}
	for _, part := range strings.Fields(log) {
		if k, v, ok := strings.Cut(part, "="); ok {
			n, err := strconv.Atoi(v)
			if err == nil {
				fields[k] = n
			}
		}
	}
	if fields["precheck_core_ms"] < 100 || fields["precheck_pair_peak_kib"] <= 0 || fields["mem_available_min_kib"] <= 0 || fields["samples"] < 2 {
		t.Fatal("missing concurrent resource observations")
	}
	for _, k := range []string{"swap_free_min_kib", "swap_total_kib"} {
		if n, ok := fields[k]; !ok || n < 0 {
			t.Fatal("missing swap")
		}
	}
	if n := platform.PairedRSSKiB(-1); n != -1 {
		t.Fatal("unknown RSS accepted")
	}
	t.Logf("sanitized local check: %s", log)
}
