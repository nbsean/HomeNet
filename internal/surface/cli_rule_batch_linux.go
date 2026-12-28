// SPDX-License-Identifier: GPL-3.0-or-later
//go:build linux

package surface

import (
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"io"
	"maps"
	"os"
	"slices"
	"strings"

	"github.com/nbsean/HomeNet/internal/compiler"
	"github.com/nbsean/HomeNet/internal/platform"
)

func ruleSources() []string { return strings.Fields(compiler.PublicMetaDomains) }

type ruleBatch struct {
	ID    string
	Files []rulePart
	Bytes int64
}
type rulePart struct {
	Name, Sum string
	Size      int64
}

func ruleReadSlot(etc, file, id string) map[string]string {
	f, info, err := platform.OpenRegularRead(platform.JoinPath(etc, file), compiler.PublicIndexBytes)
	if err != nil {
		return nil
	}
	defer f.Close()
	if info.Mode()&0022 != 0 {
		return nil
	}
	files := compiler.RuleInputs(compiler.PublicFile{Reader: f, Size: info.Size(), Receipt: id})
	after, err := os.Lstat(f.Name())
	if err != nil || !platform.SameRevision(info, after) {
		return nil
	}
	// Both reviewed slots must carry the full baseline. A local receipt
	// may additionally pin a subset of the supported private selection.
	base := ruleSources()
	for _, name := range base {
		if files[name] == "" {
			return nil
		}
	}
	count := len(base)
	for _, name := range strings.Fields(compiler.PublicOptionalDomains) {
		if files[name] != "" {
			count++
		}
	}
	if count != len(files) {
		return nil
	}
	return files
}

// Neither paths nor option flags are selected by the transport. The order
// and expected filenames are local facts. Reclamation consumes a complete
// verification pass; staging reads the stream again with exclusive creates.
func ruleInput(etc string, in io.Reader) (ruleBatch, []string, bool) {
	var b ruleBatch
	raw, st, err := platform.ReadRegularFileInfo(platform.JoinPath(etc, "public-review.lock"), 130)
	if err != nil || st.Mode()&0022 != 0 || len(raw) != 130 || raw[64] != '\n' || raw[129] != '\n' {
		return b, nil, false
	}
	both := []string{string(raw[:64]), string(raw[65:129])}
	var h [68]byte
	if _, err = io.ReadFull(in, h[:]); err != nil || string(h[:4]) != "HNR1" {
		return b, nil, false
	}
	b.ID = string(h[4:])
	var spec map[string]string
	for i, name := range []string{"public-current.rules", compiler.PublicCandidateFile} {
		items := ruleReadSlot(etc, name, both[i])
		if items == nil {
			return b, nil, false
		}
		if b.ID == both[i] {
			spec = items
		}
	}
	if len(spec) == 0 || len(spec) > 127 {
		return b, nil, false
	}
	for _, id := range slices.Sorted(maps.Keys(spec)) {
		sum := spec[id]
		var size [4]byte
		if _, err = io.ReadFull(in, size[:]); err != nil || len(sum) != 64 {
			return b, nil, false
		}
		n := int64(binary.BigEndian.Uint32(size[:]))
		if n == 0 || n > 8<<20 {
			return b, nil, false
		}
		b.Bytes += n
		b.Files = append(b.Files, rulePart{id + "-" + sum + ".mrs", sum, n})
	}
	return b, both, b.Bytes <= 16<<20
}

func (b ruleBatch) receive(in io.Reader, dir string, created map[string]os.FileInfo) bool {
	for _, p := range b.Files {
		hash := sha256.New()
		var dst io.Writer = hash
		var out *os.File
		var err error
		if dir != "" {
			out, err = os.OpenFile(platform.JoinPath(dir, p.Name), os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
			if err != nil {
				return false
			}
			dst = io.MultiWriter(out, hash)
		}
		n, err := io.CopyN(dst, in, p.Size)
		ok := err == nil && n == p.Size && hex.EncodeToString(hash.Sum(nil)) == p.Sum
		if out != nil {
			ok = ok && out.Sync() == nil
			if fi, err := out.Stat(); err == nil {
				created[p.Name] = fi
			} else {
				ok = false
			}
			if out.Close() != nil {
				return false
			}
		}
		if !ok {
			return false
		}
	}
	var tail [1]byte
	n, err := in.Read(tail[:])
	return n == 0 && err == io.EOF
}

// A slow transport must not retire anything on a stale pair of review slots.
func slotRevision(etc string) string {
	var keys []any
	for _, file := range []string{"public-review.lock", "public-current.rules", compiler.PublicCandidateFile} {
		fi, err := os.Lstat(platform.JoinPath(etc, file))
		if err != nil || !fi.Mode().IsRegular() || fi.Mode()&0022 != 0 {
			return ""
		}
		keys = append(keys, platform.RevisionKey(fi))
	}
	return ruleKey(keys)
}
