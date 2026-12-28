// SPDX-License-Identifier: GPL-3.0-or-later
package compiler

import (
	"crypto/sha256"
	_ "embed"
	"encoding/hex"
	"hash"
	"io"
	"math/bits"
	"sort"
	"strconv"
	"strings"

	"github.com/nbsean/HomeNet/internal/business"
	"github.com/nbsean/HomeNet/internal/platform"
)

// Each directory pins the catalog, source identities, gaps and page hashes.
// Only one payload page per generation is retained. No URL or path lookup.
const (
	PublicIndexBytes    = 16 << 20
	PublicCandidateFile = "public-candidate.rules"
	indexDirectory      = 384 << 10
	indexPage           = 16384
	indexTerms          = 400000
)

type PublicFile struct {
	Reader  io.ReaderAt
	Size    int64
	Receipt string
}
type SourceEvidence struct {
	ID         string `json:"id"`
	Digest     string `json:"sha256"`
	Status     string `json:"status"`
	Active     bool   `json:"active,omitempty"`
	Pinned     bool   `json:"pin_required,omitempty"`
	Count      int    `json:"terms"`
	Projection string `json:"projection,omitempty"`
	// Local trial output, never a replacement source digest or a pin.
	TextSHA   string `json:"preview_text_sha256,omitempty"`
	TextBytes int    `json:"preview_text_bytes,omitempty"`
}
type IndexEvidence struct {
	Converter string           `json:"converter"`
	Sources   []SourceEvidence `json:"sources"`
	Pages     int              `json:"pages"`
	Read      int              `json:"pages_read"`
	Complete  bool             `json:"verified_domain_stream"`
}
type indexBlock struct {
	first, digest string
	offset        int64
	size          int
}
type generation struct {
	version, revision       string
	evidence                *IndexEvidence
	file                    PublicFile
	order                   []SourceEvidence
	bits                    map[string]uint64
	blocks                  []indexBlock
	allow, hits, suffixHits uint64
	meta                    uint64
	// Temporary point lookup or stream decoder, never shared across RPCs.
	prefix hash.Hash // directory hash state, continued only for a download trial
	data   []byte
	page   int
}

func decimal(s string, max int) (int, bool) {
	n, e := strconv.Atoi(s)
	return n, e == nil && n >= 0 && n <= max && strconv.Itoa(n) == s
}

func reverseKey(s string) string {
	var b strings.Builder
	b.Grow(len(s) + 1)
	for {
		i := strings.LastIndexByte(s, '.')
		b.WriteString(s[i+1:])
		if i < 0 {
			return b.String()
		}
		b.WriteByte('.')
		s = s[:i]
	}
}

func keyName(key string) string {
	if len(key) < 2 || len(key) > 254 || key[len(key)-1] != '.' {
		return ""
	}
	name := reverseKey(key[:len(key)-1])
	// Directory entries have no role mask. The row validator checks
	// the source and predicate kind before any hit can be observed.
	depth := strings.Count(name, ".")
	if depth == 0 {
		if business.CanonicalDomain("x." + name) {
			return name
		}
		return ""
	}
	if depth >= 48 || !business.CanonicalDomain(name) {
		return ""
	}
	return name
}

//go:embed public_gaps.txt
var publicGapCodes string

func knownGap(status string) bool {
	for _, code := range strings.Fields(publicGapCodes) {
		if status == code {
			return true
		}
	}
	return false
}

