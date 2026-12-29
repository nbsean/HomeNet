// SPDX-License-Identifier: GPL-3.0-or-later
package txn

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/nbsean/HomeNet/internal/compiler"
	"github.com/nbsean/HomeNet/internal/platform"
	"github.com/nbsean/HomeNet/internal/policy"
	"github.com/nbsean/HomeNet/internal/runtime"
)

// The compiler emits quoted relative paths. Unrecognized providers or
// missing inputs are never eligible for reuse.
var providerPath = regexp.MustCompile(`(?m)^ +path: "\./((?:proxy|rule)_provider/[^/"]+)"$`)

type precheckProof struct {
	key    string
	assets []precheckAsset
}

type precheckAsset struct {
	rel, link, digest string
}

// A full check may have run with a link removed (new URL), a broken
// link, or a freshly fetched private copy. None proves the live bytes.
func (p *precheckProof) verifyPrivate(tmp string) {
	if p.key == "" {
		return
	}
	for _, asset := range p.assets {
		path := filepath.Join(tmp, asset.rel)
		if asset.link != "" {
			if target, err := os.Readlink(path); err == nil && target == asset.link {
				continue
			}
		} else if platform.PrivateDigestMatches(path, asset.digest, 16<<20) {
			continue
		}
		p.key = ""
		return
	}
}

func (e *Engine) precheckKey(raw []byte) string {
	var p precheckProof
	e.inputKey(context.Background(), raw, &p)
	return p.key
}

// Return a fixed reason only. No paths, IDs, hashes or raw errors in logs.
func (e *Engine) inputKey(ctx context.Context, raw []byte, proof *precheckProof) string {
	*proof = precheckProof{}
	if e.adoptSeeds != nil {
		return "adoption"
	}
	// File-backed public generations require full proof on every run.
	if bytes.Contains(raw, []byte("rule_provider/hn5-")) {
		return "public"
	}
	var b bytes.Buffer
	b.WriteString("precheck-v3:" + policy.SHA256Bytes(raw))
	add := func(path, kind, rel string) string {
		info, err := os.Lstat(path)
		if os.IsNotExist(err) {
			return kind + "_missing"
		}
		if err != nil || !info.Mode().IsRegular() {
			return kind + "_invalid"
		}
		if info.Size() == 0 {
			return kind + "_empty"
		}
		var digest string
		if kind == "core" {
			digest, err = runtime.CoreDigest(ctx, path)
		} else {
			digest, err = platform.RegularSHA256(path, 1<<30)
		}
		if after, statErr := os.Lstat(path); err != nil || statErr != nil || !platform.SameRevision(info, after) {
			return kind + "_unverified"
		}
		if rel != "" {
			asset := precheckAsset{rel: rel, link: path}
			if kind == "rule" {
				asset.link, asset.digest = "", digest
			}
			proof.assets = append(proof.assets, asset)
		}
		b.WriteByte(0)
		b.WriteString(path)
		b.WriteByte(0)
		b.WriteString(digest)
		return ""
	}
	if why := add(e.Env.CoreBin, "core", ""); why != "" {
		return why
	}
	paths := providerPath.FindAllSubmatch(raw, -1)
	if len(paths) == 0 || len(paths) != bytes.Count(raw, []byte("path: \"./")) {
		return "provider_path"
	}
	for _, p := range paths {
		name := string(p[1])
		if strings.HasPrefix(name, "rule_provider/") {
			if !(strings.HasSuffix(name, ".mrs") || strings.HasPrefix(name, "rule_provider/sk_") && strings.HasSuffix(name, ".txt")) {
				return "rule_path"
			}
			if why := add(platform.JoinPath(e.Env.RuleDir, filepath.Base(name)), "rule", name); why != "" {
				return why
			}
		} else if !strings.HasPrefix(name, "proxy_provider/sub_") || !strings.HasSuffix(name, ".yaml") {
			return "proxy_path"
		} else if why := add(platform.JoinPath(e.providerDir(), filepath.Base(name)), "proxy", name); why != "" {
			return why
		}
	}
	files, err := os.ReadDir(e.Env.OpenClashDir)
	if err != nil {
		return "geo_dir"
	}
	for _, f := range files {
		if strings.HasSuffix(f.Name(), ".dat") || strings.HasSuffix(f.Name(), ".mmdb") {
			if why := add(platform.JoinPath(e.Env.OpenClashDir, f.Name()), "geo", f.Name()); why != "" {
				return why
			}
		}
	}
	proof.key = policy.SHA256Bytes(b.Bytes())
	return ""
}

// Bound the reuse window, never extend it on a hit. A restored, modified or
// merely staged config must pass a fresh check before becoming eligible.
func (e *Engine) reusePrecheck(raw []byte, key string) bool {
	why := e.precheckMiss(raw, key)
	if why != "" && e.Log != nil {
		e.Log("precheck_miss=" + why)
	}
	return why == ""
}

func (e *Engine) precheckMiss(raw []byte, key string) string {
	if key == "" || os.Getenv("HOMENET_FORCE_PRECHECK") == "1" {
		return "forced"
	}
	path := platform.JoinPath(compiler.PendingDir(e.v4Staging()), "precheck.sha256")
	data, info, err := platform.ReadRegularFileInfo(path, 64)
	if err != nil || info.Mode().Perm() != 0600 {
		return "no_record"
	}
	if string(data) != key {
		return "inputs_changed"
	}
	if age := time.Since(info.ModTime()); age < 0 || age > 15*time.Minute {
		return "expired"
	}
	applied, err := compiler.Applied(e.v4Staging())
	if err != nil || applied.ConfigSHA256 != policy.SHA256Bytes(raw) {
		return "not_applied"
	}
	live, err := platform.ReadRegularFile(e.v4Target(), maxSeedBytes)
	if err != nil || !bytes.Equal(raw, live) {
		return "live_mismatch"
	}
	return ""
}
