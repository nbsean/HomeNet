// SPDX-License-Identifier: GPL-3.0-or-later
package task

import (
	"encoding/json"
	"io"
	"os"
	"time"

	"github.com/nbsean/HomeNet/internal/platform"
)

const (
	PlanArg        = "--plan-fd=4"
	MaxPlanBytes   = 8192
	MaxDetailBytes = (48 << 10) - 1 // writeJSON appends LF
	receiptLife    = 10 * time.Minute
)

func ReadPlanFD() []byte {
	f := os.NewFile(SecretFD, "public")
	if f == nil {
		return nil
	}
	defer f.Close()
	if fi, err := f.Stat(); err != nil || fi.Mode()&os.ModeNamedPipe == 0 {
		return nil
	}
	b, err := io.ReadAll(io.LimitReader(f, MaxPlanBytes+1))
	if err != nil || len(b) > MaxPlanBytes {
		return nil
	}
	return b
}

func receiptPath(dir string) string { return platform.JoinPath(tasksDir(dir), "public.detail") }

func clearReceipt(dir string) error {
	err := platform.RemoveRegularFile(receiptPath(dir))
	if os.IsNotExist(err) {
		return nil
	}
	return err
}

func writeReceipt(dir, id string, b []byte) string {
	if len(b) > MaxDetailBytes || len(b) == 0 {
		return ""
	}
	raw := append([]byte(id+"\n"), b...)
	if platform.WritePrivateFile(receiptPath(dir), raw) != nil {
		return ""
	}
	return platform.SHA256Hex(raw)
}

// The final rename is visible before the directory sync and Run's
// deferred slot close. Keep both public readers on the running side of
// that window. The detached runner exits after Run. A zombie or reused
// PID must not hide a completed result.
func (r *Record) publicFinishing() bool {
	return r.Action == "public" && r.ExitCode != nil && platform.ProcAlive(r.RunnerPID, r.RunnerStart)
}

// The current record must still name this receipt. Never probe using
// unchecked IDs. A new running task invalidates the preceding receipt.
func PublicDetail(dir, id string, now time.Time) []byte {
	if !ValidID(id) {
		return nil
	}
	path := recPath(dir, id)
	buf, _, err := platform.ReadRegularFileInfo(path, maxRecordBytes)
	var r Record
	if err != nil || json.Unmarshal(buf, &r) != nil || r.TaskID != id || r.Action != "public" || r.ExitCode == nil || r.Receipt == "" || r.publicFinishing() {
		return nil
	}
	raw, _, err := platform.ReadRegularFileInfo(receiptPath(dir), MaxDetailBytes+len(id)+1)
	if err != nil || !platform.MatchesPrivateFile(receiptPath(dir), raw) || len(raw) <= len(id)+1 || string(raw[:len(id)+1]) != id+"\n" || platform.SHA256Hex(raw) != r.Receipt {
		return nil
	}
	then, err := time.Parse(time.RFC3339, r.FinishedAt)
	if err != nil || now.Before(then) || now.Sub(then) >= receiptLife {
		// Never unlink a newer receipt when racing a task start.
		if lock, e := platform.TryLockFileNoFollow(lockPath(dir)); e == nil {
			defer lock.Close()
			if platform.MatchesPrivateFile(receiptPath(dir), raw) {
				_ = clearReceipt(dir)
			}
		}
		return nil
	}
	if !platform.MatchesPrivateFile(path, buf) {
		return nil
	}
	return raw[len(id)+1:]
}
