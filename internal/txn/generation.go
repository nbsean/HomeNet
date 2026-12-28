package txn

import (
	"os"

	"github.com/nbsean/HomeNet/internal/compiler"
	"github.com/nbsean/HomeNet/internal/platform"
	"github.com/nbsean/HomeNet/internal/policy"
)

// A digest binds the reviewed input. Identity and change time also catch a
// rewrite during verification, even if the old bytes were put back.
type txFile struct {
	path string
	info os.FileInfo
}

func pinFile(path string) txFile {
	info, _ := os.Lstat(path)
	return txFile{path, info}
}

func (f txFile) same() bool {
	st, err := os.Lstat(f.path)
	return err == nil && f.info != nil && st.Mode().IsRegular() && platform.SameRevision(f.info, st)
}

func (f txFile) matches(digest string) bool {
	sum, err := platform.RegularSHA256(f.path, policy.MaxRuntimePolicyBytes)
	return err == nil && sum == digest && f.same()
}

// Cold starts compare against the promoted source; reloads compare the
// controller input against the stage, before promoting either file.
func (e *Engine) verifyPair(source, run txFile, smart bool) bool {
	v := e.v4
	if source.matches(v.staged.Manifest.ConfigSHA256) && run.same() {
		var codes string
		if p := e.public; p != nil && p.projection != nil {
			if !p.projection.VerifyCopies(source.path, run.path, v.mode, smart) {
				codes = "projection"
			}
		} else {
			codes = compiler.FailCodes(compiler.VerifyRuntime(source.path, run.path, v.mode, smart, e.Env.OpenClashDir))
		}
		if codes != "" {
			e.Warn("RUNTIME_POLICY_DRIFT: 运行配置偏离发布产物（字段: " + codes + "）")
			return false
		}
		if source.same() && run.same() {
			v.running = run
			return true
		}
	}
	e.Warn("RUNTIME_POLICY_DRIFT: 核对期间配置已变化或无法读取")
	return false
}

// Only the injected probe seam can skip the runtime policy comparison.
func (v *v4State) published() bool {
	return v.source.same() && (v.running.path == "" || v.running.same())
}

func (e *Engine) commitReady() bool {
	if e.commitHook != nil {
		e.commitHook()
	}
	v := e.v4
	if !e.checkClaim() || !v.stage.same() || !v.source.matches(v.staged.Manifest.ConfigSHA256) || !v.published() {
		return false
	}
	// Bind the edit-only receipt after validating the live pair and claim.
	// Snapshot metadata carries the same receipt on a verified rollback.
	if p := e.public; p != nil && p.projection != nil {
		m := &v.staged.Manifest
		m.EditBinding, _ = p.claim.Next.EditBinding(m, e.Env, e.etcDir())
		if m.EditBinding == "" {
			return false
		}
	}
	if p := e.public; p != nil && p.history != nil {
		h := p.history
		if !h.publish(e) {
			return false
		}
	}
	return e.currentInputs(v.mode)
}

func stableInputs(pins []txFile) bool {
	for _, f := range pins {
		if !f.same() {
			return false
		}
	}
	return true
}

// Keep document and asset pins in capture order, including repeats.
func appendPins(dst []txFile, files ...txFile) []txFile {
	return append(dst, files...)
}

func appendPin(dst []txFile, file txFile) []txFile {
	return append(dst, file)
}
