// SPDX-License-Identifier: GPL-3.0-or-later

package surface

import (
	"bufio"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/nbsean/HomeNet/internal/inbound"
	"github.com/nbsean/HomeNet/internal/platform"
	"github.com/nbsean/HomeNet/internal/vault"
)

// v1.5.0 PR L: the homenet-web console entry (enable switch + port), shared
// by the console itself and both LuCI front ends. web_config reads; it
// writes and spawns nothing. web_config_set writes ONLY the UCI options
// homenet_web.main.enabled / .port and restarts ONLY the homenet-web init
// script, detached after a short delay so the reply reaches a client that
// talks through that very instance. uhttpd.main (the LuCI web server),
// network, firewall and the proxy plugin are never touched. This file must
// not import txn or task.

var cfgWebMethods = []cfgMethod{
	{name: "web_config", run: runWebConfig},
	{name: "web_config_set", write: true, run: runWebConfigSet, params: []paramSpec{
		{"enabled", kindBool, true}, {"port", kindInt, true}}},
}

const webDefaultPort = 8090

// webAlwaysReserved: the LuCI web server ports and the default proxy core
// controller port (the console init script refuses the same three).
var webAlwaysReserved = []int{80, 443, 9090}

func webInit() string {
	if p := os.Getenv("HOMENET_WEB_INIT"); p != "" {
		return p
	}
	return "/etc/init.d/homenet-web"
}

func webRunning() bool {
	out, ok := cfgCommand("ubus", "call", "service", "list", `{"name":"homenet-web"}`)
	if !ok {
		return false
	}
	var sv map[string]struct {
		Instances map[string]struct {
			Running bool `json:"running"`
		} `json:"instances"`
	}
	if json.Unmarshal(out, &sv) != nil {
		return false
	}
	in, ok := sv["homenet-web"].Instances["homenet-web"]
	return ok && in.Running
}

var webAssets = [...]string{
	"index.html", "asset.txt", "app.css", "app.js", "api.js", "static.bin", "lang.js", "lang-en.js", "qr.js",
	"page-overview.js", "page-routes.js", "page-inbound.js", "page-vps.js", "page-maintenance.js",
}

// A modified UCI file survives package removal. Require the standalone
// console's own runtime files, independent of the optional LuCI view.
// This is a presence check, not a package integrity or health verdict.
func webPresent() bool {
	initPath := webInit()
	share := platform.ShareDir()
	paths := []string{
		initPath,
		platform.JoinPath(filepath.Dir(initPath), "../hotplug.d/iface/90-homenet-web"),
		platform.JoinPath(share, "../rpcd/acl.d/homenet-web.json"),
	}
	for _, name := range webAssets {
		paths = append(paths, filepath.Join(share, "www", name))
	}
	for _, p := range paths {
		info, err := os.Lstat(p)
		if err != nil || !info.Mode().IsRegular() || info.Size() == 0 || p == initPath && info.Mode()&0o111 == 0 {
			return false
		}
	}
	_, ok := cfgUCI("homenet_web.main")
	return ok
}

func runWebConfig(_ map[string]any) map[string]any {
	present := webPresent()
	en, _ := cfgUCI("homenet_web.main.enabled")
	port := webDefaultPort
	if s, ok := cfgUCI("homenet_web.main.port"); ok && s != "" {
		if n, err := strconv.Atoi(s); err == nil {
			port = n
		}
	}
	return map[string]any{
		"present": present, "enabled": present && en != "0", "port": port, "running": present && webRunning(),
		"reserved_ports": webReserved(),
	}
}

func runWebConfigSet(p map[string]any) map[string]any {
	enabled, _ := p["enabled"].(bool)
	port := asInt(p["port"])
	if port < 1024 || port > 65535 {
		return cfgFieldError("port", vault.CodeRange)
	}
	for _, r := range webReserved() {
		if r == port {
			return cfgFieldError("port", vault.CodeConflict)
		}
	}
	return withCfgLock(func(string) map[string]any {
		if !webPresent() {
			return cfgErr(codeNotFound)
		}
		en := "0"
		if enabled {
			en = "1"
		}
		for _, a := range [][]string{
			{"set", "homenet_web.main.enabled=" + en},
			{"set", "homenet_web.main.port=" + strconv.Itoa(port)},
			{"commit", "homenet_web"},
		} {
			if _, ok := cfgCommand("uci", a...); !ok {
				_, _ = cfgCommand("uci", "revert", "homenet_web")
				return cfgErr(codeInternal)
			}
		}
		webRestartDetached()
		return map[string]any{"enabled": enabled, "port": port, "restart": "scheduled"}
	})
}

// webRestartDetached restarts the console instance after the reply (sh -c
// sleep; restart) in its own session; only that init script is run.
func webRestartDetached() {
	delay := "1"
	if d := os.Getenv("HOMENET_WEB_RESTART_DELAY"); d != "" {
		if _, err := strconv.Atoi(d); err == nil {
			delay = d
		}
	}
	sh := "/bin/sh"
	_, _ = platform.SpawnDetached(sh, []string{"-c", `sleep "$1"; exec "$2" restart`, "sh", delay, webInit()}, os.Environ(), nil)
}

// webReserved: 80 / 443 / 9090, every listen port of the proxy core's live
// config (controller, mixed / socks / redir / tproxy / http, dns listen) and
// every enabled intent listener port. Read-only, best effort: unreadable
// sources add nothing (the init script still refuses 80 / 443 / 9090).
func webReserved() []int {
	seen := map[int]bool{}
	var out []int
	add := func(n int) {
		if n > 0 && n < 65536 && !seen[n] {
			seen[n] = true
			out = append(out, n)
		}
	}
	for _, n := range webAlwaysReserved {
		add(n)
	}
	for _, n := range coreConfigPorts() {
		add(n)
	}
	if v := readCfgView(); v.Code == "" {
		for _, l := range inbound.Listeners(v.Loaded.Doc) {
			add(l.Port)
		}
	}
	return out
}

// coreConfigPorts scans the top-level listen keys of the proxy core config
// named by openclash.config.config_path (no YAML library: key: value lines
// at indent 0, plus `listen:` under `dns:`).
func coreConfigPorts() []int {
	path, ok := cfgUCI("openclash.config.config_path")
	if !ok {
		return nil
	}
	f, err := os.Open(path)
	if err != nil {
		return nil
	}
	defer f.Close()
	var ports []int
	inDNS := false
	sc := bufio.NewScanner(io.LimitReader(f, 1<<20)) // the live config is far smaller
	for sc.Scan() {
		line := sc.Text()
		if line != "" && line[0] != ' ' && line[0] != '\t' {
			inDNS = strings.HasPrefix(line, "dns:")
		}
		k, v, ok := strings.Cut(strings.TrimSpace(line), ":")
		if !ok {
			continue
		}
		top := line != "" && line[0] != ' '
		switch {
		case top && (k == "port" || k == "mixed-port" || k == "socks-port" || k == "redir-port" || k == "tproxy-port"):
		case top && k == "external-controller":
		case inDNS && !top && k == "listen":
		default:
			continue
		}
		v = strings.Trim(strings.TrimSpace(v), `"'`)
		if i := strings.LastIndexByte(v, ':'); i >= 0 {
			v = v[i+1:]
		}
		if n, err := strconv.Atoi(v); err == nil {
			ports = append(ports, n)
		}
	}
	return ports
}

func asInt(v any) int {
	switch x := v.(type) {
	case float64:
		return int(x)
	case int:
		return x
	case json.Number:
		n, _ := x.Int64()
		return int(n)
	}
	return 0
}
