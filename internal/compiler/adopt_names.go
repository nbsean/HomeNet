// SPDX-License-Identifier: GPL-3.0-or-later

package compiler

import (
	"strconv"
	"strings"

	"github.com/nbsean/HomeNet/internal/platform"
)

// Only applied on import. Existing IDs are part of the cache and pin keys.
var nameNoise = platform.LazyRegexp(`(?i)([0-9]+(\.[0-9]+)?\s*[x倍×]|[x×]\s*[0-9]+(\.[0-9]+)?|官网|倍率|IPLC|IEPL|BGP|专线|中转|[\x{200b}-\x{200f}\x{feff}]|[^a-z0-9一-鿿]+)`)

func cleanWords(name string) []string {
	words := strings.Fields(nameNoise().ReplaceAllString(name, " "))
	out := words[:0]
	const skip = "|sub|node|pool|front|rs|rule|rules|ruleset|provider|proxy|airport|self|relay|syn|订阅|节点|机场|自建|"
	for _, word := range words {
		if strings.Contains(skip, "|"+strings.ToLower(word)+"|") {
			continue
		}
		out = append(out, word)
	}
	return out
}

func (a *adoptCtx) label(base string) string {
	s := truncLabel(base)
	for i := 2; a.used[s]; i++ {
		x := " " + strconv.Itoa(i)
		r := []rune(base)
		s = string(r[:min(len(r), 32-len(x))]) + x
	}
	a.used[s] = true
	return s
}

func (a *adoptCtx) subscriptionName(name string, priority int) (string, string) {
	id, text := "main", "主力订阅"
	if priority > 1 {
		id, text = "backup", "备用订阅"
	}
	for _, w := range cleanWords(name) {
		low := strings.ToLower(w)
		if low[0] >= '0' && low[0] <= '9' || strings.HasPrefix(low, "provider") || strings.HasPrefix(low, "airport") {
			continue
		}
		if low[0] <= 'z' {
			id = low
		}
		text = w
		break
	}
	return uniqueAdoptID(id, "main", a.used, 16), a.label("✈️ " + text)
}

func (a *adoptCtx) ruleSetID(name string) string {
	id := strings.ToLower(strings.Join(cleanWords(name), "_"))
	if id == "" || id[0] < 'a' || id[0] > 'z' {
		id = "set"
	}
	if _, ok := ruleProviders.lookup(id); ok {
		id = "r_" + id
	}
	return uniqueAdoptID(id, "set", a.used, 16)
}

func (a *adoptCtx) nodeName(name, region string, n int) (string, string) {
	id, tail := strings.ToLower(region), strconv.Itoa(n)
	if n < 10 {
		tail = "0" + tail
	}
	id += strconv.Itoa(n)
	// Keep the carrier suffix when a region is glued to it. Strip only
	// the known region of this endpoint, never another word in the name.
	english := map[string]string{"HK": "HongKong", "TW": "Taiwan", "JP": "Japan", "SG": "Singapore", "US": "UnitedStates", "KR": "Korea", "GB": "UnitedKingdom", "DE": "Germany"}[region]
	words := cleanWords(name)
	for i := 0; i < len(words); i++ {
		w := strings.TrimPrefix(words[i], regionZH(region))
		if i+1 < len(words) && len(w) > 0 && len(w) < len(english) && strings.EqualFold(w, english[:len(w)]) && strings.HasPrefix(strings.ToLower(words[i+1]), strings.ToLower(english[len(w):])) {
			i++
			w += words[i]
		}
		for _, prefix := range []string{english, region} {
			if prefix != "" && len(w) >= len(prefix) && strings.EqualFold(w[:len(prefix)], prefix) {
				w = w[len(prefix):]
				break
			}
		}
		if w == "" || w[0] >= '0' && w[0] <= '9' {
			continue
		}
		tail = w
		if w[0] < 128 {
			id = strings.ToLower(region) + "_" + w
		}
		break
	}
	return uniqueAdoptID(id, "n", a.used, 16), a.label(regionTable[regionRow(region)].flag + " " + regionZH(region) + "-" + tail)
}

func (a *adoptCtx) newPool(i int, strategy string) adPool {
	id := uniqueAdoptID([...]string{"daily", "cost", "ai", "hq"}[i], "p", a.used, 16)
	return adPool{ID: id, Label: "🛡️ " + [...]string{"日常落地", "低成本落地", "AI专用池", "高质量IP专用池"}[i], Strategy: strategy}
}
