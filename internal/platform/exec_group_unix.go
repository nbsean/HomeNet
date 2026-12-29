//go:build linux || darwin || dragonfly || freebsd || netbsd || openbsd

package platform

import (
	"context"
	"os/exec"
	"syscall"
	"time"
)

// Keep the leader waitable until the last group signal. Even when it exits
// on TERM, its PID cannot be recycled while a descendant ignores TERM or
// still holds a pipe. Only cmd.Wait reaps it and joins the pipe copiers.
func runPrecheckGroup(ctx context.Context, cmd *exec.Cmd) (int, error) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if err := cmd.Start(); err != nil {
		return -1, err
	}
	pid := cmd.Process.Pid
	observe, _ := ctx.Value(precheckPIDKey{}).(func(int))
	if observe != nil {
		observe(pid)
	}
	exited := make(chan error)
	go func() { exited <- observeExit(pid) }()
	var observeErr error
	select {
	case observeErr = <-exited:
		// Prechecks must not daemonize, even on a successful exit.
		if observeErr != syscall.ECHILD {
			_ = syscall.Kill(-pid, syscall.SIGKILL)
		}
	case <-ctx.Done():
		_ = syscall.Kill(-pid, syscall.SIGTERM)
		time.Sleep(150 * time.Millisecond)
		_ = syscall.Kill(-pid, syscall.SIGKILL)
		<-exited
	}
	if observe != nil {
		observe(0)
	}
	waitErr := cmd.Wait()
	if err := ctx.Err(); err != nil {
		return -1, err
	}
	if observeErr != nil {
		return -1, observeErr
	}
	return exitStatus(cmd, waitErr)
}
