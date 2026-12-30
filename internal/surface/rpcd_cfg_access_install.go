// SPDX-License-Identifier: GPL-3.0-or-later
package surface

import (
	"context"
	"github.com/nbsean/HomeNet/internal/pkgmgr"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/nbsean/HomeNet/internal/platform"
)

// Populated by the release builder after packaging the companion packages.
// A local build without trusted pins cannot install downloaded packages.
var accessPins string

// Core, Web, LuCI and USTAR overhead in addition to the pinned companion.
const bundleAllowance = 4 << 20

type accessPackage struct {
	version, arch, digest, program, service, release, file string
	size, installed                                        int
}

type accessHost struct {
	backend             pkgmgr.Backend
	run                 platform.Runner
	etc, bin, init, tmp string
	resources           func(accessPackage) string
	ctx                 context.Context
}

func newAccessHost() accessHost {
	return accessHost{run: platform.ExecRunner{}, etc: cfgDir(), bin: "/usr/bin/homenet-access",
		init: "/etc/init.d/homenet-access", tmp: platform.TaskRunDir(), resources: accessResources,
		ctx: context.Background()}
}

func accessResources(pkg accessPackage) string {
	staging := 2*pkg.size + bundleAllowance
	kb, ok := platform.AvailableKB(platform.MeminfoPath())
	if !ok || kb < 24576+(staging+1023)/1024 {
		return "memory"
	}
	mount := "/"
	if exists("/overlay") {
		mount = "/overlay"
	}
	flash, err := platform.Statfs(mount)
	temp, e := platform.Statfs("/tmp")
	// The task slot is normally tmpfs. Check it too if it is a separate mount.
	dir := platform.TaskRunDir()
	if !exists(dir) {
		dir = filepath.Dir(dir)
	}
	slot, se := platform.Statfs(dir)
	if se != nil || slot.AvailableBytes < uint64(staging)+(2<<20) {
		return "space"
	}
	if err != nil || e != nil || flash.AvailableBytes < uint64(pkg.installed)+(2<<20) ||
		temp.AvailableBytes < uint64(staging)+(2<<20) {
		return "space"
	}
	return ""
}

func (h *accessHost) command(name string, args ...string) (string, bool) {
	ctx, cancel := context.WithTimeout(h.ctx, 25*time.Second)
	defer cancel()
	out, _, rc, err := h.run.Run(ctx, name, args, nil)
	return string(out), err == nil && rc == 0
}

func (h *accessHost) driver() pkgmgr.Backend {
	if h.backend == nil {
		h.backend = pkgmgr.Selected(h.command)
	}
	return h.backend
}
func (h *accessHost) installed(name string) (string, string) {
	if b := h.driver(); b != nil {
		if v, a, ok := b.Installed(name, h.command); ok {
			return v, a
		}
	}
	return "", ""
}
func (h *accessHost) absent() bool {
	if b := h.driver(); b != nil {
		v, a, ok := b.Installed("homenet-access", h.command)
		return ok && v == "" && a == ""
	}
	return false
}

func pinnedAccess(b pkgmgr.Backend, version, arch, pins string) accessPackage {
	var result accessPackage
	if b == nil {
		return result
	}
	for _, entry := range strings.Split(pins, ";") {
		f := strings.Split(entry, ",")
		if len(f) != 11 || f[0] != b.Format() || f[2] != version || f[4] != arch {
			continue
		}
		size, e := strconv.Atoi(f[6])
		installed, err := strconv.Atoi(f[7])
		if result.digest != "" || e != nil || err != nil || size <= 0 || size > 8<<20 || installed <= 0 || installed > 32<<20 ||
			strings.Trim(f[1], "0123456789.rc-") != "" || f[1] == "" || strings.Contains(f[1], "..") ||
			strings.Trim(arch, "abcdefghijklmnopqrstuvwxyz0123456789_-") != "" || arch == "" ||
			f[3] == "" || f[3][0] == '0' || strings.Trim(f[3], "0123456789") != "" || !b.Match(version, f[1], f[3], arch, f[5]) {
			return accessPackage{}
		}
		for _, d := range f[8:] {
			if len(d) != 64 || strings.Trim(d, "0123456789abcdef") != "" {
				return accessPackage{}
			}
		}
		result = accessPackage{version: version, arch: arch, digest: f[8], program: f[9], service: f[10], release: f[1], file: f[5], size: size, installed: installed}
	}
	return result
}

