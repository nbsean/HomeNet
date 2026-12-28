package txn

import (
	"context"

	"github.com/nbsean/HomeNet/internal/compiler"
	"github.com/nbsean/HomeNet/internal/platform"
	"github.com/nbsean/HomeNet/internal/runtime"
)

// ProbeEnv builds the runtime probe seams from the CLI env. inApply mirrors
// _HOMENET_IN_APPLY (process-internal, never from the environment).
func (e *Engine) ProbeEnv(inApply bool) runtime.ProbeEnv {
	p := runtime.ProbeEnv{
		Locate: runtime.LocateEnv{
			OpenClashDir:     e.Env.OpenClashDir,
			CoreBin:          e.Env.CoreBin,
			RuntimeActiveCfg: e.Env.RuntimeActiveCfg,
			RuntimeProcCmd:   e.Env.RuntimeProcCmd,
			ProcRoot:         e.Env.RuntimeProcRoot,
			ProbeServiceSet:  e.Env.ProbeServiceCmd != "",
		},
		Run:             e.Run,
		ProbeURL:        e.Env.ProbeURL,
		ProbeCurlBin:    e.Env.ProbeCurlBin,
		ProbeServiceCmd: e.Env.ProbeServiceCmd,
		NodeRetries:     e.Env.NodeProbeRetries,
		Attempts:        e.Env.ProbeAttempts,
		DatapathVerify:  e.Env.ProbeDatapathVerify,
		InApply:         inApply,
		NoSubs:          e.v4 != nil && len(e.v4Airports()) == 0,
		Log:             e.Log,
		Warn:            e.Warn,
		Sleep:           func(s int) { e.sleep(context.Background(), s) },
		Look:            e.Look,
		Attrib: func(chain []string, ps []any) {
			e.Attribution = map[string]any{"egress_chain": chain, "providers": ps, "restored_snapshot": e.tx.snapBase}
		},
	}
	if !inApply {
		p.AdoptFallback = e.probeFallback
	}
	return p
}

// The signed first adoption already owns the transaction lock. For a
// later explicit probe, only an active, unchanged ordinary registration
// can authorize a one-shot check, under its existing lock until completion.
func (e *Engine) probeFallback(ctx context.Context, id runtime.CoreIdentity, nodes map[string]int, check func(*compiler.FallbackProbe)) {
	if len(nodes) < 2 {
		return
	}
	if e.adopting {
		if e.v4VerifyPolicy(ctx, e.liveCfg(), id) {
			check(compiler.AdoptFallback(e.v4.mode.Intent.Doc, nodes))
		}
		return
	}
	lock, err := platform.TryExistingLock(e.backup(".homenet.lock"))
	if err != nil {
		return
	}
	defer lock.Close()
	ref := markerRef(e.backup("adopt-last"))
	if ref == "" || !e.activeAdoption(ref) || e.ledgerPending() || !e.ordinaryAllowed() {
		return
	}
	m, err := compiler.Applied(e.v4Staging())
	md := compiler.DetectMode(e.etcDir())
	if err != nil || m.PublicIndex != "" || !md.V4() || !m.MatchesInputs(&md) {
		return
	}
	plan := compiler.AdoptFallback(md.Intent.Doc, nodes)
	if plan == nil {
		return
	}
	pair := e.runtimeInputs(ctx, &PublicGeneration{Sum: m.ConfigSHA256}, md)
	if pair != nil && pair[1].path == id.Cfg {
		check(plan)
	}
}

// v4Airports is the `airports` list of the bound v4 intent (nil outside v4;
// empty in the B2 pure self-hosted mode).
func (e *Engine) v4Airports() []any {
	if e.v4 == nil {
		return nil
	}
	a, _ := e.v4.mode.Intent.Doc["airports"].([]any)
	return a
}

// probePhase ports the PROBING subshell (homenet:2670-2681): wait for
// readiness, probe_connectivity (fail → 11), verify_runtime_policy against
// the probe-locked identity (fail → 12). 11/12 never leave txn.
func (e *Engine) probePhase(ctx context.Context) int {
	p := e.ProbeEnv(true)
	if e.adopting {
		p.FinalFailures = &e.adoptProbe
		p.AdoptFallback = e.probeFallback
	}
	p.SubNodes = func(m map[string]int) { e.subNodes = m }
	cfg := e.liveCfg()
	p.WaitReady(ctx, cfg, e.Env.ApplySettleSecs, e.Env.ApplyReadyTimeout)
	var id runtime.CoreIdentity
	var ok bool
	if e.Probe == nil {
		id, ok = p.ProbeConnectivity(ctx, cfg)
	} else {
		id, ok = e.Probe(ctx, cfg)
	}
	if !ok || ctx.Err() != nil {
		return probeFailed
	}
	if e.Verify == nil {
		ok = e.v4VerifyPolicy(ctx, cfg, id)
	} else {
		ok = e.Verify(ctx, cfg, id)
	}
	if !ok {
		return policyFailed
	}
	return 0
}

// The caller owns the engine lock. No standalone probe lock and no
// authorization inferred from the current draft for the previous pair.
func (h *hotState) authorizeRelay(e *Engine) func(context.Context, runtime.CoreIdentity, map[string]int, func(*compiler.FallbackProbe)) {
	return func(ctx context.Context, id runtime.CoreIdentity, nodes map[string]int, check func(*compiler.FallbackProbe)) {
		ref := markerRef(e.backup("adopt-last"))
		if ref == "" || !e.activeAdoption(ref) || !e.ordinaryAllowed() || !e.previousIntact(h) {
			return
		}
		if h.candidate {
			v := e.v4
			if v.stage.same() && h.input.same() && e.currentInputs(v.mode) {
				check(compiler.AdoptFallback(v.mode.Intent.Doc, nodes))
			}
			return
		}
		plan := compiler.PreviousRelay(h.original.path, h.running, e.Env.OpenClashDir, e.uciGet(ctx, "openclash.config.auto_smart_switch") == "1", nodes)
		if plan != nil && e.previousIntact(h) {
			check(plan)
		}
	}
}
