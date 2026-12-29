// Package surface is the process entry point and the only package allowed to
// write to stdout/stderr. It dispatches rpcd (installed or __rpcd test mode),
// __task-run and the native CLI, and it owns the JSON envelope, the
// stdin drain limit and the single-write stdout discipline.
package surface

import (
	"encoding/json"
	"errors"
	"os"
	goruntime "runtime"
	"runtime/debug"
	"strconv"
	"strings"
	"time"

	"github.com/nbsean/HomeNet/internal/intent"
	"github.com/nbsean/HomeNet/internal/platform"
	"github.com/nbsean/HomeNet/internal/policy"
	"github.com/nbsean/HomeNet/internal/redact"
	"github.com/nbsean/HomeNet/internal/runtime"
)

// rpcdPath is the literal argv[0] used when rpcd invokes the handler via its
// /usr/libexec/rpcd/homenet symlink.
const rpcdPath = "/usr/libexec/rpcd/homenet"

// A small cgroup can have a much larger /proc/meminfo than its own limit.
// Ignore absent, unlimited or malformed values. Never raise a mode ceiling
// or a stricter process limit, and don't export these settings to children.
func processMemory(ceiling int64) {
	if goruntime.GOOS == "linux" {
		cfg := platform.Config{MeminfoPath: "/proc/meminfo"}
		total, _, _ := cfg.Meminfo()
		kib, _ := strconv.ParseInt(total, 10, 64)
		if smallHost(kib, os.ReadFile) {
			if os.Getenv("GOMAXPROCS") == "" {
				goruntime.GOMAXPROCS(1)
			}
			if os.Getenv("GOGC") == "" {
				debug.SetGCPercent(75)
			}
			if os.Getenv("GOMEMLIMIT") == "" {
				ceiling = min(ceiling, 32<<20)
			}
		}
	}
	debug.SetMemoryLimit(min(ceiling, debug.SetMemoryLimit(-1)))
}

func smallHost(kib int64, read func(string) ([]byte, error)) bool {
	if kib > 0 && kib <= 512<<10 {
		return true
	}
	for _, path := range []string{"/sys/fs/cgroup/memory.max", "/sys/fs/cgroup/memory/memory.limit_in_bytes"} {
		if b, err := read(path); err == nil {
			n, _ := strconv.ParseInt(strings.TrimSpace(string(b)), 10, 64)
			return n > 0 && n <= 512<<20
		}
	}
	return false
}

// Listing static method signatures has no workload to tune.
func dispatchRPC(args []string) int {
	if len(args) == 1 && args[0] == "list" {
		debug.SetMemoryLimit(min(24<<20, debug.SetMemoryLimit(-1)))
	} else {
		processMemory(24 << 20)
	}
	return rpcdMain(args)
}

// Main dispatches on argv (blueprint §1.1, first match wins). It returns the
// process exit code. Mode ceilings are 24 MiB for rpcd and 64 MiB for
// __task-run and the CLI, with lower limits on small Linux hosts.
func Main(args []string) int {
	switch {
	case len(args) > 0 && args[0] == rpcdPath:
		return dispatchRPC(args[1:])
	case len(args) > 1 && args[1] == "__rpcd":
		return dispatchRPC(args[2:])
	case len(args) == 2 && (args[1] == "__media-check" || args[1] == "__media-hint" || args[1] == "__media-burst"):
		processMemory(24 << 20)
		platform.SetUmask077()
		return checkMedia(args[1])
	case len(args) == 2 && args[1] == "__boot-relay":
		processMemory(24 << 20)
		platform.SetUmask077()
		return bootRelay()
	case len(args) == 2 && args[1] == "__cfg-recover":
		if intent.Recover(cfgDir()) != nil {
			return 1
		}
		return 0
	case len(args) > 1 && args[1] == "__task-run":
		return taskRunMain(args[2:])
	}
	var rest []string
	if len(args) > 1 {
		rest = args[1:]
	}
	if len(rest) == 2 && rest[0] == "sync" && rest[1] == "--public-plan" {
		return cliMain(rest)
	}
	if err := intent.Recover(cfgDir()); err != nil {
		if errors.Is(err, platform.ErrLocked) {
			return emitError("config", "E_BUSY", "task_busy")
		}
		return emitError("config", "E_RECOVERY_REQUIRED", "configuration_unavailable")
	}
	return cliMain(rest)
}

