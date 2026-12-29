// SPDX-License-Identifier: GPL-3.0-or-later

package surface

import (
	"context"
	"encoding/json"
	"strings"
	"time"

	"github.com/nbsean/HomeNet/internal/compiler"
	"github.com/nbsean/HomeNet/internal/intent"
	"github.com/nbsean/HomeNet/internal/platform"
	"github.com/nbsean/HomeNet/internal/runtime"
)

// v2.1.3 sub_status (read group): what the running core reports for every
// upstream subscription (GET /providers/proxies on the loopback controller,
// one call, 6 s). Per sub_<id>: node / alive counts, last update time and
// the provider's subscription header numbers (traffic, expiry). Never a
// node name, a server address or a URL; nothing is written. The manual
// update is the diag task task_start_sub_update. This file must not import
// txn or task.

var cfgSubMethods = []cfgMethod{
	{name: "service_rules", run: runServiceRules, params: []paramSpec{{"plan", kindObject, false}}},
	{name: "sub_status", run: runSubStatus},
}

// subCtlGet is the controller seam (tests): "<body>\n<status>".
var subCtlGet = func(ctx context.Context, path string) string {
	paths := platform.LoadPaths()
	cfg := paths.ResolveAuditConfig()
	if path == "/proxies" || path == "/connections" {
		paths.LoadedConfig = paths.OpenClashDir + "/HomeNet-v4.yaml"
		if rt := paths.ResolveAuditConfig(); rt != "" {
			cfg = rt
		}
	}
	if cfg == "" {
		return ""
	}
	p := runtime.ProbeEnv{Run: platform.ExecRunner{}}
	out, _ := p.Controller(ctx, cfg, runtime.ControllerRequest{Method: "GET", Path: path, Connect: 2, Timeout: 5})
	return string(out)
}

func runServiceRules(p map[string]any) map[string]any {
	if platform.PairPending(cfgDir()) {
		return cfgErr("E_RECOVERY_REQUIRED")
	}
	if plan, ok := p["plan"].(map[string]any); ok {
		if plan["inspect"] == true {
			return inspectPlan(plan)
		}
		result, valid := intent.PlanServices(plan)
		if !valid {
			return cfgErr(codeInvalidParam)
		}
		return result
	}
	ctx, cancel := context.WithTimeout(context.Background(), 6*time.Second)
	defer cancel()
	body, ok := strings.CutSuffix(subCtlGet(ctx, "/providers/rules"), "\n200")
	var data struct {
		Providers map[string]struct {
			UpdatedAt string `json:"updatedAt"`
		} `json:"providers"`
	}
	times := map[string]string{}
	ok = ok && json.Unmarshal([]byte(body), &data) == nil && data.Providers != nil
	if ok {
		for name, provider := range data.Providers {
			service, domain := strings.CutSuffix(name, "_domain")
			if compiler.PublicProvider(name) || name == "telegram_ip" || (domain && intent.KnownService(service)) {
				times[name] = ""
				if t, err := time.Parse(time.RFC3339Nano, provider.UpdatedAt); err == nil && !t.IsZero() {
					times[name] = t.UTC().Format(time.RFC3339)
				}
			}
		}
	}
	return map[string]any{"available": ok, "providers": times, "covered": intent.CoveredServices(times)}
}

func runSubStatus(_ map[string]any) map[string]any {
	ctx, cancel := context.WithTimeout(context.Background(), 6*time.Second)
	defer cancel()
	body, ok := strings.CutSuffix(subCtlGet(ctx, "/providers/proxies"), "\n200")
	res := map[string]any{"available": false, "subs": []any{}, "at": time.Now().UTC().Format(time.RFC3339)}
	if !ok {
		res["reason"] = "controller_unreachable"
		return res
	}
	subs, incomplete, ok := runtime.RegionalStatus(body)
	if len(incomplete) != 0 {
		res["incomplete"] = incomplete
	}
	if !ok {
		res["reason"] = "invalid_provider"
		return res
	}
	list := make([]any, 0, len(subs))
	for _, s := range subs {
		list = append(list, s)
	}
	res["available"], res["subs"] = true, list
	return res
}
