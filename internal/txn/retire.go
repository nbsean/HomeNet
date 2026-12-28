// SPDX-License-Identifier: GPL-3.0-or-later

package txn

import (
	"context"
	"os"

	"github.com/nbsean/HomeNet/internal/compiler"
	"github.com/nbsean/HomeNet/internal/platform"
	"github.com/nbsean/HomeNet/internal/runtime"
)

// An ordinary first publish can leave a rendered copy outside the snapshot.
// Identify it before stopping OC. Never require a healthy outgoing copy in
// order to restore the target, and never use its name alone to remove it.
type departure struct {
	source, record, running, active txFile
}

func (e *Engine) departing(ctx context.Context, d *departure) {
	dir := e.v4Staging()
	source := pinFile(e.liveCfg())
	reg := pinFile(platform.JoinPath(dir, "applied.json"))
	m, err := compiler.SnapshotRecord(reg.path)
	applied := err == nil
	if err == compiler.ErrNoStaging {
		// First publish failed before commit. Only the generation named
		// by this transaction can stand in for a registered source.
		gen, _ := platform.TransactionState(e.backup("tx-state.json"))["generation_id"].(string)
		m, err = compiler.Active(dir)
		if m.GenerationID != gen {
			return
		}
	}
	if err != nil || m.PublicIndex != "" || !platform.PrivateDigestMatches(source.path, m.ConfigSHA256, 4<<20) {
		return
	}
	if applied && reg.same() && platform.PrivateRuleFile(reg.info) {
		d.record, d.source = reg, source
	}
	run := pinFile(compiler.ConfigPath(e.Env.OpenClashDir))
	if run.path == source.path || !run.same() {
		return
	}
	if !run.matches(m.ConfigSHA256) {
		// OC may have rewritten the copy at startup. Require the same
		// provider, group, rule, DNS and endpoint checks as a live probe.
		md := compiler.DetectMode(e.etcDir())
		if !md.V4() || !m.MatchesInputs(&md) {
			return
		}
		v := runtime.PolicyEnv{Probe: e.ProbeEnv(true), RuntimeCoreSmart: e.Env.RuntimeCoreSmart}
		if compiler.FailCodes(compiler.VerifyRuntime(source.path, run.path, md, v.SmartAllowed(ctx), e.Env.OpenClashDir)) != "" {
			return
		}
	}
	if source.same() && run.same() {
		d.running = run
	}
}

func (d *departure) retireCopy() {
	if d.running.same() {
		_ = os.Remove(d.running.path)
	}
}

// The transaction and intent locks are held. A staged but unpublished
// adoption can be discarded without touching any other intent's stage.
func (e *Engine) retireGeneration(d *departure) {
	if d.record.same() && d.source.same() {
		d.retireCopy()
		if os.Remove(d.source.path) == nil && d.record.same() {
			_ = compiler.ForgetApplied(e.v4Staging())
		}
	}
	dir := e.v4Staging()
	if m, err := compiler.Active(dir); err == nil && m.PublicIndex == "" && (m.GenerationID == e.GenerationOut || d.active.same()) {
		if _, err := compiler.VerifyStaged(dir, m.GenerationID, compiler.DetectMode(e.etcDir())); err == nil {
			compiler.Discard(dir, &m)
		}
	}
	if !e.generationPaths().CanInitialize() {
		e.Warn("仍有无法核实或清理的同名文件，请先核对并单独留存，再重新接管")
	}
}
