// SPDX-License-Identifier: GPL-3.0-or-later
package surface

import (
	"context"
	"encoding/json"
	"io"

	"github.com/nbsean/HomeNet/internal/intent"
	"github.com/nbsean/HomeNet/internal/task"
)

// Queue records describe the job only. All substantive output, including
// rejection reasons, belongs exclusively to the short-lived admin receipt.
func publicAction(id string, raw []byte) task.Action {
	return func(ctx context.Context, _ io.Writer) task.Result {
		value, err := intent.DecodeJSON(raw)
		clear(raw)
		req, ok := value.(map[string]any)
		if err != nil || !ok || !publicRequestOK(req) || req["action"] == "resume_http" {
			return task.Result{ExitCode: 1, ResultCode: "E_INVALID_PARAM"}
		}
		e := newTaskEngine(io.Discard)
		defer e.Close()
		e.PublicDeadline = ctx
		body := cfgErr("E_TIMEOUT")
		if !e.PublicExpired() {
			body = localPlan(e, req)
			if e.PublicExpired() {
				body = cfgErr("E_TIMEOUT")
			}
		}
		status := cliEnvelope(body)
		result := task.Result{ExitCode: status, ResultCode: "PUBLIC_DONE"}
		if status != 0 {
			result.ResultCode = "PUBLIC_FAILED"
			if body["code"] == "E_TIMEOUT" {
				result.ResultCode = "E_TIMEOUT"
			}
			switch body["code"] {
			case "E_RECOVERY_REQUIRED":
				result.ExitCode = 3
				result.ResultCode = "E_RECOVERY_REQUIRED"
			case "E_ACTIVATION_RESTORED":
				result.ExitCode = 2
			}
		}
		out := map[string]any{"method": "public_result", "task_id": id, "ok": true, "outcome": body}
		addEnvelope(out)
		doc, safe := guardMethod("public_result", out)
		b, err := json.Marshal(doc)
		if !safe || err != nil || len(b) > task.MaxDetailBytes {
			result.ResultCode = "E_RECEIPT_UNAVAILABLE"
			return result
		}
		result.Private = b
		return result
	}
}
