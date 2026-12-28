// SPDX-License-Identifier: GPL-3.0-or-later
//go:build linux

package txn

import (
	"encoding/json"
	"io"
	"os"
	"strings"

	"github.com/nbsean/HomeNet/internal/compiler"
	"github.com/nbsean/HomeNet/internal/platform"
)

// A private dependency record, not a ledger entry, grant or activation.
// The bounded active list comes from the compiler, not the exception list.
type ProjectionRecord struct {
	Generation PublicGeneration
	Seal       string
	prepared   *string
}

// The owner callback runs under the provider lock. It validates all original
// MRS and stamped text files. Pin the exact required subset too: removing
// both a text and its ticket can leave an otherwise valid, smaller tree.
func (e *Engine) projectionSeal(a *PublicGeneration, files []platform.Projection, work map[string]string, ticket string) string {
	if len(ticket) != 64 || len(files) == 0 {
		return ""
	}
	state := platform.JoinPath(e.etcDir(), "public-rule-tickets")
	ids := make(map[string]any)
	stamp := func(path string) bool {
		st, err := os.Lstat(path)
		if err != nil || !platform.PrivateRuleFile(st) {
			return false
		}
		ids[path] = platform.RevisionKey(st)
		return true
	}
	if !stamp(platform.JoinPath(state, a.Index)) {
		return ""
	}
	for _, p := range files {
		key := platform.ProjectionKey(p.Source, p.Digest)
		if key == "" || !stamp(platform.JoinPath(state, a.Index+"."+key)) {
			return ""
		}
	}
	for rel := range work {
		if strings.HasPrefix(rel, "rule_provider/hn5-") {
			if !stamp(platform.JoinPath(e.Env.OpenClashDir, rel)) {
				return ""
			}
		}
	}
	data, err := json.Marshal([]any{a, files, work, ticket, ids})
	if err != nil {
		return ""
	}
	return platform.SHA256Hex(data)
}

// This hook runs once, after the last HND2 page but before Store can
// publish the first leaf. Pure reuse must pass it as well.
type checkedProjections struct {
	*compiler.FrozenProjections
	after func() bool
}

func (v checkedProjections) WriteProjections(root string, dst []io.Writer) (int, bool) {
	pages, ok := v.FrozenProjections.WriteProjections(root, dst)
	return pages, ok && v.after()
}

func dynamicInputs(work map[string]string) map[string]string {
	live := map[string]string{}
	for rel, sum := range work {
		if !strings.HasPrefix(rel, "rule_provider/hn5-") {
			live[rel] = sum
		}
	}
	return live
}

// Pin input revisions before reading content. The original cache digests
// are meaningful only within this candidate check, not across generations.
func pinInputs(root string, assets map[string]string) []txFile {
	pins := make([]txFile, 0, len(assets))
	for rel := range assets {
		pins = appendPin(pins, pinFile(platform.JoinPath(root, rel)))
	}
	return pins
}

// Private preparation only. The caller must already hold the configuration,
// transaction and heavy locks. Store takes the one provider lock around all
// capacity, ownership, generation and readback checks. Nothing is staged.
func (e *Engine) StoreProjections(p *compiler.FrozenProjections, l *PublicLedger, match func(map[string]string, string) bool, owner func(root, etc, id string) string) (*ProjectionRecord, string) {
	if p == nil || match == nil || owner == nil || l == nil || e.DryRun || e.Env.RuleDir != platform.JoinPath(e.Env.OpenClashDir, "rule_provider") {
		return nil, "inputs_unavailable"
	}
	a, work := p.Retained()
	v := p.Inputs()
	root, etc := e.Env.OpenClashDir, e.etcDir()
	pins := pinInputs(root, v.Assets)
	proof := platform.JoinPath(etc, a.ProofName())
	ownership, owned := l.Owned[a.Proof]
	if owned {
		pins = appendPin(pins, pinFile(proof))
	}
	batch, why := e.projectionBudget(&v, l, a.Index)
	if why != "" {
		return nil, why
	}
	for rel, sum := range work {
		if sum == "" {
			work[rel] = v.Assets[rel]
		}
	}
	valid := func() bool {
		if !owned {
			if _, err := os.Lstat(proof); !os.IsNotExist(err) {
				return false
			}
		}
		return l.Owned[a.Proof] == ownership && !e.ledgerPending() && !platform.PairPending(etc) &&
			!platform.Upgrading() && e.publicContext().Err() == nil && stableInputs(pins)
	}
	if !valid() || !match(v.Assets, v.Sum) {
		return nil, "inputs_changed"
	}
	rec := ProjectionRecord{Generation: a}
	// The compiler rechecks the projected HTTP sources. Digest every
	// remaining dynamic rule, proxy and runtime input once after streaming,
	// against the filled-in first pass (including initially unknown hashes).
	checked := checkedProjections{p, func() bool {
		return planFiles(root, "", dynamicInputs(work), false) && valid() && match(v.Assets, v.Sum)
	}}
	why = batch.Store(root, etc, os.TempDir(), checked, func(id string) string {
		if id != a.Index || !valid() {
			return ""
		}
		key := owner(root, etc, id)
		// Earlier callbacks may see a missing file. Only the last callback
		// can attest the complete set, after new files have been read back.
		rec.Seal = e.projectionSeal(&a, batch.Files, work, key)
		return key
	})
	if why != "" {
		return nil, why
	}
	if rec.Seal == "" || !valid() || !match(v.Assets, v.Sum) {
		return nil, "inputs_changed"
	}
	return rec.prepare(p), ""
}

