// SPDX-License-Identifier: GPL-3.0-or-later
package compiler

import (
	"encoding/json"
	"os"

	"github.com/nbsean/HomeNet/internal/platform"
)

const ProofDir = "public-proofs"

// ProofTicket binds the private proof to one retained file revision.
func ProofTicket(index string, fi os.FileInfo) string {
	b, _ := json.Marshal(platform.RevisionKey(fi))
	return index + platform.SHA256Hex(b)
}

func (a *PublicGeneration) ProofName() string { return platform.JoinPath(ProofDir, a.Proof) }

// Retain one authoritative transition, not a second store of access rights.
// The sealed manifests determine which endpoint actually survived a restart.
type PublicGeneration struct {
	// The sealed inventory is reconstructed from this endpoint's own
	// receipt. Never treat its raw MRS subset as a complete inventory.
	Seal     string `json:"seal,omitempty"`
	verified string
	Origin   string   `json:"original_generation_id,omitempty"`
	Proof    string   `json:"proof,omitempty"`
	ID       string   `json:"id"`
	Sum      string   `json:"sum"`
	Index    string   `json:"index"`
	Modified bool     `json:"modified,omitempty"`
	Files    []string `json:"files,omitempty"`
	Cut      string   `json:"cut,omitempty"`
	Fix      string   `json:"fix,omitempty"`
	Effect   string   `json:"effect,omitempty"`
}

type PublicPoint struct {
	Barrier  bool             `json:"withdrawal,omitempty"`
	Before   PublicGeneration `json:"before"`
	Snapshot string           `json:"snapshot"`
	Archive  string           `json:"archive"`
}
type PublicClaim struct {
	PublicPoint
	Next    PublicGeneration         `json:"next"`
	Last    *PublicPoint             `json:"last,omitempty"`
	Grant   uint64                   `json:"grant"`
	Scope   string                   `json:"scope"`
	Recipes map[string]*PublicRecipe `json:"recipes,omitempty"`
}

func (a *PublicGeneration) Matches(m *Manifest) bool {
	return a.ID == m.GenerationID && a.Sum == m.ConfigSHA256 && a.Index == m.PublicIndex
}

func (c *PublicClaim) Recipe(a *PublicGeneration) (*PublicRecipe, bool) {
	// A raw endpoint can still have a digest of the exact overlaps
	// acknowledged by withdrawal. That proof is not an active correction.
	if a == nil || c == nil {
		return nil, false
	}
	if !a.Modified && a.Fix == "" {
		if a.Seal != "" {
			return nil, false
		}
		return nil, a.Effect == "" && a.Cut == ""
	}
	r := c.Recipes[a.Fix]
	if r.downloads() {
		if !a.checked() || !(c.Next.identity() == a.verified || c.Before.identity() == a.verified || c.Last != nil && c.Last.Before.identity() == a.verified) {
			return nil, false
		}
	}
	return a.recipe(r)
}

// Include the complete identity, not just the recipe key shared by
// different attempts. This short-lived witness is never serialized.
func (a *PublicGeneration) identity() string {
	b, _ := json.Marshal(a)
	return sha256Hex(b)
}

func (a *PublicGeneration) checked() bool {
	return a.verified != "" && a.identity() == a.verified
}

func (a *PublicGeneration) recipe(r *PublicRecipe) (*PublicRecipe, bool) {
	if r == nil || r.Adjusted() != a.Modified || !a.Modified && (!hexID(r.Overlap, 64) || a.Cut != "") || r.Receipt != a.Index || r.Key() != a.Fix || len(a.Effect) != 64 || r.downloads() != (a.Seal != "") {
		return nil, false
	}
	out := r.snapshot()
	out.Scope = a.Effect
	if r.downloads() {
		if !hexID(a.Effect, 64) || !hexID(out.DownloadOwners, 64) || len(out.Cuts) > PublicMaxExceptions {
			return nil, false
		}
		out.registered = a.Fix + a.Effect
		out.endpoint = a.verified
	}
	return out, true
}

func (c *PublicClaim) Remember(r *PublicRecipe) {
	if r == nil || r.registered != "" && !r.registeredKeeps() {
		return
	}
	if c.Recipes == nil {
		c.Recipes = map[string]*PublicRecipe{}
	}
	c.Recipes[r.Key()] = r.snapshot()
}

// Endpoint selects the record by the registered manifest, never by the
// latest draft or newest claim. Callers must also verify the backing files.
func (c *PublicClaim) Endpoint(m Manifest) (*PublicGeneration, string) {
	if c == nil {
		if m.PublicIndex != "" {
			return nil, "unknown"
		}
		return &PublicGeneration{ID: m.GenerationID, Sum: m.ConfigSHA256}, "unverified_http"
	}
	var a *PublicGeneration
	var state string
	switch {
	case c.Next.Matches(&m):
		a, state = &c.Next, "registered"
	case c.Before.Matches(&m):
		a, state = &c.Before, "previous"
	case c.Last != nil && c.Last.Before.Matches(&m):
		a, state = &c.Last.Before, "rolled_back"
	default:
		return nil, "unknown"
	}
	return a, state
}
