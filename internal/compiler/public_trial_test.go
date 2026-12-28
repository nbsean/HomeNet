// SPDX-License-Identifier: GPL-3.0-or-later
package compiler

import "testing"

func TestPublicTrialFollowsCandidatePredicate(t *testing.T) {
	d := publicDoc("balanced")
	base := map[string]string{"telegram_domain": "+.msg.example", "sk_download": "+.files.example", "ads_domain": "+.ads.example"}
	a := memoryFile(testIndex(t, d, "a", base))
	// Mixed exact and suffix terms have the same source mask. They must
	// keep their own semantics even on a memo hit or a subsequent page.
	base["ads_domain"] = "+.b.msg.example\ta.msg.example\tc.msg.example\td.msg.example\te.msg.example\tf.msg.example\tg.msg.example"
	base["sk_download"] = "+.files.example\t+.h.msg.example\ti.msg.example"
	b := memoryFile(testIndex(t, d, "b", base))
	seen := map[string]string{}
	for off := 0; ; off += PublicPage {
		r := ReviewPublicFiles(d, [2]PublicFile{a, b}, "", PublicException{}, off, false)
		if r.State != "blocked" {
			t.Fatal(r.State)
		}
		for _, change := range r.Changes {
			if _, duplicate := seen[change.Domain]; duplicate {
				t.Fatal("repeated page witness", change.Domain)
			}
			// The old ad suffix was removed. It also has an unnamed sibling.
			example := change.Domain == "000000.ads.example" || change.Domain == "000000.b.msg.example" || change.Domain == "000000.h.msg.example"
			if change.Example != example {
				t.Fatal("incorrect example marker", change.Domain)
			}
			seen[change.Domain] = change.Trial + change.Limit
		}
		if off+PublicPage >= r.Total {
			break
		}
	}
	for host, want := range map[string]string{"a": "exact", "b": "ad_suffix", "c": "exact", "g": "exact", "h": "order", "i": "exact_download", "000000.b": "ad_suffix", "000000.h": "order"} {
		if got, ok := seen[host+".msg.example"]; !ok || got != want {
			t.Fatalf("host %s: %v", host, seen)
		}
	}
}

func TestPublicTrialExampleFromPartition(t *testing.T) {
	d := publicDoc("balanced")
	terms := map[string]string{"telegram_domain": "+.msg.example", "ads_domain": "blocked.example"}
	a := memoryFile(testIndex(t, d, "a", terms))
	terms["telegram_domain"] += "\tblocked.example"
	terms["ads_domain"] = "000000.msg.example\tblocked.example"
	terms["sk_download"] = "+.msg.example"
	pair := [2]PublicFile{a, memoryFile(testIndex(t, d, "b", terms))}
	r := ReviewPublicFiles(d, pair, "", PublicException{}, 0, false)
	var hidden, literal, sibling bool
	for _, c := range r.Changes {
		switch c.Domain {
		case "blocked.example":
			hidden = c.Trial == "" && c.After.Traffic.Hidden == "telegram_domain" && c.After.DNS.Hidden == "telegram_domain"
		case "000000.msg.example":
			literal = !c.Example
		default:
			sibling = sibling || c.Example && c.Trial == "order"
		}
	}
	if r.State != "blocked" || !hidden || !literal || !sibling {
		t.Fatal(r.State, r.Changes)
	}
}
