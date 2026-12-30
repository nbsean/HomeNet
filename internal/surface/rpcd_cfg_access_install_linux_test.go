// SPDX-License-Identifier: GPL-3.0-or-later
//go:build linux

package surface

import (
	"archive/tar"
	"bytes"
	"context"
	"encoding/json"
	"github.com/nbsean/HomeNet/internal/pkgmgr/apk"
	"github.com/nbsean/HomeNet/internal/policy"
	"github.com/nbsean/HomeNet/internal/task"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/nbsean/HomeNet/internal/platform"
)

func releaseVersion(t *testing.T) string {
	t.Helper()
	b, err := os.ReadFile("../../VERSION")
	if err != nil {
		t.Fatal(err)
	}
	return strings.TrimSpace(string(b))
}

func candidate(t *testing.T) string {
	t.Helper()
	return strings.Replace(releaseVersion(t), "-rc.", "_rc", 1)
}

func fixturePins(t *testing.T, digest string) string {
	sum := platform.SHA256Hex([]byte("fixture"))
	return "apk," + releaseVersion(t) + "," + candidate(t) + "-r1,1,x86_64,homenet-access-" + candidate(t) + "-r1-x86_64.apk,4,100," + digest + "," + sum + "," + sum + ";"
}

type accessFake struct {
	t                 *testing.T
	host              accessHost
	fault             string
	downloads, writes int
	path              string
}

func (f *accessFake) Run(_ context.Context, name string, args []string, stdin []byte) ([]byte, []byte, int, error) {
	f.t.Helper()
	cmd := name + " " + strings.Join(args, " ")
	var out string
	switch {
	case name == "apk" && strings.Contains(cmd, " query --installed "):
		target := args[len(args)-1]
		out = "[]"
		if (target != "homenet-access" || f.writes > 0) && !(target == "tailscale" && f.fault == "tailscale") {
			version := candidate(f.t) + "-r1"
			if f.fault == "old" && target == "homenet-access" {
				version = "4.13.1-r1"
			}
			status := []string{"installed"}
			if target == "homenet-access" && f.fault == "broken" {
				status = append(status, "broken-script")
			}
			b, _ := json.Marshal([]any{map[string]any{"name": target, "version": version, "arch": "x86_64", "status": status}})
			out = string(b)
		}
	case cmd == "tailscale version":
		if cmd == "tailscale version" && (f.fault == "memory" || f.fault == "space") {
			f.t.Fatal("ran Tailscale before resource checks")
		}
	case name == "curl":
		f.downloads++
		if strings.Contains(cmd, "fixture-pass") {
			f.t.Fatal("credential in argv")
		}
		if f.downloads == 1 {
			if !strings.Contains(cmd, "--noproxy *") || len(stdin) != 0 {
				f.t.Fatal("direct route")
			}
			switch f.fault {
			case "proxy", "twice", "unavailable":
				os.WriteFile(args[len(args)-2], []byte("cut"), 0600)
				return nil, nil, 28, nil
			case "cert":
				return nil, nil, 60, nil
			case "size":
				return nil, nil, 63, nil
			case "notfound":
				return nil, nil, 22, nil
			}
		} else {
			if f.downloads != 2 || !strings.Contains(cmd, "--proxy http://127.0.0.1:7890") || !strings.Contains(string(stdin), "fixture-pass") {
				f.t.Fatal("proxy request")
			}
			if f.fault == "twice" {
				return nil, nil, 52, nil
			}
		}
		if args[0] != "-q" || args[len(args)-1] != "https://github.com/nbsean/HomeNet/releases/download/v"+releaseVersion(f.t)+"/homenet-v"+releaseVersion(f.t)+"-openwrt-apk-x86_64.tar" ||
			!strings.Contains(cmd, "--proto =https --proto-redir =https") || !strings.Contains(cmd, "--max-filesize 4194308") {
			f.t.Fatal("curl arguments")
		}
		f.path = strings.TrimSuffix(args[len(args)-2], ".tar")
		data := "good"
		if f.fault == "download" {
			return nil, []byte("sensitive stderr"), 1, nil
		}
		if f.fault == "checksum" {
			data = "evil"
		}
		var buf bytes.Buffer
		w := tar.NewWriter(&buf)
		for _, member := range []string{"core", "homenet-access-" + candidate(f.t) + "-r1-x86_64.apk", "web", "luci", "sha256sums"} {
			if err := w.WriteHeader(&tar.Header{Name: member, Size: int64(len(data)), Mode: 0644, Format: tar.FormatUSTAR}); err != nil {
				f.t.Fatal(err)
			}
			if _, err := w.Write([]byte(data)); err != nil {
				f.t.Fatal(err)
			}
		}
		if err := w.Close(); err != nil {
			f.t.Fatal(err)
		}
		if err := os.WriteFile(f.path+".tar", buf.Bytes(), 0600); err != nil {
			f.t.Fatal(err)
		}
	case name == "apk" && strings.HasSuffix(cmd, " verify "+f.path):
		if f.fault == "bad-signature" {
			return nil, nil, 1, nil
		}
	case name == "apk" && strings.HasSuffix(cmd, " add --simulate "+f.path):
		if f.fault == "preflight" {
			return nil, nil, 1, nil
		}
		if f.fault == "swap" {
			os.WriteFile(f.path, []byte("swap"), 0600)
		}
		if f.fault == "pending" {
			os.WriteFile(filepath.Join(f.host.etc, "ts-exit-pending"), nil, 0600)
		}
	case name == "apk" && strings.HasSuffix(cmd, " add "+f.path):
		if b, err := os.ReadFile(f.host.pending()); err != nil || string(b) != platform.SHA256Hex([]byte("good")) {
			f.t.Fatal("missing write checkpoint")
		}
		f.writes++
		if f.fault == "package" {
			return nil, nil, 1, nil
		}
		if f.fault != "verify" {
			for _, p := range []string{f.host.bin, f.host.init} {
				if e := os.WriteFile(p, []byte("fixture"), 0755); e != nil {
					f.t.Fatal(e)
				}
			}
		}
	default:
		f.t.Fatalf("unexpected command %s", cmd)
	}
	return []byte(out), nil, 0, nil
}
func installAccessPublicKey(t *testing.T, root string) {
	t.Helper()
	dir := filepath.Join(root, "keys.d")
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	key, err := os.ReadFile("../../packaging/apk/keys/homenet.pub")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "homenet.pub"), key, 0644); err != nil {
		t.Fatal(err)
	}
}

