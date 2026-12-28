// SPDX-License-Identifier: GPL-3.0-or-later
package compiler

import (
	"maps"
	"slices"
	"strings"

	"github.com/nbsean/HomeNet/internal/platform"
	"github.com/nbsean/HomeNet/internal/policy"
)

// RuleInputs is used by the offline maintenance executable only. Reuse the
// complete HND2 validator, including page and per-source projection checks.
func RuleInputs(file PublicFile) map[string]string {
	g, reason := readIndex(file)
	if reason != "" {
		return nil
	}
	s := newStream(g)
	for !g.evidence.Complete {
		if !s.advance() {
			return nil
		}
	}
	out := map[string]string{}
	for _, v := range g.order {
		if v.Status == "META" {
			out[v.ID] = v.Digest
		} else if strings.HasSuffix(indexPath(v.ID), ".mrs") {
			// A listed but unavailable MRS is not an unselected service.
			return nil
		}
	}
	return out
}

// RuntimeRuleSet binds the registered index to both rule-provider maps.
// A stale or locally substituted runtime tree cannot release another tree.
func RuntimeRuleSet(target, live, root, index string) bool {
	a, b := providerModel(target, index, "", false), providerModel(live, index, "", true)
	return a != nil && b != nil && maps.Equal(a.ruleShapes, b.ruleShapes) && b.verifyFiles(root)
}

// StagedRuleSet checks the policy behind a staging pointer without
// treating a pending proposal as applied or requiring the latest draft.
func StagedRuleSet(path, root string, m Manifest) bool {
	model := providerModel(path, m.PublicIndex, m.ConfigSHA256, false)
	return len(m.ConfigSHA256) == 64 && model != nil && model.verifyFiles(root)
}

func providerModel(path, index, expected string, live bool) *model {
	data, err := platform.ReadRegularFile(path, policy.MaxRuntimePolicyBytes)
	if err != nil || expected != "" && sha256Hex(data) != expected {
		return nil
	}
	node, err := policy.ParseBoundedYAML(data, policy.MaxRuntimePolicyBytes, policy.MaxYAMLAliases)
	if err != nil || node.Kind != policy.YMap {
		return nil
	}
	m, ok := modelFromYAML(node)
	if !ok || !m.runtimeProviders(node, live) {
		return nil
	}
	seen := index == ""
	for _, v := range m.ruleShapes {
		if v.typ == "file" {
			if index == "" || !strings.HasPrefix(v.path, managedPrefix+index+"/") {
				return nil
			}
			seen = true
		} else if strings.Contains(v.path, "hn5-") {
			return nil
		}
	}
	if !seen {
		return nil
	}
	return m
}

// The proof digest is verified by the transaction layer. Its independently
// authenticated HND2 header already binds each raw MRS digest. Persist only
// the ordered active subset and the private cut hash in the bounded ledger.
func RetainedFiles(file PublicFile, ids []string, cut string) map[string]string {
	g, reason := readIndex(file)
	if reason != "" || len(ids) == 0 {
		return nil
	}
	out := map[string]string{}
	prefix := managedPrefix[2:] + file.Receipt + "/"
	last := ""
	for _, id := range ids {
		if id <= last {
			return nil
		}
		last = id
		found := false
		for _, s := range g.order {
			if s.ID == id && s.Status == "META" {
				out[prefix+id+"-"+s.Digest+".mrs"] = s.Digest
				found = true
				break
			}
		}
		if !found {
			return nil
		}
	}
	if cut != "" {
		if !hexID(cut, 64) || !slices.Contains(ids, "ads_domain") {
			return nil
		}
		out[prefix+"ads_domain-cut-"+cut+".txt"] = cut
	}
	return out
}
