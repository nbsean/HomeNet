package platform

import (
	"context"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

func TestPrecheckGroupExit(t *testing.T) {
	for _, rc := range []int{0, 3} {
		dir := t.TempDir()
		cmd := filepath.Join(dir, "probe")
		body := "#!/bin/sh\ntrap '' TERM\nsleep 51 &\necho $!\necho diagnostic >&2\nexit " + strconv.Itoa(rc) + "\n"
		if err := os.WriteFile(cmd, []byte(body), 0700); err != nil {
			t.Fatal(err)
		}
		ctx, cancel := context.WithTimeout(WithPrecheckGroup(context.Background()), childPipeWaitDelay)
		out, stderr, code, err := (ExecRunner{}).Run(ctx, cmd, nil, nil)
		cancel()
		pid, parseErr := strconv.Atoi(strings.TrimSpace(string(out)))
		if err != nil || code != rc || string(stderr) != "diagnostic\n" || parseErr != nil || pid <= 1 {
			t.Fatal("probe lost exit status or blocked on inherited pipes")
		}
		deadline := time.Now().Add(time.Second)
		for {
			stat, err := os.ReadFile(filepath.Join("/proc", strconv.Itoa(pid), "stat"))
			if os.IsNotExist(err) || strings.Contains(string(stat), ") Z ") {
				break
			}
			if time.Now().After(deadline) {
				t.Fatal("probe left a running descendant")
			}
			time.Sleep(5 * time.Millisecond)
		}
	}
}

func TestPrecheckGroupAlreadyCancelled(t *testing.T) {
	ctx, cancel := context.WithCancel(WithPrecheckGroup(context.Background()))
	cancel()
	_, _, code, err := (ExecRunner{}).Run(ctx, filepath.Join(t.TempDir(), "missing"), nil, nil)
	if code != -1 || err != context.Canceled {
		t.Fatal("attempted start after cancellation")
	}
}
