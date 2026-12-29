// SPDX-License-Identifier: GPL-3.0-or-later

package runtime

import (
	"hash/maphash"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/nbsean/HomeNet/internal/compiler"
	"github.com/nbsean/HomeNet/internal/intent"
)

// v2.1.3 subscription status: what the running core reports for every
// upstream subscription provider (sub_<id>) on GET /providers/proxies.
// Counts, times and the provider's own subscription header numbers only:
// never a node name, a server address or a URL.

// SubStatus is one sub_<id> provider.
type SubStatus struct {
	Regions   map[string][2]int `json:"regions,omitempty"` // online, total; absent for incomplete data
	ID        string            `json:"id"`                // the intent airport id (provider name without "sub_")
	Nodes     int               `json:"nodes"`             // proxies in the provider
	Alive     int               `json:"alive"`             // proxies whose last health check succeeded
	Unknown   int               `json:"unknown,omitempty"` // absent or malformed health, not an offline result
	UpdatedAt string            `json:"updated_at"`        // RFC 3339 (core clock), "" when never fetched
	Upload    int64             `json:"upload"`            // bytes; -1 = not reported
	Download  int64             `json:"download"`
	Total     int64             `json:"total"`
	Expire    int64             `json:"expire"` // unix seconds; 0 = no expiry, -1 = not reported
}

// ParseSubStatus reads the /providers/proxies body. ok is false when the
// body is not the expected JSON object.
func ParseSubStatus(body string) ([]SubStatus, bool) {
	return parseSubs(body, "", nil, nil)
}

// RegionalStatus is the read-only view. Missing lists never become zero counts.
// Cache writes and single-provider refreshes still require a complete snapshot.
func RegionalStatus(body string) (rows []SubStatus, incomplete []string, ok bool) {
	rows, ok = parseSubs(body, "", nil, &incomplete)
	sort.Strings(incomplete)
	return rows, incomplete, ok && (len(rows) != 0 || len(incomplete) == 0)
}

var membershipSeed = maphash.MakeSeed()

// SubMembership contains only ephemeral digests, never provider payloads.
type SubMembership struct {
	counts  map[uint64]int
	present bool
}

// Present distinguishes a present provider from a trustworthy list. A bad
// old list may still be refreshed once, but cannot prove a change or retention.
func (m SubMembership) Present() bool { return m.present }