func TestAccessInstall(t *testing.T) {
	old := accessPins
	defer func() { accessPins = old }()
	digest := platform.SHA256Hex([]byte("good"))
	accessPins = fixturePins(t, digest)
	if pinnedAccess(apk.Driver{}, candidate(t)+"-r1", "other", accessPins).digest != "" || pinnedAccess(apk.Driver{}, "4.13.2-r1", "x86_64", accessPins).digest != "" {
		t.Fatal("foreign package selected")
	}
	for _, fault := range []string{"ok", "memory", "space", "tailscale", "download", "checksum", "preflight", "swap", "pending", "package", "verify", "existing", "proxy", "twice", "unavailable", "cert", "size", "notfound"} {
		t.Run(fault, func(t *testing.T) {
			root := t.TempDir()
			t.Setenv("HOMENET_BACKUP_DIR", root)
			t.Setenv("HOMENET_RUN_DIR", root)
			t.Setenv("HOMENET_ETC", root)
			f := &accessFake{t: t, fault: fault}
			installAccessPublicKey(t, root)
			h := accessHost{backend: apk.Driver{}, run: f, etc: root, bin: filepath.Join(root, "bin"), init: filepath.Join(root, "init"), tmp: root, ctx: t.Context(), resources: func(p accessPackage) string {
				if fault == "memory" || fault == "space" {
					return fault
				}
				return ""
			}}
			f.host = h
			if fault == "existing" {
				os.Symlink("absent", h.bin)
			}
			view := h.manage(map[string]any{"action": "status"})
			if view["state"] != "missing" || f.downloads != 0 || f.writes != 0 {
				t.Fatal(view)
			}
			if fault == "ok" {
				if view["revision"] != digest {
					t.Fatal(view)
				}
				for _, q := range []map[string]any{
					{"action": "install", "revision": digest},
					{"action": "install", "revision": "stale", "confirm": true},
					{"action": "install", "revision": digest, "confirm": true, "url": "https://example.invalid"},
					{"action": "install", "revision": digest, "confirm": false},
				} {
					h.manage(q)
				}
				if f.downloads != 0 || f.writes != 0 {
					t.Fatal("unconfirmed install")
				}
			}
			q := map[string]any{"action": "install", "confirm": true, "revision": digest}
			worker := accessWorker{accessHost: h, proxy: func(context.Context) (policy.Endpoints, bool) {
				if fault != "proxy" && fault != "unavailable" && fault != "twice" {
					t.Fatal("must not retry this error")
				}
				return policy.Endpoints{MixedConnectHost: "127.0.0.1", MixedPort: 7890, ProxyAuth: "fixture:fixture-pass"}, fault != "unavailable"
			}}
			result := worker.execute(digest)
			if fault == "proxy" || fault == "twice" {
				if f.downloads != 2 {
					t.Fatal("retry count")
				}
			}
			expected := fault
			if fault == "swap" {
				expected = "checksum"
			}
			if fault == "pending" {
				expected = "existing"
			}
			switch fault {
			case "twice", "unavailable", "cert", "size", "notfound":
				expected = "download"
			}
			if fault == "ok" || fault == "proxy" {
				if result != "" || exists(h.pending()) {
					t.Fatal(result)
				}
				h.manage(q)
			} else if result != expected {
				t.Fatal(result)
			}
			n := 0
			if fault == "ok" || fault == "proxy" || fault == "verify" || fault == "package" {
				n = 1
			}
			if f.writes != n {
				t.Fatalf("writes %d", f.writes)
			}
			if f.path != "" && (exists(f.path) || exists(f.path+".tar")) {
				t.Fatal("leftover download")
			}
		})
	}
}

