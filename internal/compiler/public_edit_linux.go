// SPDX-License-Identifier: GPL-3.0-or-later
//go:build linux

package compiler

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"

	"github.com/nbsean/HomeNet/internal/platform"
	"github.com/nbsean/HomeNet/internal/policy"
)

// A published copy can be shared only within the current audit, after
// checking the exact generation digest. Editors read the file themselves.
type editCheck struct {
	etc, assets, config string
	published           *policy.BoundedNode
	trial               map[string]string
}

func (l *PublicLedger) auditDownloads(m *Manifest, etc, assets string, published *policy.BoundedNode) map[string]string {
	input := editCheck{etc: etc, assets: assets, published: published, trial: make(map[string]string)}
	if order, _ := l.checkedOrder(m, &input); order == nil {
		return nil
	}
	return input.trial
}

// EditOrder returns only detached rank and owner constraints. A deserialized
// claim is never marked verified and cannot confer an execution permit.
// The bool distinguishes lock contention from a missing or stale proof.
func (l *PublicLedger) EditOrder(m *Manifest, env platform.CLIEnv, etc string) (*PublicRecipe, bool) {
	return l.checkedOrder(m, &editCheck{etc: etc, assets: env.OpenClashDir, config: env.ConfigDir})
}

func (l *PublicLedger) checkedOrder(m *Manifest, in *editCheck) (*PublicRecipe, bool) {
	a, _ := l.Claim.Endpoint(*m)
	if a == nil || a.Seal == "" || m.EditBinding == "" {
		return nil, false
	}
	binding, busy := a.readBinding(m, in)
	if binding != m.EditBinding {
		return nil, busy
	}
	fi, err := os.Lstat(platform.JoinPath(in.etc, a.ProofName()))
	if err != nil || l.Owned[a.Proof] != ProofTicket(a.Index, fi) {
		return nil, false
	}
	p, ok := a.recipe(l.Claim.Recipes[a.Fix])
	if !ok {
		return nil, false
	}
	return &PublicRecipe{Order: p.Order, Subgroup: p.Subgroup, editOwners: p.PersonalOwners()}, false
}

// EditBinding anchors the rank guard to the committed endpoint, its own
// proof and the exact managed files in the published policy. The rpcd
// process never reconstructs a trusted recipe or runs a kernel probe.
// Application still requires full replay of both endpoints.
func (a *PublicGeneration) EditBinding(m *Manifest, env platform.CLIEnv, etc string) (binding string, busy bool) {
	return a.readBinding(m, &editCheck{etc: etc, assets: env.OpenClashDir, config: env.ConfigDir})
}

func (a *PublicGeneration) readBinding(m *Manifest, in *editCheck) (string, bool) {
	lock, why := platform.LockProviders(in.assets)
	if why != "" {
		return "", why == "provider_busy"
	}
	defer lock.Close()
	return a.editBinding(m, in), false
}

func (a *PublicGeneration) editBinding(m *Manifest, in *editCheck) string {
	if !a.Matches(m) || !hexID(a.Seal, 64) || !hexID(a.Index, 64) || !hexID(a.Proof, 64) {
		return ""
	}
	for _, name := range []string{"public-rule-tickets", ProofDir} {
		if st, err := os.Lstat(platform.JoinPath(in.etc, name)); err != nil || !platform.PrivateCacheDirectory(st) {
			return ""
		}
	}
	// A passive audit can supply its own digest-checked published copy.
	root := in.published
	if root == nil {
		raw, err := platform.ReadRegularFile(ConfigPath(in.config), policy.MaxRuntimePolicyBytes)
		if err != nil || sha256Hex(raw) != a.Sum {
			return ""
		}
		root, err = policy.ParseBoundedYAML(raw, policy.MaxRuntimePolicyBytes, policy.MaxYAMLAliases)
		if err != nil {
			return ""
		}
	}
	providers := get(root, "rule-providers")
	if providers == nil || providers.Kind != policy.YMap {
		return ""
	}
	var paths []string
	left := 16 << 20
	download := false
	for i, id := range providers.Keys() {
		v := providers.Vals()[i]
		if scalar(get(v, "type")) != "file" {
			continue
		}
		path := scalar(get(v, "path"))
		leaf, ok := strings.CutPrefix(path, managedPrefix+a.Index+"/")
		if !ok || filepath.Base(leaf) != leaf {
			return ""
		}
		src, digest := platform.ProjectionLeaf(leaf)
		if src != "" {
			if src != id {
				return ""
			}
			if downloadSource(id) {
				download = true
				if in.trial != nil {
					in.trial[id] = path
				}
			}
		} else {
			digest = fileDigest(id, ruleShape{typ: "file", path: path, format: scalar(get(v, "format")), behavior: scalar(get(v, "behavior"))})
		}
		rel := path[2:]
		got, n := platform.AssetDigest(in.assets, rel, "", min(left, 8<<20))
		if got == "" || got != digest {
			return ""
		}
		paths = append(paths, rel)
		left -= n
	}
	if !download {
		return ""
	}
	return a.editStamp(m, in.assets, in.etc, paths)
}

// Both editors and a full replay bind the same private files and tickets.
// Only the compiler or the validated published provider list supplies paths.
func (a *PublicGeneration) editStamp(m *Manifest, root, etc string, paths []string) string {
	ids := map[string]any{}
	stamp := func(path string) bool {
		info, err := os.Lstat(path)
		if err != nil || !platform.PrivateRuleFile(info) {
			return false
		}
		ids[path] = platform.RevisionKey(info)
		return true
	}
	ticket := filepath.Join(etc, "public-rule-tickets", a.Index)
	if !stamp(ticket) || !stamp(platform.JoinPath(etc, a.ProofName())) {
		return ""
	}
	for _, rel := range paths {
		if !stamp(platform.JoinPath(root, rel)) {
			return ""
		}
		src, digest := platform.ProjectionLeaf(filepath.Base(rel))
		if src != "" && !stamp(ticket+"."+platform.ProjectionKey(src, digest)) {
			return ""
		}
	}
	b, _ := json.Marshal([]any{a, m.IntentSHA256, m.SecretsSHA256, ids})
	return sha256Hex(b)
}

// The transaction separately replays the index and verifies the bytes under
// the provider lock. Recheck the manifest stamp without a second asset scan.
func (p *FrozenProjections) MatchesRegistration(a *PublicGeneration, m *Manifest, root, etc string) bool {
	return m.EditBinding != "" && m.EditBinding == a.editStamp(m, root, etc, p.preview.publishedFiles)
}