func rpcdMain(args []string) int {
	if len(args) == 0 {
		return emitError("", "E_USAGE", "usage")
	}
	switch args[0] {
	case "list":
		sig := rpcdSignatures()
		for _, table := range cfgTables {
			addCfgSignatures(sig, table)
		}
		addVPSSignatures(sig)
		return writeJSON(sig)
	case "call":
		if len(args) < 2 {
			return emitError("", "E_USAGE", "usage")
		}
		method := args[1]
		switch method {
		case "task_status":
			return callTaskStatus()
		case "public_result":
			return publicResult()
		case "task_start_public":
			return startPublic()
		}
		// Package comparisons and rule inspections must not recover a
		// pending transaction. The other reads use ReadFence.
		if method == "intent_get" || method == "secret_list" || method == "network_review" || method == "service_rules" {
			return callCfg(method)
		}
		if err := intent.Recover(cfgDir()); err != nil {
			drainStdin()
			if errors.Is(err, platform.ErrLocked) {
				return emitCfg(method, cfgErr(codeBusy))
			}
			return emitCfg(method, cfgErr("E_RECOVERY_REQUIRED"))
		}
		switch {
		case method == "status" || method == "snapshots":
			drainStdin()
			return callMethod(method)
		case method == vpsRenewMethod || method == vpsDiscoverMethod || method == vpsNodesMethod: // B4, B3b, v2.2.0: same typed parameters + secret pipe
			return callVPSTask(method)
		}
		for i := range taskStartActions {
			t := &taskStartActions[i]
			if t.method == method {
				return callTaskStart(method, t.action)
			}
		}
		return callCfg(method)
	default:
		return emitError(args[0], "E_USAGE", "usage")
	}
}

// drainStdin consumes at most 64 KiB then discards up to a further 1 MiB so a
// hostile/garbage stdin can never block the read-only handler.
func drainStdin() {
	const limit = 64*1024 + 1024*1024
	buf := make([]byte, 64*1024)
	total := 0
	for total < limit {
		n, err := os.Stdin.Read(buf)
		total += n
		if err != nil || n == 0 {
			return
		}
	}
}

func callMethod(method string) int {
	cfg := platform.Load()
	var body map[string]any
	errCode := ""

	switch method {
	case "status":
		body = runtime.Status(cfg)
	case "snapshots":
		body, errCode = runtime.Snapshots(cfg)
	}

	if errCode != "" {
		emitError(method, errCode, "snapshot_dir_unavailable")
		return 0
	}

	out := map[string]any{
		"ok":             true,
		"schema_version": policy.SchemaVersion,
		"method":         method,
		"source":         policy.Source,
		"collected_at":   nowUTC(),
	}
	for k, v := range body {
		out[k] = v
	}
	if method == "status" {
		addContract(out, statusCapabilities()) // B4 contract + B1 contract_max / capabilities (rpcd_ro_contract.go)
	}
	return writeJSON(out)
}

// emitError writes a contract 3 failure: code + an ASCII detail_code (the
// envelope repeats both).
func emitError(method, code, detailCode string) int {
	writeJSON(map[string]any{
		"ok":             false,
		"schema_version": policy.SchemaVersion,
		"method":         redact.StripCRLF(redact.Redact(method)),
		"code":           code,
		"detail_code":    detailCode,
	})
	return 1
}

// v1.6.0 byte budget: kept out of line (called from many sites; inlining
// copies cost several KiB of router binary).
//
//go:noinline
func writeJSON(v map[string]any) int {
	addEnvelope(v) // contract 3 mandatory envelope (rpcd_ro_envelope.go); no-op without "ok"
	b, err := json.Marshal(v)
	if err != nil {
		return 1
	}
	writeJSONBytes(b)
	return 0
}

func writeJSONBytes(b []byte) {
	os.Stdout.Write(b)
	os.Stdout.WriteString("\n")
}

func nowUTC() string {
	return time.Now().UTC().Format("2006-01-02T15:04:05Z")
}
