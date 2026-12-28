package surface

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"os"
	"strings"
	"time"

	"github.com/nbsean/HomeNet/internal/compiler"
	"github.com/nbsean/HomeNet/internal/intent"
	"github.com/nbsean/HomeNet/internal/platform"
	"github.com/nbsean/HomeNet/internal/policy"
	"github.com/nbsean/HomeNet/internal/redact"
	"github.com/nbsean/HomeNet/internal/task"
	"github.com/nbsean/HomeNet/internal/vault"
)

// rpcd entry for the P2 task methods (blueprint §2.2). This file runs in the
// rpcd process: it validates parameters, takes task.lock, writes the queued
// file and spawns `__task-run` via the task package. It must never import
// txn (ruling C2-1); business closures are assembled in taskrun_*.go.

// Ordinary task dispatch and the advertised string parameters share one
// closed table. checkStartParams still applies the action-specific rules.
// The frozen probe signature advertises groups as a string even though
// readParams also accepts a string array from ubus.
var taskStartActions = [...]struct {
	method, action string
	params         []string
}{
	{"task_start_probe", "probe", []string{"scope", "groups"}},
	{"task_start_sync", "sync", nil},
	{"task_start_apply", "apply", []string{"generation_id", "confirm_window"}},
	{"task_start_rollback", "rollback", []string{"snapshot", "retry"}},
	{"task_start_nezha_pull", "nezha_pull", nil},
	{"task_start_adopt", "adopt", []string{"confirm", "confirm_window", "clean"}},
	{"task_start_adopt_restore", "adopt_restore", []string{"retry"}},
	{"task_start_data_refresh", "data_refresh", nil},
	{"task_start_sub_update", "sub_update", []string{"sub"}},
}

// Base signatures for list. Configuration and VPS methods add typed fields.
func rpcdSignatures() map[string]any {
	sig := map[string]any{
		"status": map[string]any{}, "snapshots": map[string]any{},
		"task_start_public": map[string]any{"request": map[string]any{}},
		"public_result":     map[string]any{"task_id": "string"},
		"task_status":       map[string]any{"task_id": "string"},
	}
	for i := range taskStartActions {
		t := &taskStartActions[i]
		params := make(map[string]any, len(t.params))
		for _, key := range t.params {
			params[key] = "string"
		}
		sig[t.method] = params
	}
	return sig
}

// readParams reads the bounded stdin (64 KiB, rest drained up to 1 MiB) and
// decodes it. Empty input and `null` are an empty object; anything that is
// not a JSON object with string values is invalid.
func readParams() (map[string]string, bool) {
	raw := readBoundedStdin()
	t := bytes.TrimSpace(raw)
	if len(t) == 0 || string(t) == "null" {
		return map[string]string{}, true
	}
	var m map[string]any
	dec := json.NewDecoder(bytes.NewReader(t))
	if err := dec.Decode(&m); err != nil || m == nil || dec.More() {
		return nil, false
	}
	out := map[string]string{}
	for k, v := range m {
		s, ok := v.(string)
		if !ok && k == "groups" { // B1: task_start_probe groups may be a JSON array
			s, ok = probeGroupsArray(v)
		}
		if !ok {
			return nil, false
		}
		out[k] = s
	}
	return out, true
}

// rpcSessionKey is the field rpcd's HTTP /ubus bridge adds to every call's
// arguments (blueprint part 2 C3, PR-G3.3). It is a live login credential.
const rpcSessionKey = "ubus_rpc_session"

// stripRPCSession deletes exactly the rpcd-injected session key before the
// §2.2 whitelist checks, so the value is dropped at once: it never reaches
// task.Start Params, the task file, log_tail or any error detail. Only this
// one key is removed; other `ubus_*` keys stay unknown parameters. Its value
// is already guaranteed to be a JSON string: readParams rejects the whole
// input when any value (this one included) is not a string.
func stripRPCSession(p map[string]string) {
	delete(p, rpcSessionKey)
}

func readBoundedStdin() []byte {
	b, _ := io.ReadAll(io.LimitReader(os.Stdin, 64*1024))
	drainStdin()
	return b
}

