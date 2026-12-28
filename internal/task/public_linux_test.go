// SPDX-License-Identifier: GPL-3.0-or-later
package task

import (
	"context"
	"errors"
	"io"
	"os"
	"testing"
	"time"
)

func privateRunner(t *testing.T) *runner {
	t.Helper()
	dir := t.TempDir()
	if err := prepareDir(dir); err != nil {
		t.Fatal(err)
	}
	dl, _ := Deadline("public")
	rec, err := queuedRecord(StartSpec{Action: "public"}, time.Now(), dl)
	if err != nil {
		t.Fatal(err)
	}
	return &runner{dir: dir, rec: rec, now: time.Now}
}

func TestPublicReceiptBoundedAndPrivate(t *testing.T) {
	r := privateRunner(t)
	id := r.rec.TaskID
	raw := []byte(`{"private":"private.example"}`)
	r.finish(Succeeded, Result{Private: raw})
	now := time.Now()
	path := receiptPath(r.dir)
	valid := func() bool { return string(PublicDetail(r.dir, id, now)) == string(raw) }
	if !valid() || PublicDetail(r.dir, "../"+id, now) != nil {
		t.Fatal("binding")
	}
	b, _ := os.ReadFile(path)
	b[len(b)-3]++
	if os.WriteFile(path, b, 0600) != nil || valid() {
		t.Fatal("same size replacement")
	}
	b[len(b)-3]--
	if os.WriteFile(path, b, 0600) != nil || !valid() {
		t.Fatal("fixture")
	}
	if _, err := Start(StartSpec{Action: "public", Dir: r.dir, Plan: []byte("{}"), Exe: "/does-not-exist"}); err == nil || !valid() {
		t.Fatal("failed spawn lost previous receipt")
	}
	if os.Chmod(path, 0644) != nil || valid() {
		t.Fatal("open receipt")
	}
	if os.Chmod(path, 0600) != nil || !valid() {
		t.Fatal("mode")
	}
	now = now.Add(receiptLife)
	if valid() {
		t.Fatal("expired receipt")
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatal("stale detail not removed")
	}
	if writeReceipt(r.dir, id, make([]byte, MaxDetailBytes)) == "" || writeReceipt(r.dir, id, make([]byte, MaxDetailBytes+1)) != "" {
		t.Fatal("wire budget including newline")
	}
}

func TestPublicReceiptFailurePreservesOutcome(t *testing.T) {
	for _, code := range []int{0, 2, 3} {
		r := privateRunner(t)
		if err := os.Mkdir(receiptPath(r.dir), 0700); err != nil {
			t.Fatal(err)
		}
		st := StateForExit(code)
		r.finish(st, Result{ExitCode: code, Private: []byte("{}")})
		got, err := Get(r.dir, r.rec.TaskID)
		if err != nil || got.State != st || *got.ExitCode != code || got.ResultCode != "E_RECEIPT_UNAVAILABLE" || got.Receipt != "" {
			t.Fatal(st)
		}
	}
}

func TestPublicTaskDeadline(t *testing.T) {
	for _, item := range []struct {
		res   Result
		state State
	}{
		{Result{ExitCode: 1, ResultCode: "E_TIMEOUT"}, TimedOut},
		{Result{ExitCode: 2, ResultCode: "PUBLIC_FAILED"}, Recovered},
		{Result{ExitCode: 3, ResultCode: "E_RECOVERY_REQUIRED"}, RecoveryFailed},
		{Result{ResultCode: "PUBLIC_DONE"}, Succeeded},
	} {
		r := privateRunner(t)
		r.execute(func(ctx context.Context, _ io.Writer) Result {
			<-ctx.Done()
			time.Sleep(5 * time.Millisecond)
			return item.res
		}, time.Millisecond)
		if r.rec.State != item.state {
			t.Fatal(r.rec.State)
		}
	}
	r := privateRunner(t)
	r.awaitAfterDeadline(make(chan outcome), io.Discard, time.Millisecond)
	if r.rec.State != RecoveryFailed || r.rec.ResultCode != "E_RECOVERY_REQUIRED" {
		t.Fatal(r.rec.State)
	}
}

// Reproduce the interval between the final record rename and the deferred
// close in Run. Neither a terminal poll nor a receipt may invite another
// submit while the finishing runner still owns the single task slot.
func TestPublicCompletionWindow(t *testing.T) {
	for _, code := range []int{1, 0, 2, 3} {
		r := privateRunner(t)
		id := r.rec.TaskID
		lock, err := platformTryLockFile(lockPath(r.dir))
		if err != nil {
			t.Fatal(err)
		}
		if err := r.markRunning(); err != nil {
			t.Fatal(err)
		}
		r.finish(StateForExit(code), Result{ExitCode: code, ResultCode: "PUBLIC_DONE", Private: []byte("{}")})
		disk, err := readRecord(recPath(r.dir, id))
		if err != nil || disk.ExitCode == nil || *disk.ExitCode != code {
			t.Fatal("missing terminal record")
		}
		st, err := Get(r.dir, id)
		detail := PublicDetail(r.dir, id, time.Now())
		next := StartSpec{Dir: r.dir, Action: "public", Plan: []byte(`{"action":"save"}`)}
		_, busy := Start(next)
		if err := lock.Close(); err != nil {
			t.Fatal(err)
		}
		if !errors.Is(busy, ErrBusy) {
			t.Fatalf("second submit while active: %v", busy)
		}
		if err != nil || st.State != Running || st.Stale || st.ExitCode != nil || st.FinishedAt != "" || st.Receipt != "" || st.ResultCode != "" || detail != nil {
			t.Errorf("disk exit=%d, still locked: state=%s detail=%t next=%v", code, st.State, detail != nil, busy)
		}
		// A reused PID cannot keep the former runner's outcome hidden.
		disk.RunnerStart = "0"
		if err := writeRecord(r.dir, &disk); err != nil {
			t.Fatal(err)
		}
		st, err = Get(r.dir, id)
		if err != nil || st.State != StateForExit(code) || st.ExitCode == nil || *st.ExitCode != code || string(PublicDetail(r.dir, id, time.Now())) != "{}" {
			t.Fatalf("lost completed outcome for exit %d", code)
		}
	}
}
