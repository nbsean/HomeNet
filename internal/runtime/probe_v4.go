package runtime

import (
	"context"
	"encoding/json"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/nbsean/HomeNet/internal/compiler"
	"github.com/nbsean/HomeNet/internal/policy"
)

// Probe pieces: providers are sub_<id>; self nodes are inline proxies of
// HomeNet-v4.yaml named <REGION>-Self-Direct-<id> / <REGION>-Self-Relay-<id>.

// Empty subscriptions may only pass a standalone probe when the active
// YAML explicitly has none and the controller confirms no sub_* entry.
func subSummary(body string, selfHosted bool) (bool, int, int) {
	root, ok := decodeJSONObject(body)
	if !ok {
		return false, 0, 0
	}
	provs, valid := root["providers"].(map[string]any)
	n, total := 0, 0
	for k, v := range provs {
		if !strings.HasPrefix(k, "sub_") {
			continue
		}
		c, fine := proxiesLen(v)
		if !fine {
			return false, 0, 0
		}
		n++
		total += c
	}
	return total > 0 || selfHosted && valid && n == 0 && json.Valid([]byte(body)), n, total
}

func (r *probeRun) subProviders(selfHosted bool) string {
	code, body := r.ctrlGet("/providers/proxies")
	if code != "200" || r.curlRC != 0 {
		r.p.Warn("FAIL subscription-providers: HTTP=" + orZeros(code))
		r.fail("subscription-providers")
		r.p.AdoptFallback = nil
		return body
	}
	if r.p.NoSubs {
		r.p.Log("NOT_RUN subscription-providers: 意图未定义订阅（纯自建）")
		return body
	}
	ok, n, total := subSummary(body, selfHosted)
	if ok && n == 0 {
		r.p.Log("NOT_RUN subscription-providers: 运行配置无订阅（纯自建）")
		return body
	}
	line := "subscription-providers (providers=" + strconv.Itoa(n) + ", total=" + strconv.Itoa(total) + ")"
	if ok {
		r.p.Log("PASS " + line)
	} else {
		r.p.Warn("FAIL " + line + "：订阅节点数为 0")
		r.fail("subscription-nodes")
	}
	return body
}

// attribute (B2) runs after a failed v4 probe pass: the live Proxies
// selection chain ("now", at most 3 hops) from the loopback controller and
// the node count of every sub_* provider from the /providers/proxies body
// already read (0 = the fetch failed or was refused, e.g. HTTP 403). Names
// and counts only, each line redacted.
func (r *probeRun) attribute(provBody string) {
	hops, name := []string{"Proxies"}, "Proxies"
	for len(hops) <= 3 { // Proxies + at most 3 hops (B2 log contract)
		_, body := r.ctrlGet("/proxies/" + policy.URLQuote(name))
		root, _ := decodeJSONObject(body)
		now, _ := root["now"].(string)
		if now == "" || now == name {
			break
		}
		hops, name = append(hops, redacted(now)), now
	}
	r.p.Warn(redacted("失败归因 默认出口: " + strings.Join(hops, " → ")))
	root, _ := decodeJSONObject(provBody)
	provs, _ := root["providers"].(map[string]any)
	var names []string
	for k := range provs {
		if strings.HasPrefix(k, "sub_") {
			names = append(names, k)
		}
	}
	sort.Strings(names)
	ps := []any{}
	for _, k := range names {
		n, _ := proxiesLen(provs[k])
		r.p.Warn(redacted("失败归因 订阅 " + k + ": 节点数=" + strconv.Itoa(n)))
		st := "ok"
		if n == 0 {
			st = "empty"
		}
		ps = append(ps, map[string]any{"name": redacted(k), "nodes": n, "status": st})
	}
	if r.p.Attrib != nil {
		r.p.Attrib(hops[:min(len(hops), 3)], ps) // B4 spec: <= 3 entries
	}
}

// The relay template can strand every default landing behind the same
// empty front. Read the provider snapshot before the first real request.
// A controller that is still starting does not consume the one-shot check.
func (r *probeRun) warmRelay(body string) bool {
	if !r.poolPass {
		var code string
		code, body = r.ctrlGet("/providers/proxies")
		if code != "200" || r.curlRC != 0 || r.ctx.Err() != nil {
			return false
		}
	}
	nodes := SubNodeCounts(body)
	if len(nodes) == 2 {
		for _, n := range nodes {
			if n == 0 {
				r.p.AdoptFallback(r.ctx, r.id, nodes, func(plan *compiler.FallbackProbe) {
					if plan != nil && plan.Front != "" {
						r.refreshBackup(plan)
						if r.p.refreshed.reload {
							// Re-read the live choices and pins after the child
							// check. Only then can the global fallback be stale.
							r.poolPass = true
							r.refreshBackup(plan)
						}
					}
				})
				break
			}
		}
	}
	return r.p.refreshed.backup
}

func (r *probeRun) sameCore() bool {
	id, why := Locate(r.ctx, r.p.Locate, true, "")
	return why == "" && id == r.id && r.ctx.Err() == nil
}

func automatic(get func(string) []byte, name string, order []string) *recoveryGroup {
	var g recoveryGroup
	if readProxy(get, name, &g) != nil || !g.ordinary() || g.Fixed != "" || !slices.Equal(g.All, order) {
		return nil
	}
	return &g
}

func automaticGroup(get func(string) []byte, name string, order []string) string {
	if g := automatic(get, name, order); g != nil && g.selectedFallback() {
		return g.Now
	}
	return ""
}

