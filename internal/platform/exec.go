package platform

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

// Runner is the frozen blueprint §2.5 shell-free exec seam.
type Runner interface {
	Run(ctx context.Context, name string, args []string, stdin []byte) (stdout, stderr []byte, code int, err error)
}

// ExecRunner runs platform tools (uci, init scripts, curl, ...) without a
// shell; PATH lookup preserves the test stub seams.
type ExecRunner struct {
	Env []string // nil = inherit
	Dir string
}

// newCmd builds an exec.Cmd with explicit streams via a composite literal
// (PATH lookup reuses exec.Command's resolution, including its Err).
func newCmd(name string, args, env []string, dir string, in io.Reader, out, errw io.Writer) *exec.Cmd {
	base := exec.Command(name, args...)
	return &exec.Cmd{
		Path: base.Path, Args: base.Args, Err: base.Err,
		Env: env, Dir: dir,
		Stdin: in, Stdout: out, Stderr: errw,
		// A daemonizing child (e.g. `/etc/init.d/openclash start`) may leave
		// a grandchild holding the captured pipes; never wait on it forever.
		WaitDelay: childPipeWaitDelay,
	}
}

const childPipeWaitDelay = 2 * time.Second

type precheckGroupKey struct{}

// WithPrecheckGroup scopes the lifetime of each core probe to its Run call.
// Ordinary commands (notably init scripts) may leave a daemon behind.
func WithPrecheckGroup(ctx context.Context) context.Context {
	return context.WithValue(ctx, precheckGroupKey{}, true)
}

// Run executes name with args. code is the process exit status; err is only
// set when the process could not be started or ctx expired (child killed).
func (r ExecRunner) Run(ctx context.Context, name string, args []string, stdin []byte) ([]byte, []byte, int, error) {
	var out, errb bytes.Buffer
	code, err := r.run(ctx, name, args, stdin, &out, &errb)
	return out.Bytes(), errb.Bytes(), code, err
}

// RunTo sends stdout directly to a bounded consumer. Wait joins the pipe
// copier before the caller can inspect the result, including on cancellation.
func (r ExecRunner) RunTo(ctx context.Context, name string, args []string, stdin []byte, dst io.Writer) (int, error) {
	return r.run(ctx, name, args, stdin, dst, nil)
}

// RunBounded streams real child output even on older curl versions
// which ignore --max-filesize for chunked responses. A supplied streaming
// filter enforces its own wire limit before reducing the response.
func RunBounded(ctx context.Context, r Runner, name string, args []string, in []byte, dst io.Writer, limit int) ([]byte, int, error) {
	b := limitedBuffer{max: limit}
	if dst == nil {
		dst = &b
	}
	var rc int
	var err error
	if w, ok := r.(interface {
		RunTo(context.Context, string, []string, []byte, io.Writer) (int, error)
	}); ok {
		rc, err = w.RunTo(ctx, name, args, in, dst)
	} else {
		// In-memory test runners still pass through the same sink.
		var out []byte
		out, _, rc, err = r.Run(ctx, name, args, in)
		if rc == 0 && err == nil {
			_, err = dst.Write(out)
		}
	}
	if rc != 0 || err != nil {
		return nil, rc, err
	}
	if b.over {
		return nil, 63, ErrTooLarge
	}
	return b.Bytes(), 0, ctx.Err()
}

type precheckPIDKey struct{}

// CheckQuiet sends both streams directly to the null device. Never retain
// core output, even on failure. On Unix the optional observer sees only
// the live leader's PID and is detached before the leader can be reaped.
func (r ExecRunner) CheckQuiet(ctx context.Context, name string, args []string, observe func(int)) (int, error) {
	if observe != nil {
		ctx = context.WithValue(ctx, precheckPIDKey{}, observe)
	}
	return r.run(ctx, name, args, nil, nil, nil)
}

func (r ExecRunner) run(ctx context.Context, name string, args []string, stdin []byte, stdout, stderr io.Writer) (int, error) {
	var in io.Reader
	if stdin != nil {
		in = bytes.NewReader(stdin)
	}
	cmd := newCmd(name, args, r.Env, r.Dir, in, stdout, stderr)
	if ctx.Value(precheckGroupKey{}) == true {
		if err := ctx.Err(); err != nil {
			return -1, err
		}
		return runPrecheckGroup(ctx, cmd)
	}
	return runSingle(ctx, cmd)
}