func SubSnapshot(body, sub string) (*SubStatus, SubMembership) {
	var members SubMembership
	list, ok := parseSubs(body, sub, &members, nil)
	if !ok || len(list) != 1 {
		return nil, members
	}
	return &list[0], members
}
func (m SubMembership) Changes(next SubMembership) (added, removed int, ok bool) {
	if m.counts == nil || next.counts == nil {
		return 0, 0, false
	}
	for k, n := range m.counts {
		removed += max(0, n-next.counts[k])
	}
	for k, n := range next.counts {
		added += max(0, n-m.counts[k])
	}
	return added, removed, true
}
func parseSubs(body, sub string, members *SubMembership, incomplete *[]string) ([]SubStatus, bool) {
	providers, ok := subscriptionObject(body)
	if !ok {
		return nil, false
	}
	out := []SubStatus{}
	var filters []regionFilter
	if incomplete != nil {
		filters = subscriptionRegions()
	}
	seen := make(map[string]bool)
	ok = providers.each('{', func(k string, provider subJSON) bool {
		id, subKey := strings.CutPrefix(k, "sub_")
		if !subKey || members != nil && id != sub {
			return true
		}
		if !intent.ValidID(id) {
			return incomplete != nil
		}
		// Bound returned rows independently of the byte budget. An
		// oversized table cannot be an authoritative HomeNet snapshot.
		if seen[id] || len(seen) >= intent.MaxAirports {
			return false
		}
		seen[id] = true
		s := SubStatus{ID: strings.Clone(id), Upload: -1, Download: -1, Total: -1, Expire: -1}
		if !s.readProvider(provider, members, filters) {
			if incomplete == nil {
				return false
			}
			*incomplete = append(*incomplete, s.ID)
			return true
		}
		out = append(out, s)
		return true
	})
	if !ok {
		if members != nil {
			members.counts = nil
		}
		return nil, false
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out, true
}

func (s *SubStatus) readProvider(provider subJSON, members *SubMembership, filters []regionFilter) bool {
	var fields [3]subJSON
	if !provider.fields(fields[:], "proxies", "updatedAt", "subscriptionInfo") || !fields[0].starts('[') {
		return false
	}
	if members != nil {
		members.present = true
		members.counts = make(map[uint64]int)
	}
	if filters != nil {
		s.Regions = make(map[string][2]int, len(filters))
		for _, r := range filters {
			s.Regions[r.code] = [2]int{}
		}
	}
	if !fields[0].each('[', func(_ string, p subJSON) bool {
		var node [2]subJSON
		if s.Nodes >= 20000 || !p.fields(node[:], "name", "alive") || len(node[0]) > 6*1024+2 {
			return false
		}
		name, ok := node[0].text()
		if !ok || len(name) > 1024 || strings.TrimSpace(name) == "" {
			return false
		}
		s.Nodes++
		if members != nil {
			members.counts[maphash.String(membershipSeed, name)]++
		}
		switch node[1] {
		case "true":
			s.Alive++
		case "false":
		default:
			s.Unknown++
			s.Regions = nil
		}
		if s.Regions != nil {
			s.countRegions(name, node[1] == "true", filters)
		}
		return true
	}) {
		return false
	}
	if u, ok := fields[1].text(); ok && len(u) <= 64 && !strings.HasPrefix(u, "0001-") {
		if _, err := time.Parse(time.RFC3339Nano, u); err == nil {
			s.UpdatedAt = strings.Clone(u)
		}
	}
	if fields[2] != "" && fields[2] != "null" {
		var info [4]subJSON
		if !fields[2].fields(info[:], "Upload", "Download", "Total", "Expire") {
			return false
		}
		for i, dst := range []*int64{&s.Upload, &s.Download, &s.Total, &s.Expire} {
			if v, err := strconv.ParseUint(string(info[i]), 10, 63); err == nil {
				*dst = int64(v)
			}
		}
	}
	return true
}

// Use literal alternatives only for simple ASCII choices in the compiler's
// fixed region table. For Unicode names (including non-ASCII case folds),
// or a new expression outside this grammar, keep the original regexp.
type regionFilter struct {
	code  string
	re    *regexp.Regexp
	ascii []string
}

func subscriptionRegions() []regionFilter {
	filters := compiler.RegionFilters()
	out := make([]regionFilter, 0, len(filters))
	for code, re := range filters {
		out = append(out, regionFilter{code, re, regionLiterals(re.String())})
	}
	return out
}

func regionLiterals(expr string) []string {
	body, ok := strings.CutPrefix(expr, "(?i)")
	if !ok {
		return nil
	}
	var literals []string
	for _, token := range strings.Split(body, "|") {
		word := strings.Replace(token, " ?", "", 1)
		if word == "" {
			return nil
		}
		ascii := true
		for _, c := range word {
			switch {
			case 'a' <= c && c <= 'z' || 'A' <= c && c <= 'Z':
			case 0x4e00 <= c && c <= 0x9fff:
				ascii = false
			default:
				return nil
			}
		}
		if ascii {
			literals = append(literals, strings.ToLower(word))
			if token != word {
				literals = append(literals, strings.ToLower(strings.Replace(token, " ?", " ", 1)))
			}
		}
	}
	return literals
}

func (s *SubStatus) countRegions(name string, alive bool, filters []regionFilter) {
	ascii := true
	for i := 0; i < len(name); i++ {
		if name[i] >= 128 {
			ascii = false
			break
		}
	}
	var lower string
	if ascii {
		lower = strings.ToLower(name)
	}
	for _, r := range filters {
		hit := false
		if ascii && r.ascii != nil {
			for _, w := range r.ascii {
				if strings.Contains(lower, w) {
					hit = true
					break
				}
			}
		} else {
			hit = r.re.MatchString(name)
		}
		if hit {
			c := s.Regions[r.code]
			if alive {
				c[0]++
			}
			c[1]++
			s.Regions[r.code] = c
		}
	}
}

// SubNodeCounts (v2.4.0) is provider name (sub_<id>) -> node count from a
// /providers/proxies body; nil when the body is not the expected object.
func SubNodeCounts(body string) map[string]int {
	subs, ok := ParseSubStatus(body)
	if !ok {
		return nil
	}
	m := map[string]int{}
	for _, s := range subs {
		m["sub_"+s.ID] = s.Nodes
	}
	return m
}
