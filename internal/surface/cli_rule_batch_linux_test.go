// SPDX-License-Identifier: GPL-3.0-or-later
//go:build linux

package surface

import (
	"bytes"
	"encoding/binary"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/nbsean/HomeNet/internal/compiler"
	"github.com/nbsean/HomeNet/tests/indexfixture"
)

// An optional MRS belongs to one independently checked slot. HNR1 cannot
// introduce a name, fill a gap, or use one slot to extend the other.
func TestRuleOptionalSlots(t *testing.T) {
	base := ruleSources()
	extra := strings.Fields(compiler.PublicOptionalDomains)
	if len(base) != 21 || len(extra) != 6 {
		t.Fatal("unexpected source inventory")
	}
	root := t.TempDir()
	slot := func(which int, ids []string, missing string) (string, []byte) {
		paths, terms := map[string]string{}, map[string]string{}
		for _, id := range ids {
			file := strings.TrimSuffix(id, "_domain")
			if file == "ads" {
				file = "category-ads-all"
			} else if file == "steam_cn" {
				file = "steam@cn"
			}
			paths[id] = "geo/geosite/" + file + ".mrs"
			terms[id] = strings.ReplaceAll(id, "_", "-") + ".example"
		}
		if missing != "" {
			terms[missing] = ""
		}
		raw := indexfixture.Build(paths, terms, "a", compiler.PublicCatalog)
		putEvidence(t, filepath.Join(root, publicSlots[which]), raw)
		key := indexfixture.Receipt(raw)
		wire := []byte("HNR1" + key)
		for _, id := range ids {
			wire = binary.BigEndian.AppendUint32(wire, uint32(len(terms[id])))
		}
		for _, id := range ids {
			wire = append(wire, terms[id]...)
		}
		return key, wire
	}
	current, first := slot(0, base, "")
	bind := func(next string) {
		putEvidence(t, filepath.Join(root, publicReceipt), []byte(current+"\n"+next+"\n"))
	}
	check := func(wire []byte, want int) {
		t.Helper()
		r := bytes.NewReader(wire)
		b, _, ok := ruleInput(root, r)
		if ok && b.receive(r, "", nil) {
			if want == 0 || len(b.Files) != want {
				t.Fatal("unexpected membership", len(b.Files))
			}
		} else if want != 0 {
			t.Fatal("valid batch rejected", want, ok)
		}
	}
	for _, more := range [][]string{{"signal_domain"}, {"whatsapp_domain"}, extra} {
		ids := append(slices.Clone(base), more...)
		slices.Sort(ids)
		next, second := slot(1, ids, "")
		bind(next)
		check(first, len(base))
		check(second, len(ids))
		check(second[:len(second)-1], 0)
		check(append(slices.Clone(second), 0), 0)
		wrong := bytes.Clone(second)
		copy(wrong[4:], current)
		check(wrong, 0)
		slices.Reverse(ids)
		id, reordered := slot(1, ids, "")
		if id != next {
			t.Fatal("directory depends on transport order")
		}
		check(reordered, 0)
	}
	for _, test := range []struct {
		names []string
		gap   string
	}{
		{append(slices.Clone(base), "meta_domain"), ""},
		{append(slices.Clone(base), "signal_domain"), "signal_domain"},
		{append(slices.Clone(base[1:]), "signal_domain"), ""},
	} {
		next, _ := slot(1, test.names, test.gap)
		bind(next)
		check(first, 0)
	}
}
