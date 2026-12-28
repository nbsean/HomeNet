// SPDX-License-Identifier: GPL-3.0-or-later
package compiler

import (
	"encoding/json"
	"maps"
	"slices"
	"strings"

	"github.com/nbsean/HomeNet/internal/business"
)

// Position is a local projection. The original document is still the
// saved document, including after activation, rollback or withdrawal.
type Position struct {
	Layer    int `json:"layer"`
	Priority int `json:"priority"`
}

type SubgroupOrigin struct {
	ID       string   `json:"id"`
	Business string   `json:"business"`
	From     Position `json:"from"`
	Binding  string   `json:"binding"`
}

func (s *SubgroupOrigin) at(doc map[string]any, at Position) map[string]any {
	cfg := maps.Clone(asMap(doc["business"]))
	rules := slices.Clone(asList(cfg["rules"]))
	for i, v := range rules {
		if m := asMap(v); m["id"] == s.ID {
			edit := maps.Clone(m)
			edit["layer"], edit["priority"] = at.Layer, at.Priority
			rules[i] = edit
			cfg["rules"] = rules
			out := maps.Clone(doc)
			out["business"] = cfg
			return out
		}
	}
	return nil
}

// Bind the exact original group, predicate, exclusions and routing policy.
// Neither the owner nor the new rank comes from an editable rule object.
func subgroupPosition(doc map[string]any, x PublicException, old *SubgroupOrigin, removing bool) (*SubgroupOrigin, *Position, string) {
	id, personal := strings.CutPrefix(x.Owner, "rule:")
	if !personal && old == nil {
		return nil, nil, ""
	}
	if personal && (x.Source == "sk_download" || x.Source == "sk_download_extra") {
		cfg, err := business.Decode(doc["business"])
		if err == nil {
			for _, r := range cfg.Rules {
				if r.ID != id || !r.Enabled || r.Kind != "personal" || cfg.Paused(&r) || r.Match != "suffix" || r.Exit == "REJECT" {
					continue
				}
				from := Position{9, r.Priority}
				to := Position{6, 10}
				if old != nil {
					from = old.From
					if r.Layer == 6 {
						if removing {
							return nil, nil, "personal_order_in_use"
						}
						to.Priority = r.Priority
					} else if (r.Layer != 0 && r.Layer != 9) || r.Priority != from.Priority {
						return nil, nil, "UPSTREAM_TAKEOVER"
					}
				} else if r.Layer != 0 && r.Layer != 9 {
					break
				}
				r.Name, r.Layer, r.Priority = "", 0, 0
				b, err := json.Marshal(r)
				s := &SubgroupOrigin{id, r.Owner, from, sha256Hex(b)}
				if err != nil || from.Layer != 9 || old != nil && *s != *old {
					break
				}
				return s, &to, ""
			}
		}
	}
	return nil, nil, "unsupported_order"
}

// CheckSubgroup fences a stale rank before intent_set. The full
// public sweep and fresh execution consent are still required at apply.
func (p *PublicRecipe) CheckSubgroup(doc map[string]any) string {
	if p == nil || p.Subgroup == nil {
		return ""
	}
	if p.Order == nil {
		return "unsupported_order"
	}
	s, pos, why := subgroupPosition(doc, *p.Order, p.Subgroup, false)
	if why != "" {
		return why
	}
	if CheckBusiness(s.at(doc, *pos)) != nil {
		return "unsupported_order"
	}
	return ""
}

func (p *PublicPreserve) project(doc map[string]any) map[string]any {
	if p != nil && p.Subgroup != nil {
		return p.Subgroup.at(doc, *p.Effective)
	}
	return doc
}

// DeclaredPosition is the actual personal selection, before public projection.
// Call only for a replay-validated subgroup. The default personal layer is 9.
func (p *PublicRecipe) DeclaredPosition(doc map[string]any) *Position {
	if p != nil && p.Subgroup != nil {
		if cfg, err := business.Decode(doc["business"]); err == nil {
			for _, r := range cfg.Rules {
				if r.ID == p.Subgroup.ID {
					if r.Layer == 0 {
						r.Layer = 9
					}
					return &Position{r.Layer, r.Priority}
				}
			}
		}
	}
	return nil
}

func (p *PublicRecipe) EffectivePosition(doc map[string]any) *Position {
	if p == nil || p.Subgroup == nil || p.Order == nil {
		return nil
	}
	_, pos, _ := subgroupPosition(doc, *p.Order, p.Subgroup, false)
	return pos
}