func runSingle(ctx context.Context, cmd *exec.Cmd) (int, error) {
	if err := cmd.Start(); err != nil {
		return -1, err
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	var err error
	select {
	case err = <-done:
	case <-ctx.Done():
		_ = cmd.Process.Kill()
		<-done
		return -1, ctx.Err()
	}
	return exitStatus(cmd, err)
}

// exitStatus maps cmd.Wait's error to (code, err). exec.ErrWaitDelay only
// means a grandchild still held the captured pipes after the child itself
// exited normally; the real exit status is in ProcessState, so a daemonizing
// init script that exits 0 is a success, not -1.
func exitStatus(cmd *exec.Cmd, err error) (int, error) {
	if err == nil {
		return 0, nil
	}
	var ee *exec.ExitError
	if errors.As(err, &ee) {
		return ee.ExitCode(), nil
	}
	if errors.Is(err, exec.ErrWaitDelay) && cmd.ProcessState != nil {
		return cmd.ProcessState.ExitCode(), nil
	}
	return -1, err
}

// RunInherit runs name with args in the foreground without capturing its
// output: the child writes straight to this process's stdout/stderr (stdin
// is /dev/null, like a bash `&` job). This is how bash `_run_interruptible`
// runs `/etc/init.d/* stop|start|reload`, so a daemonizing grandchild that
// keeps the streams open can neither stall Wait nor get SIGPIPE.
//
// Redaction (blueprint §2.4): in CLI mode init-script output goes directly
// to the terminal, exactly as with bash (it is not an engine-rendered line);
// in `__task-run` mode the process stdio is already /dev/null (§2.3), so
// nothing reaches a task file or log_tail through this path.
//
// Optional KEY=value overrides apply only to the child. os/exec uses the
// last value for each key.
// code is the exit status; err is set only when the process could not be
// started or ctx expired (child killed).
func RunInherit(ctx context.Context, name string, args []string, overrides ...string) (int, error) {
	out, errw := inheritedStdio()
	cmd := newCmd(name, args, nil, "", nil, out, errw)
	if len(overrides) != 0 {
		cmd.Env = append(os.Environ(), overrides...)
	}
	if err := cmd.Start(); err != nil {
		return -1, err
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	select {
	case err := <-done:
		return exitStatus(cmd, err)
	case <-ctx.Done():
		_ = cmd.Process.Kill()
		<-done
		return -1, ctx.Err()
	}
}

// RunForeground runs name in the foreground with stdin, stdout and stderr
// all inherited (bash running "$0" ... as a simple command; the menu). The
// exit code of a signal-killed child is 128+signo like bash `$?`.
func RunForeground(ctx context.Context, name string, args []string) (int, error) {
	out, errw := inheritedStdio()
	cmd := newCmd(name, args, nil, "", os.Stdin, out, errw)
	cmd.WaitDelay = 0
	if err := cmd.Start(); err != nil {
		return -1, err
	}
	err := cmd.Wait()
	if n, ok := killedBySignal(cmd.ProcessState); ok {
		return 128 + n, nil
	}
	return exitStatus(cmd, err)
}

// RunShell executes a user-supplied command string via /bin/sh -c. Only the
// CLI honours PROBE_SERVICE_CMD / RUNTIME_PROC_CMD (blueprint §2.1.4).
func RunShell(ctx context.Context, script string) ([]byte, int) {
	out, _, code, err := ExecRunner{}.Run(ctx, "/bin/sh", []string{"-c", script}, nil)
	if err != nil {
		return out, -1
	}
	return out, code
}

// LookPath resolves a command on PATH ("" when missing).
func LookPath(name string) string {
	p, err := exec.LookPath(name)
	if err != nil {
		return ""
	}
	return p
}

// WriteFileAtomic writes data to path via tmp -> fsync -> rename with mode.
func WriteFileAtomic(path string, data []byte, mode os.FileMode) error {
	dir := filepath.Dir(path)
	f, err := os.CreateTemp(dir, "."+filepath.Base(path)+".tmp.")
	if err != nil {
		return err
	}
	tmp := f.Name()
	if err := writeSyncClose(f, data, mode); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	if err := os.Rename(tmp, path); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	if d, err := os.Open(dir); err == nil {
		_ = d.Sync()
		d.Close()
	}
	return nil
}

func writeSyncClose(f *os.File, data []byte, mode os.FileMode) error {
	if err := f.Chmod(mode); err != nil {
		f.Close()
		return err
	}
	if _, err := f.Write(data); err != nil {
		f.Close()
		return err
	}
	if err := f.Sync(); err != nil {
		f.Close()
		return err
	}
	return f.Close()
}

// ProcStartTicks returns field 22 (starttime) of <procRoot>/<pid>/stat,
// parsed after the last ')' exactly like the bash reference. ok=false when
// unreadable or non-numeric.
func ProcStartTicks(procRoot, pid string) (string, bool) {
	b, err := os.ReadFile(filepath.Join(procRoot, pid, "stat"))
	if err != nil {
		return "", false
	}
	s := strings.TrimSpace(string(b))
	rp := strings.LastIndex(s, ")")
	if rp < 0 || rp+2 > len(s) {
		return "", false
	}
	fields := strings.Fields(s[rp+2:])
	if len(fields) < 20 || !isDigits(fields[19]) {
		return "", false
	}
	return fields[19], true
}
