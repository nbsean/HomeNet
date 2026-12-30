// SPDX-License-Identifier: GPL-3.0-or-later
package compiler

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"
	"time"
)

// Only scripts/release/release-metrics.py requests this test, inside an offline
// container. Use a synthetic subscription and no settings from a router.
func TestReleaseSample(t *testing.T) {
	work := os.Getenv("HOMENET_RELEASE_BENCH")
	if work == "" || runtime.GOARCH != "amd64" {
		t.Skip("offline amd64 release comparison only")
	}
	root := t.TempDir()
	etc := writeFixture(t, fw3Doc())
	for _, d := range []string{"oc/config", "backup", "run", "openclash"} {
		if err := os.MkdirAll(filepath.Join(root, d), 0700); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(root, "openclash", SkeletonName), skeleton(t), 0600); err != nil {
		t.Fatal(err)
	}
	md := DetectMode(etc)
	dir := StagingDir(filepath.Join(root, "oc", "sec_providers", ".staging"))
	man, err := Stage(dir, mustCompile(t, md))
	if err != nil {
		t.Fatal(err)
	}
	staged, err := VerifyStaged(dir, man.GenerationID, md)
	if err != nil {
		t.Fatal(err)
	}
	if err := Promote(staged, ConfigPath(filepath.Join(root, "oc", "config"))); err != nil {
		t.Fatal(err)
	}
	if err := MarkApplied(dir, staged); err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 150*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "go", "run", "../platform/release_sample.go", work, root, etc, man.ConfigSHA256)
	cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
	if err := cmd.Run(); err != nil {
		t.Fatal(err)
	}
}
