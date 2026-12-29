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
	spec := publicRequestParams(op)
	if spec == nil || !validParams(req, spec) {
		return false
	}
	if opts, ok := req["proposal"].(map[string]any); ok {
		if !validParams(opts, publicProposalParams) {
			return false
		}
		_, _, valid := publicChoices(opts)
		return valid
	}
	if remove, ok := req["remove"].(map[string]any); ok {
		if !validParams(remove, publicRemoveParams) {
			return false
		}
		xs, x, valid := publicChoices(remove)
		return valid && (len(xs) > 0 || x.Domain != "")
	}
	return true
}

func startPublic() int {
	const m = "task_start_public"
	p, ok := readCfgParams(os.Stdin, taskStartPublicParams)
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
	p, ok := readCfgParams(os.Stdin, publicResultParams)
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