// Rebuild p from authenticated replay. Require the retained HND2's complete
// byte hash and inode ticket. A new HTTP cache can neither repair nor
// invalidate an already sealed download. Remaining dynamic inputs still
// require their original bytes.
func (e *Engine) CheckProjections(p *compiler.FrozenProjections, l *PublicLedger, rec *ProjectionRecord, owner func(root, etc, id string) string) bool {
	if p == nil || rec == nil || rec.Seal == "" {
		return false
	}
	a, work := p.Retained()
	return sameProjection(&a, &rec.Generation) && e.checkProjectionFiles(p, l, &a, work, owner, nil, nil) == rec.Seal
}

// scanned is set only after replay verified all bytes through the same
// descriptor. Other callers must re-read the retained index.
func (e *Engine) checkProjectionFiles(p *compiler.FrozenProjections, l *PublicLedger, a *PublicGeneration, work map[string]string, owner func(root, etc, id string) string, scanned os.FileInfo, held *os.File) string {
	if owner == nil || e.Env.RuleDir != platform.JoinPath(e.Env.OpenClashDir, "rule_provider") {
		return ""
	}
	root, etc := e.Env.OpenClashDir, e.etcDir()
	if held == nil {
		dir, why := platform.LockProviders(root)
		if why != "" {
			return ""
		}
		defer dir.Close()
	} else {
		// Maintenance owns this open description until retirement finishes.
		// Reaffirm the flock on it, never compete with it via a new open.
		st, err := held.Stat()
		at, lookup := os.Lstat(e.Env.RuleDir)
		if err != nil || lookup != nil || !os.SameFile(st, at) || !platform.LockRuleDirectory(held) {
			return ""
		}
	}
	pins := pinInputs(root, work)
	pins = appendPin(pins, pinFile(platform.JoinPath(etc, a.ProofName())))
	if n, why := e.checkProof(l, a.Index, a.Proof, p.IndexBytes(), scanned); why != "" || n != 0 {
		return ""
	}
	dynamic := dynamicInputs(work)
	if !planFiles(root, "", dynamic, true) {
		return ""
	}
	for rel, sum := range dynamic {
		work[rel] = sum
	}
	key := owner(root, etc, a.Index)
	seal := e.projectionSeal(a, p.ProjectionFiles(), work, key)
	if !stableInputs(pins) {
		return ""
	}
	return seal
}

// CheckProjectionRuntime is an offline check of both files and both policy
// copies, not a health probe. The normal verifier remains closed to trials.
func (e *Engine) CheckProjectionRuntime(p *compiler.FrozenProjections, l *PublicLedger, rec *ProjectionRecord, owner func(root, etc, id string) string, md compiler.Mode, smart bool) bool {
	if e.Env.ConfigDir == "" || e.Env.RuntimeActiveCfg == "" {
		return false
	}
	source, live := pinFile(e.v4Target()), pinFile(e.Env.RuntimeActiveCfg)
	return source.same() && live.same() && e.CheckProjections(p, l, rec, owner) &&
		p.VerifyCopies(source.path, live.path, md, smart) && source.same() && live.same()
}