// Resolve the role from the compiler tables. A floating source cannot
// declare itself locked, and a missing entry cannot carry positive terms.
func sourceInfo(f []string) (SourceEvidence, bool) {
	var s SourceEvidence
	if len(f) != 7 && len(f) != 5 {
		return s, false
	}
	s.ID, s.Digest, s.Status = f[1], f[3], f[4]
	if s.Digest != "-" && !hexID(s.Digest, 64) {
		return s, false
	}
	if f[0] == "I" && len(f) == 5 {
		spec, ok := providerSource(s.ID)
		return s, ok && spec[0] == "ipcidr" && f[2] == "geo/"+spec[1]+".mrs" && (s.Status == "IP_SCOPE" && s.Digest != "-" || knownGap(s.Status) && s.Digest == "-")
	}
	if f[0] != "S" || len(f) != 7 || f[2] == "" || f[2] != indexPath(s.ID) {
		return s, false
	}
	n, ok := decimal(f[5], indexTerms)
	if !ok {
		return s, false
	}
	if n == 0 {
		return s, f[6] == "-" && knownGap(s.Status)
	}
	role := "META"
	if _, ok := sukka.lookup(s.ID); ok {
		role = "FLOATING_REFERENCE"
	} else if strings.HasPrefix(s.ID, "GEOSITE:") {
		role = "RUNTIME"
	}
	s.Count, s.Projection = n, f[6]
	return s, s.Status == role && s.Digest != "-" && hexID(s.Projection, 64)
}

func readIndex(file PublicFile) (*generation, string) {
	var size [8]byte
	if file.Size < 8 || file.Size > PublicIndexBytes || file.Reader == nil {
		return nil, "integrity"
	}
	if _, e := file.Reader.ReadAt(size[:], 0); e != nil || !hexID(string(size[:]), 8) {
		return nil, "integrity"
	}
	n, _ := strconv.ParseUint(string(size[:]), 16, 32)
	if n == 0 || n > indexDirectory || int64(n)+8 > file.Size {
		return nil, "integrity"
	}
	buf := make([]byte, n+8)
	if _, e := file.Reader.ReadAt(buf, 0); e != nil {
		return nil, "integrity"
	}
	prefix := sha256.New()
	prefix.Write(buf)
	if hex.EncodeToString(prefix.Sum(nil)) != file.Receipt {
		return nil, "integrity"
	}
	const bad = "invalid_index"
	head, body, _ := strings.Cut(string(buf[8:]), "\n")
	f := strings.SplitN(head, "\t", 6)
	if len(f) != 5 || f[0] != "HND2" || f[3] != PublicCatalog || !hexID(f[1], 64) || !hexID(f[2], 40) || f[4] != "-" && !hexID(f[4], 64) || buf[len(buf)-1] != '\n' {
		return nil, bad
	}
	g := &generation{file: file, prefix: prefix, version: f[1], revision: f[2], evidence: &IndexEvidence{Converter: f[4]}, bits: map[string]uint64{}, page: -1, data: make([]byte, indexPage)}
	off, total := int64(len(buf)), 0
	prev, last := "", ""
	for body != "" {
		var line string
		line, body, _ = strings.Cut(body, "\n")
		f = strings.SplitN(line, "\t", 8)
		if f[0] == "P" {
			if len(f) != 4 || len(g.blocks) >= 1024 || f[1] <= last || keyName(f[1]) == "" || !hexID(f[3], 64) {
				return nil, bad
			}
			length, ok := decimal(f[2], indexPage)
			if !ok || length == 0 {
				return nil, bad
			}
			g.blocks = append(g.blocks, indexBlock{f[1], f[3], off, length})
			last = f[1]
			off += int64(length)
			continue
		}
		s, ok := sourceInfo(f)
		if !ok || s.Status == "META" && g.evidence.Converter == "-" || last != "" || s.ID <= prev || len(g.evidence.Sources) >= 72 {
			return nil, bad
		}
		prev = s.ID
		g.evidence.Sources = append(g.evidence.Sources, s)
		if f[0] == "I" {
			continue
		}
		if len(g.order) >= 64 {
			return nil, bad
		}
		b := uint64(1) << len(g.order)
		g.bits[s.ID] = b
		if s.Count > 0 {
			g.allow |= b
			if s.Status == "META" {
				g.meta |= b
			}
		}
		g.order = append(g.order, s)
		total += s.Count
	}
	if total > indexTerms || off != file.Size || (total > 0) != (len(g.blocks) > 0) {
		return nil, bad
	}
	g.evidence.Pages = len(g.blocks)
	return g, ""
}

type predicate struct {
	key           string
	exact, suffix uint64
}

func mask(raw string) (uint64, bool) {
	v, e := strconv.ParseUint(raw, 16, 64)
	return v, e == nil && len(raw) <= 16 && len(raw) > 0 && (len(raw) == 1 || raw[0] != '0')
}

