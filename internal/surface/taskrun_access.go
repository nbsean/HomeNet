// SPDX-License-Identifier: GPL-3.0-or-later
package surface

import (
	"archive/tar"
	"context"
	"github.com/nbsean/HomeNet/internal/pkgmgr"
	"io"
	"os"
	"runtime/debug"
	"strconv"
	"strings"
	"time"

	"github.com/nbsean/HomeNet/internal/intent"
	"github.com/nbsean/HomeNet/internal/platform"
	"github.com/nbsean/HomeNet/internal/policy"
	"github.com/nbsean/HomeNet/internal/runtime"
	"github.com/nbsean/HomeNet/internal/task"
)

type accessWorker struct {
	accessHost
	log   io.Writer
	proxy func(context.Context) (policy.Endpoints, bool)
}

func accessProxy(ctx context.Context) (policy.Endpoints, bool) {
	cfg := platform.Load()
	_, path := cfg.RunningCore(cfg.ResolveAuditConfig())
	if path == "" {
		return policy.Endpoints{}, false
	}
	ep, reason := (runtime.ProbeEnv{Run: platform.ExecRunner{}}).ResolveEndpoints(ctx, path)
	return ep, reason == "" && ep.HasMixed()
}

func (h *accessWorker) stage(name string) {
	if h.log != nil {
		io.WriteString(h.log, name+"\n")
	}
}

// Never use an archive path as a filesystem path. The core pins the exact
// companion bytes independently of the release manifest and the transport.
func stageCompanion(pkg accessPackage, path string) string {
	src, err := os.Open(path + ".tar")
	if err != nil {
		return "download"
	}
	defer src.Close()
	reader := tar.NewReader(io.LimitReader(src, int64(pkg.size+bundleAllowance)))
	found := false
	for i := 0; i < 5; i++ {
		entry, err := reader.Next()
		if err != nil || entry.Format != tar.FormatUSTAR || entry.Typeflag != tar.TypeReg ||
			strings.ContainsAny(entry.Name, "/\\") || strings.Contains(entry.Name, "..") {
			return "checksum"
		}
		if entry.Name != pkg.file {
			continue
		}
		if found || entry.Size != int64(pkg.size) {
			return "checksum"
		}
		dst, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
		if err != nil {
			return "space"
		}
		n, err := io.Copy(dst, reader)
		if dst.Close() != nil || err != nil || n != entry.Size {
			return "checksum"
		}
		found = true
	}
	if _, err := reader.Next(); !found || err != io.EOF {
		return "checksum"
	}
	return ""
}

// Only transport failures qualify for one retry. Never retry an HTTP,
// certificate, file size, local I/O or digest error using another route.
func (h *accessWorker) download(pkg accessPackage, path string) string {
	format := pkg.file[strings.LastIndexByte(pkg.file, '.')+1:]
	url := "https://github.com/nbsean/HomeNet/releases/download/v" + pkg.release + "/homenet-v" + pkg.release + "-openwrt-" + format + "-" + pkg.arch + ".tar"
	archive := path + ".tar"
	defer os.Remove(archive)
	if err := os.Remove(archive); err != nil && !os.IsNotExist(err) {
		return "space"
	}
	fetch := func(route []string, auth []byte) int {
		ctx, stop := context.WithTimeout(h.ctx, 25*time.Second)
		defer stop()
		args := append([]string{"-q", "-fsSL", "--proto", "=https", "--proto-redir", "=https", "--max-redirs", "5", "--connect-timeout", "5", "--max-time", "20", "--max-filesize", strconv.Itoa(pkg.size + bundleAllowance)}, route...)
		_, _, rc, err := h.run.Run(ctx, "curl", append(args, "-o", archive, url), auth)
		if err != nil || ctx.Err() != nil {
			return -1
		}
		return rc
	}
	h.stage("direct")
	switch fetch([]string{"--noproxy", "*"}, nil) {
	case 0:
		return stageCompanion(pkg, path)
	case 5, 6, 7, 16, 18, 28, 35, 52, 55, 56, 92:
	default:
		return "download"
	}
	if h.ctx.Err() != nil {
		return "interrupted"
	}
	if err := os.Remove(archive); err != nil && !os.IsNotExist(err) {
		return "space"
	}
	if reason := h.resources(pkg); reason != "" {
		return reason
	}
	ctx, stop := context.WithTimeout(h.ctx, 5*time.Second)
	defer stop()
	ep, ok := h.proxy(ctx)
	if !ok || ctx.Err() != nil {
		return "download"
	}
	h.stage("proxy")
	auth := ep.ProxyConfig()
	defer clear(auth)
	host := ep.MixedConnectHost
	if strings.Contains(host, ":") && host[0] != '[' {
		host = "[" + host + "]"
	}
	if fetch([]string{"-K", "-", "--noproxy", "", "--proxy", "http://" + host + ":" + strconv.Itoa(ep.MixedPort)}, auth) != 0 {
		return "download"
	}
	return stageCompanion(pkg, path)
}

