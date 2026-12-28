// SPDX-License-Identifier: GPL-3.0-or-later
package surface

import (
	"context"
	"encoding/json"
	"github.com/nbsean/HomeNet/internal/task"
	"github.com/nbsean/HomeNet/internal/txn"
	"io"
	"os"
	"path/filepath"
	"testing"
)

func TestPublicTaskReadAndDeadline(t *testing.T) {
	root := t.TempDir()
	t.Setenv("HOMENET_ETC", root)
	backup := filepath.Join(root, "backups")
	t.Setenv("BACKUP_DIR", backup)
	read := func() map[string]any {
		e := newTaskEngine(io.Discard)
		defer e.Close()
		return localPlan(e, map[string]any{"action": "read"})
	}
	if got := read(); got["baseline"] != "unknown" || got["head"] != "empty" {
		t.Fatal(got)
	}
	if _, err := os.Lstat(backup); !os.IsNotExist(err) {
		t.Fatal("read created backup")
	}
	if os.Mkdir(backup, 0700) != nil || os.Chmod(backup, 0750) != nil {
		t.Fatal("fixture")
	}
	if os.WriteFile(filepath.Join(backup, "pending"), []byte("fixture"), 0600) != nil {
		t.Fatal("pending")
	}
	if got := read(); got["activation"] != "recovery_required" {
		t.Fatal(got)
	}
	if st, _ := os.Stat(backup); st.Mode().Perm() != 0750 {
		t.Fatal("reader changed mode")
	}
	if os.Remove(filepath.Join(backup, "pending")) != nil {
		t.Fatal("fixture")
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	res := publicAction("test", []byte(`{"action":"read"}`))(ctx, io.Discard)
	if res.ResultCode != "E_TIMEOUT" || res.ExitCode != 1 {
		t.Fatal(res.ResultCode)
	}
	var receipt map[string]any
	if err := json.Unmarshal(res.Private, &receipt); err != nil {
		t.Fatal(err)
	}
	checkFailedOutcome(t, loadContracts(t), receipt, "E_TIMEOUT")
	e := newTaskEngine(io.Discard)
	defer e.Close()
	e.PublicDeadline = ctx
	if out := writePlan(e, &txn.PublicLedger{}, "empty"); out["code"] != "E_TIMEOUT" || e.PublicCommitted {
		t.Fatal(out)
	}
	if _, err := os.Stat(filepath.Join(root, "public-plan")); !os.IsNotExist(err) {
		t.Fatal("expired write")
	}
}
func TestPublicTaskStatusFields(t *testing.T) {
	r := task.Status{Record: task.Record{Action: "public", Reason: "private.example", ResultCode: "private.example", GenerationID: "private", LogTail: []string{"private"}, Result: map[string]any{"private": true}}}
	out := statusBody(r)
	if out["result"] != nil || out["generation_id"] != nil || out["reason"] != nil || out["result_code"] != nil || len(out["log_tail"].([]string)) > 0 {
		t.Fatal("detail in read")
	}
}

// Reading the administrator receipt succeeded, even if the reviewed action failed.
func checkFailedOutcome(t *testing.T, set schemaSet, receipt map[string]any, code string) {
	t.Helper()
	checkEnvelope(t, set, "public_result", receipt)
	outcome, _ := receipt["outcome"].(map[string]any)
	envelope, _ := outcome["envelope"].(map[string]any)
	if receipt["ok"] != true || receipt["code"] != nil || outcome["ok"] != false ||
		outcome["code"] != code || envelope["ok"] != false || envelope["code"] != code {
		t.Fatalf("incorrect receipt or nested failure for %s", code)
	}
}

func TestPublicTaskErrorChannels(t *testing.T) {
	set := loadContracts(t)
	b := newRPCBox(t)
	b.env = append(b.env, "HOMENET_ETC="+b.root, "HOMENET_SNAPSHOT_DIR="+filepath.Join(b.root, "missing"))
	for method, want := range map[string]string{"snapshots": "E_UNAVAILABLE", "public_result": "E_INVALID_PARAM"} {
		reply, _, rc := b.call(method, "{}")
		checkEnvelope(t, set, method, reply)
		if rc != 0 || reply["ok"] != false || reply["code"] != want {
			t.Fatalf("%s: expected %s", method, want)
		}
	}

	// No controlled baseline exists. The worker refuses review, not task admission.
	start, _, _ := b.call("task_start_public", `{"request":{"action":"review_saved","head":"empty"}}`)
	checkEnvelope(t, set, "task_start_public", start)
	id, _ := start["task_id"].(string)
	if id == "" {
		t.Fatalf("task not started: %v", start["code"])
	}
	done := b.waitFinal(id)
	checkEnvelope(t, set, "task_status", done)
	if msg := set.check("task_status.schema.json", done); msg != "" {
		t.Fatal(msg)
	}
	if done["ok"] != true || done["state"] != "failed" || done["result_code"] != "PUBLIC_FAILED" ||
		done["outcome"] != nil || done["code"] != nil || done["reason"] != nil || done["result"] != nil {
		t.Fatal("public status confused with private failure")
	}
	receipt, _, _ := b.call("public_result", `{"task_id":"`+id+`"}`)
	checkFailedOutcome(t, set, receipt, "E_BASELINE_REQUIRED")
}

func TestPublicTaskResultCodes(t *testing.T) {
	for _, code := range []string{"PUBLIC_DONE", "PUBLIC_FAILED", "E_TIMEOUT", "E_RECEIPT_UNAVAILABLE",
		"E_INTERNAL", "E_INVALID_PARAM", "E_RECOVERY_REQUIRED", "E_BASELINE_REQUIRED", "E_UNKNOWN_TASK", "PUBLIC_UNKNOWN"} {
		st := task.Status{Record: task.Record{Action: "public", ResultCode: code}}
		got := statusBody(st)
		var want any = code
		switch code {
		case "E_BASELINE_REQUIRED", "E_UNKNOWN_TASK", "PUBLIC_UNKNOWN":
			want = nil
		}
		if got["ok"] != true || got["result_code"] != want || got["code"] != nil {
			t.Fatalf("unexpected status for %s", code)
		}
	}
}
