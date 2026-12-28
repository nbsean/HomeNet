// SPDX-License-Identifier: GPL-3.0-or-later

package intent

import (
	"encoding/json"

	"github.com/nbsean/HomeNet/internal/business"
	"github.com/nbsean/HomeNet/internal/vault"
)

// postBusiness runs after resource validation, including pure self-hosted
// path checks. It never resolves credentials or consults a live provider.
func postBusiness(v *validator, in, out map[string]any) {
	// postRule handles literal REJECT. Whether a sensitive exit rejects
	// depends on the normalized pools and the explicit fallback policy.
	resources := business.ResourcesFrom(out)
	for i, raw := range intentList(out["custom_rules"]) {
		rule := asServiceMap(raw)
		dns, explicit := rule["dns_target"].(string)
		if !explicit || rule["disabled"] == true {
			continue
		}
		target, _ := rule["target"].(string)
		if resources[dns].Reject || resources[target].Reject {
			v.add(idx("custom_rules", i)+".dns_target", vault.CodeConflict)
		}
	}
	if len(v.errs) != 0 {
		return
	}
	raw, present := in["business"]
	if !present {
		out["business"] = map[string]any{"preset": "balanced", "rules": []any{}}
		return
	}
	cfg, err := business.Decode(raw)
	if err != nil {
		v.add("business", vault.CodeType)
		return
	}
	if cfg.Preset == "blank" && len(asServiceMap(out["service_routes"])) != 0 {
		v.add("service_routes", vault.CodeConflict)
		return
	}
	plan, err := business.Compile(cfg, resources)
	if err == nil {
		// A valid classifier can still contain a hole that cannot be
		// represented by an ordered list of positive domain predicates.
		_, err = plan.Emit()
	}
	if err != nil {
		switch err {
		case business.ErrDelegate:
			v.add("business.rules.exclude", vault.CodeConflict)
		case business.ErrTarget:
			v.add("business.rules", vault.CodePattern)
		case business.ErrExit:
			v.add("business.rules", vault.CodeRefMissing)
		case business.ErrException:
			v.add("business.exceptions", vault.CodeConflict)
		case business.ErrTemplate, business.ErrTie, business.ErrStrict:
			v.add("business.rules", vault.CodeConflict)
		case business.ErrConfig:
			v.add("business", vault.CodeEnum)
		default:
			// DNS and delegation can involve both rules and standalone
			// records. Avoid attaching a finding to an unrelated field.
			v.add("business", vault.CodeConflict)
		}
		return
	}

	// Keep all declarations, including disabled templates, unselected
	// bindings and exact exceptions. Emit and Rules are lossy projections.
	b, err := json.Marshal(plan.Config())
	if err != nil {
		v.add("business", vault.CodeType)
		return
	}
	normalized, err := DecodeJSON(b)
	if err != nil {
		v.add("business", vault.CodeType)
		return
	}
	if sensitiveBusiness(normalized) {
		v.add("business", vault.CodeSensitive)
		return
	}
	out["business"] = normalized
}

// Inspect values in the closed, normalized wire object. This includes
// free-form names, inactive declarations, DNS and exception references.
func sensitiveBusiness(value any) bool {
	switch x := value.(type) {
	case string:
		return sensitive(x)
	case map[string]any:
		for _, child := range x {
			if sensitiveBusiness(child) {
				return true
			}
		}
	case []any:
		for _, child := range x {
			if sensitiveBusiness(child) {
				return true
			}
		}
	}
	return false
}
