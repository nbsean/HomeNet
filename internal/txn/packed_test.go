// SPDX-License-Identifier: GPL-3.0-or-later
package txn

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestPackedWindow(t *testing.T) {
	e := cacheFixture(t)
	write := func(b string) {
		t.Helper()
		if err := os.WriteFile(e.Env.CoreBin, []byte(b), 0700); err != nil {
			t.Fatal(err)
		}
	}
	write("#!/bin/sh\n# UPX!")
	if packedCore(e.Env.CoreBin) {
		t.Fatal("non-ELF classified as packed")
	}
	write("\x7fELF" + strings.Repeat("x", 232) + "UPX!")
	if !packedCore(e.Env.CoreBin) {
		t.Fatal("missed packed header")
	}
	var ticks int
	var warnings []string
	e.Log = func(string) {}
	e.Warn = func(s string) { warnings = append(warnings, s) }
	e.Sleep = func(_ context.Context, n int) { ticks += n }
	budget := 135
	wait := func(m memorySample) bool {
		return e.waitForHeadroom(context.Background(), func() (memorySample, bool) {
			return m, true
		}, nil, &budget)
	}
	// Former packed-only exclusions must not delay a healthy ordinary window.
	for _, m := range []memorySample{{35796, 151068, 188412}, {41464, 121724, 188412}, {79 << 10, 0, 0}} {
		if !wait(m) || ticks != 0 || len(warnings) != 0 {
			t.Fatal("UPX detection changed normal admission")
		}
	}
	edge := memorySample{33 << 10, 0, 0}
	low := memorySample{29 << 10, 0, 0}
	if !wait(edge) || ticks != 1 || budget != 134 || len(warnings) != 1 {
		t.Fatal("expected a stability check and one warning")
	}
	ctx, stop := watchPrecheck(context.Background(), func() error { return low })
	defer stop()
	for _, s := range []string{warnings[0], e.pressureMessage(ctx)} {
		for _, phrase := range []string{"UPX", "60 MiB", "OpenClash", "标准未压缩内核"} {
			if !strings.Contains(s, phrase) {
				t.Fatal("missing operational advice", phrase)
			}
		}
	}
	if wait(low) || ticks != 135 || budget != 0 || len(warnings) != 2 {
		t.Fatal("shared budget or warning frequency changed")
	}
	if e.pressureMessage(context.Background()) != "" {
		t.Fatal("unexpected advice without pressure")
	}
	write("\x7fELFplain")
	budget = 135
	if !wait(edge) || len(warnings) != 3 || strings.Contains(warnings[2], "UPX") || e.pressureMessage(ctx) != low.Error() {
		t.Fatal("false alarm for plain ELF")
	}
}

// Model the CLI signal goroutine, which calls CleanupTemps before os.Exit.
func TestSignalJoinsCheck(t *testing.T) {
	e := cacheFixture(t)
	tmp, err := e.precheckDir()
	if err != nil {
		t.Fatal(err)
	}
	ctx, finish := e.registerCheck(context.Background())
	done := make(chan struct{})
	go func() { e.CleanupTemps(); close(done) }()
	select {
	case <-ctx.Done():
	case <-time.After(2 * time.Second):
		t.Fatal("signal did not cancel")
	}
	if _, err := os.Stat(tmp); err != nil {
		t.Fatal("temp removed while child active")
	}
	finish()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("signal blocked after wait")
	}
	ctx, finish = e.registerCheck(context.Background())
	defer finish()
	if _, err := os.Stat(filepath.Clean(tmp)); !os.IsNotExist(err) || ctx.Err() == nil {
		t.Fatal("cleanup incomplete")
	}
}
