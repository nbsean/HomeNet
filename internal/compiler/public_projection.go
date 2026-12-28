// SPDX-License-Identifier: GPL-3.0-or-later
package compiler

import (
	"bufio"
	"encoding/json"
	"io"
	"maps"
	"os"
	"slices"

	"github.com/nbsean/HomeNet/internal/intent"
	"github.com/nbsean/HomeNet/internal/platform"
)

// The private layout alone supplies these descriptors. Inventory copies
// cannot change the layout. This grants no permission to stage or switch.
func (v *PublicPreview) ProjectionFiles() []platform.Projection { return slices.Clone(v.batch) }

// WriteProjections rechecks the authenticated directory, every page and both
// predicate masks once for the entire batch. Discard all output on failure.
func (v *PublicPreview) WriteProjections(dst []io.Writer) (int, bool) {
	if len(v.batch) < 1 || len(v.batch) > 3 || len(dst) != len(v.batch) || v.receipt != "" {
		return 0, false
	}
	return v.writeTexts(v.batch, dst)
}

// The single ad preflight and the guarded batch use distinct entry checks.
// Both authenticate one whole index and verify every emitted byte and term.
func (v *PublicPreview) writeTexts(files []platform.Projection, dst []io.Writer) (int, bool) {
	g, why := readIndex(v.index)
	if why != "" {
		return 0, false
	}
	var writers [3]*correctionWriter
	var buffers [3]*bufio.Writer
	for i, file := range files {
		if dst[i] == nil {
			return 0, false
		}
		buf := bufio.NewWriterSize(dst[i], 8192)
		buffers[i] = buf
		var w *correctionWriter
		if file.Source == "ads_domain" {
			w = batchCorrection(g, append([]PublicException{v.cut.PublicException}, v.cut.Additional...), buf)
		} else if downloadSource(file.Source) {
			w = &correctionWriter{}
			w.Source = file.Source
			w.start(g, buf)
		} else {
			return 0, false
		}
		writers[i] = w
	}
	if !streamCorrections(g, writers[:len(files)]) || !g.evidence.Complete {
		return 0, false
	}
	for i, file := range files {
		got := writers[i].result()
		if got.Form != "text" || got.Terms != file.Terms || got.Bytes != file.Bytes || got.Digest != file.Digest || buffers[i].Flush() != nil {
			return 0, false
		}
	}
	return g.evidence.Read, true
}

// LocalProjections binds a fresh layout to the reviewed document and receipt.
// Neither the private writer nor any new fields are available via the JSON API.
func (r *PublicReport) LocalProjections(md Mode, skeleton []byte, env Env, receipt string) (*FrozenProjections, error) {
	if !r.DownloadPreview() {
		return nil, ErrInvalidIntent
	}
	v, err := publicLayout(md, skeleton, env, receipt, r)
	if err != nil {
		return nil, err
	}
	if !hexID(r.indexSum, 64) {
		return nil, ErrInvalidIntent
	}
	f := &FrozenProjections{preview: v, savedFrom: r.savedFrom, inputs: v.inputs(r.indexSum), intent: md.IntentSHA256, secrets: md.SecretsSHA256, adjusted: r.guarded.Adjusted(), fix: r.guarded.Key(), effect: r.guarded.Scope}
	for _, s := range r.Evidence[1].Sources {
		if s.Active && s.Status == "META" {
			f.ids = append(f.ids, s.ID)
		}
	}
	slices.Sort(f.ids)
	return f, nil
}

// FrozenProjections binds file preparation to one layout. It has neither
// an approval nor a generation ID and cannot be decoded from a plan.
type FrozenProjections struct {
	// One immutable inventory per compilation. Return detached views to
	// callers that resolve missing hashes or replace the HTTP sources.
	preview                PublicPreview
	inputs                 PublicInputs
	adjusted               bool
	fix, effect, savedFrom string
	intent, secrets        string
	history                string
	ids                    []string
}

func (p *FrozenProjections) Inputs() PublicInputs {
	v := p.inputs
	v.Batch = slices.Clone(v.Batch)
	v.Assets = maps.Clone(v.Assets)
	return v
}

func (p *FrozenProjections) Document() (string, string) { return p.intent, p.secrets }

func (p *FrozenProjections) IndexBytes() int64 { return p.inputs.IndexBytes }

