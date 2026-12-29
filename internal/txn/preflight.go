package txn

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"runtime/debug"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/nbsean/HomeNet/internal/compiler"
	"github.com/nbsean/HomeNet/internal/platform"
	"github.com/nbsean/HomeNet/internal/policy"
	"github.com/nbsean/HomeNet/internal/runtime"
)

func (e *Engine) nonRootRefused() bool {
	return !e.Env.ApplyAllowNonroot && platform.EUID() != 0
}

// preflightFor is the locked v4 preflight; it binds the generation.
func (e *Engine) preflightFor(ctx context.Context, md compiler.Mode) (string, bool) {
	if !e.applyV4Preflight(md) {
		return "", false
	}
	// Controlled plans hold the heavy slot and already validate the exact
	// private workspace in publicEnv and checkWorkspace.
	if e.public == nil && len(compiler.NaiveProfiles(e.v4.mode)) > 0 {
		if !e.naivePreflight(ctx, e.v4.mode) || !e.corePrecheck(ctx, e.v4.staged.Config) {
			return "", false
		}
	}
	gid := e.v4.staged.Manifest.GenerationID
	e.GenerationOut = gid
	return gid, true
}

// Adoption and apply must independently gate a changed or missing binary.
// Reuse only digest-bound synthetic results, never a previous version guess.
func (e *Engine) naivePreflight(ctx context.Context, md compiler.Mode) bool {
	profiles := compiler.NaiveProfiles(md)
	if len(profiles) == 0 {
		return true
	}
	bin := e.Env.CoreBin
	if !isExecutable(bin) {
		e.Err("naive_unknown: 未找到可执行内核")
		return false
	}
	slot, err := e.coreSlot(ctx)
	if err != nil {
		return false
	}
	defer slot.Close()
	probeCtx, finish := e.registerCheck(runtime.WithCoreDigest(ctx))
	defer finish()
	probeCtx, stop := watchPrecheck(probeCtx, readPressure)
	defer stop()
	env, err := runtime.CompileEnvProbe(probeCtx, e.runner(), runtime.SyncFeatureProbe(bin, false), md, bin, true, nil)
	if err != nil || probeCtx.Err() != nil {
		return false
	}
	for _, profile := range profiles {
		if result := env.Naive[profile]; result != "yes" {
			e.Err(naiveFailure(result))
			return false
		}
	}
	return true
}

func naiveFailure(code string) string {
	switch code {
	case "no", "naive_unsupported":
		return "naive_unsupported: 当前内核不支持 Naive 出站，请更换支持该功能的标准核心"
	case "memory", "naive_low_memory":
		return "naive_low_memory: 内存余量不足"
	case "failed", "naive_probe_failed":
		return "naive_probe_failed: 内核探测执行失败"
	}
	return "naive_unknown: 未能确认内核支持 Naive 出站"
}

// A cold version probe can unpack an entire core, just like -t. Share
// the heavy-work slot with rule inspection and release it between phases.
func (e *Engine) coreSlot(ctx context.Context) (*os.File, error) {
	for i := 0; ; i++ {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		slot, err := platform.LockHeavy(e.etcDir())
		if err != platform.ErrLocked || i >= 8 {
			return slot, err
		}
		e.sleep(ctx, 1)
	}
}

// corePrecheck ports run_core_precheck (homenet:264-296): `$CORE_BIN -d
// <dir> -t -f <cfg>` with the low-memory Go runtime knobs; staging configs
// are checked with private MRS copies and linked geo/subscription assets.
func (e *Engine) corePrecheck(ctx context.Context, cfg string) bool {
	if e.CorePrecheck != nil {
		return e.CorePrecheck(ctx, cfg)
	}
	if !isExecutable(e.Env.CoreBin) {
		return e.v4 == nil || len(compiler.NaiveProfiles(e.v4.mode)) == 0
	}
	pending := compiler.PendingDir(e.v4Staging())
	if !strings.HasPrefix(cfg, pending+"/") {
		// Restore validates the installed file, without a private staging tree.
		return e.executeCheck(ctx, cfg, e.Env.OpenClashDir, false, false)
	}
	return e.checkCandidate(ctx, cfg, pending, sampleMemory)
}

