//go:build linux

// SPDX-License-Identifier: GPL-3.0-or-later
package surface

import (
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"testing"

	"github.com/nbsean/HomeNet/internal/business"
	"github.com/nbsean/HomeNet/internal/compiler"
)

func TestProductUnboundFrontBypass(t *testing.T) {
	for _, method := range []string{"intent_set", "secret_batch"} {
		for _, fail := range []string{"direct", "reject"} {
			t.Run(method+"/"+fail, func(t *testing.T) {
				b := newCfgBox(t)
				d := minimalIntent()
				d["front_groups"] = []any{policyMap{"id": "unused", "members": []any{"sub:s1"}, "fallback": fail}}
				p := policyDraft(d, 0)
				if method == "secret_batch" {
					delete(d, "self_nodes")
					delete(d, "nezha")
					p = policyMap{"items": []any{policyMap{"type": "url", "ref": "sub_a", "value": cfgCanaryURL}}, "initial": d}
				} else {
					b.seed()
				}
				if fail == "direct" {
					var before string
					if method == "intent_set" {
						before = dirDigest(t, b.etc)
					}
					requirePolicyCode(t, b.fail(method, js(t, p), codeValidation), business.ErrConfirmation.Error())
					p["business_review"] = policyMap{"mode": "preview"}
					r := b.ok(method, p)["business_review"].(policyMap)
					if r["requires_permission"] != true || !hasBusinessFinding(r, "PERMISSION_EXPANDED", "front:unused", "") {
						t.Fatalf("missing permission: %v", r["issues"])
					}
					accept := policyMap{"mode": "confirm", "changes": true, "fingerprint": r["fingerprint"]}
					p["business_review"] = accept
					requirePolicyCode(t, b.fail(method, js(t, p), codeValidation), business.ErrPermission.Error())
					if method == "secret_batch" {
						// A real write request can acquire the lock. Neither member
						// of the transaction may be committed without permission.
						for _, name := range []string{"intent.json", "secrets.yaml"} {
							if _, err := os.Stat(filepath.Join(b.etc, name)); !os.IsNotExist(err) {
								t.Fatal("wrote unapproved pair", name)
							}
						}
					} else if dirDigest(t, b.etc) != before {
						t.Fatal("wrote unapproved draft")
					}
					accept["permission"] = true
				}
				b.ok(method, p)
			})
		}
	}
}

func TestProductProjection(t *testing.T) {
	b, d, _ := policySetup(t)
	savePolicy(t, b, policyDraft(d, 0))
	p := policyDraft(d, 1)
	before := dirDigest(t, b.etc)
	request := policyMap{"mode": "preview", "path_previous": "pool:fixed", "path_target": "exit:game"}
	p["business_review"] = request
	r := b.ok("intent_set", p)["path_review"].(policyMap)
	if r["limit"] != float64(compiler.GroupLimit) || r["groups"].(float64) <= 0 || r["simulation"] != nil || r["faults"] != nil {
		t.Fatal("ordinary path inspection", r)
	}
	fixed, game := r["saved"].(policyMap), r["draft"].(policyMap)
	if r["expanded"] != true || fixed["state"] != "paths" || game["state"] != "paths" ||
		len(fixed["paths"].([]any)) != 1 || len(game["paths"].([]any)) < 2 {
		t.Fatalf("bad projection: %v", r)
	}
	path := fixed["paths"].([]any)[0].(policyMap)
	if path["landing"] != "node:n2" || path["front"] != "node:n1" {
		t.Fatalf("unexpected path %v", path)
	}
	for _, field := range []string{"path_previous", "path_target"} {
		value := request[field]
		request[field] = "pool:missing"
		b.fail("intent_set", js(t, p), codeInvalidParam)
		request[field] = value
	}
	if dirDigest(t, b.etc) != before {
		t.Fatal("preview mutated state")
	}
}