// callTaskStart handles task_start_*. Business errors are ok:false, exit 0.
func callTaskStart(method, action string) int {
	params, ok := readParams()
	if !ok {
		return emitBusiness(method, "E_INVALID_PARAM", "invalid_params")
	}
	stripRPCSession(params)
	if msg := checkStartParams(action, params); msg != "" {
		return emitBusiness(method, "E_INVALID_PARAM", msg)
	}
	if _, has := params["groups"]; has && action == "probe" { // B1: names must exist
		names, known := compiler.GroupNames(compiler.StagingDir(platform.LoadCLIEnv().StagingDir))
		if probeGroupsUnknown(params, names, known) {
			return emitVPSFieldError(method, "groups", vault.CodeEnum)
		}
	}
	cfg := platform.LoadPaths()
	// Pin a pending restore even for a direct administrator request.
	// A retry supplied by a view must still match at admission and again
	// inside the worker. It can never turn into a new rollback.
	token := params["retry"]
	if token != "" || exists(cfg.Pending) || exists(cfg.TXState) {
		if action != "rollback" && action != "adopt_restore" || params["snapshot"] != "" {
			return emitBusiness(method, "E_PENDING_TX", "pending_tx")
		}
		current := platform.RecoveryRetry(cfg.Pending, platform.TransactionState(cfg.TXState))
		if !strings.HasPrefix(current, action+":") || token != "" && token != current {
			return emitBusiness(method, "E_PENDING_TX", "pending_tx")
		}
		params["retry"] = current
	}
	if code, msg := checkGenerationEntry(action, params); code != "" {
		return emitBusiness(method, code, msg)
	}
	probe := action == "probe"
	if left := probeCooldown(params, cfg.EnvCheckCache, time.Now()); probe && left > 0 {
		return writeJSON(map[string]any{"ok": false, "schema_version": policy.SchemaVersion, "method": method,
			"code": "E_RATE_LIMIT", "retry_after_s": left})
	}
	exe, err := os.Executable()
	if err != nil {
		return emitBusiness(method, "E_INTERNAL", "self_exe_unresolved")
	}
	// A busy result takes precedence, but a missing argument must never
	// reach Start, even if another task releases the lock in between.
	missing := ""
	if action == "adopt" && params["confirm"] == "" {
		missing = "confirm_required"
	}
	if action == "sub_update" && params["sub"] == "" {
		missing = "sub_required"
	}
	if missing != "" {
		if taskBusy() {
			return emitBusiness(method, "E_BUSY", "task_busy")
		}
		return emitBusiness(method, "E_INVALID_PARAM", missing)
	}
	return submitTask(method, task.StartSpec{Dir: platform.TaskRunDir(), Action: action, Params: params, Exe: exe, Env: os.Environ()}, cfg.EnvCheckCache)
}

// Both task families enter here after their own validation. A one-time
// credential belongs only to StartSpec.Secret, never to Params or the reply.
func submitTask(method string, spec task.StartSpec, envCache string) int {
	rec, err := task.Start(spec)
	switch {
	case errors.Is(err, task.ErrBusy):
		return emitBusiness(method, "E_BUSY", "task_busy")
	case err != nil:
		return emitBusiness(method, "E_INTERNAL", "task_start_failed")
	}
	if spec.Action == "probe" { // B1: only an accepted task starts the scope's cooldown
		probeCooldownStamp(spec.Params, envCache, time.Now())
	}
	return writeJSON(map[string]any{
		"ok": true, "schema_version": policy.SchemaVersion, "method": method,
		"task_id": rec.TaskID, "action": spec.Action, "state": string(rec.State), "accepted_at": rec.AcceptedAt,
	})
}

// checkStartParams enforces the §2.2 parameter whitelist: only rollback
// accepts {snapshot?}, validated by the same gate as the CLI entry.
func checkStartParams(action string, p map[string]string) string {
	for k, v := range p {
		if k == "retry" && (action == "rollback" || action == "adopt_restore") && len(p) == 1 && strings.HasPrefix(v, action+":") {
			continue // equality with the complete local token is mandatory before queuing
		}
		if action == "probe" && (k == "scope" || k == "groups") { // B4
			if !probeScopeOK(p) {
				return "invalid_scope_or_groups"
			}
			continue
		}
		if action == "adopt" && k == "clean" && v == "1" {
			continue
		}
		if action == "adopt" && k == "confirm" { // v1.6.0 PR D: 12 lowercase hex
			if len(v) != 12 || strings.Trim(v, "0123456789abcdef") != "" {
				return "invalid_confirm"
			}
			continue
		}
		if (action == "apply" || action == "adopt") && k == "confirm_window" { // v1.6.0 PR H
			if v != "1" {
				return "invalid_confirm_window"
			}
			continue
		}
		if action == "sub_update" && k == "sub" { // v2.1.3: the intent airport id grammar
			if !intent.ValidID(v) {
				return "invalid_sub"
			}
			continue
		}
		if action == "apply" && k == "generation_id" {
			if !compiler.ValidGenerationID(v) {
				return "invalid_generation_id"
			}
			continue
		}
		if action != "rollback" || k != "snapshot" {
			return "unknown_param"
		}
		if !platform.RollbackSnapshotNameOK(v) {
			return "invalid_snapshot_name"
		}
	}
	if action == "apply" && p["generation_id"] == "" {
		return "invalid_generation_id"
	}
	return ""
}