func (e *Engine) checkCandidate(ctx context.Context, cfg, pending string, read func() (memorySample, bool)) bool {
	start := time.Now()
	raw := platform.ReadInspectionCache(cfg, maxSeedBytes)
	if raw == nil {
		return false
	}
	var proof precheckProof
	miss := e.inputKey(ctx, raw, &proof)
	e.Log("precheck_key_ms=" + strconv.FormatInt(time.Since(start).Milliseconds(), 10))
	if miss != "" {
		e.Log("precheck_miss=" + miss)
	} else if e.reusePrecheck(raw, proof.key) {
		e.Log("已核对生效配置、内核、订阅和规则摘要，复用近期成功的静态预检")
		return ctx.Err() == nil
	}
	cache := platform.JoinPath(pending, "precheck.sha256")
	if err := os.Remove(cache); err != nil && !os.IsNotExist(err) {
		return false
	}
	slot, lockErr := e.coreSlot(ctx)
	if lockErr != nil {
		e.Warn("规则检查占用资源，预检已暂停，请稍后重试")
		return false
	}
	defer slot.Close()
	admit, cancel := context.WithTimeout(ctx, 135*time.Second)
	defer cancel()
	budget := 135
	// Keep only the digest across the child lifetime. Re-read the exact
	// candidate for the required post-check instead of retaining up to
	// four MiB in the parent while the packed core unpacks.
	var digest string
	if miss == "" {
		digest = policy.SHA256Bytes(raw)
	}
	if !e.waitForHeadroom(admit, read, debug.FreeOSMemory, &budget) ||
		!e.runCandidate(ctx, admit, cfg, raw, read, &budget, &proof) {
		return false
	}
	if miss == "" {
		start = time.Now()
		current := platform.ReadInspectionCache(cfg, maxSeedBytes)
		switch {
		case proof.key == "":
			e.Log("precheck_skip=private_inputs")
		case current == nil || digest != policy.SHA256Bytes(current) || proof.key != e.precheckKey(current):
			e.Log("precheck_skip=inputs_changed")
		case ctx.Err() != nil:
			return false
		case platform.WritePrivateFile(cache, []byte(proof.key)) != nil:
			e.Log("precheck_skip=write_failed")
		}
		e.Log("precheck_recheck_ms=" + strconv.FormatInt(time.Since(start).Milliseconds(), 10))
	}
	return ctx.Err() == nil
}

// Release the private copies before rehashing the live inputs.
func (e *Engine) runCandidate(ctx, admit context.Context, cfg string, raw []byte, read func() (memorySample, bool), budget *int, proof *precheckProof) bool {
	start := time.Now()
	tmp, err := e.precheckDir()
	if err != nil {
		return false
	}
	defer e.releaseTemp(tmp)
	// A candidate using the same provider ID with a different URL
	// must not validate against, or write through to, the old cache.
	current := e.activeSources()
	for name, key := range subscriptionSources(raw) {
		if e.adoptSeeds != nil || current[name] != key {
			if err := os.Remove(filepath.Join(tmp, "proxy_provider", name+".yaml")); err != nil && !os.IsNotExist(err) {
				return false
			}
		}
	}
	if e.adoptSeeds != nil {
		e.seedAdoptedCaches(e.adoptSeeds, platform.JoinPath(tmp, "proxy_provider"))
	}
	if !copyRuleCaches(e.Env.RuleDir, tmp, raw) {
		e.Warn("无法安全复制候选配置的规则缓存，请检查文件类型和大小（合计不超过 16 MiB）")
		return false
	}
	proof.verifyPrivate(tmp)
	// Retire parsing and digest buffers before the packed core starts.
	debug.FreeOSMemory()
	e.Log("precheck_prepare_ms=" + strconv.FormatInt(time.Since(start).Milliseconds(), 10))
	if !e.waitForHeadroom(admit, read, nil, budget) || !e.executeCheck(ctx, cfg, tmp, true, false) {
		return false
	}
	proof.verifyPrivate(tmp)
	return true
}

