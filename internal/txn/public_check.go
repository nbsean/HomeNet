// SPDX-License-Identifier: GPL-3.0-or-later
package txn

import (
	"context"
	"maps"
	"os"
	"path/filepath"
	"runtime/debug"
	"strings"
	"time"

	"github.com/nbsean/HomeNet/internal/compiler"
	"github.com/nbsean/HomeNet/internal/intent"
	"github.com/nbsean/HomeNet/internal/platform"
	"github.com/nbsean/HomeNet/internal/runtime"
)

// CheckPublic runs while the local review owns the heavy slot. It neither
// writes a generation manifest nor touches the sync/apply precheck cache.
func (e *Engine) CheckPublic(md compiler.Mode, receipt string, report *compiler.PublicReport) bool {
	return e.CheckPublicBound(md, receipt, report, nil)
}

func (e *Engine) publicEnv(ctx context.Context, md compiler.Mode) ([]byte, compiler.Env, bool) {
	if e.DryRun || platform.Upgrading() || !isExecutable(e.Env.CoreBin) || e.Env.RuleDir != platform.JoinPath(e.Env.OpenClashDir, "rule_provider") || !e.waitPrecheckMemory(ctx) {
		return nil, compiler.Env{}, false
	}
	skel, err := compiler.LoadSkeleton(compiler.SkeletonPath())
	if err != nil {
		return nil, compiler.Env{}, false
	}
	registered, finish := e.registerCheck(ctx)
	defer finish()
	probeCtx, stop := watchPrecheck(registered, readPressure)
	env, err := runtime.CompileEnvProbe(probeCtx, e.runner(), runtime.SyncFeatureProbe(e.Env.CoreBin, true), md, e.Env.CoreBin, true, nil)
	failed := err != nil || probeCtx.Err() != nil
	stop()
	if failed {
		if detail := e.pressureMessage(probeCtx); detail != "" {
			e.Warn("内存余量不足，取消本次内核探测" + detail)
		}
		return nil, compiler.Env{}, false
	}
	return skel, env, true
}

// PublicInventory is read-only, using the exact same resolver as preflight.
func (e *Engine) PublicInventory(md compiler.Mode, receipt string, report *compiler.PublicReport) (map[string]string, string) {
	if report.DownloadPreview() {
		for _, v := range []*projectionView{e.sealed, e.fallback} {
			if v != nil && v.source.Index == receipt && report.MatchesProjection(&v.source) {
				doc, secrets := v.frozen.Document()
				if doc == md.IntentSHA256 && secrets == md.SecretsSHA256 && v.current(&v.source) {
					return maps.Clone(v.assets), v.source.Sum
				}
			}
		}
		if e.sealed != nil || e.fallback != nil {
			return nil, ""
		}
	}
	assets, sum, _ := e.TrialInventory(md, receipt, report, nil)
	return assets, sum
}

// TrialInventory adds an observational space check for local download
// trials only. The active transaction and its proof ledger are untouched.
func (e *Engine) TrialInventory(md compiler.Mode, receipt string, report *compiler.PublicReport, l *PublicLedger) (map[string]string, string, string) {
	ctx, cancel := context.WithTimeout(e.publicContext(), 45*time.Second)
	defer cancel()
	skel, env, ok := e.publicEnv(ctx, md)
	if !ok {
		return nil, "", "inputs_unavailable"
	}
	v := report.Inventory(md, skel, env, receipt)
	return e.checkInventory(ctx, v, l, receipt)
}

func (e *Engine) checkInventory(ctx context.Context, v compiler.PublicInputs, l *PublicLedger, receipt string) (map[string]string, string, string) {
	if v.Sum == "" || v.Reserve < 0 || v.Reserve > 8<<20 {
		return nil, "", "inventory_unavailable"
	}
	batch, why := e.projectionBudget(&v, l, receipt)
	if why != "" {
		return nil, "", why
	}
	if len(batch.Files) > 0 {
		if why = batch.Check(e.Env.OpenClashDir, e.etcDir(), os.TempDir()); why != "" {
			return nil, "", why
		}
	}
	if ctx.Err() != nil {
		return nil, "", "timeout"
	}
	return v.Assets, v.Sum, ""
}

// A file already present changes the allocation, never the approved inputs.
func (e *Engine) projectionBudget(v *compiler.PublicInputs, l *PublicLedger, receipt string) (platform.ProjectionBudget, string) {
	var batch platform.ProjectionBudget
	var sizes *[]int
	if len(v.Batch) > 0 {
		sizes = &batch.Scratch
	}
	if !planFilesLimit(e.Env.OpenClashDir, "", v.Assets, true, (16<<20)-v.Reserve, sizes) {
		return batch, "inputs_or_budget"
	}
	if sizes != nil {
		var scanned os.FileInfo
		if e.sealed != nil && e.sealed.source.Index == receipt && e.sealed.source.Proof == v.IndexSum {
			scanned = e.sealed.proof.info
		}
		proof, why := e.checkProof(l, receipt, v.IndexSum, v.IndexBytes, scanned)
		if why != "" {
			return batch, why
		}
		batch.Files = v.Batch
		batch.Proof = proof
		batch.Keep = e.Env.MinFreeMiB
		batch.Ledger = ledgerLimit
		batch.Intent = intent.MaxFileBytes
		batch.ProofDir = platform.JoinPath(e.etcDir(), proofDir)
		batch.YAML = v.YAMLBytes
	}
	return batch, ""
}

