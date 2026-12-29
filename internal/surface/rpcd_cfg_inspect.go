// SPDX-License-Identifier: GPL-3.0-or-later
package surface

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"maps"
	"net/netip"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/nbsean/HomeNet/internal/compiler"
	"github.com/nbsean/HomeNet/internal/intent"
	"github.com/nbsean/HomeNet/internal/platform"
	"github.com/nbsean/HomeNet/internal/policy"
	"github.com/nbsean/HomeNet/internal/runtime"
)

// A draft may change local business and routing declarations, never the
// source of a provider, a credential reference or an inspection cache path.
// Rehydrate redacted references only for IDs already in the saved document.
func inspectionDraft(doc, draft map[string]any) bool {
	for key, value := range draft {
		switch key {
		case "base":
			continue
		case "general", "business", "sensitive":
			if _, ok := value.(map[string]any); !ok {
				return false
			}
		case "self_pools", "front_groups", "exit_groups":
		case "airports", "self_nodes":
			ref := "node_ref"
			if key == "airports" {
				ref = "subscription_ref"
			}
			refs := map[string]any{}
			saved, _ := doc[key].([]any)
			for _, v := range saved {
				row := v.(map[string]any)
				refs[row["id"].(string)] = row[ref]
			}
			items, ok := value.([]any)
			if !ok {
				return false
			}
			for _, v := range items {
				row, _ := v.(map[string]any)
				id, _ := row["id"].(string)
				if _, supplied := row[ref]; supplied || refs[id] == nil {
					return false
				}
				row[ref] = refs[id]
			}
		default:
			return false
		}
		doc[key] = value
	}
	return true
}