func automaticPool(get func(string) []byte, plan *compiler.FallbackPool) *recoveryGroup {
	pool := automatic(get, plan.Name, plan.Members)
	if pool == nil {
		return nil
	}
	if plan.Strategy == "fallback" && pool.selectedFallback() || plan.Strategy == "url-test" &&
		(pool.Type == "URLTest" && slices.Contains(pool.All, pool.Now) || pool.Type == "Smart" && pool.Now == "Smart - Select") {
		return pool
	}
	return nil
}

// Health belongs to each nested group. A working member does not make its
// pool healthy. Never probe a parent, a pinned path or a shared pool whose
// other owner has a pin. The sensitive parents keep REJECT first.
func (r *probeRun) warmPools(get func(string) []byte, plan *compiler.FallbackProbe) {
	pools := plan.Pools
	if len(pools) != 4 || pools[2].Name != pools[3].Name {
		return
	}
	r.p.refreshed.pools = true
	// One final retry interval only for an automatic front still lagging
	// behind a healthy backup. The front's own alive bit can remain stale.
	if automaticGroup(get, plan.Front, plan.Via) == plan.Order[0] {
		r.p.sleep(2)
	}
next:
	for i := range pools[:3] {
		p := &pools[i]
		pool := automaticPool(get, p)
		if pool == nil || pool.Alive == nil || pool.online() {
			continue
		}
		for j := range pools {
			parent := &pools[j]
			if parent.Name == p.Name && (j < i || automaticGroup(get, parent.Parent, parent.Order) == "") {
				continue next
			}
		}
		if automaticGroup(get, plan.Front, plan.Via) != plan.Global ||
			automaticGroup(get, plan.Global, plan.Order) != plan.Backup || automaticGroup(get, "Proxies", plan.Root) == "" {
			return
		}
		if !r.sameCore() {
			return
		}
		r.p.Log("单次复核落地池健康")
		get(compiler.RecoveryDelayPath(p.Name))
	}
}

// A stale negative health result can leave the automatic fallback on an
// empty subscription. Refresh one approved backup, never select a proxy.
// Even a positive delay proves nothing about the data path.
func (run *probeRun) refreshBackup(plan *compiler.FallbackProbe) {
	if plan == nil || len(plan.Order) < 2 || plan.Backup == "" {
		return
	}
	r := *run
	global, order, backup := plan.Global, plan.Order, plan.Backup
	timeout, selected := 6*time.Second, order[0]
	if r.poolPass {
		timeout, selected = 16*time.Second, backup
	}
	ctx, cancel := context.WithTimeout(r.ctx, timeout)
	defer cancel()
	r.ctx = ctx
	get := func(path string) []byte {
		code, data := r.ctrlGet(path)
		if code != "200" || r.curlRC != 0 {
			return nil
		}
		return []byte(data)
	}
	if automaticGroup(get, "Proxies", plan.Root) == "" {
		return
	}
	g := automatic(get, global, order)
	if g == nil || !g.selectedFallback() || g.Now != selected {
		return
	}
	if plan.Front != "" && (!r.poolPass || r.p.refreshed.reload) && (len(plan.Pools) == 0 || automaticPool(get, &plan.Pools[0]) == nil ||
		automaticGroup(get, plan.Front, plan.Via) == "") {
		return
	}
	var a, b struct {
		recoveryGroup
		EmptyFallback string
	}
	if readProxy(get, order[0], &a) != nil || a.Fixed != "" || a.EmptyFallback != "REJECT" ||
		len(a.All) != 1 || a.All[0] != "REJECT" || !a.ordinary() ||
		readProxy(get, backup, &b) != nil || b.Type != a.Type || b.EmptyFallback != "REJECT" ||
		!b.probeable() || b.Now == "" || b.Now == "REJECT-DROP" || !b.ordinary() || ctx.Err() != nil {
		return
	}
	// Smart reports its selection algorithm even for an empty provider.
	// Only the verified rewrite with this exact marker is supported.
	switch a.Type {
	case "URLTest":
		if a.Now != "REJECT" {
			return
		}
	case "Smart":
		if a.Now != "Smart - Select" || b.Now != a.Now || slices.Contains(b.All, b.Now) ||
			slices.Contains(b.All, "REJECT-DROP") || slices.Contains(b.All, "COMPATIBLE") {
			return
		}
	default:
		return
	}
	if r.poolPass {
		if !b.online() {
			return
		}
		if !r.p.refreshed.reload {
			r.warmPools(get, plan)
		} else if g.Alive != nil && !g.online() && automaticGroup(get, plan.Front, plan.Via) == order[0] && r.sameCore() {
			// The standard front sees the global group's own health,
			// even after the latter starts selecting its healthy backup.
			r.p.Log("单次复核全局组健康")
			r.p.refreshed.backup = true
			get(compiler.RecoveryDelayPath(global))
		}
		return
	}
	if !r.sameCore() {
		return
	}
	r.p.Log("首选订阅为空，单次复核备用组健康")
	r.p.refreshed.backup = true
	get(compiler.RecoveryDelayPath(backup))
}

// WarmReload checks at most one backup and its stale global fallback
// within the same budget. Pools, mixed egress and DNS still need proof.
func (p *ProbeEnv) WarmReload(ctx context.Context, cfg, pid, ticks string) bool {
	if p.AdoptFallback == nil || p.ProbeURL != compiler.RecoveryProbeURL {
		return false
	}
	ctx, cancel := context.WithTimeout(ctx, 6*time.Second)
	defer cancel()
	r := probeRun{p: *p, ctx: ctx, cfg: cfg, id: CoreIdentity{Cfg: cfg, PID: pid, Ticks: ticks}}
	r.p.refreshed = &probeBudget{reload: true}
	if r.sameCore() && r.endpoints(pid) == "" {
		r.auth = []byte(r.ep.ControllerHeader())
		return r.warmRelay("")
	}
	return false
}
