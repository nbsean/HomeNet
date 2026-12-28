// SPDX-License-Identifier: GPL-3.0-or-later
//go:build linux

package surface

import (
	"context"
	"os"
	"path/filepath"

	"github.com/nbsean/HomeNet/internal/compiler"
	"github.com/nbsean/HomeNet/internal/platform"
	"github.com/nbsean/HomeNet/internal/txn"
)

// The request describes the operation only. Each hook acquires its own
// evidence under the caller's locks before it can authorize any change.
func newProjectionReview(e *txn.Engine, req map[string]any) *projectionReview {
	gate := &projectionReview{}
	gate.verified = func(l *txn.PublicLedger, key string) bool {
		if l.Claim == nil || l.Claim.Next.ID != e.GenerationOut || l.Claim.Next.Seal == "" {
			return false
		}
		if req["action"] == "restore_history" {
			if l.Last != "history_attempt" || l.Claim.Grant != 0 || l.Claim.Next.Origin != req["generation_id"] || l.Claim.Scope != req["fingerprint"] {
				return false
			}
		} else if req["action"] == "apply_saved" || req["action"] == "withdraw" {
			state := "personal"
			if req["action"] == "withdraw" {
				state = "withdrawn"
			}
			if l.Last != state || l.Claim.Barrier != (state == "withdrawn") || l.Claim.Grant != 0 || l.Claim.Scope == "" || l.Claim.Scope != gate.scope || l.Claim.Before.Index != l.Claim.Next.Index {
				return false
			}
		} else if l.Grant != nil || l.Last != "consumed" || l.Claim.Scope != gate.scope {
			return false
		}
		m, err := compiler.Applied(compiler.StagingDir(e.Env.StagingDir))
		if err != nil || !l.Claim.Next.Matches(&m) {
			return false
		}
		_, current := txn.ReadLedger(platform.JoinPath(cfgDir(), "public-plan"))
		return current == key && e.RollbackIssue == "" && e.PersistenceIssue == "" && !cfgRecoveryPending(e.Env.BackupDir) && !platform.PairPending(cfgDir())
	}
	switch req["action"] {
	case "history", "preview_history", "restore_history", "preview_predecessor", "rollback_predecessor":
		role := txn.ProjectionClaim
		if req["action"] != "preview_predecessor" && req["action"] != "rollback_predecessor" {
			role = txn.ProjectionBranch
			gate.restore = func(head string, md compiler.Mode, raw []byte, r *compiler.PublicReport) bool {
				return e.CheckProjectionHistory(head, md, raw, r, projectionOwner)
			}
		}
		gate.edge = func(head, name string, offset int) (*compiler.ProjectionComparison, func(), string) {
			return e.OpenProjectionPair(head, name, offset, role, projectionOwner)
		}
		return gate
	case "review_saved", "apply_saved", "review_withdraw", "withdraw":
		gate.saved = func(index *retainedIndex, s *savedReview, head string, md compiler.Mode, file compiler.PublicFile, domain string, offset int) func() {
			pair := &compiler.ProjectionComparison{Saved: true, Target: md.Intent.Doc, Domain: domain, Offset: offset}
			if index.remove != nil {
				pair.Target, pair.Remove = nil, index.remove
			}
			g, prior, release := e.OpenSavedProjection(head, s.active.ID, file, pair, projectionOwner)
			if g == nil {
				return nil
			}
			fix, ok := s.ledger.Claim.Recipe(g)
			if !ok {
				release()
				return nil
			}
			index.fix, s.active, s.pair, s.prior = fix, g, pair, prior
			gate.check = func(current compiler.Mode, r *compiler.PublicReport, match func(map[string]string, string) bool, prepare bool) bool {
				if !prepare {
					_, files, sum := e.SavedProjection(current, r)
					return match(files, sum)
				}
				return e.CheckSavedProjection(head, current, prior, r, match, projectionOwner)
			}
			return release
		}
		return gate
	case "preview", "save", "review", "approve", "review_grant", "activate":
	default:
		return nil
	}
	var candidate *txn.ProjectionCandidate
	var head string
	gate.trial.open = func(key, id string) (func() *compiler.PublicGeneration, func()) {
		return openRegistered(e, key, id)
	}
	gate.inspect = func(l *txn.PublicLedger, key string, md compiler.Mode, pair [2]string, r *compiler.PublicReport) (string, bool) {
		gate.scope, gate.issue = "", "baseline_unverified"
		a, _ := e.PublicBase(l.Claim)
		if a == nil || a.Index == "" || a.Index != pair[0] || a.Index == pair[1] || a.Seal == "" && (a.Modified || a.Fix != "") {
			return "", false
		}
		var assets map[string]string
		var sum string
		candidate, assets, sum, gate.issue = e.InspectProjection(md, pair[1], r, l, key, projectionOwner)
		if candidate == nil {
			if sum == "" {
				return "", false
			}
			return publicBasis(e, cfgDir(), r, pair[0], assets, sum), false
		}
		head = key
		scope := publicBasis(e, cfgDir(), r, pair[0], assets, sum)
		if scope == "" {
			return "", false
		}
		ticket, err := os.Lstat(filepath.Join(cfgDir(), "public-rule-tickets", pair[1]))
		if err != nil || !platform.PrivateRuleFile(ticket) {
			return "", false
		}
		gate.basis = scope
		if a.Seal != "" {
			live, err := os.Lstat(e.Env.RuntimeActiveCfg)
			if err != nil || !live.Mode().IsRegular() {
				return "", false
			}
			gate.sealedBase = a
			scope = businessDigest([]any{"sealed-renewal", scope, a, platform.RevisionKey(live)})
		}
		gate.scope = candidate.BindScope(scope)
		if gate.scope == "" {
			return "", false
		}
		return businessDigest([]any{"sealed-review", gate.scope, l.History, platform.RevisionKey(ticket)}), true
	}
	gate.check = func(md compiler.Mode, r *compiler.PublicReport, match func(map[string]string, string) bool, prepare bool) bool {
		return candidate != nil && e.CheckProjection(candidate, md, r, head, prepare, match, projectionOwner)
	}
	return gate
}

func resumeSealed(e *txn.Engine) (int, bool) {
	l, _ := txn.ReadLedger(platform.JoinPath(cfgDir(), "public-plan"))
	if l.Claim == nil || l.Claim.Next.Seal == "" {
		return 0, false
	}
	return e.ResumeProjection(context.Background(), projectionRecoveryOwner), true
}

func openRegistered(e *txn.Engine, head, id string) (func() *compiler.PublicGeneration, func()) {
	return e.OpenProjectionReview(head, id, projectionOwner)
}