func TestAccessLostWorker(t *testing.T) {
	old := accessPins
	defer func() { accessPins = old }()
	pin := platform.SHA256Hex([]byte("good"))
	accessPins = fixturePins(t, pin)
	root := t.TempDir()
	t.Setenv("HOMENET_BACKUP_DIR", root)
	t.Setenv("HOMENET_RUN_DIR", root)
	f := &accessFake{t: t}
	installAccessPublicKey(t, root)
	h := accessHost{backend: apk.Driver{}, run: f, etc: root, init: filepath.Join(root, "init"), bin: filepath.Join(root, "bin"), tmp: root, resources: func(accessPackage) string { return "" }, ctx: t.Context()}
	f.host = h
	write := func(path, data string) {
		t.Helper()
		if err := os.WriteFile(path, []byte(data), 0700); err != nil {
			t.Fatal(err)
		}
	}
	status := func() map[string]any { return h.manage(map[string]any{"action": "status"}) }
	write(h.pending(), strings.Repeat("z", 64))
	if v := status(); v["install_error"] != "verify" {
		t.Fatal(v)
	}
	write(h.pending(), platform.SHA256Hex([]byte("older release")))
	if v := status(); v["install_error"] != "interrupted" || v["revision"] != pin {
		t.Fatal(v)
	}
	id := "t-20261219T100000Z-12345678"
	if err := os.Mkdir(filepath.Join(root, "tasks"), 0700); err != nil {
		t.Fatal(err)
	}
	write(h.handle(), id)
	write(filepath.Join(root, "tasks", id+".json"), `{"task_id":"`+id+`","state":"failed","reason":"download","action":"access_install"}`)
	if v := status(); v["install_error"] != "download" || v["revision"] != pin {
		t.Fatal(v)
	}
	write(h.bin, "partial")
	if v := status(); v["install_error"] != "verify" || v["revision"] != nil {
		t.Fatal(v)
	}
	f.writes = 1
	write(h.init, "complete")
	write(h.pending(), "wrong")
	if v := status(); v["install_error"] != "verify" {
		t.Fatal(v)
	}
	write(h.pending(), platform.SHA256Hex([]byte("older release")))
	if v := status(); v["install_error"] != "verify" {
		t.Fatal(v)
	}
	write(h.bin, "fixture")
	write(h.init, "fixture")
	f.fault = "old"
	if v := status(); v["install_error"] != "version" {
		t.Fatal(v)
	}
	f.fault = ""
	if v := status(); v != nil || exists(h.pending()) || f.downloads != 0 || f.writes != 1 {
		t.Fatal("confirmed write must not run twice", v)
	}
}

