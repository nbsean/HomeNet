// SPDX-License-Identifier: GPL-3.0-or-later
package surface

import (
	"encoding/json"
	"os"
	"time"

	"github.com/nbsean/HomeNet/internal/intent"
	"github.com/nbsean/HomeNet/internal/platform"
	"github.com/nbsean/HomeNet/internal/task"
)

// One closed grammar for CLI, RPC and detached runner. RPC never resolves
// private files or invokes any transaction or command handler.
func publicRequestOK(req map[string]any) bool {
	op, _ := req["action"].(string)
	spec := []paramSpec{{"action", kindString, true}, {"head", kindString, op != "read" && op != "history"}}
	switch op {
	case "preview":
		spec = append(spec, paramSpec{"proposal", kindObject, true}, paramSpec{"domain", kindString, false}, paramSpec{"offset", kindInt, false}, paramSpec{"fingerprint", kindString, false})
	case "history":
	case "preview_history", "preview_predecessor":
		spec = append(spec, paramSpec{"personal_offset", kindInt, false}, paramSpec{"generation_id", kindString, op == "preview_history"}, paramSpec{"domain", kindString, false}, paramSpec{"offset", kindInt, false}, paramSpec{"fingerprint", kindString, false})
	case "review_saved", "review_withdraw":
		spec = append(spec, paramSpec{"domain", kindString, false}, paramSpec{"offset", kindInt, false}, paramSpec{"fingerprint", kindString, false})
		if op == "review_saved" {
			spec = append(spec, paramSpec{"personal_offset", kindInt, false})
		} else {
			spec = append(spec, paramSpec{"remove", kindObject, true})
		}
	case "apply_saved", "withdraw", "restore_history", "rollback_predecessor":
		if op != "withdraw" {
			spec = append(spec, paramSpec{"personal_permission", kindBool, false})
		}
		if op == "restore_history" || op == "rollback_predecessor" {
			spec = append(spec, paramSpec{"generation_id", kindString, true}, paramSpec{"exception_permission", kindBool, false})
		}
		if op == "withdraw" {
			spec = append(spec, paramSpec{"remove", kindObject, true}, paramSpec{"restore_ads", kindBool, false}, paramSpec{"restore_download", kindBool, false})
		}
		spec = append(spec, paramSpec{"permission", kindBool, false}, paramSpec{"order_permission", kindBool, false}, paramSpec{"accept_scope_change", kindBool, false})
		spec = append(spec, paramSpec{"challenge", kindString, true}, paramSpec{"fingerprint", kindString, true}, paramSpec{"confirm", kindBool, true}, paramSpec{"window_confirmed", kindBool, true})
	case "resume_http":
		spec = append(spec, paramSpec{"confirm", kindBool, true}, paramSpec{"accept_unverified_http", kindBool, true})
	case "save":
		spec = append(spec, paramSpec{"proposal", kindObject, true}, paramSpec{"fingerprint", kindString, true}, paramSpec{"replace_draft", kindBool, false})
	case "approve":
		spec = append(spec, paramSpec{"confirm_retirement", kindBool, false}, paramSpec{"accept_scope_change", kindBool, false}, paramSpec{"challenge", kindString, true}, paramSpec{"confirm", kindBool, true}, paramSpec{"permission", kindBool, false}, paramSpec{"order_permission", kindBool, false}, paramSpec{"replace_grant", kindBool, false})
	case "review", "review_grant":
		spec = append(spec, paramSpec{"offset", kindInt, false}, paramSpec{"domain", kindString, false})
	case "activate":
		spec = append(spec, paramSpec{"grant_sequence", kindInt, true}, paramSpec{"initialize", kindBool, true}, paramSpec{"accept_unverified_http", kindBool, false}, paramSpec{"window_confirmed", kindBool, true}, paramSpec{"confirm", kindBool, true})
	case "read", "cancel", "revoke":
	default:
		return false
	}

	if !validParams(req, spec) {
		return false
	}
	if opts, ok := req["proposal"].(map[string]any); ok {
		if !validParams(opts, []paramSpec{{"exception", kindObject, false}, {"exceptions", kindArray, false}, {"preserve", kindObject, false}, {"retire_obsolete", kindBool, false}}) {
			return false
		}
		_, _, valid := publicChoices(opts)
		return valid
	}
	if remove, ok := req["remove"].(map[string]any); ok {
		if !validParams(remove, []paramSpec{{"exceptions", kindArray, false}, {"preserve", kindObject, false}}) {
			return false
		}
		xs, x, valid := publicChoices(remove)
		return valid && (len(xs) > 0 || x.Domain != "")
	}
	return true
}

func startPublic() int {
	const m = "task_start_public"
	p, ok := readCfgParams(os.Stdin, []paramSpec{{"request", kindObject, true}})
	req, _ := p["request"].(map[string]any)
	if !ok || !publicRequestOK(req) || req["action"] == "resume_http" {
		return emitCfg(m, cfgErr(codeInvalidParam))
	}
	raw, err := json.Marshal(req)
	if err != nil || len(raw) > task.MaxPlanBytes {
		return emitCfg(m, cfgErr(codeInvalidParam))
	}
	exe, err := os.Executable()
	if err != nil {
		return emitCfg(m, cfgErr(codeInternal))
	}
	return submitTask(m, task.StartSpec{Dir: platform.TaskRunDir(), Action: "public", Plan: raw, Exe: exe, Env: os.Environ()}, "")
}

func publicResult() int {
	const m = "public_result"
	p, ok := readCfgParams(os.Stdin, []paramSpec{{"task_id", kindString, true}})
	id, _ := p["task_id"].(string)
	if !ok || !task.ValidID(id) {
		return emitCfg(m, cfgErr(codeInvalidParam))
	}
	raw := task.PublicDetail(platform.TaskRunDir(), id, time.Now())
	if raw == nil {
		return emitCfg(m, cfgErr(codeNotFound))
	}
	defer clear(raw)
	v, err := intent.DecodeJSON(raw)
	out, valid := v.(map[string]any)
	if err != nil || !valid || out["task_id"] != id || out["method"] != m {
		return emitCfg(m, cfgErr(codeInternal))
	}
	return emitCfg(m, out)
}