func (h *accessHost) check(pkg accessPackage) string {
	for _, p := range []string{h.bin, h.init, platform.JoinPath(h.etc, "ts-exit-boot"), platform.JoinPath(h.etc, "ts-exit-pending")} {
		if _, e := os.Lstat(p); !os.IsNotExist(e) {
			return "existing"
		}
	}
	if !h.absent() {
		return "existing"
	}
	// Reject low headroom before launching even the Tailscale version check.
	if reason := h.resources(pkg); reason != "" {
		return reason
	}
	if v, _ := h.installed("tailscale"); v == "" {
		return "tailscale"
	}
	if _, ok := h.command("tailscale", "version"); !ok {
		return "tailscale"
	}
	return h.resources(pkg)
}

func (h *accessHost) selected() (accessPackage, string) {
	version, arch := h.installed("homenet")
	pkg := pinnedAccess(h.driver(), version, arch, accessPins)
	if pkg.digest == "" {
		return pkg, "unsupported"
	}
	return pkg, ""
}

func (h *accessHost) plan() (accessPackage, string) {
	pkg, reason := h.selected()
	if reason != "" {
		return pkg, reason
	}
	return pkg, h.check(pkg)
}

func installedExecutable(f os.FileInfo, e error) bool {
	return e == nil && f.Mode().IsRegular() && f.Size() > 0 && f.Mode().Perm()&0111 != 0
}

func (h *accessHost) verified(pkg accessPackage) bool {
	v, a := h.installed("homenet-access")
	match := func(path, want string) bool {
		if !installedExecutable(os.Lstat(path)) {
			return false
		}
		got, err := platform.RegularSHA256(path, pkg.installed)
		return err == nil && got == want
	}
	return v == pkg.version && a == pkg.arch && match(h.bin, pkg.program) && match(h.init, pkg.service)
}

func (h *accessHost) pending() string { return platform.JoinPath(h.etc, ".access-install-pending") }
func (h *accessHost) path() string {
	suffix := ""
	if b := h.driver(); b != nil {
		suffix = b.Suffix()
	}
	return platform.JoinPath(h.tmp, "homenet-access"+suffix)
}

// After a lost runner the package manager may still be alive. Only a confirmed
// installation or a provably empty target can leave the uncertain state.
// Never run a partly installed management binary.
func (h *accessHost) reconcile() string {
	pin, err := platform.ReadRegularFile(h.pending(), 64)
	if os.IsNotExist(err) {
		return ""
	}
	if err != nil || len(pin) != 64 || strings.Trim(string(pin), "0123456789abcdef") != "" {
		return "verify"
	}
	if live, known := platform.ProcArgvRunning(h.path()); live || !known {
		return "verify"
	}
	pkg, reason := h.selected()
	// A previous package may have left its checkpoint across an upgrade.
	// The marker never authorizes a write. Only current payload hashes
	// can confirm a completed install, even when the pin itself matches.
	if reason != "" {
		return "verify"
	}
	if h.verified(pkg) {
		return ""
	}
	if v, a := h.installed("homenet-access"); v != "" && (v != pkg.version || a != pkg.arch) {
		return "version"
	}
	if !h.absent() {
		return "verify"
	}
	for _, p := range []string{h.bin, h.init} {
		if _, err := os.Lstat(p); !os.IsNotExist(err) {
			return "verify"
		}
	}
	return "interrupted"
}

func missingAccess(reason string) map[string]any {
	return map[string]any{"state": "missing", "install_error": reason}
}
