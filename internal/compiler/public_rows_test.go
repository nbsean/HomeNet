// SPDX-License-Identifier: GPL-3.0-or-later
package compiler

import (
	"bytes"
	"strings"
	"testing"
)

type shortLine struct{}

func (shortLine) Write(p []byte) (int, error) { return len(p) - 1, nil }

func TestProjectionLineBoundaries(t *testing.T) {
	name := strings.Repeat(strings.Repeat("x", 63)+".", 3) + strings.Repeat("y", 61)
	longKey := reverseKey(name) + "."
	if len(name) != 253 || keyName(longKey) != name || keyName("z."+longKey) != "" {
		t.Fatal("domain limit changed")
	}
	g := &generation{bits: map[string]uint64{"sk_download_extra": 1, "sk_download": 2}}
	var a, b correctionWriter
	var classical, domain bytes.Buffer
	a.Source, b.Source = "sk_download_extra", "sk_download"
	a.start(g, &classical)
	b.start(g, &domain)
	for _, p := range []predicate{
		{key: "org.x.", exact: 3},
		{key: longKey, exact: 3, suffix: 3},
		{key: "org.y.", suffix: 3},
	} {
		a.row(p)
		b.row(p)
	}
	check := func(w *correctionWriter, buf *bytes.Buffer, want string) {
		t.Helper()
		v := w.result()
		if v.Form != "text" || v.Terms != 4 || v.Bytes != len(want) || v.Digest != sha256Hex([]byte(want)) || buf.String() != want {
			t.Fatal("projection mismatch", w.Source)
		}
	}
	check(&a, &classical, "DOMAIN,x.org\nDOMAIN,"+name+"\nDOMAIN-SUFFIX,"+name+"\nDOMAIN-SUFFIX,y.org\n")
	check(&b, &domain, "x.org\n"+name+"\n+."+name+"\n+.y.org\n")

	var fail correctionWriter
	fail.start(g, shortLine{})
	fail.line("", name)
	fail.line("", "a.org")
	if v := fail.result(); v.Form != "write_failed" || v.Bytes != 0 || v.Terms != 0 || v.Digest != "" {
		t.Fatal(v)
	}
	var limit correctionWriter
	var end bytes.Buffer
	limit.start(g, &end)
	limit.Bytes = (8 << 20) - 6
	limit.line("", "x.org")
	if limit.Bytes != 8<<20 || limit.Form != "text" {
		t.Fatal("exact limit")
	}
	limit.line("", name)
	if limit.result().Form != "budget" || end.String() != "x.org\n" {
		t.Fatal("over limit")
	}
}