// The pressure watcher already samples every 100 ms. Share it with the
// local counters, without another ticker or retaining individual readings.
type checkMetrics struct {
	sync.Mutex
	pid, peak, available, free, total, samples int
}

func (m *checkMetrics) observe(pid int) {
	m.Lock()
	defer m.Unlock()
	m.pid = pid
	if pid != 0 {
		m.peak = max(m.peak, platform.PairedRSSKiB(pid))
	}
}

func (m *checkMetrics) pressure() error {
	now, ok := sampleMemory()
	if !ok {
		return os.ErrInvalid
	}
	m.Lock()
	if m.samples == 0 || now.available < m.available {
		m.available = now.available
	}
	if m.samples == 0 || now.free < m.free {
		m.free, m.total = now.free, now.total
	}
	m.samples++
	if m.pid != 0 {
		m.peak = max(m.peak, platform.PairedRSSKiB(m.pid))
	}
	m.Unlock()
	return now.critical()
}

func (m *checkMetrics) summary() string {
	m.Lock()
	defer m.Unlock()
	return "precheck_pair_peak_kib=" + strconv.Itoa(m.peak) +
		" mem_available_min_kib=" + strconv.Itoa(m.available) +
		" swap_free_min_kib=" + strconv.Itoa(m.free) +
		" swap_total_kib=" + strconv.Itoa(m.total) +
		" samples=" + strconv.Itoa(m.samples)
}

func (e *Engine) executeCheck(ctx context.Context, cfg, dir string, guard, quiet bool) bool {
	ctx, finish := e.registerCheck(ctx)
	defer finish()
	if ctx.Err() != nil {
		return false
	}
	env := append(os.Environ(),
		"GOGC="+platform.EnvOr("CORE_PRECHECK_GOGC", "10"),
		"GOMEMLIMIT="+platform.EnvOr("CORE_PRECHECK_GOMEMLIMIT", "24MiB"),
		"GOMAXPROCS="+platform.EnvOr("CORE_PRECHECK_GOMAXPROCS", "1"))
	var child context.Context
	var observe func(int)
	if guard {
		pressure := readPressure
		if !quiet {
			m := &checkMetrics{peak: -1, available: -1, free: -1, total: -1}
			pressure, observe = m.pressure, m.observe
			defer func() { e.Log(m.summary()) }()
		}
		var stop context.CancelFunc
		child, stop = watchPrecheck(ctx, pressure)
		defer stop()
		if child.Err() != nil {
			if ctx.Err() == nil {
				e.Warn("内存余量不足，停止预检" + e.pressureMessage(child))
			}
			return false
		}
		e.Log("[precheck:core] 正在校验候选配置")
	} else {
		child = platform.WithPrecheckGroup(ctx)
	}
	start := time.Now()
	runner := platform.ExecRunner{Env: env}
	args := []string{"-d", dir, "-t", "-f", cfg}
	if quiet {
		runner.Dir = dir
	}
	code, err := runner.CheckQuiet(child, e.Env.CoreBin, args, observe)
	if guard && !quiet {
		e.Log("precheck_core_ms=" + strconv.FormatInt(time.Since(start).Milliseconds(), 10))
	}
	if child.Err() != nil && ctx.Err() == nil {
		e.Warn("内存余量下降，已停止候选预检，现有配置未变" + e.pressureMessage(child))
		return false
	}
	if ctx.Err() != nil {
		return false
	}
	if (code != 0 || err != nil) && !quiet && e.Log != nil {
		// No arbitrary stdout, stderr, paths or error strings in task logs.
		reason := "exit_" + strconv.Itoa(code)
		if err != nil {
			reason = "exec"
		} else if code < 0 {
			reason = "signal"
		}
		e.Log("precheck_failure=" + reason)
	}
	return err == nil && code == 0
}

