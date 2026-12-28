// SPDX-License-Identifier: GPL-3.0-or-later
package compiler

import (
	"bytes"
	"compress/gzip"
	"encoding/json"
	"io"
	"os"

	"github.com/nbsean/HomeNet/internal/platform"
)

// Keep the regular, small record directly readable. The same single-head
// transaction can hold three distinct long-domain recipes, grant and draft.
// Only exceptionally large records use gzip. Bound both storage and decode.
const maxLedgerJSON = 32 << 10

func (l *PublicLedger) Encode() []byte {
	b, err := json.Marshal(l)
	if err != nil || len(b) > maxLedgerJSON {
		return nil
	}
	if len(b) <= PublicLedgerLimit {
		return b
	}
	var dst bytes.Buffer
	w := gzip.NewWriter(&dst)
	if _, err = w.Write(b); err != nil || w.Close() != nil || dst.Len() > PublicLedgerLimit {
		return nil
	}
	return dst.Bytes()
}

// Separate from intent, applied manifests and rollback archives. One bounded
// head contains both slots, so cancelling a draft cannot restore a grant.
// The head name commits to the complete canonical bytes, including the
// nonce. Never pick a "latest valid" file or recover a grant by fallback.
const PublicLedgerLimit = 16 << 10

type PublicProposal struct {
	Current     string         `json:"current_index"`
	Candidate   string         `json:"candidate_index"`
	Options     map[string]any `json:"proposal"`
	Fingerprint string         `json:"fingerprint"`
	Sequence    uint64         `json:"sequence"`
	Scope       string         `json:"scope_hash,omitempty"`
	Permission  bool           `json:"permission,omitempty"`
	Reorder     bool           `json:"order_permission,omitempty"`
	ScopeChange bool           `json:"accept_scope_change,omitempty"`
	Replaces    uint64         `json:"replaces,omitempty"`
}

type PublicLedger struct {
	History  string            `json:"history,omitempty"`
	Owned    map[string]string `json:"owned_proofs,omitempty"`
	Claim    *PublicClaim      `json:"claim,omitempty"`
	Sequence uint64            `json:"sequence"`
	Nonce    string            `json:"nonce"`
	Draft    *PublicProposal   `json:"draft,omitempty"`
	Grant    *PublicProposal   `json:"grant,omitempty"`
	Revoked  uint64            `json:"revoked,omitempty"`
	Last     string            `json:"last"`
}

func ReadPublicLedger(dir string) (PublicLedger, string) {
	var l PublicLedger
	info, err := os.Lstat(dir)
	if os.IsNotExist(err) {
		return l, "empty"
	}
	if err != nil || !platform.PrivateCacheDirectory(info) {
		return l, ""
	}
	f, err := os.Open(dir)
	if err != nil {
		return l, ""
	}
	defer f.Close()
	names, err := f.Readdirnames(2)
	if err != nil || len(names) != 1 || len(names[0]) != 64 {
		return l, ""
	}
	path := platform.JoinPath(dir, names[0])
	b, err := platform.ReadRegularFile(path, PublicLedgerLimit)
	if err != nil || platform.SHA256Hex(b) != names[0] || !platform.MatchesPrivateFile(path, b) {
		return l, ""
	}
	if len(b) > 0 && b[0] == 0x1f {
		src := bytes.NewReader(b)
		z, e := gzip.NewReader(src)
		if e != nil {
			return l, ""
		}
		z.Multistream(false)
		raw, err := io.ReadAll(io.LimitReader(z, maxLedgerJSON+1))
		if z.Close() != nil || err != nil || src.Len() != 0 || len(raw) <= PublicLedgerLimit || len(raw) > maxLedgerJSON {
			return l, ""
		}
		b = raw
	}
	if json.Unmarshal(b, &l) != nil {
		return l, ""
	}
	canon, err := json.Marshal(l)
	if err != nil || !bytes.Equal(b, canon) || l.Sequence == 0 || len(l.Nonce) != 32 {
		return l, ""
	}
	return l, names[0]
}
