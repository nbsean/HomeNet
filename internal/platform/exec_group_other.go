//go:build !linux && !darwin && !dragonfly && !freebsd && !netbsd && !openbsd

package platform

import (
	"context"
	"os/exec"
)

// Targets without either non-reaping primitive retain the single-child path.
func runPrecheckGroup(ctx context.Context, cmd *exec.Cmd) (int, error) {
	return runSingle(ctx, cmd)
}
