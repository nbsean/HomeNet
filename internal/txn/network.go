// SPDX-License-Identifier: GPL-3.0-or-later
package txn

import (
	"context"
	"encoding/json"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/nbsean/HomeNet/internal/compiler"
	"github.com/nbsean/HomeNet/internal/policy"
	"github.com/nbsean/HomeNet/internal/runtime"
)

// Refresh the actual pool, not REJECT. A check against REJECT can never
// clear stale health. No selection writes or application retries.
func (e *Engine) recoverNetwork(ctx context.Context, h *hotState, raw []byte) bool {
	e.NetworkState = "unverified"
	check, cancel := context.WithTimeout(ctx, 28*time.Second)
	defer cancel()
	var frozen *compiler.FrozenProjections
	if v := e.fallback; v != nil {
		// restoreAllowed verified the exact target before extraction.
		// The departing generation is not a substitute for that witness.
		if v.frozen == nil || !v.current(&v.source) {
			return false
		}
		frozen = v.frozen
	}
	var bindings map[string][]string
	if h.early() {
		bindings = make(map[string][]string)
	}
	pools, groups, shared := frozen.RecoveryBindings(raw, bindings)
	if frozen != nil && groups == nil {
		return false
	}
	// A mixed request may match a dedicated rule rather than Proxies.
	// A native pre-adoption restore need not have HomeNet groups at all.
	requireDaily := h.candidate || h.priorID != "" || h.registered || frozen != nil
	p := e.ProbeEnv(true)
	if e.networkProbe == nil && groups != nil && h.ticks != "" && e.public == nil && e.fallback == nil && e.release != nil && e.v4 != nil {
		p.AdoptFallback = h.authorizeRelay(e)
	}
	targets := append([]string{"Proxies"}, pools...)
	started := time.Now()
	for attempt := 0; attempt < 5; attempt++ {
		if attempt != 0 {
			h.waitNormal(check)
			e.sleep(check, attempt)
		}
		if check.Err() != nil || readPressure() != nil {
			break
		}
		// A provider snapshot may arrive late. Only a real, authorized
		// backup check spends the single attempt for this generation.
		if p.WarmReload(check, h.running, h.pid, h.ticks) {
			p.AdoptFallback = nil
			if shared != "" {
				// Only the first warm round gives the guarded landing
				// priority. Keep Proxies ahead of every optional target.
				i := slices.Index(targets, shared)
				copy(targets[1:], targets[:i])
				targets[0] = shared
			}
			e.sleep(check, 2)
		}
		// Leave a separate budget for real requests even on a dead pool.
		probe, stop := context.WithTimeout(check, 7*time.Second)
		var proofs map[string]runtime.DelayProof
		if len(bindings) > 0 && h.early() {
			proofs = make(map[string]runtime.DelayProof)
		}
		daily := !requireDaily
		unavailable := false
		for _, name := range targets {
			if probe.Err() != nil || readPressure() != nil {
				break
			}
			start := time.Now()
			out, timeout := e.ctlResponse(probe, h.running, "GET", compiler.RecoveryDelayPath(name), "", 4)
			code := statusOf(out)
			if name == "Proxies" && requireDaily && !timeout && code == "200" {
				end := time.Now()
				if readPressure() != nil {
					break
				}
				body := e.ctlBody(probe, h.running, "/proxies/Proxies")
				daily = probe.Err() == nil && runtime.DailyDelay(strings.TrimSuffix(out, "\n200"), body, start, end)
			} else if proofs != nil && !timeout && code == "200" {
				proofs[name] = runtime.MeasuredDelay(strings.TrimSuffix(out, "\n200"), start, time.Now())
			}
			if (name == "Proxies" || name == shared) && code == "503" {
				unavailable = true
			}
		}
		stop()
		if targets[0] == shared {
			targets[0], targets[1] = "Proxies", shared
		}
		if check.Err() != nil || readPressure() != nil {
			break
		}
		var ok bool
		if e.networkProbe != nil {
			ok = e.networkProbe(check, h.running, h.pid)
		} else {
			ok = p.CheckNetwork(check, h.running, h.pid)
		}
		id, tok := e.settleSample(check)
		if tok != "" || id.PID != h.pid || h.ticks != "" && id.Ticks != h.ticks || check.Err() != nil {
			break
		}
		if !ok || !daily {
			if ok {
				e.Warn("[network] 日常出口未能单独核实")
			}
			// A subscription can already be healthy while the fallback
			// still serves REJECT for its first ten-second refresh cycle.
			// Extend only fast daily or shared landing 503s.
			if attempt >= 2 && (!unavailable || time.Since(started) >= 10*time.Second) {
				break
			}
			e.Warn("[network] 日常出口或 DNS 未通过，限时复测")
			continue
		}
		restricted := groups == nil
		if h.early() && (restricted || len(groups) != 0) {
			if !restricted && len(proofs) > 0 && e.hotGroups(check, h.running, groups, bindings, proofs) {
				groups = nil // all selections and their exact pool checks were verified
			} else {
				h.waitNormal(check)
			}
		}
		for _, group := range groups {
			var sel struct{ Now string }
			s := e.ctlBody(check, h.running, "/proxies/"+policy.URLQuote(group))
			if json.Unmarshal([]byte(s), &sel) != nil || sel.Now == "" || sel.Now == "REJECT" {
				restricted = true
			}
		}
		if check.Err() != nil {
			break
		}
		if restricted && len(groups) > 0 && attempt < 2 {
			continue
		}
		if restricted {
			e.NetworkState = "restricted"
			e.Warn("[network] 日常出口和 DNS 通过，专用组仍拒绝或未确认，保留原策略")
		} else {
			e.NetworkState = "verified"
			e.Log("[network] 日常出口和 DNS 通过")
		}
		return true
	}
	e.Warn("[network] 未确认出口和 DNS 可用")
	return false
}

