// SPDX-License-Identifier: GPL-3.0-or-later
package platform

import (
	"context"
	"strconv"
	"strings"
	"testing"
)

func TestPairFraming(t *testing.T) {
	frame := func(body string) string {
		return body + "\n200\napplication/json\x1e" + strconv.Itoa(len(body)) + "\x1e"
	}
	a, b := frame(`{"id":1}`), frame(`{"id":2}`)
	if r, err := parsePair([]byte(a + b)); err != nil || string(r[0].Body) != `{"id":1}` || string(r[1].Body) != `{"id":2}` {
		t.Fatal("pair")
	}
	for _, bad := range []string{
		a, a + b[:len(b)-1], a + b + "x", a + a + b, strings.Replace(a, "\x1e8", "\x1e7", 1) + b,
		strings.Replace(a, "200", "0200", 1) + b, strings.Replace(a, "200", "200\x1e8\x1e", 1) + b,
		frame("ok\x1e2\x1e") + b, frame("") + b, a + frame(strings.Repeat("a", curlRPCMaxReply+1)),
	} {
		if r, err := parsePair([]byte(bad)); err == nil || r[0].Body != nil || r[1].Body != nil {
			t.Fatal("ambiguous or incomplete pair")
		}
	}
}

func TestPairConfigRefusals(t *testing.T) {
	bodies := [2][]byte{[]byte("{}"), []byte("{}")}
	for _, bad := range []string{"http://example.invalid", rpcTestURL + "\nnext", rpcTestURL + "\x00"} {
		if _, err := CurlReadPair(t.Context(), bad, rpcTestTok, bodies); err != ErrCurlConfig {
			t.Fatal("untrusted source")
		}
	}
	if _, err := CurlReadPair(t.Context(), rpcTestURL, rpcTestTok+"\nheader = injected", bodies); err != ErrCurlConfig {
		t.Fatal("header injection")
	}
	bodies[1] = []byte("{}\rnext")
	if _, err := CurlReadPair(t.Context(), rpcTestURL, rpcTestTok, bodies); err != ErrCurlConfig {
		t.Fatal("invalid second request")
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := CurlReadPair(ctx, rpcTestURL, rpcTestTok, bodies); err != ErrCurlFailed {
		t.Fatal("cancelled")
	}
}