func TestAccessTaskResume(t *testing.T) {
	dir := t.TempDir()
	h := accessHost{tmp: dir, ctx: t.Context(), etc: dir, bin: filepath.Join(dir, "bin")}
	id := "t-20261219T100000Z-12345678"
	if err := os.Mkdir(filepath.Join(dir, "tasks"), 0700); err != nil {
		t.Fatal(err)
	}
	os.WriteFile(h.handle(), []byte(id), 0600)
	file := filepath.Join(dir, "tasks", id+".json")
	data := "{\"task_id\":\"" + id + "\",\"state\":\"queued\",\"action\":\"access_install\",\"accepted_at\":\"" + time.Now().UTC().Format(time.RFC3339) + "\",\"log_tail\":[\"proxy\"]}"
	os.WriteFile(file, []byte(data), 0600)
	for i := 0; i < 2; i++ {
		if s := h.manage(map[string]any{"action": "status"}); s["state"] != "installing" || s["stage"] != "proxy" {
			t.Fatal(s)
		}
	}
	if q := h.manage(map[string]any{"action": "install"}); q["code"] != "E_BUSY" {
		t.Fatal(q)
	}
	if v, err := task.Get(dir, id); err != nil || v.State != task.Queued {
		t.Fatal(v, err)
	}
}

func TestAccessCancelBeforeWrite(t *testing.T) {
	old := accessPins
	defer func() { accessPins = old }()
	pin := platform.SHA256Hex([]byte("good"))
	accessPins = fixturePins(t, pin)
	root := t.TempDir()
	t.Setenv("HOMENET_BACKUP_DIR", root)
	t.Setenv("HOMENET_RUN_DIR", root)
	f := &accessFake{t: t}
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	log := new(bytes.Buffer)
	installAccessPublicKey(t, root)
	h := accessHost{backend: apk.Driver{}, run: f, etc: root, init: filepath.Join(root, "init"), bin: filepath.Join(root, "bin"), tmp: root, resources: func(accessPackage) string { return "" }, ctx: ctx}
	f.host = h
	worker := accessWorker{accessHost: h, log: log}
	if s := worker.execute(pin); s != "interrupted" || f.writes != 0 || exists(h.pending()) || exists(h.path()) {
		t.Fatal(s)
	}
	if strings.Contains(log.String(), pin) {
		t.Fatal("pin in progress")
	}
}

func TestAccessUpgradeFence(t *testing.T) {
	root := t.TempDir()
	t.Setenv("HOMENET_RUN_DIR", root)
	t.Setenv("HOMENET_BACKUP_DIR", root)
	h := accessWorker{accessHost: accessHost{etc: root, ctx: t.Context()}}
	lock, err := platform.TryLockFile(filepath.Join(root, ".homenet.lock"))
	if err != nil {
		t.Fatal(err)
	}
	if result := h.execute("unused"); result != "busy" {
		t.Fatal(result)
	}
	lock.Close()
	if err := os.Mkdir(filepath.Join(root, "upgrade.guard"), 0700); err != nil {
		t.Fatal(err)
	}
	if result := h.execute("unused"); result != "busy" {
		t.Fatal(result)
	}
	if _, err := task.Start(task.StartSpec{Dir: root, Action: "access_install"}); err != task.ErrBusy {
		t.Fatal(err)
	}
}