func TestProductPathSimulation(t *testing.T) {
	b, d, _ := policySetup(t)
	savePolicy(t, b, policyDraft(d, 0))
	p := policyDraft(d, 1)
	before := dirDigest(t, b.etc)
	req := policyMap{"mode": "preview", "path_target": "exit:game", "path_domain": "a.game.example", "path_failures": []any{"node:n1>node:n2"}}
	p["business_review"] = req
	reply := b.ok("intent_set", p)
	paths := reply["path_review"].(policyMap)
	sim := paths["simulation"].(policyMap)
	if paths["groups"].(float64) <= 0 || paths["limit"] != float64(compiler.GroupLimit) ||
		!slices.Contains(paths["faults"].([]any), any("node:n1>node:n2")) || sim["first"] != "main" ||
		sim["path"].(policyMap)["landing"] != "node:n1" || sim["dns_path"].(policyMap)["landing"] != "node:n1" {
		t.Fatal(paths)
	}
	approval := policyMap{"mode": "confirm", "changes": true, "permission": true, "fingerprint": reply["business_review"].(policyMap)["fingerprint"]}
	p["business_review"] = approval
	b.fail("intent_set", js(t, p), codeConflict)
	for _, key := range []string{"path_domain", "path_target", "path_failures"} {
		approval[key] = req[key]
		b.fail("intent_set", js(t, p), codeInvalidParam)
		delete(approval, key)
	}
	p["business_review"] = req
	simulate := func() policyMap {
		t.Helper()
		return b.ok("intent_set", p)["path_review"].(policyMap)["simulation"].(policyMap)
	}
	req["path_target"], req["path_domain"], req["path_failures"] = "PROXY", "dl.game.example", []any{"pool:fixed"}
	sim = simulate()
	if sim["dns_source"] != "standalone" || sim["reason"] != "dns_unavailable" || sim["action"] != "proxy" || sim["dns_allowed"] != false {
		t.Fatal(sim)
	}
	req["path_target"], req["path_domain"], req["path_failures"] = "pool:fixed", "pay.game.example", []any{}
	sim = simulate()
	if sim["dns_source"] != "independent" || sim["dns"] != "DIRECT" || sim["dns_allowed"] != true {
		t.Fatal(sim)
	}
	req["path_failures"] = []any{"pool:fixed"}
	sim = simulate()
	if sim["action"] != "reject" || sim["dns_allowed"] != false {
		t.Fatal(sim)
	}
	delete(req, "path_domain")
	sim = simulate()
	if sim["first"] != "" || sim["dns"] != "" || sim["domain"] != "" || sim["action"] != "reject" {
		t.Fatal(sim)
	}
	for _, failures := range []any{"node:n2", []any{1}, []any{""}, []any{"node:n2", "node:n2"}, []any{"pool:wide"}, make([]any, 17)} {
		req["path_failures"] = failures
		b.fail("intent_set", js(t, p), codeInvalidParam)
	}
	req["path_failures"] = []any{}
	for _, name := range []string{"", "outside.example", "a.game.example", "chat.example"} {
		req["path_domain"] = name
		b.fail("intent_set", js(t, p), codeInvalidParam)
	}
	delete(req, "path_failures")
	req["path_domain"] = "pay.game.example"
	b.fail("intent_set", js(t, p), codeInvalidParam)
	delete(req, "path_domain")
	delete(req, "path_target")
	req["path_failures"] = []any{}
	b.fail("intent_set", js(t, p), codeInvalidParam)
	if dirDigest(t, b.etc) != before {
		t.Fatal("path simulation or invalid confirmation wrote state")
	}
}

func TestPathFaultBounds(t *testing.T) {
	var options []business.Path
	var failures []any
	for i := range 40 {
		id := "node:n" + strconv.Itoa(i)
		options = append(options, business.Path{Landing: id})
		failures = append(failures, id)
	}
	const target = "pool:wide"
	plan, err := business.Compile(business.Config{Preset: "blank"}, business.Resources{target: {Paths: options}})
	if err != nil {
		t.Fatal(err)
	}
	paths := policyMap{}
	if !simulatePaths(paths, plan, target, nil, failures[:16]) || len(paths["faults"].([]string)) != 64 ||
		paths["simulation"].(*business.Result).Path.Landing != "node:n16" {
		t.Fatal("valid faults or menu cap", paths)
	}
	if simulatePaths(paths, plan, target, nil, failures[:17]) {
		t.Fatal("more than 16 failures accepted")
	}
	if !simulatePaths(paths, plan, target, nil, failures[39:]) {
		t.Fatal("menu cap truncated validation")
	}
}