// precheckDir creates the homenet-precheck.* dir through the engine temp
// registry (CleanupTemps removes it if a signal ends the process before the
// caller's deferred releaseTemp runs).
func (e *Engine) precheckDir() (string, error) {
	return e.newTempDir("homenet-precheck.", e.fillPrecheckDir)
}

func (e *Engine) fillPrecheckDir(tmp string) {
	_ = os.Chmod(tmp, 0o700)
	// v4 sub_* caches live in proxy_provider/ and are linked under the
	// ./proxy_provider/ path the v4 config names; link only geo data
	// next to them.
	for _, d := range []string{"proxy_provider", "rule_provider"} {
		_ = os.MkdirAll(platform.JoinPath(tmp, d), 0o700)
	}
	link := func(src, dst string) {
		if _, err := os.Stat(src); err == nil {
			_ = os.Remove(dst)
			_ = os.Symlink(src, dst)
		}
	}
	for _, pat := range []struct{ glob, sub string }{
		{platform.JoinPath(e.Env.OpenClashDir, "*.mmdb"), ""}, {platform.JoinPath(e.Env.OpenClashDir, "*.dat"), ""},
		{platform.JoinPath(e.providerDir(), lkgGlob), "proxy_provider"},
	} {
		matches, _ := filepath.Glob(pat.glob)
		for _, f := range matches {
			link(f, filepath.Join(tmp, pat.sub, filepath.Base(f)))
		}
	}
}

// Public previews have their own, shorter context deadline.
func (e *Engine) waitPrecheckMemory(ctx context.Context) bool {
	budget := 135
	return e.waitForHeadroom(ctx, sampleMemory, debug.FreeOSMemory, &budget)
}

// Both sides of the private copy spend the same 135-second allowance.
// A reading within 4 MiB of either admission boundary needs a second
// passing sample one second later. A low reading resets that evidence.
func (e *Engine) waitForHeadroom(ctx context.Context, read func() (memorySample, bool), release func(), budget *int) bool {
	var start time.Time
	stable := false
	for ctx.Err() == nil {
		m, ok := read()
		if !ok {
			e.Warn("无法读取预检内存余量")
			return false
		}
		margin := m.margin()
		if margin >= 0 && (stable || margin >= 4096) {
			return ctx.Err() == nil
		}
		if start.IsZero() {
			start = time.Now()
			defer func() { e.Log("precheck_wait_ms=" + strconv.FormatInt(time.Since(start).Milliseconds(), 10)) }()
			if margin < 0 && release != nil {
				release()
				continue
			}
		}
		if *budget <= 0 {
			e.Warn("内存余量仍不足，取消本次预检，保留现有配置。待运行内核释放内存后再重试" + m.Error())
			return false
		}
		if *budget == 135 {
			e.Warn("[precheck:wait] 等待内存余量稳定（合计最多 135 秒）" + e.packedHint())
		}
		stable = margin >= 0
		*budget--
		e.sleep(ctx, 1)
	}
	if !start.IsZero() && ctx.Err() == context.DeadlineExceeded {
		e.Warn("等待内存余量恢复已到期，取消本次预检。请等运行内核释放内存后重试")
	}
	return false
}

type memorySample struct{ available, free, total int }

func memoryCounters(info []byte) (memorySample, bool) {
	m := memorySample{-1, -1, -1}
	for len(info) > 0 {
		var line []byte
		line, info, _ = bytes.Cut(info, []byte("\n"))
		var dst *int
		name, v, _ := bytes.Cut(line, []byte(":"))
		switch string(name) {
		case "MemAvailable":
			dst = &m.available
		case "SwapFree":
			dst = &m.free
		case "SwapTotal":
			dst = &m.total
		default:
			continue
		}
		v, ok := bytes.CutSuffix(bytes.TrimSpace(v), []byte("kB"))
		if !ok {
			continue
		}
		x, err := strconv.Atoi(string(bytes.TrimSpace(v)))
		if err != nil || x < 0 {
			continue
		}
		*dst = x
	}
	return m, m.available >= 0 && m.free >= 0 && m.total >= m.free
}