// CheckPublicBound optionally verifies that even the copied unowned
// dependencies and the compiled YAML match a prior read-only inventory.
func (e *Engine) CheckPublicBound(md compiler.Mode, receipt string, report *compiler.PublicReport, match func(map[string]string, string) bool) bool {
	return e.CheckForSwitch(md, receipt, report, match, false)
}

func (e *Engine) CheckForSwitch(md compiler.Mode, receipt string, report *compiler.PublicReport, match func(map[string]string, string) bool, prepare bool) bool {
	return e.checkForSwitch(md, md, receipt, report, match, prepare)
}

func (e *Engine) checkForSwitch(md, current compiler.Mode, receipt string, report *compiler.PublicReport, match func(map[string]string, string) bool, prepare bool) bool {
	ctx, cancel := context.WithTimeout(e.publicContext(), 45*time.Second)
	defer cancel()
	skel, env, ok := e.publicEnv(ctx, md)
	if !ok {
		return false
	}
	plan, err := report.Compile(md, skel, env, receipt)
	if err != nil {
		return false
	}
	tmp, err := e.newTempDir("homenet-public.", nil)
	if err != nil {
		return false
	}
	defer e.releaseTemp(tmp)
	cfg := platform.JoinPath(tmp, compiler.ConfigName)
	_, _, reserve := plan.Derived()
	if platform.WritePrivateFile(cfg, plan.YAML) != nil || !inventoryFiles(e.Env.OpenClashDir, tmp, plan.Assets, reserve) {
		e.Warn("候选文件缺失、内容不符或超出临时空间预算")
		return false
	}
	sum := platform.SHA256Hex(plan.YAML)
	if match != nil && !match(plan.Assets, sum) {
		return false
	}
	work := e.checkDerived(ctx, current, &plan, tmp, cfg, sum, plan.Assets, match, prepare)
	return work != nil && (!prepare || e.stagePublic(&plan, work, sum, report))
}

// Both ordinary corrections and sealed withdrawals must pass the private
// kernel check on the complete tree before publishing the exclusive cut.
func (e *Engine) checkDerived(ctx context.Context, current compiler.Mode, plan *compiler.PublicPreview, tmp, cfg, sum string, assets map[string]string, match func(map[string]string, string) bool, prepare bool) map[string]string {
	rel, sumCut, _ := plan.Derived()
	work := assets
	if rel != "" {
		f, err := os.OpenFile(platform.JoinPath(tmp, rel), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
		if err != nil {
			return nil
		}
		ok := plan.WriteDerived(f)
		if f.Close() != nil || !ok || ctx.Err() != nil {
			return nil
		}
		work = maps.Clone(assets)
		work[rel] = sumCut
	}
	if !e.checkWorkspace(ctx, current, cfg, tmp, sum, assets, work, match) {
		return nil
	}
	if !prepare {
		return work
	}
	if match == nil || rel != "" && !platform.InstallDerivedAt(e.Env.OpenClashDir, e.etcDir(), tmp, rel, sumCut, e.Env.MinFreeMiB) {
		return nil
	}
	return work
}

func (e *Engine) checkWorkspace(ctx context.Context, current compiler.Mode, cfg, tmp, expected string, assets, work map[string]string, match func(map[string]string, string) bool) bool {
	// The core must inspect the same relative tree as the final YAML.
	// Never link a mutable cache into the private workspace.
	debug.FreeOSMemory()
	if !planFiles(tmp, "", work, false) || !e.waitPrecheckMemory(ctx) || !e.executeCheck(ctx, cfg, tmp, true, true) {
		return false
	}
	sum, err := platform.RegularSHA256(cfg, maxSeedBytes)
	if err != nil || sum != expected || !planFiles(tmp, "", work, false) || !planFiles(e.Env.OpenClashDir, "", assets, false) {
		return false
	}
	if ctx.Err() != nil || platform.Upgrading() || !e.currentInputs(current) || match != nil && !match(assets, sum) {
		return false
	}
	return true
}

// Both phases must reserve space for the same derived provider. Empty
// destination means inventory only, with no scratch files or kernel test.
func inventoryFiles(root, tmp string, assets map[string]string, reserve int) bool {
	return reserve >= 0 && reserve <= 8<<20 && planFilesLimit(root, tmp, assets, true, (16<<20)-reserve, nil)
}

// Copy only the named inputs, with a shared upper bound across rules,
// subscriptions and auxiliary data. Uncontrolled local dependencies are
// pinned for this invocation only. This makes no claim about future updates.
func planFiles(root, tmp string, assets map[string]string, copyIn bool) bool {
	return planFilesLimit(root, tmp, assets, copyIn, 16<<20, nil)
}
func planFilesLimit(root, tmp string, assets map[string]string, copyIn bool, left int, sizes *[]int) bool {
	for rel, want := range assets {
		if !filepath.IsLocal(rel) || filepath.Clean(rel) != rel || strings.Contains(rel, "\\") {
			return false
		}
		dst := ""
		if copyIn && tmp != "" {
			dst = platform.JoinPath(tmp, rel)
			if err := os.MkdirAll(filepath.Dir(dst), 0700); err != nil {
				return false
			}
		}
		got, n := platform.AssetDigest(root, rel, dst, left)
		if got == "" || got != want && (!copyIn || want != "") {
			return false
		}
		assets[rel] = got
		if sizes != nil {
			*sizes = append(*sizes, n)
		}
		left -= n
	}
	return true
}