func (g *generation) block(i int) ([]byte, bool) {
	b := g.blocks[i]
	page := g.data[:b.size]
	if g.page != i {
		if _, err := g.file.Reader.ReadAt(page, b.offset); err != nil || platform.SHA256Hex(page) != b.digest || page[len(page)-1] != '\n' {
			return nil, false
		}
		g.page = i
		g.evidence.Read++
	}
	return page, true
}

// A page starts at its directory key. No row can trespass on the next
// page. Verify the whole selected page even on an early point hit.
func (g *generation) walk(i int, visit func(predicate) bool) bool {
	page, ok := g.block(i)
	if !ok {
		return false
	}
	body := string(page)
	prev := ""
	for body != "" {
		var line string
		line, body, _ = strings.Cut(body, "\n")
		key, tail, _ := strings.Cut(line, "\t")
		a, b, _ := strings.Cut(tail, "\t")
		exact, x := mask(a)
		suffix, y := mask(b)
		if !x || !y || exact|suffix == 0 || (exact|suffix)&^g.allow != 0 || key <= prev || prev == "" && key != g.blocks[i].first || keyName(key) == "" {
			return false
		}
		if strings.IndexByte(key, '.') == len(key)-1 && (exact != 0 || suffix&^g.meta != 0) {
			return false
		}
		if !visit(predicate{key, exact, suffix}) {
			return false
		}
		prev = key
	}
	return i+1 == len(g.blocks) || prev < g.blocks[i+1].first
}

// Binary search only the pages containing the host and its suffixes.
// No query data is written to the public projection or an access log.
func (g *generation) point(name string) bool {
	g.hits, g.suffixHits = 0, 0
	key := reverseKey(name) + "."
	last := -1
	for i, c := range key {
		if c != '.' {
			continue
		}
		prefix := key[:i+1]
		pos := sort.Search(len(g.blocks), func(j int) bool { return g.blocks[j].first > prefix }) - 1
		if pos == last {
			continue
		}
		last = pos
		if !g.walk(pos, func(r predicate) bool {
			if strings.HasPrefix(key, r.key) {
				g.hits |= r.suffix
				g.suffixHits |= r.suffix
			}
			if key == r.key {
				g.hits |= r.exact
			}
			return true
		}) {
			return false
		}
	}
	return true
}

// Full review checks per-source counts and normalized digests in addition
// to the page hashes. The stream has at most one decoded page per side.
type stream struct {
	g            *generation
	next         int
	rows, buffer []predicate
	counts       []int
	sums         []hash.Hash
	proof        hash.Hash
	rowBuf       []byte
}

func newStream(g *generation) *stream {
	s := &stream{g: g, counts: make([]int, len(g.order))}
	for range g.order {
		s.sums = append(s.sums, sha256.New())
	}
	return s
}

func (s *stream) advance() bool {
	g := s.g
	if s.next == len(g.blocks) {
		for i, src := range g.order {
			if s.counts[i] != src.Count || src.Count != 0 && hex.EncodeToString(s.sums[i].Sum(nil)) != src.Projection {
				return false
			}
		}
		g.evidence.Complete = true
		return true
	}
	i := s.next
	s.next++
	clear(s.buffer)
	s.rows = s.buffer[:0]
	ok := g.walk(i, func(r predicate) bool {
		for mask := r.exact | r.suffix; mask != 0; mask &= mask - 1 {
			k := bits.TrailingZeros64(mask)
			v := (r.exact>>k)&1 | ((r.suffix>>k)&1)<<1
			s.counts[k] += bits.OnesCount64(v)
			if s.counts[k] > g.order[k].Count {
				return false
			}
			s.rowBuf = append(s.rowBuf[:0], r.key...)
			s.rowBuf = append(s.rowBuf, '\t', byte('0'+v), '\n')
			s.sums[k].Write(s.rowBuf)
		}
		s.rows = append(s.rows, r)
		s.buffer = s.rows
		return true
	})
	if ok && s.proof != nil {
		s.proof.Write(g.data[:g.blocks[i].size])
	}
	return ok
}
