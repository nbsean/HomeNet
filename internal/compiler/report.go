package compiler

import (
	"bytes"
	"encoding/json"
	"path/filepath"
	"sort"

	"github.com/nbsean/HomeNet/internal/platform"
	"github.com/nbsean/HomeNet/internal/policy"
)

// audit_v4 and render_report payloads. Both are read-only: no write, no
// child process. Findings carry {code, severity, path} only.

// Paths are the locations the read-only reports inspect.
type Paths struct {
	Etc, Staging, ConfigDir, Share, RunDir, OpenClashDir string
	Recovering                                           bool
}

// DefaultPaths resolves the production locations from the environment.
func DefaultPaths() Paths {
	env := platform.LoadCLIEnv()
	return Paths{Etc: platform.EtcDir(), Staging: StagingDir(env.StagingDir), ConfigDir: env.ConfigDir,
		Share: platform.ShareDir(), RunDir: platform.TaskRunDir(), OpenClashDir: env.OpenClashDir}
}

func (p Paths) skeleton() string { return filepath.Join(p.Share, "openclash", SkeletonName) }

func modeFindings(md Mode) []Finding {
	if md.Kind == ModeInvalid && len(md.Errors) == 0 {
		return []Finding{{"pair_unverified", sevFail, "intent"}}
	}
	out := []Finding{}
	for _, e := range md.Errors {
		out = append(out, Finding{Code: "intent_" + e.Code, Severity: sevFail, Path: e.Path})
	}
	return out
}

// GenerationState is derived from the same manifests as apply. A matching
// published file is not proof of the current in-memory controller state.
func GenerationState(p Paths, md Mode) (string, string, *Manifest) {
	state, stage := "unknown", "none"
	if m, e := Active(p.Staging); e == nil {
		stage = "stale"
		if _, err := VerifyStaged(p.Staging, m.GenerationID, md); err == nil {
			stage = "ready"
		}
	}
	if m, e := Applied(p.Staging); e == nil {
		return AppliedState(p, md, m), stage, &m
	}
	return state, stage, nil
}

// AppliedState checks the running generation without loading unrelated staged drafts.
func AppliedState(p Paths, md Mode, m Manifest) string {
	var state string
	digest, err := platform.RegularSHA256(ConfigPath(p.ConfigDir), policy.MaxRuntimePolicyBytes)
	switch {
	case err != nil:
		state = "unknown"
	case digest != m.ConfigSHA256:
		state = "drift"
	case !md.V4() || !m.MatchesInputs(&md):
		state = "pending"
	default:
		state = "applied"
	}
	return state
}

// Audit builds the audit_v4 body.
func Audit(p Paths) map[string]any {
	md := observedMode(p.Etc)
	body := map[string]any{"ok": true, "mode": md.Kind, "pass": false, "intent_drift": false, "generation_id": nil}
	var fs []Finding
	switch md.Kind {
	case ModeUnmanaged:
		fs = []Finding{{Code: "unmanaged", Severity: sevInfo, Path: "intent"}}
	case ModeInvalid:
		fs = modeFindings(md)
	default:
		fs = auditConfig(p, md, body)
		body["pass"] = !hasFail(fs)
	}
	if p.Recovering {
		// Applied is evidence of a past publish, not of a healthy undo.
		body["pass"], body["generation_id"], body["plan_mode"] = false, nil, "unknown"
		fs = appendFailure(fs, "recovery_pending", "tx")
	}
	body["findings"], body["summary"] = fs, summarize(fs)
	return body
}

// A passive dispatch hint only. A missing or mismatched registration never
// authorizes ordinary sync. Only the locked worker can prove either endpoint.
func (parsed *auditParse) planMode(p Paths, applied Manifest, err error) string {
	l, head := ReadPublicLedger(platform.JoinPath(p.Etc, "public-plan"))
	if head == "" {
		return "unknown"
	}
	if l.Claim == nil && applied.PublicIndex == "" {
		if err == nil || err == ErrNoStaging && p.emptyPair() {
			return "ordinary"
		}
	}
	if a, _ := l.Claim.Endpoint(applied); err == nil && a != nil {
		if a.Index != "" {
			if a.Seal != "" || applied.EditBinding != "" {
				parsed.ledger, parsed.etc, parsed.assets = &l, p.Etc, p.OpenClashDir
			}
			return "controlled"
		}
		return "uncontrolled"
	}
	return "unknown"
}

func auditConfig(p Paths, md Mode, body map[string]any) []Finding {
	fs := []Finding{}
	var parsed auditParse
	if asMap(md.Intent.Doc["general"])["smart_lightgbm"] == true {
		// Only a rendering hint. Read the current generation again next
		// to the deployed config, in case an apply finished during compile.
		if hint, err := Applied(p.Staging); err == nil {
			parsed.published = hint.ConfigSHA256
		}
	}
	skel, err := LoadSkeleton(p.skeleton())
	if err != nil {
		fs = appendFailure(fs, "skeleton_missing", "skeleton")
	} else if _, err := compileEnv(md, skel, auditEnv, &parsed); err != nil {
		fs = append(fs, compileFindings(err)...)
	}
	applied, aerr := Applied(p.Staging)
	body["plan_mode"] = parsed.planMode(p, applied, aerr)
	if aerr == nil {
		body["generation_id"] = applied.GenerationID
		body["intent_drift"] = !applied.MatchesInputs(&md)
	} else if aerr == ErrNoStaging && p.emptyPair() {
		fs = append(fs, Finding{"not_applied", sevInfo, "generation"})
	} else {
		fs = appendFailure(fs, "stale_generation", "generation")
	}
	return append(fs, liveFindings(ConfigPath(p.ConfigDir), applied, aerr == nil, md, parsed)...)
}

