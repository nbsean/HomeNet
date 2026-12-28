// SPDX-License-Identifier: GPL-3.0-or-later
package surface

import (
	"github.com/nbsean/HomeNet/internal/business"
)

// A projection of the validated resource graph, not a live selector. Keep
// the UI response small, but compare the full graph including identities.
func pathSummary(x business.Exit) map[string]any {
	state := "unknown"
	switch {
	case x.Direct:
		state = "direct"
	case x.Reject:
		state = "reject"
	case len(x.Paths) > 0:
		state = "paths"
	}
	return map[string]any{"state": state, "count": len(x.Paths), "paths": reviewWindow(x.Paths, 0)}
}

func simulatePaths(paths map[string]any, plan *business.Plan, target string, request map[string]any, failures []any) bool {
	if len(failures) > 16 {
		return false
	}
	down := make(map[string]bool, len(failures))
	for _, raw := range failures {
		id, ok := raw.(string)
		if !ok || down[id] {
			return false
		}
		down[id] = true
	}
	domain, _ := request["path_domain"].(string)
	out, faults, err := plan.Simulate(target, domain, down)
	if err != nil {
		return false
	}
	paths["simulation"], paths["faults"] = out, faults
	return true
}

// A first-hop group can be shared or temporarily unused. Authorizing a
// no-front fallback expands that group's permissions even if no currently
// selected business rule would have triggered the domain comparison.
func checkNewBypasses(saved, draft map[string]any, r *business.ReviewResult) {
	allowed := map[string]bool{}
	old, _ := saved["front_groups"].([]any)
	for _, item := range old {
		g := item.(map[string]any)
		allowed[g["id"].(string)] = g["fallback"] == "direct"
	}
	groups, _ := draft["front_groups"].([]any)
	for _, item := range groups {
		g := item.(map[string]any)
		id := g["id"].(string)
		if g["fallback"] == "direct" && !allowed[id] {
			r.RequiresPermission = true
			r.Issues = append(r.Issues, business.Issue{
				Code: "PERMISSION_EXPANDED", Severity: "review", Target: "front:" + id, Scope: "front",
			})
		}
	}
}