// Use one bounded group table in place of the individual selector GETs
// while checking early readiness. Never issue a probe to a reported name.
func (e *Engine) hotGroups(ctx context.Context, cfg string, groups []string, bindings map[string][]string, proofs map[string]runtime.DelayProof) bool {
	out, _ := e.ctlResponse(ctx, cfg, "GET", "/proxies", "", 4)
	var table struct{ Proxies map[string]json.RawMessage }
	body, ok := strings.CutSuffix(out, "\n200")
	if !ok || json.Unmarshal([]byte(body), &table) != nil {
		return false
	}
	for _, group := range groups {
		var sel struct {
			Now, Fixed, Type string
			All              []string
		}
		if json.Unmarshal(table.Proxies[group], &sel) != nil || sel.Fixed != "" ||
			!strings.EqualFold(sel.Type, "fallback") || !slices.Contains(sel.All, sel.Now) ||
			!slices.Contains(bindings[group], sel.Now) || !proofs[sel.Now].Matches(table.Proxies[sel.Now]) {
			return false
		}
	}
	return true
}

func (e *Engine) providerWarnings(nodes map[string]int) {
	for i, item := range e.v4Airports() {
		m, _ := item.(map[string]any)
		id, _ := m["id"].(string)
		if nodes["sub_"+id] < 1 {
			e.sourceWarning("订阅 " + strconv.Itoa(i+1) + " 未确认有可用节点")
		}
	}
}

func (e *Engine) missingRuleWarning(name string) { e.ruleWarning(name, " 缺失或为空") }
func (e *Engine) ruleWarning(name, suffix string) {
	if name == "?" {
		e.sourceWarning("未读取到规则集状态")
		return
	}
	label := "规则集"
	if compiler.ManagedRuleURL(name+".txt") != "" || compiler.ManagedRuleURL(name+".mrs") != "" {
		label += " " + name
	} else if strings.HasPrefix(name, "u-") && e.v4 != nil {
		sets, _ := e.v4.mode.Intent.Doc["rule_sets"].([]any)
		for i, item := range sets {
			m, _ := item.(map[string]any)
			if m["id"] == name[2:] {
				label = "自定义规则集 " + strconv.Itoa(i+1)
				break
			}
		}
	}
	e.sourceWarning(label + suffix)
}