func precheckPressure(info []byte) (bool, bool) {
	m, ok := memoryCounters(info)
	if !ok {
		return false, false
	}
	return m.pressure()
}

func (m memorySample) margin() int {
	if m.total <= 0 {
		return m.available - 32*1024
	}
	return max(m.available-80*1024, m.available+m.free-min(148*1024, 56*1024+m.total/2))
}

func (m memorySample) pressure() (bool, bool) {
	a, s, total := m.available, m.free, m.total
	if total <= 0 {
		return a < 32*1024, a < 14*1024
	}
	// Swap isn't equivalent to RAM on compressed devices. Reserve headroom
	// before unpacking, then abort while a live core can still reclaim pages.
	critical := a < 32*1024 && s < min(48*1024, total/4) || a+s < min(64*1024, 16*1024+total/4)
	return m.margin() < 0, critical
}

func lowPrecheckMemory(info []byte) bool {
	low, _ := precheckPressure(info)
	return low
}

// Only the sample that caused cancellation is retained. Do not report a
// fresh sample taken after the child has already released its memory.
func (m memorySample) Error() string {
	return "（可用内存 " + strconv.Itoa(m.available) + " KiB，剩余交换空间 " + strconv.Itoa(m.free) + " / " + strconv.Itoa(m.total) + " KiB）"
}
func pressureDetail(ctx context.Context) string {
	if m, ok := context.Cause(ctx).(memorySample); ok {
		return m.Error()
	}
	return ""
}
func (e *Engine) pressureMessage(ctx context.Context) string {
	if detail := pressureDetail(ctx); detail != "" {
		return detail + e.packedHint()
	}
	return ""
}
func sampleMemory() (memorySample, bool) {
	info, err := os.ReadFile("/proc/meminfo")
	if err != nil {
		return memorySample{}, false
	}
	return memoryCounters(info)
}

func readPressure() error {
	m, ok := sampleMemory()
	if !ok {
		return os.ErrInvalid
	}
	return m.critical()
}

func (m memorySample) critical() error {
	if _, critical := m.pressure(); critical {
		return m
	}
	return nil
}

func watchPrecheck(parent context.Context, critical func() error) (context.Context, context.CancelFunc) {
	child, cancel := context.WithCancelCause(platform.WithPrecheckGroup(parent))
	stop := func() { cancel(nil) }
	if cause := critical(); cause != nil {
		cancel(cause)
		return child, stop
	}
	go func() {
		t := time.NewTicker(100 * time.Millisecond)
		defer t.Stop()
		for {
			select {
			case <-child.Done():
				return
			case <-t.C:
				if cause := critical(); cause != nil {
					cancel(cause)
					return
				}
			}
		}
	}()
	return child, stop
}

// Never expose the running core's writable MRS caches to a candidate.
// Copy only referenced files, with a bound on private tmpfs usage.
func copyRuleCaches(src, tmp string, raw []byte) bool {
	// The ordinary staging flow has no bound public receipt.
	if bytes.Contains(raw, []byte("rule_provider/hn5-")) {
		return false
	}
	if src == "" {
		return true
	}
	files, err := os.ReadDir(src)
	if err != nil {
		return os.IsNotExist(err)
	}
	left := 16 << 20
	for _, f := range files {
		name := f.Name()
		if !(strings.HasSuffix(name, ".mrs") || strings.HasPrefix(name, "sk_") && strings.HasSuffix(name, ".txt")) || !bytes.Contains(raw, []byte("./rule_provider/"+name+"\"")) {
			continue
		}
		n := platform.CopyRuleCache(platform.JoinPath(src, name), filepath.Join(tmp, "rule_provider", name), left)
		if n < 0 {
			return false
		}
		left -= n
	}
	return true
}

// passthrough forwards a child's captured streams unchanged (bash runs these
// children in the foreground without capturing).
func (e *Engine) passthrough(out, errb []byte) {
	if len(out) > 0 && e.Out != nil {
		e.Out(string(out))
	}
	e.stderrRaw(string(errb))
}
