// SPDX-License-Identifier: GPL-3.0-or-later

package opkg

import (
	"github.com/nbsean/HomeNet/internal/platform"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
)

type Driver struct{}

func (Driver) Format() string { return "opkg" }
func (Driver) Suffix() string { return ".ipk" }
func info(root string) string {
	if d := os.Getenv("HOMENET_OPKG_INFO"); root == "" && d != "" {
		return d
	}
	return filepath.Join(root, "/usr/lib/opkg/info")
}
func (Driver) Present(root string) bool { s, e := os.Stat(info(root)); return e == nil && s.IsDir() }

var valid = sync.OnceValue(func() *regexp.Regexp { return regexp.MustCompile(`^[0-9]+(\.[0-9]+){1,3}(~rc[1-9][0-9]*)?(-[0-9]+)?$`) })

func (Driver) Metadata(root string, names []string) (map[string]string, bool) {
	out := make(map[string]string)
	for _, name := range names {
		b, err := platform.ReadRegularFile(filepath.Join(info(root), name+".control"), 8192)
		if os.IsNotExist(err) {
			continue
		}
		if err != nil {
			return nil, false
		}
		for _, ln := range strings.Split(string(b), "\n") {
			if v, ok := strings.CutPrefix(ln, "Version: "); ok {
				v = strings.TrimSpace(v)
				if name == "homenet" && !valid().MatchString(v) {
					return nil, false
				}
				if _, exists := out[name]; exists {
					return nil, false
				}
				out[name] = v
			}
		}
		if _, found := out[name]; !found && name != "homenet" {
			out[name] = ""
		}
	}
	return out, true
}
func (Driver) Installed(name string, q func(string, ...string) (string, bool)) (string, string, bool) {
	raw, ok := q("opkg", "status", name)
	if !ok {
		return "", "", false
	}
	if strings.TrimSpace(raw) == "" {
		return "", "", true
	}
	var version, arch string
	found, active := false, false
	for _, line := range strings.Split(raw, "\n") {
		key, value, _ := strings.Cut(line, ": ")
		switch key {
		case "Package":
			if found || value != name {
				return "", "", false
			}
			found = true
		case "Status":
			if active || !strings.HasPrefix(value, "install ") || !strings.HasSuffix(value, " installed") {
				return "", "", false
			}
			active = true
		case "Version":
			if version != "" {
				return "", "", false
			}
			version = value
		case "Architecture":
			if arch != "" {
				return "", "", false
			}
			arch = value
		}
	}
	if !found || !active || version == "" || arch == "" {
		return "", "", false
	}
	return version, arch, true
}
func (Driver) Match(v, release, rev, arch, file string) bool {
	return v == strings.Replace(release, "-rc.", "~rc", 1)+"-"+rev && file == "homenet-access_"+release+"-"+rev+"_"+arch+".ipk"
}
func (Driver) Preflight(p, _ string, q func(string, ...string) (string, bool)) bool {
	if s, ok := q("opkg", "list-installed", "homenet-access"); !ok || strings.TrimSpace(s) != "" {
		return false
	}
	_, ok := q("opkg", "--noaction", "install", p)
	return ok
}
func (Driver) Command(p, _ string) (string, []string) { return "opkg", []string{"install", p} }
