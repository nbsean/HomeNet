//go:build linux

package surface

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

func runWithStdin(t *testing.T, env []string, stdin string, args ...string) (string, string, int) {
	t.Helper()
	cmd := exec.Command(os.Args[0], args...)
	cmd.Env = append(append(os.Environ(), "SURFACE_TEST_AS_HOMENET=1"), env...)
	cmd.Stdin = strings.NewReader(stdin)
	var o, e bytes.Buffer
	cmd.Stdout, cmd.Stderr = &o, &e
	_ = cmd.Run()
	return o.String(), e.String(), cmd.ProcessState.ExitCode()
}

// TestCLIMenu: banner, invalid option, EOF / 0 exit with the last non-zero
// child code, and a failing child (sync on an unmanaged router) reported
// with its exit code.
func TestCLIMenu(t *testing.T) {
	b := newCLIBox(t)
	o, _, c := runWithStdin(t, b.env, "0\n")
	if c != 0 || !strings.Contains(o, "1) sync") || !strings.Contains(o, "5) adopt") || strings.Contains(o, "init") {
		t.Fatalf("banner: rc=%d %q", c, o)
	}
	if o, _, c := runWithStdin(t, b.env, "x\n0\n", "menu"); c != 1 || !strings.Contains(o, "无效选项，请输入 0-6") {
		t.Fatalf("invalid option: rc=%d %q", c, o)
	}
	_, e, c := runWithStdin(t, b.env, "1\n0\n")
	if c != 1 || !strings.Contains(e, "[homenet][WARN] 菜单操作 'sync' 执行失败（退出码: 1）") || !strings.Contains(e, "尚未由 HomeNet 管理") {
		t.Fatalf("failing child: rc=%d err=%q", c, e)
	}
}

// TestMenuChildSeesUnreadStdin: the parent reads stdin one byte at a time,
// so a child inheriting it receives exactly the bytes after the choice.
func TestMenuChildSeesUnreadStdin(t *testing.T) {
	r, w, _ := os.Pipe()
	w.WriteString("1\nREST-FOR-CHILD\n")
	w.Close()
	defer r.Close()
	lr := newLineReader(r)
	if l, ok := lr.readLine(); !ok || l != "1" {
		t.Fatalf("first line %q", l)
	}
	cmd := exec.Command("/bin/sh", "-c", "read x; printf '%s' \"$x\"")
	cmd.Stdin = r
	o, err := cmd.Output()
	if err != nil || string(o) != "REST-FOR-CHILD" {
		t.Fatalf("child read %q (%v)", o, err)
	}
}

func TestMenuApplyGeneration(t *testing.T) {
	const gen = "g4-20261226T121315Z-01abcdef"
	dir := t.TempDir()
	child, trace := filepath.Join(dir, "child"), filepath.Join(dir, "args")
	writeWebExec(t, child, "#!/bin/sh\nprintf '%s\\n' \"$@\" >>\"$TRACE\"\nexit \"$STATUS\"\n")
	t.Setenv("TRACE", trace)
	oldTTY, oldSelf := stdinIsTTY, menuSelf
	defer func() { stdinIsTTY, menuSelf = oldTTY, oldSelf }()
	menuSelf = func() (string, error) { return child, nil }

	run := func(t *testing.T, flags cliFlags, input string, tty bool, code int) string {
		t.Helper()
		stdinIsTTY = func() bool { return tty }
		r, w, err := os.Pipe()
		if err != nil {
			t.Fatal(err)
		}
		defer r.Close()
		w.WriteString(input)
		w.Close()
		var out, errs bytes.Buffer
		c := &cli{flags: flags, stdin: newLineReader(r), outW: &out, errW: &errs}
		if got := cmdMenu(c, nil); got != code {
			t.Fatalf("rc=%d want=%d errors=%s", got, code, errs.String())
		}
		return errs.String()
	}

	for _, tc := range []struct {
		name, input string
		flags       cliFlags
		tty         bool
		code        int
	}{
		{"pipe", "2\n" + gen + "\n4\n", cliFlags{}, false, 1},
		{"non-interactive", "2\n" + gen + "\n4\n", cliFlags{nonInteractive: true}, true, 1},
		{"no input", "", cliFlags{}, true, 0},
		{"EOF", "2\n", cliFlags{}, true, 1},
		{"unterminated", "2\n" + gen, cliFlags{}, true, 1},
		{"empty", "2\n\n", cliFlags{}, true, 1},
		{"partial", "2\n" + gen[:len(gen)-1] + "\n", cliFlags{}, true, 1},
		{"extra flag", "2\n" + gen + " --window\n", cliFlags{}, true, 1},
		{"cancel", "2\n0\n0\n", cliFlags{}, true, 0},
		{"previous failure", "x\n2\n0\n0\n", cliFlags{}, true, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			errs := run(t, tc.flags, tc.input, tc.tty, tc.code)
			if strings.Contains(errs, gen) {
				t.Fatal("unvalidated input echoed")
			}
			if _, err := os.Stat(trace); !os.IsNotExist(err) {
				t.Fatal("unexpected child invocation")
			}
		})
	}
	want := ""
	for _, rc := range []int{0, 1, 2, 3, 130, 143} {
		t.Setenv("STATUS", strconv.Itoa(rc))
		run(t, cliFlags{dryRun: rc == 0}, "2\n"+gen+"\n0\n", true, rc)
		if rc == 0 {
			want += "--dry-run\n"
		}
		want += "apply\n--generation\n" + gen + "\n"
		if b, err := os.ReadFile(trace); err != nil || string(b) != want {
			t.Fatalf("argv: %q, %v", b, err)
		}
	}
}
