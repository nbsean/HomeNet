// SPDX-License-Identifier: GPL-3.0-or-later
package txn

import (
	"context"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/nbsean/HomeNet/internal/compiler"
	"github.com/nbsean/HomeNet/internal/platform"
)

// The leader exits cleanly on TERM, the worker records TERM and keeps
// waiting, and its child ignores TERM and inherits both output pipes.
// Only the last child publishes readiness, after every trap is installed.
const precheckTree = `#!/bin/sh
set -eu
case "$1" in
leaf)
    trap '' TERM
    echo $$ > "$TRACE/leaf"
    : > "$TRACE/ready"
    exec sleep 53
    ;;
worker)
    echo $$ > "$TRACE/worker"
    trap 'test -d "$2" && : > "$TRACE/term"' TERM
    "$0" leaf "$2" &
    leaf=$!
    while kill -0 "$leaf" 2>/dev/null; do wait "$leaf" || :; done
    ;;
*)
    echo $$ > "$TRACE/leader"
    trap 'exit 0' TERM
    echo captured
    echo diagnostic >&2
    "$0" worker "$2" &
    wait
    ;;
esac
`

func TestPrecheckGroupCancellation(t *testing.T) {
	for _, mode := range []string{"candidate", "quiet", "restore", "probe"} {
		t.Run(mode, func(t *testing.T) {
			e := cacheFixture(t)
			e.Log, e.Warn = func(string) {}, func(string) {}
			e.EtcDir = e.Env.OpenClashDir
			trace, tmp := t.TempDir(), t.TempDir()
			t.Setenv("TRACE", trace)
			t.Setenv("TMPDIR", tmp)
			cfg := filepath.Join(compiler.PendingDir(e.v4Staging()), "draft")
			if err := os.MkdirAll(filepath.Dir(cfg), 0700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(cfg, []byte("# synthetic\n"), 0600); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(e.Env.CoreBin, []byte(precheckTree), 0700); err != nil {
				t.Fatal(err)
			}
			parent, cancel := context.WithTimeout(context.Background(), 6*time.Second)
			defer cancel()
			ctx, stop := watchPrecheck(parent, func() error {
				if _, err := os.Stat(filepath.Join(trace, "ready")); err != nil {
					return nil
				}
				if mode == "candidate" {
					if slot, err := platform.LockHeavy(e.EtcDir); err != platform.ErrLocked {
						if slot != nil {
							slot.Close()
						}
						return os.ErrInvalid
					}
				}
				return memorySample{8000, 0, 0}
			})
			defer stop()
			start := time.Now()
			switch mode {
			case "candidate":
				if e.checkCandidate(ctx, cfg, filepath.Dir(cfg), func() (memorySample, bool) {
					return memorySample{96 << 10, 0, 0}, true
				}) {
					t.Fatal("cancelled candidate accepted")
				}
				slot, err := platform.LockHeavy(e.EtcDir)
				if err != nil {
					t.Fatal("heavy slot retained")
				}
				slot.Close()
				if entries, err := os.ReadDir(tmp); err != nil || len(entries) != 0 || len(e.temps.dirs) != 0 {
					t.Fatal("private directory retained")
				}
			case "quiet", "restore":
				// Forward cancellation without inheriting the outer watcher's
				// marker. Both executeCheck branches must opt in themselves.
				plain, cancelPlain := context.WithCancel(parent)
				defer cancelPlain()
				unhook := context.AfterFunc(ctx, cancelPlain)
				defer unhook()
				quiet := mode == "quiet"
				if quiet {
					e.Out = func(string) { t.Error("quiet check disclosed output") }
					e.RawErr = e.Out
				}
				if e.executeCheck(plain, cfg, tmp, quiet, quiet) {
					t.Fatal("cancelled check accepted")
				}
			case "probe":
				_, _, code, err := (platform.ExecRunner{}).Run(ctx, e.Env.CoreBin, []string{"-v", tmp}, nil)
				if code != -1 || err != context.Canceled {
					t.Fatal("lost probe cancellation")
				}
			}
			if pressureDetail(ctx) == "" || parent.Err() != nil || time.Since(start) > 3*time.Second {
				t.Fatal("expected prompt pressure cancellation while holding the slot")
			}
			if _, err := os.Stat(filepath.Join(trace, "term")); err != nil {
				t.Fatal("worker did not receive TERM before workspace cleanup")
			}
			for _, role := range []string{"leader", "worker", "leaf"} {
				data, err := os.ReadFile(filepath.Join(trace, role))
				pid, parseErr := strconv.Atoi(strings.TrimSpace(string(data)))
				if err != nil || parseErr != nil || pid <= 1 {
					t.Fatal("missing child identity")
				}
				deadline := time.Now().Add(time.Second)
				for {
					status, err := os.ReadFile(filepath.Join("/proc", strconv.Itoa(pid), "stat"))
					// Only the leader is ours to reap. A container's init
					// may not yet have reaped its orphaned descendants.
					if os.IsNotExist(err) || (role != "leader" && strings.Contains(string(status), ") Z ")) {
						break
					}
					if time.Now().After(deadline) {
						t.Fatalf("%s survived cancellation", role)
					}
					time.Sleep(5 * time.Millisecond)
				}
			}
		})
	}
}