// Retained uses exactly the enabled batch, never the subset named by
// individual exceptions. HTTP inputs for non-projected sources stay live.
func (p *FrozenProjections) Retained() (PublicGeneration, map[string]string) {
	a := p.Generation()
	work := maps.Clone(p.inputs.Assets)
	for _, f := range p.inputs.Batch {
		if downloadSource(f.Source) {
			delete(work, cachePath(f.Source))
		}
		work[f.Rel] = f.Digest
	}
	return a, work
}

func (p *FrozenProjections) Generation() PublicGeneration {
	a := PublicGeneration{Files: slices.Clone(p.ids), Index: p.preview.index.Receipt, Proof: p.inputs.IndexSum, Sum: p.inputs.Sum, Modified: p.adjusted, Fix: p.fix, Effect: p.effect}
	for _, f := range p.inputs.Batch {
		if !downloadSource(f.Source) {
			a.Cut = f.Digest
		}
	}
	return a
}

func cachePath(id string) string { return "rule_provider/" + id + ".txt" }

// Select a replay in a two-sided inventory even if document and index
// are identical. The caller separately checks the live endpoint identity.
func (r *PublicReport) MatchesProjection(g *PublicGeneration) bool {
	return g != nil && r.DownloadPreview() && r.indexSum == g.Proof && r.guarded.Key() == g.Fix && r.guarded.Scope == g.Effect
}

// ReplacementCut exposes only the compiler-selected ad writer. The
// authenticated downloads remain the same files. No config or staging
// authority is present on this isolated writer.
func (p *FrozenProjections) ReplacementCut(a *PublicGeneration) *PublicPreview {
	v := &p.preview
	if v.rel == "" || v.cut.Digest == a.Cut || !a.checked() || p.savedFrom != a.verified || a.Proof != p.inputs.IndexSum || a.Index != p.Receipt() {
		return nil
	}
	return &PublicPreview{index: v.index, rel: v.rel, cut: v.cut}
}

func (p *FrozenProjections) ProjectionFiles() []platform.Projection {
	return p.preview.ProjectionFiles()
}
func (p *FrozenProjections) WriteProjections(root string, dst []io.Writer) (int, bool) {
	// Also detect a replacement with identical bytes during the stream.
	before := map[string]os.FileInfo{}
	for _, f := range p.preview.batch {
		if downloadSource(f.Source) {
			name := cachePath(f.Source)
			st, err := os.Lstat(platform.JoinPath(root, name))
			if err != nil || !st.Mode().IsRegular() {
				return 0, false
			}
			before[name] = st
		}
	}
	pages, ok := p.preview.WriteProjections(dst)
	if !ok {
		return 0, false
	}
	for name, st := range before {
		sum, _ := platform.AssetDigest(root, name, "", 8<<20)
		now, err := os.Lstat(platform.JoinPath(root, name))
		if err != nil || !platform.SameRevision(st, now) || sum == "" || sum != p.preview.Assets[name] {
			return 0, false
		}
	}
	return pages, true
}

// WriteConfig copies the bound renderer output into an isolated precheck.
func (p *FrozenProjections) WriteConfig(dst string) error {
	return platform.WritePrivateFile(dst, p.preview.YAML)
}

// RenewsProjection requires both the locally verified registration and the
// exact left input swept during this comparison. A receipt alone is not
// proof of a particular retained file or its active correction scope.
func (r *PublicReport) RenewsProjection(a *PublicGeneration) bool {
	return a != nil && a.Seal != "" && a.checked() && r.DownloadPreview() &&
		r.priorProof == a.Index+a.Fix+a.Effect+a.Proof+a.verified
}

// GrantScope separates an internal, sealed transition from ordinary
// approvals. The input basis already binds the rendered YAML and both
// indexes. Include the recipe and its witnessed extent independently.
func (p *FrozenProjections) GrantScope(basis string) string {
	if p == nil || !hexID(basis, 64) || p.fix == "" || p.effect == "" {
		return ""
	}
	raw, err := json.Marshal([]string{basis, p.inputs.Sum, p.inputs.IndexSum, p.fix, p.effect, p.intent, p.secrets})
	if err != nil {
		return ""
	}
	return sha256Hex(raw)
}

func (p *FrozenProjections) Receipt() string { return p.preview.index.Receipt }

