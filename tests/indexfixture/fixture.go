// SPDX-License-Identifier: GPL-3.0-or-later
// Package indexfixture writes synthetic HND2 pages for offline tests only.
package indexfixture

import (
	"crypto/sha256"
	"fmt"
	"slices"
	"sort"
	"strconv"
	"strings"
)

func digest(s string) string { return fmt.Sprintf("%x", sha256.Sum256([]byte(s))) }
func Receipt(data []byte) string {
	if len(data) < 8 {
		return ""
	}
	n, e := strconv.ParseUint(string(data[:8]), 16, 32)
	if e != nil || n+8 > uint64(len(data)) {
		return ""
	}
	return digest(string(data[:8+n]))
}
func Build(paths, terms map[string]string, revision, catalog string) []byte {
	var ids []string
	for id := range paths {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	var meta, body strings.Builder
	rows := map[string][2]uint64{}
	for i, id := range ids {
		text, found := terms[id]
		if !found {
			text = fmt.Sprintf("s%d.example", i)
		}
		if text == "" {
			meta.WriteString(fmt.Sprintf("S\t%s\t%s\t-\tUNAVAILABLE\t0\t-\n", id, paths[id]))
			continue
		}
		status := "META"
		if strings.HasPrefix(id, "sk_") {
			status = "FLOATING_REFERENCE"
		}
		if strings.HasPrefix(id, "GEOSITE:") {
			status = "RUNTIME"
		}
		keys := map[string]int{}
		var ordered []string
		prev := ""
		for _, term := range strings.Split(text, "\t") {
			suffix := 0
			if strings.HasPrefix(term, "+.") {
				suffix = 1
			}
			labels := strings.Split(strings.TrimPrefix(term, "+."), ".")
			slices.Reverse(labels)
			key := strings.Join(labels, ".") + "."
			if term <= prev {
				key = "INVALID."
			}
			prev = term
			if keys[key] == 0 {
				ordered = append(ordered, key)
			}
			keys[key] |= 1 << suffix
			pair := rows[key]
			pair[suffix] |= 1 << i
			rows[key] = pair
		}
		sort.Strings(ordered)
		var projection strings.Builder
		for _, key := range ordered {
			projection.WriteString(fmt.Sprintf("%s\t%d\n", key, keys[key]))
		}
		meta.WriteString(fmt.Sprintf("S\t%s\t%s\t%s\t%s\t%d\t%s\n", id, paths[id], digest(text), status, strings.Count(text, "\t")+1, digest(projection.String())))
	}
	var all []string
	for key := range rows {
		all = append(all, key)
	}
	sort.Strings(all)
	var page strings.Builder
	first := ""
	flush := func() {
		if first == "" {
			return
		}
		meta.WriteString(fmt.Sprintf("P\t%s\t%d\t%s\n", first, page.Len(), digest(page.String())))
		body.WriteString(page.String())
		page.Reset()
		first = ""
	}
	for _, key := range all {
		pair := rows[key]
		line := fmt.Sprintf("%s\t%x\t%x\n", key, pair[0], pair[1])
		if page.Len()+len(line) > 4096 {
			flush()
		}
		if first == "" {
			first = key
		}
		page.WriteString(line)
	}
	flush()
	header := fmt.Sprintf("HND2\t%s\t%s\t%s\t%s\n%s", digest(revision+meta.String()), strings.Repeat(revision, 40), catalog, digest("mock"), meta.String())
	return []byte(fmt.Sprintf("%08x%s%s", len(header), header, body.String()))
}