func inspectPlan(plan map[string]any) (reply map[string]any) {
	for k, v := range plan {
		switch k {
		case "inspect", "rules":
		case "sukka_reject", "business", "layered", "compare":
			if _, ok := v.(bool); !ok {
				return cfgErr(codeInvalidParam)
			}
		case "profile":
			if _, ok := v.(string); !ok {
				return cfgErr(codeInvalidParam)
			}
		case "disabled", "parts", "previous", "routes", "draft":
			if _, ok := v.(map[string]any); !ok {
				return cfgErr(codeInvalidParam)
			}
		case "remove":
			if _, ok := v.([]any); !ok {
				return cfgErr(codeInvalidParam)
			}
		default:
			return cfgErr(codeInvalidParam)
		}
	}
	dir := cfgDir()
	stable := intent.ObservePair(dir)
	st, code := loadVault(dir)
	if code != "" {
		return cfgErr(code)
	}
	l, err := intent.Load(dir, st)
	if !stable() {
		return cfgErr(codeBusy)
	}
	rules, ok := plan["rules"].([]any)
	if err != nil || !l.Present || !l.Valid || !ok {
		return cfgErr(codeInvalidParam)
	}
	defer func() {
		if sum, err := platform.RegularSHA256(intent.Path(dir), intent.MaxFileBytes); err != nil || sum != l.SHA256 || !stable() {
			reply = cfgErr(codeConflict)
		}
	}()
	doc := l.Doc
	draft, _ := plan["draft"].(map[string]any)
	if draft != nil {
		if draft["base"] != strconv.Itoa(l.Revision)+"-"+l.SHA256[:12] {
			return cfgErr(codeConflict)
		}
		if !inspectionDraft(doc, draft) {
			return cfgErr(codeInvalidParam)
		}
	}
	saved, _ := doc["custom_rules"].([]any)
	doc["custom_rules"] = rules
	apply := func(d, step map[string]any) {
		g := d["general"].(map[string]any)
		for k, key := range map[string]string{"disabled": "disabled_rules", "sukka_reject": "sukka_reject", "layered": "layered_rules", "profile": "rule_profile", "business": "business_rules", "parts": "business_parts"} {
			if val, ok := step[k]; ok {
				g[key] = val
			}
		}
		if val, ok := step["routes"]; ok {
			d["service_routes"] = val
		}
	}
	apply(doc, plan)
	res := intent.Validate(doc, st)
	if len(res.Errors) > 0 {
		return cfgErr(codeInvalidParam)
	}
	slot, err := platform.LockHeavy(dir)
	if err != nil {
		return cfgErr(codeBusy)
	}
	defer slot.Close()
	if ids, ok := plan["remove"].([]any); ok {
		remove := map[int]bool{}
		for _, v := range ids {
			n, _ := v.(json.Number)
			i, e := strconv.Atoi(n.String())
			if e != nil || i < 1 || i > len(rules) || remove[i] {
				return cfgErr(codeInvalidParam)
			}
			remove[i] = true
		}
		kept := []any{}
		for i, r := range rules {
			if !remove[i+1] {
				kept = append(kept, r)
			}
		}
		doc["custom_rules"] = kept
		after := intent.Validate(doc, st)
		if len(after.Errors) > 0 {
			return cfgErr(codeInvalidParam)
		}
		if invalid := businessPrecheck(after.Doc); invalid != nil {
			return invalid
		}
		// Removing a conflict can produce a valid draft. There is still
		// no policy to compare on the original side of that repair.
		if businessPrecheck(res.Doc) != nil {
			return map[string]any{"remaining": len(kept), "partial": true, "dns_unknown": true}
		}
		return map[string]any{"remaining": len(kept), "dns_changed": compiler.RuleDNSChanged(res.Doc, after.Doc)}
	}
	if invalid := businessPrecheck(res.Doc); invalid != nil {
		return invalid
	}
	var previous map[string]any
	if plan["compare"] == true {
		if prev, ok := plan["previous"].(map[string]any); ok {
			previous = maps.Clone(doc)
			previous["general"] = maps.Clone(doc["general"].(map[string]any))
			apply(previous, prev)
		} else {
			previous = compiler.AlternateRuleOrder(res.Doc)
		}
		// Validate both explicit and implicit baselines before comparing policy.
		old := intent.Validate(previous, st)
		if len(old.Errors) > 0 {
			return cfgErr(codeInvalidParam)
		}
		previous = old.Doc
		if invalid := businessPrecheck(previous); invalid != nil {
			return invalid
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 6*time.Second)
	defer cancel()
	low, read, sites := inspectionReader(ctx)
	rows, partial := compiler.InspectLocalRules(ctx, res.Doc, low, read, sites)
	if previous != nil {
		diff := compiler.OrderDelta(previous, res.Doc, rows)
		diff["inspection"] = rows
		diff["partial"] = partial
		return diff
	}
	current, _ := res.Doc["custom_rules"].([]any)
	same := slices.EqualFunc(saved, current, func(a, b any) bool {
		// Both inputs have passed the scalar-only custom rule schema.
		return maps.Equal(a.(map[string]any), b.(map[string]any))
	})
	if len(rows) > 0 && same && len(draft) <= 1 && ctx.Err() == nil {
		// A cold curl/controller after a reload can take over a second on
		// low-memory routers. Keep this inside the overall inspection deadline.
		probe, stop := context.WithTimeout(ctx, 3*time.Second)
		defer stop()
		if body, ok := strings.CutSuffix(subCtlGet(probe, "/rules"), "\n200"); ok && len(body) <= 1<<20 {
			compiler.AttachRuleHits(res.Doc, rows, runtime.ReviewRules([]byte(body)))
		}
	}
	sources := compiler.SourceMatches(res.Doc)
	compiler.SuggestTidy(res.Doc, rows, sources, low || ctx.Err() != nil)
	return map[string]any{"sources": sources, "inspection": rows, "partial": partial, "low_memory": low}
}

func inspectionReader(ctx context.Context) (bool, compiler.CacheReader, compiler.GeoStream) {
	env := platform.LoadCLIEnv()
	remaining := 16 << 20
	path := platform.MeminfoPath()
	free := func() int {
		kb, _ := platform.AvailableKB(path)
		return kb
	}
	low := free() < 80*1024
	if low {
		remaining = 256 << 10
	}
	read := func(name string) []byte {
		if ctx.Err() != nil || filepath.Base(name) != name {
			return nil
		}
		kb := free()
		if kb < 24*1024 || (!low && kb < 80*1024) {
			return nil
		}
		if name == "GeoSite.dat" {
			size := 16 << 20
			if low {
				size = 6 << 20
			}
			return platform.ReadInspectionCache(platform.JoinPath(env.OpenClashDir, name), size)
		}
		limit := min(remaining, 4<<20)
		if limit <= 0 {
			return nil
		}
		if low && strings.HasSuffix(name, ".mrs") {
			return nil
		}
		b := platform.ReadInspectionCache(filepath.Join(env.OpenClashDir, "rule_provider", name), limit)
		if strings.HasSuffix(name, ".mrs") {
			b = platform.DecodeDomainCache(ctx, env.CoreBin, b, limit)
		}
		remaining -= len(b)
		return b
	}
	stream := func(visit func(io.Reader) bool) bool {
		return ctx.Err() == nil && free() >= 24*1024 && platform.VisitInspectionCache(platform.JoinPath(env.OpenClashDir, "GeoSite.dat"), 6<<20, visit)
	}
	return low, read, stream
}

func runNetworkReview(p map[string]any) map[string]any {
	probe := p["dns_probe"] == true
	proof, supplied := p["dns_proof"].(string)
	if probe != supplied || probe && len(proof) != 64 {
		return cfgErr(codeInvalidParam)
	}
	query, v6 := p["query"].(string), false
	if name, ok := strings.CutPrefix(query, "packages:"); ok {
		if probe || name == "." {
			return cfgErr(codeInvalidParam)
		}
		opts, _ := p["draft"].(map[string]any)
		return reviewPublic(name, opts)
	}
	stable := intent.ObservePair(cfgDir())
	if !stable() {
		return cfgErr("E_RECOVERY_REQUIRED")
	}
	if probe {
		// Only probes use this prefix. IPv6 literals may also start with aaaa:
		query, v6 = strings.CutPrefix(query, "aaaa:")
		if p["draft"] != nil || !intent.PublicDomain(strings.TrimSuffix(strings.ToLower(query), ".")) {
			return cfgErr(codeInvalidParam)
		}
	}
	if id, ok := strings.CutPrefix(p["query"].(string), "snapshot:"); ok {
		if !platform.RollbackSnapshotNameOK(id) || p["draft"] != nil {
			return cfgErr(codeInvalidParam)
		}
		env := platform.LoadCLIEnv()
		dir := platform.LoadPaths().SnapshotDir
		if dir != env.BackupDir {
			return cfgErr(codeInvalidParam)
		}
		result := policy.SnapshotReview(dir, platform.JoinPath(dir, id), env.RestoreRoot)
		if result == nil {
			return cfgErr(codeValidation)
		}
		return map[string]any{"comparison": result}
	}
	if cfgRecoveryPending(platform.LoadCLIEnv().BackupDir) {
		return cfgErr("E_RECOVERY_REQUIRED")
	}
	q := strings.ToLower(strings.TrimSuffix(strings.TrimSpace(query), "."))
	traffic := q == "recovery:" && !probe
	if traffic {
		q = ""
	}
	key, service := strings.CutPrefix(q, "service:")
	if service {
		if probe || p["draft"] != nil || serviceTarget(key) == "" {
			return cfgErr(codeInvalidParam)
		}
	} else if q != "" && !intent.PublicDomain(q) {
		a, e := netip.ParseAddr(q)
		if e != nil || a.Zone() != "" {
			return cfgErr(codeInvalidParam)
		}
		q = a.String()
	}
	paths := compiler.DefaultPaths()
	md := compiler.DetectMode(paths.Etc)
	saved := md.Intent
	if !md.V4() || !saved.Valid {
		return cfgErr(codeInvalidParam)
	}
	slot, err := platform.LockHeavy(paths.Etc)
	if err != nil {
		return cfgErr(codeBusy)
	}
	defer slot.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 7*time.Second)
	defer cancel()
	doc := saved.Doc
	if d, ok := p["draft"].(map[string]any); ok {
		v := intent.Validate(d, md.Vault)
		if q == "" || len(v.Errors) > 0 || v.SchemaUnsupported || businessPrecheck(v.Doc) != nil {
			return cfgErr(codeInvalidParam)
		}
		doc = v.Doc
	}
	var ep policy.Endpoints
	var core string
	idx := compiler.IndexForReview(saved.Doc)
	var dest *policy.Endpoints
	if service {
		dest = &ep
	}
	get, _ := controllerAction(ctx, false, dest, &core, &idx)
	if service {
		return checkService(ctx, ep, key, paths, md, get)
	}
	if q == "" {
		health := cfgReply(runtime.FilteredHealth(idx, get("/proxies")))
		if health == nil && !reviewMemory(platform.LoadPaths()) {
			health = map[string]any{"low_memory": true}
		}
		if health != nil && health["low_memory"] != true {
			state := "unknown"
			m, err := compiler.Applied(paths.Staging)
			if err == nil {
				state = compiler.AppliedState(paths, md, m)
			}
			health.set("recovery_state", state)
			if state == "applied" {
				st := loadMedia(paths, m.GenerationID, core)
				health.set("families", map[string]string{"destination": "unknown", "exit": "unknown"})
				if signals := evidenceSummary(st, health, time.Now().Unix()); len(signals) > 0 {
					health.set("signals", signals)
				}
				health.set("recovery", recoverySummary(st, time.Now().Unix()))
				health.set("switches", st.Events)
				if age := time.Now().Unix() - st.Watch.IncidentAt; age >= 0 && age <= 300 {
					switch st.Watch.Incident {
					case "stalled", "checked", "failed", "timeout", "unconfirmed":
						health.set("incident", map[string]any{"age": age, "result": st.Watch.Incident})
					}
				}
				if len(st.Fronts) > 0 {
					health.set("front_checks", st.Fronts)
				}
				if traffic && (len(st.Events) > 0 || len(st.Fronts) > 0) {
					reads := 0
					packets := map[string]runtime.DatagramActivity{}
					health.set("traffic", runtime.RecoveryTraffic(&idx, st.Events, health, time.Now().Unix(), func() []byte {
						if reads > 0 {
							time.Sleep(200 * time.Millisecond)
						}
						reads++
						kb, ok := platform.AvailableKB(platform.MeminfoPath())
						var body []byte
						if ok && kb >= 40*1024 && ctx.Err() == nil {
							body = get("front-streams")
						}
						if note := observationLimit(kb, ok, body); note != "" {
							health.set("observation_limit", note)
						}
						return body
					}, packets))
					if len(packets) > 0 {
						health.set("datagrams", packets)
					}
					if reads > 0 && reviewGeneration(paths, md) != m.GenerationID {
						health = map[string]any{"recovery_state": "unknown"}
					}
				}
			}
		}
		result := cfgReply{"health": map[string]any(health)}
		if traffic {
			result.set("sub_cache", runtime.SubscriptionCacheUsage(platform.LoadCLIEnv().SecDir))
		}
		if _, err := os.Stat("/usr/bin/homenet-access"); os.IsNotExist(err) {
			result.set("access_missing", true)
		}
		return result
	}
	state, stage, m := compiler.GenerationState(paths, md)
	var live, applied map[string]any
	var observed []compiler.ObservedRule
	if state == "applied" {
		applied = saved.Doc
		if p["draft"] == nil {
			data, rules := reviewPair(get("pair"))
			live = runtime.ReviewLive(idx, q, data)
			observed = runtime.ReviewRules(rules)
		}
	}
	low, read, sites := inspectionReader(ctx)
	preview, active := compiler.CompareRoutes(ctx, doc, q, low, compiler.ReviewCache(doc, applied, read), sites, observed, idx)
	if !stable() || !platform.PrivateDigestMatches(intent.Path(paths.Etc), saved.SHA256, intent.MaxFileBytes) {
		return cfgErr(codeConflict)
	}
	if state == "applied" && (m.GenerationID == "" || reviewGeneration(paths, md) != m.GenerationID) {
		state, active, live = "unknown", nil, nil
		preview = compiler.RouteReview{Partial: true}
	}
	result := cfgReply{"preview": preview, "active": active, "live": live, "low_memory": low, "state": state, "stage": stage, "saved_revision": saved.Revision, "saved_prefix": saved.SHA256[:12]}
	if state == "applied" && p["draft"] == nil {
		result.set("generation_id", m.GenerationID)
	}
	if !low && ctx.Err() == nil && state == "applied" && p["draft"] == nil && intent.PublicDomain(q) && preview.AllowsDNSProbe(active) {
		token, valid := dnsEvidence(ctx, &paths, &md, m, core, q, &preview)
		if token != "" {
			if probe && token == proof {
				return map[string]any{"dns": checkDNS(md, q, v6, get, valid)}
			}
			result.set("dns_proof", token)
		}
	}
	if probe {
		return cfgErr(codeConflict)
	}
	return result
}