// ValidGrant is a pure check, not a cached authorization. Both the store
// and the subsequent private stage must present their freshly read ledger.
func (p *FrozenProjections) ValidGrant(l *PublicLedger, basis string, r *PublicReport, prior *PublicGeneration) bool {
	if l == nil || l.Claim == nil || l.Grant == nil || p == nil || prior == nil || r == nil || !r.DownloadPreview() || r.Withdrawal != nil {
		return false
	}
	g := l.Grant
	if g.Sequence <= l.Revoked || g.Sequence > l.Sequence || g.Current != prior.Index || g.Current == g.Candidate || g.Candidate != p.Receipt() ||
		!hexID(g.Scope, 64) || !hexID(g.Fingerprint, 64) || g.Scope != p.GrantScope(basis) ||
		r.Permission != g.Permission || (r.Preserve != nil) != g.Reorder || r.ScopeChanged != g.ScopeChange ||
		p.fix != r.guarded.Key() || p.effect != r.guarded.Scope || p.inputs.IndexSum != r.indexSum {
		return false
	}
	if prior.Seal != "" {
		_, ok := l.Claim.Recipe(prior)
		return ok && r.RenewsProjection(prior)
	}
	active, _ := l.Claim.Endpoint(Manifest{GenerationID: prior.ID, ConfigSHA256: prior.Sum, PublicIndex: prior.Index})
	return active != nil && active.identity() == prior.identity() && !prior.Modified && prior.Fix == "" && r.priorProof == g.Current
}

// StageGrant is confined to a private transaction slot. A decoded report or
// an unapproved trial cannot go through the ordinary StageChecked contract.
func (p *FrozenProjections) StageGrant(dir, ledger, head, basis string, r *PublicReport, prior *PublicGeneration) (Manifest, error) {
	l, key := ReadPublicLedger(ledger)
	if key == "" || key != head || !p.ValidGrant(&l, basis, r, prior) {
		return Manifest{}, ErrStale
	}
	return p.stageReviewed(dir)
}

// Both operations require a fresh comparison with the authenticated endpoint.
// Only an exact subtraction can change the recipe on this proof. The caller
// confirms the remaining scope and the separate effects being restored.
func (p *FrozenProjections) StageSaved(dir string, r *PublicReport, a *PublicGeneration) (Manifest, error) {
	if a == nil || !a.checked() || p == nil || r == nil || !r.DownloadPreview() || !r.Replay || p.savedFrom != a.verified || r.savedFrom != a.verified ||
		p.Receipt() != a.Index || p.inputs.IndexSum != a.Proof || (p.fix != a.Fix) != (r.Withdrawal != nil) || p.effect != r.guarded.Scope ||
		r.indexSum != a.Proof || r.guarded.Key() != p.fix || r.priorProof != a.Index+a.Fix+a.Effect ||
		r.ScopeChanged != (a.Effect != p.effect) {
		return Manifest{}, ErrStale
	}
	return p.stageReviewed(dir)
}

// Reissue only the exact retained policy. The source digest and the
// verified replay bind the document before advancing its revision.
func (p *FrozenProjections) HistoryRevision(a *PublicGeneration, r *PublicReport, prior intent.Loaded, next intent.Loaded) *FrozenProjections {
	if p == nil || a == nil || !a.checked() || r == nil || !r.MatchesProjection(a) || !r.Replay ||
		prior.SHA256 != p.intent || r.fileBinding != r.binding(prior.Doc, a.Index) ||
		a.Sum != p.inputs.Sum || a.Proof != p.inputs.IndexSum || a.Index != p.Receipt() || p.fix != a.Fix || p.effect != a.Effect {
		return nil
	}
	raw, err := intent.Encode(prior.Doc, next.Revision)
	if err != nil || sha256Hex(raw) != next.SHA256 {
		return nil
	}
	v := *p
	v.intent, v.preview.validated.intentSHA256, v.history = next.SHA256, next.SHA256, a.verified
	return &v
}

func (p *FrozenProjections) StageHistory(dir string, r *PublicReport, a *PublicGeneration) (Manifest, error) {
	if a == nil || !a.checked() || p == nil || p.history != a.verified || r == nil || !r.Replay || !r.MatchesProjection(a) {
		return Manifest{}, ErrStale
	}
	return p.stageReviewed(dir)
}

func (p *FrozenProjections) stageReviewed(dir string) (Manifest, error) {
	v := p.preview
	v.receipt = p.Receipt()
	return v.StageChecked(dir, p.inputs.Sum)
}
