// SPDX-License-Identifier: GPL-3.0-or-later
package compiler

// Continuity is evidence for a new approval, never permission to carry the
// previous grant forward. Give a reason per existing adjustment even if a
// different adjustment is no longer representable.
type Continuity struct {
	PublicException
	State string `json:"state"`
}

// Keep the prior order independent of the requested order. In particular,
// a preview without the move must still show the old corrected winner.
func (o *publicOrder) continuity(a, b *generation, items []PublicException, move PublicException, out *PublicReport, retire bool) bool {
	ok := true
	inspect := func(x PublicException, group bool) {
		state := "renew"
		name := x.Domain
		if !a.point(name) || !b.point(name) {
			state = "integrity"
		} else {
			before := o.previous(a, name)
			raw := o.lookup(b, name, PublicException{})
			mask := b.bits[x.Source]
			switch {
			case before.Traffic.Source != x.Owner || mask == 0:
				state = "unproven"
			case b.hits&mask == 0:
				state = "owner_changed"
				if raw == before {
					state = "no_longer_needed"
					if group {
						state = "order_witness_removed"
					}
				}
			case !group && b.suffixHits&mask != 0:
				state = "suffix_coverage"
			case group && b.suffixHits&mask == 0:
				state = "order_scope_changed"
			case !o.validException(a, b, x):
				state = "owner_changed"
			case !group && o.lookup(b, name, x) != before:
				state = "destination_changed"
			case group && move != x || !group && exactAt(items, name) != x:
				state = "confirmation_required"
			}
		}
		// Opt-in retirement is possible only for omitted, obsolete actions.
		// The old winner must already be the raw winner on both lanes. The
		// subsequent complete sweep still checks the rest of the suffix.
		if retire && (state == "no_longer_needed" && exactAt(items, name).Domain == "" || state == "order_witness_removed" && move == (PublicException{})) {
			out.Retired = true
			state = "retire_obsolete"
		} else if state != "renew" {
			ok = false
		}
		out.Continuity = append(out.Continuity, Continuity{x, state})
	}
	for _, x := range o.replay.Cuts {
		inspect(x, false)
	}
	if x := o.replay.Order; x != nil {
		inspect(*x, true)
	}
	return ok && out.Retired == retire
}

// ReviewPublicUpdate is only for a fresh proposal against an already
// corrected, registered baseline. Same-receipt edits use ReplayPublic.
func ReviewPublicUpdate(doc map[string]any, files [2]PublicFile, query string, items []PublicException, move PublicException, offset int, lookup bool, prior *PublicRecipe) PublicReport {
	return ReviewUpdatePlan(doc, files, query, items, move, offset, lookup, prior, false)
}

func ReviewUpdatePlan(doc map[string]any, files [2]PublicFile, query string, items []PublicException, move PublicException, offset int, lookup bool, prior *PublicRecipe, retire bool) PublicReport {
	if prior == nil || prior.Receipt != files[0].Receipt || prior.Receipt == files[1].Receipt || prior.Scope == "" || len(prior.Cuts) > PublicMaxExceptions || !prior.Adjusted() && prior.Overlap == "" {
		return PublicReport{State: "invalid_baseline"}
	}
	return reviewBatch(doc, files, query, items, move, offset, lookup, reviewBase{recipe: prior, update: true, retire: retire})
}