// Describe this on-demand observation only. The larger diagnostic read
// can succeed even when the background flow sampler cannot use the table.
func observationLimit(kb int, ok bool, body []byte) string {
	switch {
	case !ok:
		return "unavailable"
	case kb < 40*1024:
		return "memory"
	case len(body) == 0:
		return "unavailable"
	case len(body) > 32<<10:
		return "table"
	}
	return ""
}

// A configuration saved but not yet applied must never label live paths.
// Only inspect the active manifest, without reading an unrelated draft.
func reviewGeneration(paths compiler.Paths, md compiler.Mode) string {
	m, err := compiler.Applied(paths.Staging)
	if err == nil && compiler.AppliedState(paths, md, m) == "applied" {
		return m.GenerationID
	}
	return ""
}

func reviewMemory(paths platform.Config) bool {
	kb, _ := platform.AvailableKB(paths.MeminfoPath)
	return kb >= 24*1024
}

// Resolve the running controller once, independent of the saved or staged
// config. Never use a draft, a user-provided endpoint or a CLI shell seam.
func controllerAction(ctx context.Context, unpin bool, dest *policy.Endpoints, core *string, health ...*compiler.ReviewIndex) (func(string) []byte, func(string) bool) {
	unavailable := func(string) []byte { return nil }
	paths := platform.LoadPaths()
	enough := func() bool {
		return ctx.Err() == nil && reviewMemory(paths)
	}

	if !enough() {
		return unavailable, nil
	}
	env := platform.LoadCLIEnv()
	p := runtime.ProbeEnv{Run: platform.ExecRunner{}, Locate: runtime.LocateEnv{OpenClashDir: env.OpenClashDir, CoreBin: env.CoreBin, ProcRoot: paths.ProcDir}}
	rt, tok := runtime.Locate(ctx, p.Locate, true, "")
	if tok != "" {
		return unavailable, nil
	}
	ctx = runtime.WithController(ctx, rt)
	if dest != nil {
		ep, tok := p.ResolveEndpoints(ctx, rt.Cfg)
		if tok != "" {
			return unavailable, nil
		}
		*dest = ep
	}
	request := func(method, path string, idx *compiler.ReviewIndex) []byte {
		timeout := 5
		if strings.HasPrefix(path, "/dns/query?") {
			timeout = 4
		}
		raw, rc := p.Controller(ctx, rt.Cfg, runtime.ControllerRequest{Method: method, Path: path, Connect: 2, Timeout: timeout, Index: idx})
		if path == "service-sample" && rc == 63 {
			return []byte{}
		}
		return raw
	}
	// A core can restart under the same applied configuration. Do not
	// interpret its selection against a previous process's counters.
	if core != nil {
		*core = rt.PID + ":" + rt.Ticks
	}
	return func(path string) []byte {
			if !enough() {
				return nil
			}
			if strings.HasPrefix(path, "/proxies/") && strings.Contains(path, "\x1e") {
				return request("GET", path, nil)
			}
			if path == "pair" {
				return request("GET", path, nil)
			}
			var idx *compiler.ReviewIndex
			if path == "/proxies" && len(health) > 0 {
				idx = health[0]
			}
			raw := request("GET", path, idx)
			if path == "service-sample" && raw != nil && len(raw) == 0 {
				return raw // size limit, distinct from a missing response
			}
			if strings.HasPrefix(path, "/proxies/") && strings.Contains(path, "/delay?timeout=3500&") {
				return recoveryBody(raw)
			}
			return checkedBody(raw, 2<<20)
		}, func(id string) bool {
			if unpin {
				return enough() && string(request("DELETE", "/proxies/"+policy.URLQuote(id), nil)) == "\n204"
			}
			return enough() && string(request("DELETE", "/connections/"+id, nil)) == "\n204"
		}
}

