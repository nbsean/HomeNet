// SPDX-License-Identifier: GPL-3.0-or-later
package surface

import (
	"context"
	"os"
	"strings"

	"github.com/nbsean/HomeNet/internal/compiler"
	"github.com/nbsean/HomeNet/internal/intent"
	"github.com/nbsean/HomeNet/internal/platform"
	"github.com/nbsean/HomeNet/internal/runtime"
)

// Match the ordinary controller, manifest, both YAML copies and personal
// revision again for a probe. A sealed policy needs its retained evidence,
// which belongs to the locked administrator workflow, not this plain lookup.
func dnsEvidence(ctx context.Context, paths *compiler.Paths, md *compiler.Mode, m *compiler.Manifest, core, q string, p *compiler.RouteReview) (string, func() bool) {
	env := platform.LoadCLIEnv()
	if m.PublicIndex != "" || core == "" {
		return "", nil
	}
	l, key := compiler.ReadPublicLedger(platform.JoinPath(paths.Etc, "public-plan"))
	if key == "" || l.Claim != nil {
		return "", nil
	}
	which := func() string {
		rt, why := runtime.Locate(ctx, runtime.LocateEnv{OpenClashDir: env.OpenClashDir, CoreBin: env.CoreBin, ProcRoot: platform.LoadPaths().ProcDir}, true, "")
		if why != "" || rt.PID+":"+rt.Ticks != core {
			return ""
		}
		return rt.Cfg
	}
	run := which()
	fi, e := os.Lstat(run)
	if e != nil || !fi.Mode().IsRegular() {
		return "", nil
	}
	event := eventStamp(paths.Etc, env, m, nil)
	if event == "" || len(compiler.VerifyRuntime(compiler.ConfigPath(paths.ConfigDir), run, *md, false, env.OpenClashDir)) != 0 {
		return "", nil
	}
	valid := func() bool {
		info, err := os.Lstat(run)
		return err == nil && platform.SameRevision(fi, info) && ctx.Err() == nil && !platform.Upgrading() &&
			!cfgRecoveryPending(env.BackupDir) && !platform.PairPending(paths.Etc) && which() == run &&
			platform.PrivateDigestMatches(intent.Path(paths.Etc), md.IntentSHA256, intent.MaxFileBytes) &&
			reviewGeneration(*paths, *md) == m.GenerationID && eventStamp(paths.Etc, env, m, nil) == event
	}
	if !valid() {
		return "", nil
	}
	return businessDigest([]any{event, core, platform.RevisionKey(fi), q, p.Kind, p.Index, p.Target, p.DNS}), valid
}

// ProbeDNSFamily reads the connection table first. Recheck immediately
// before the only request that can send a domain and again after observation.
func checkDNS(md compiler.Mode, q string, v6 bool, get func(string) []byte, valid func() bool) map[string]any {
	sent := false
	r := runtime.ProbeDNSFamily(compiler.IndexForDNSReview(md.Intent.Doc), q, v6, func(path string) []byte {
		if strings.HasPrefix(path, "/dns/query?") {
			if sent || !valid() {
				return nil
			}
			sent = true
		}
		return get(path)
	})
	if !sent || !valid() {
		return map[string]any{"result": "unknown", "incomplete": true}
	}
	return r
}
