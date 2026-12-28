// SPDX-License-Identifier: GPL-3.0-or-later

package platform

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

func TestLocalAccessLimit(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	out := accessOutput{cancel: cancel}
	for _, n := range []int{7, 32768, 262144, maxAccessOutput - 262144 - 32768 - 7} {
		if k, err := out.Write(make([]byte, n)); k != n || err != nil || cap(out.data) > maxAccessOutput {
			t.Fatal("invalid cap")
		}
	}
	if n, err := out.Write([]byte{1}); n != 0 || err != io.ErrShortBuffer || len(out.data) != maxAccessOutput || ctx.Err() == nil {
		t.Fatal("overflow not cancelled")
	}
}

func TestLocalAccessProcess(t *testing.T) {
	for _, tc := range []struct {
		name, script   string
		prefs, success bool
	}{
		{"limit", "head -c 524288 /dev/zero", false, true},
		{"stderr", "head -c 1048576 /dev/zero >&2; printf ok", true, true},
		{"oversize", "head -c 524289 /dev/zero; exec sleep 20", false, false},
		{"prefs_overflow", "head -c 524289 /dev/zero; exec sleep 20", true, false},
		{"deadline", "exec sleep 20", false, false},
		{"exit", "printf ok; exit 9", true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			bin := filepath.Join(dir, "ts")
			t.Setenv("CHILD_FILE", filepath.Join(dir, "pid"))
			err := os.WriteFile(bin, []byte("#!/bin/sh\necho $$ > \"$CHILD_FILE\"\n"+tc.script+"\n"), 0700)
			if err != nil {
				t.Fatal(err)
			}
			limit := 3 * time.Second
			if tc.name == "deadline" {
				limit = 250 * time.Millisecond
			}
			ctx, cancel := context.WithTimeout(context.Background(), limit)
			defer cancel()
			start := time.Now()
			data, ok := LocalAccessOutput(ctx, bin, tc.prefs)
			if ok != tc.success || !ok && data != nil || time.Since(start) > limit+time.Second {
				t.Fatal("result or timeout")
			}
			if tc.name != "deadline" && ctx.Err() != nil {
				t.Fatal("overflow waited for outer timeout")
			}
			if tc.name == "limit" && len(data) != maxAccessOutput || tc.name == "stderr" && string(data) != "ok" {
				t.Fatal("unexpected capture")
			}
			raw, err := os.ReadFile(os.Getenv("CHILD_FILE"))
			if err != nil {
				t.Fatal(err)
			}
			pid, err := strconv.Atoi(strings.TrimSpace(string(raw)))
			if err != nil || pid <= 0 || !errors.Is(syscall.Kill(pid, 0), syscall.ESRCH) {
				t.Fatal("child not reaped")
			}
		})
	}
}