func compileFindings(err error) []Finding {
	if ce, ok := err.(*CompileError); ok {
		return ce.Findings
	}
	return []Finding{{"compile", sevFail, "config"}}
}

// liveFindings re-checks the deployed v4 config: digest drift against the
// applied generation and the I-1..I-4 invariants on what is on disk.
func liveFindings(path string, applied Manifest, hasApplied bool, md Mode, parsed auditParse) []Finding {
	b, err := platform.ReadRegularFile(path, policy.MaxRuntimePolicyBytes)
	if err != nil {
		if hasApplied {
			return []Finding{{"config_missing", sevFail, "config"}}
		}
		return nil
	}
	var out []Finding
	if hasApplied && sha256Hex(b) != applied.ConfigSHA256 {
		out = appendFailure(out, "config_drift", "config")
	}
	// Always read the live regular file and check the generation digest.
	// Even a one-byte difference requires an independent bounded parse.
	m := parsed.view
	if parsed.ledger != nil || m == nil || !bytes.Equal(b, parsed.text) {
		root, err := policy.ParseBoundedYAML(b, policy.MaxRuntimePolicyBytes, 0)
		if err != nil || root.Kind != policy.YMap {
			return appendFailure(out, "config_unparsable", "config")
		}
		// A declared file is not evidence. Only the committed endpoint
		// and its matching private files may explain the ordinary refusal.
		if hasApplied && len(out) == 0 && parsed.ledger != nil {
			invalid := []Finding{{"projection_invalid", sevFail, "config"}}
			if parsed.assets == "" || applied.SecretsSHA256 != md.SecretsSHA256 {
				return invalid
			}
			trial := parsed.ledger.auditDownloads(&applied, parsed.etc, parsed.assets, root)
			if len(trial) == 0 {
				return invalid
			}
			if _, ok := modelWithTrial(root, trial); !ok {
				return []Finding{{"config_unparsable", sevFail, "config"}}
			}
			// Full DNS and runtime checks require the locked read task.
			return []Finding{{"projection_unverified", sevFail, "config"}}
		}
		var ok bool
		if m, ok = modelFromYAML(root); !ok {
			return appendFailure(out, "config_unparsable", "config")
		}
	}
	p := newPlan(md.Intent.Doc)
	return append(out, checkModel(m, p.expectOf(), "live.")...)
}

func summarize(fs []Finding) map[string]any {
	var fail, warn, info int
	for _, f := range fs {
		switch f.Severity {
		case sevFail:
			fail++
		case sevWarn:
			warn++
		case sevInfo:
			info++
		}
	}
	return map[string]any{"fail": fail, "warn": warn, "info": info}
}

// Report builds the render_report body for the active generation, or for
// the generation bound to taskID when given. ok=false bodies carry a code.
func Report(p Paths, taskID string) map[string]any {
	md := observedMode(p.Etc)
	if md.Kind != ModeV4 {
		return map[string]any{"ok": false, "code": "E_VALIDATION", "mode": md.Kind, "findings": modeFindings(md)}
	}
	cur, err := applyCandidate(p.Staging)
	if err != nil {
		return map[string]any{"ok": false, "code": "E_NOT_FOUND"}
	}
	if taskID != "" {
		gen, ok := TaskGeneration(p.RunDir, taskID)
		if !ok {
			return map[string]any{"ok": false, "code": "E_NOT_FOUND"}
		}
		if gen != cur.GenerationID {
			return map[string]any{"ok": false, "code": "E_STALE", "detail_code": "stale_generation"}
		}
	}
	before, trusted := p.OrdinaryBase()
	fs := append([]Finding{}, cur.Findings...)
	if !trusted || !cur.MatchesInputs(&md) {
		fs = appendFailure(fs, "stale_generation", "generation")
	}
	body := map[string]any{
		"mode": ModeV4, "generation_id": cur.GenerationID, "intent_sha256": cur.IntentSHA256,
		"secrets_sha256": cur.SecretsSHA256, "compiler_version": cur.CompilerVersion,
		"diff": diffStats(before, cur.Stats), "findings": fs, "can_apply": !hasFail(fs),
	}
	b, _ := json.Marshal(body)
	body["report_sha256"] = sha256Hex(b)
	return body
}

func countDiff(before, after int) map[string]any {
	return map[string]any{"before": before, "after": after, "delta": after - before}
}

func diffStats(a, b Stats) map[string]any {
	added, removed, modified := []string{}, []string{}, []string{}
	for n, sig := range b.Groups {
		old, ok := a.Groups[n]
		switch {
		case !ok:
			added = append(added, n)
		case old != sig:
			modified = append(modified, n)
		}
	}
	for n := range a.Groups {
		if _, ok := b.Groups[n]; !ok {
			removed = append(removed, n)
		}
	}
	sort.Strings(added)
	sort.Strings(removed)
	sort.Strings(modified)
	rules := make([]map[string]any, 0, segCount)
	for s := uint8(1); s <= segCount; s++ {
		n := segNames[s]
		row := countDiff(a.Rules[n], b.Rules[n])
		row["segment"] = n
		rules = append(rules, row)
	}
	return map[string]any{
		"groups":  map[string]any{"added": added, "removed": removed, "modified": modified},
		"proxies": countDiff(a.Proxies, b.Proxies),
		"rules":   rules,
	}
}