// Preserve only the core's error category. Neither an upstream body nor
// a local transport error can be interpreted as a positive delay.
func recoveryBody(raw []byte) []byte {
	switch {
	case bytes.HasSuffix(raw, []byte("\n504")):
		return []byte("timeout")
	case bytes.HasSuffix(raw, []byte("\n503")):
		return []byte("failed")
	}
	return checkedBody(raw, 65536)
}

// RS cannot occur unescaped in JSON. Fail closed on bad framing, and
// independently verify each HTTP status and decoded input ceiling.
func checkedBody(b []byte, limit int) []byte {
	body, ok := bytes.CutSuffix(b, []byte("\n200"))
	if !ok || len(body) > limit {
		return nil
	}
	return body
}
func reviewPair(b []byte) ([]byte, []byte) {
	conn, rest, ok := bytes.Cut(b, []byte{0x1e})
	rules, tail, end := bytes.Cut(rest, []byte{0x1e})
	if !ok || !end || len(tail) != 0 {
		return nil, nil
	}
	return checkedBody(conn, 2<<20), checkedBody(rules, 1<<20)
}

func runUnpin(p map[string]any) map[string]any        { return mediaAction(p, true) }
func runDNSReconnect(p map[string]any) map[string]any { return mediaAction(p, false) }
func mediaAction(p map[string]any, unpin bool) map[string]any {
	group, _ := p["group"].(string)
	if p["confirm"] != true || group != "AI" && group != "HQ_IP" && !runtime.MediaTarget(group) {
		return cfgErr(codeInvalidParam)
	}
	if unpin && !runtime.MediaTarget(group) {
		return cfgErr(codeInvalidParam)
	}
	paths := compiler.DefaultPaths()
	slot, err := platform.LockHeavy(paths.Etc)
	if err != nil {
		return cfgErr(codeBusy)
	}
	defer slot.Close()
	md := compiler.DetectMode(paths.Etc)
	if !md.V4() {
		return cfgErr(codeValidation)
	}
	gen := reviewGeneration(paths, md)
	if gen == "" {
		return cfgErr(codeConflict)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 6*time.Second)
	defer cancel()
	get, closeOne := controllerAction(ctx, unpin, nil, nil)
	if closeOne == nil {
		return cfgErr(codeConflict)
	}
	// Revalidate after collecting live evidence, before the first action.
	// A batch is bounded to four local IDs under the same heavy lock.
	verified := false
	closeVerified := func(id string) bool {
		if !verified {
			verified = reviewGeneration(paths, md) == gen
		}
		return verified && closeOne(id)
	}
	idx := compiler.IndexForReview(md.Intent.Doc)
	m, _ := md.Intent.Doc["sensitive"].(map[string]any)
	if runtime.MediaTarget(group) {
		g, _ := md.Intent.Doc["general"].(map[string]any)
		m, _ = g["media_exits"].(map[string]any)
	}
	cfg, _ := m[strings.ToLower(group)].(map[string]any)
	if unpin {
		if !runtime.ReleaseMediaPin(idx, group, cfg, get, closeVerified) {
			return cfgErr(codeConflict)
		}
		return map[string]any{"complete": true}
	}
	count, ok := runtime.ReconnectDNS(idx, group, cfg, get, closeVerified)
	if !ok && count == 0 {
		return cfgErr(codeConflict)
	}
	return map[string]any{"closed": count, "complete": ok}
}
