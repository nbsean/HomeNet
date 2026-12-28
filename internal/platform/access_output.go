// SPDX-License-Identifier: GPL-3.0-or-later

package platform

import (
	"context"
	"io"
	"time"
)

const maxAccessOutput = 512 << 10

// Only for the local Tailscale snapshot. Bound memory while copying, rather
// than buffering arbitrary daemon output and checking its length afterwards.
type accessOutput struct {
	data   []byte
	cancel context.CancelFunc
}

func (o *accessOutput) Write(p []byte) (int, error) {
	if len(p) > maxAccessOutput-len(o.data) {
		o.cancel()
		return 0, io.ErrShortBuffer
	}
	if need := len(o.data) + len(p); need > cap(o.data) {
		b := make([]byte, len(o.data), min(maxAccessOutput, max(need, 4096, 2*cap(o.data))))
		copy(b, o.data)
		o.data = b
	}
	o.data = append(o.data, p...)
	return len(p), nil
}

// LocalAccessOutput runs only the two fixed, local CLI reads. nil stderr
// goes to the null device. Wait always reaps a started process, including
// cancellation by either the caller or the capped stdout writer.
func LocalAccessOutput(parent context.Context, bin string, prefs bool) ([]byte, bool) {
	if parent.Err() != nil {
		return nil, false
	}
	args := []string{"status", "--json", "--peers=false"}
	if prefs {
		args = []string{"debug", "prefs"}
	}
	ctx, cancel := context.WithCancel(parent)
	defer cancel()
	out := accessOutput{cancel: cancel}
	cmd := newCmd(bin, args, nil, "", nil, &out, nil)
	cmd.WaitDelay = 250 * time.Millisecond
	if cmd.Start() != nil {
		return nil, false
	}
	stop := context.AfterFunc(ctx, func() { _ = cmd.Process.Kill() })
	err := cmd.Wait()
	stop()
	if err != nil || ctx.Err() != nil {
		return nil, false
	}
	return out.data, true
}
