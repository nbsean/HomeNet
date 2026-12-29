//go:build linux

// SPDX-License-Identifier: GPL-3.0-or-later

package platform

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestReadPairConfigAndCancellation(t *testing.T) {
	frame := "{}\n200\napplication/json\x1e2\x1e"
	rec := fakeCurl(t, frame+frame, 0)
	bodies := [2][]byte{[]byte("{\"id\":1}"), []byte("{\"id\":2}")}
	if _, err := CurlReadPair(t.Context(), rpcTestURL, rpcTestTok, bodies); err != nil {
		t.Fatal(err)
	}
	argv, _ := os.ReadFile(rec + ".argv")
	cfg, _ := os.ReadFile(rec + ".stdin")
	if strings.Join(strings.Fields(string(argv)), " ") != "-q --fail-early -K -" {
		t.Fatal("unexpected argv")
	}
	parts := strings.Split(string(cfg), "\nnext\n")
	if len(parts) != 2 {
		t.Fatal("not two requests")
	}
	for i, part := range parts {
		if !strings.Contains(part, []string{`data-raw = "{\"id\":1}"`, `data-raw = "{\"id\":2}"`}[i]) {
			t.Fatal("request ordering")
		}
		for _, want := range []string{"globoff", `proto = "=https"`, `proto-redir = "=https"`, `max-redirs = "0"`, `connect-timeout = "5"`, `max-time = "15"`, `max-filesize = "1048576"`, rpcTestURL, "Authorization: Bearer " + rpcTestTok, "%{http_code}", "%{size_download}"} {
			if strings.Count(part, want) != 1 {
				t.Fatal("missing or repeated option")
			}
		}
	}
	bin := filepath.Join(filepath.Dir(rec), "curl")
	if err := os.WriteFile(bin, []byte("#!/bin/sh\nexec sleep 5\n"), 0755); err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	ctx, cancel := context.WithTimeout(t.Context(), 50*time.Millisecond)
	defer cancel()
	if _, err := CurlReadPair(ctx, rpcTestURL, rpcTestTok, bodies); err != ErrCurlFailed || ctx.Err() == nil || time.Since(start) > 2*time.Second {
		t.Fatal("blocked curl escaped budget")
	}
}