// taskBusy reports a held task lock (probe only; released at once).
func taskBusy() bool {
	f, err := platform.TryLockFile(platform.JoinPath(platform.TaskRunDir(), "task.lock"))
	if err != nil {
		return errors.Is(err, platform.ErrLocked)
	}
	f.Close()
	return false
}

func exists(p string) bool {
	_, err := os.Lstat(p)
	return err == nil
}

// callTaskStatus is read-only: no writes, no lock, no fork.
func callTaskStatus() int {
	const method = "task_status"
	params, ok := readParams()
	stripRPCSession(params) // nil-safe when !ok
	id, has := params["task_id"]
	if !ok || !has || len(params) != 1 || !task.ValidID(id) {
		return emitBusiness(method, "E_INVALID_PARAM", "task_id_invalid")
	}
	st, err := task.Get(platform.TaskRunDir(), id)
	switch {
	case errors.Is(err, task.ErrNotFound):
		return emitBusiness(method, "E_NOT_FOUND", "task_not_found")
	case err != nil:
		return emitBusiness(method, "E_INTERNAL", "task_file_unreadable")
	}
	return writeJSON(statusBody(st))
}

func statusBody(st task.Status) map[string]any {
	out := make(cfgReply, 18)
	out.set("ok", true)
	out.set("schema_version", policy.SchemaVersion)
	out.set("method", "task_status")
	out.set("source", policy.Source)
	out.set("collected_at", nowUTC())
	out.set("task_id", st.TaskID)
	out.set("action", st.Action)
	out.set("state", string(st.State))
	out.set("stale", st.Stale)
	out.set("accepted_at", st.AcceptedAt)
	out.set("started_at", nullable(st.StartedAt))
	out.set("finished_at", nullable(st.FinishedAt))
	out.set("deadline_seconds", st.DeadlineSeconds)
	out.set("exit_code", st.ExitCode)
	out.set("result_code", nullable(st.ResultCode))
	out.set("reason", nullable(st.Reason))
	out.set("generation_id", nullable(st.GenerationID))
	out.set("log_tail", st.LogTail)
	if st.Action == "public" {
		switch st.ResultCode {
		case "PUBLIC_DONE", "PUBLIC_FAILED", "E_RECEIPT_UNAVAILABLE", "E_TIMEOUT", "E_INTERNAL", "E_INVALID_PARAM", "E_RECOVERY_REQUIRED":
		default:
			out.set("result_code", nil)
		}
		out.set("log_tail", []string{})
		out.set("generation_id", nil)
		out.set("reason", nil)
		return out
	}
	if len(st.ListStageMS) > 0 {
		out.set("list_stage_ms", st.ListStageMS)
	}
	if st.Result != nil { // B4 (Contract v2): additive structured result
		out.set("result", st.Result)
		for _, k := range []string{"warn_codes", "attribution"} { // spec §6 top-level aliases
			if v, ok := st.Result[k]; ok {
				out.set(k, v)
			}
		}
	}
	return out
}

func nullable(s string) any {
	if s == "" {
		return nil
	}
	return redact.StripCRLF(redact.String(s))
}

// emitBusiness writes an ok:false business error (exit 0, §1.1).
// v1.6.0 byte budget: kept out of line (called from many sites; inlining
// copies cost several KiB of router binary).
//
//go:noinline
func emitBusiness(method, code, detail string) int {
	emitError(method, code, detail)
	return 0
}

// checkGenerationEntry is the apply entry check (ruling 8.2, first of the
// two checks): only through the compiler's read-only staging query, never
// txn. Apply parameters have already been validated.
func checkGenerationEntry(action string, p map[string]string) (string, string) {
	gen := p["generation_id"]
	if action != "apply" {
		return "", ""
	}
	md := compiler.DetectMode(platform.EtcDir())
	if md.Kind == compiler.ModeInvalid {
		return "E_VALIDATION", "intent_invalid"
	}
	stage := compiler.StagingDir(platform.LoadCLIEnv().StagingDir)
	if !md.V4() || compiler.CheckGeneration(stage, gen) != nil {
		return "E_STALE", "stale_generation"
	}
	return "", ""
}