// The task slot protects the private staging file. The configuration
// lock covers the final live recheck and write, never the network wait.
func (h *accessWorker) install(pkg accessPackage) string {
	path := h.path()
	if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
		return "space"
	}
	defer os.Remove(path)
	if reason := h.download(pkg, path); reason != "" {
		return reason
	}
	h.stage("check")
	verify := func() bool {
		hash, err := platform.RegularSHA256(path, pkg.size)
		return err == nil && hash == pkg.digest
	}
	if !verify() {
		return "checksum"
	}
	if reason := h.resources(pkg); reason != "" {
		return reason
	}
	driver := h.driver()
	keys := pkgmgr.Keys(h.etc)
	if driver == nil || !driver.Preflight(path, keys, h.command) {
		return "preflight"
	}
	unlock, err := intent.Lock(h.etc)
	if err != nil {
		return "busy"
	}
	defer unlock()
	paths := platform.LoadPaths()
	if platform.Upgrading() || exists(paths.Pending) || exists(paths.TXState) {
		return "busy"
	}
	next, reason := h.plan()
	if reason != "" {
		return reason
	}
	if next != pkg || !verify() {
		return "checksum"
	}
	if h.ctx.Err() != nil {
		return "interrupted"
	}
	if left, ok := h.ctx.Deadline(); ok && time.Until(left) < 30*time.Second {
		return "interrupted"
	}
	if err := platform.WriteFileAtomic(h.pending(), []byte(pkg.digest), 0600); err != nil {
		return "space"
	}
	h.stage("install")
	bin, args := driver.Command(path, keys)
	_, _, rc, e := h.run.Run(context.Background(), bin, args, nil)
	if e != nil || rc != 0 {
		return "package"
	}
	h.stage("verify")
	if !h.verified(pkg) || os.Remove(h.pending()) != nil {
		return "verify"
	}
	return ""
}

func (h *accessWorker) execute(revision string) string {
	h.stage("prepare")
	if err := platform.EnsurePrivateDir(h.etc); err != nil {
		return "space"
	}
	paths := platform.LoadPaths()
	if err := os.MkdirAll(paths.BackupDir, 0700); err != nil {
		return "busy"
	}
	lock, err := platform.TryLockFileNoFollow(platform.JoinPath(paths.BackupDir, ".homenet.lock"))
	if err != nil {
		return "busy"
	}
	defer lock.Close()
	if platform.Upgrading() || exists(paths.Pending) || exists(paths.TXState) {
		return "busy"
	}
	if reason := h.reconcile(); reason != "" && reason != "interrupted" {
		return reason
	}
	pkg, reason := h.plan()
	if reason != "" {
		return reason
	}
	if revision != pkg.digest {
		return "conflict"
	}
	return h.install(pkg)
}

func accessInstallAction(revision string) task.Action {
	return func(ctx context.Context, log io.Writer) task.Result {
		// Keep the original rpcd installer memory target in the detached runner.
		debug.SetMemoryLimit(min(24<<20, debug.SetMemoryLimit(-1)))
		h := accessWorker{accessHost: newAccessHost(), proxy: accessProxy, log: log}
		h.ctx = ctx
		if reason := h.execute(revision); reason != "" {
			return task.Result{ExitCode: 1, ResultCode: "ACCESS_INSTALL_FAILED", Reason: reason}
		}
		return task.Result{ResultCode: "ACCESS_INSTALLED"}
	}
}
