// SPDX-License-Identifier: GPL-3.0-or-later
package surface

import (
	"os"
	"path/filepath"

	"github.com/nbsean/HomeNet/internal/compiler"
	"github.com/nbsean/HomeNet/internal/intent"
	"github.com/nbsean/HomeNet/internal/platform"
	"github.com/nbsean/HomeNet/internal/txn"
	"github.com/nbsean/HomeNet/internal/vault"
)

// Bind the approved file set to both staged generations and the actual
// local caches, not just a catalog hash. Identities include change time
// but not access time. No paths or credentials are returned to the caller.
func publicBasis(e *txn.Engine, dir string, r *compiler.PublicReport, current string, assets map[string]string, yaml string) string {
	return publicInputs(e, dir, r, current, assets, yaml, false, nil)
}

func publicInputs(e *txn.Engine, dir string, r *compiler.PublicReport, current string, assets map[string]string, yaml string, currentOnly bool, saved *txn.PublicGeneration) string {
	if yaml == "" || len(assets) == 0 || platform.Upgrading() {
		return ""
	}
	root := e.Env.OpenClashDir
	left := 16 << 20
	// Only this trusted executable may be a symlink. Stat the executable
	// reached by the launcher, not the link or the reported version string.
	core, err := os.Stat(e.Env.CoreBin)
	if err != nil || !core.Mode().IsRegular() || core.Mode().Perm()&0111 == 0 {
		return ""
	}
	ids := map[string]any{"core": platform.RevisionKey(core)}
	stamp := func(path string) bool {
		st, err := os.Lstat(path)
		if err != nil || !st.Mode().IsRegular() {
			return false
		}
		ids[path] = platform.RevisionKey(st)
		return ids[path] != nil
	}
	if !stamp(intent.Path(dir)) {
		return ""
	}
	if saved == nil {
		for _, file := range []string{publicReceipt, publicSlots[0], publicSlots[1]} {
			if !stamp(platform.JoinPath(dir, file)) {
				return ""
			}
		}
	} else if !stamp(platform.JoinPath(dir, saved.ProofName())) ||
		saved.Cut != "" && !stamp(filepath.Join(root, "rule_provider", "hn5-"+saved.Index, "ads_domain-cut-"+saved.Cut+".txt")) {
		return ""
	}
	if p := vault.Path(dir); !stamp(p) {
		if _, err := os.Lstat(p); !os.IsNotExist(err) {
			return ""
		}
	}
	for rel := range assets {
		if !stamp(platform.JoinPath(root, rel)) {
			return ""
		}
	}
	for _, s := range r.Evidence[0].Sources {
		if s.Status != "META" || !s.Active {
			continue
		}
		rel := "rule_provider/hn5-" + current + "/" + s.ID + "-" + s.Digest + ".mrs"
		got, n := platform.AssetDigest(root, rel, "", min(left, 8<<20))
		if got == "" || got != s.Digest || !stamp(platform.JoinPath(root, rel)) {
			return ""
		}
		left -= n
	}
	if currentOnly {
		return businessDigest([]any{"switch-input-1", ids, assets, yaml})
	}
	staging := compiler.StagingDir(e.Env.StagingDir)
	if saved != nil && saved.Seal != "" && !stamp(e.Env.RuntimeActiveCfg) {
		return ""
	}
	cfg := compiler.ConfigPath(e.Env.ConfigDir)
	manifest := platform.JoinPath(staging, "applied.json")
	// An offline first installation can have neither. A partial pair or
	// disagreement is never taken as the absence of a baseline.
	_, ce := os.Lstat(cfg)
	_, me := os.Lstat(manifest)
	if !os.IsNotExist(ce) || !os.IsNotExist(me) {
		m, err := compiler.Applied(staging)
		if err != nil || !stamp(cfg) || !stamp(manifest) {
			return ""
		}
		sum, err := platform.RegularSHA256(cfg, 8<<20)
		if err != nil || sum != m.ConfigSHA256 {
			return ""
		}
		ids["applied"] = m
	}
	return businessDigest([]any{"plan-input-1", ids, assets, yaml})
}
