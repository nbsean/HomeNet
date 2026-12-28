// SPDX-License-Identifier: GPL-3.0-or-later
package surface

import (
	"github.com/nbsean/HomeNet/internal/compiler"
	"github.com/nbsean/HomeNet/internal/intent"
	"github.com/nbsean/HomeNet/internal/platform"
	"github.com/nbsean/HomeNet/internal/txn"
	"github.com/nbsean/HomeNet/internal/vault"
)

func ledgerResponse(l txn.PublicLedger, head string, e *txn.Engine) cfgReply {
	r := publicReply(l.Last)
	r.set("head", head)
	r.set("sequence", l.Sequence)
	r.set("applied", false)
	if l.Last == "" {
		r.set("state", "empty")
	}
	if l.Draft != nil {
		r.set("draft", l.Draft)
	}
	if l.Grant != nil {
		r.set("grant", l.Grant)
		r.set("grant_state", "unverified")
	}
	if l.Revoked != 0 {
		r.set("revoked_sequence", l.Revoked)
	}
	if l.Claim != nil {
		a, state := e.PublicBase(l.Claim)
		r.set("activation", state)
		if a != nil {
			if recipe, ok := l.Claim.Recipe(a); ok && recipe != nil {
				r.set("active_recipe", recipe)
			}
			if a.Origin != "" {
				r.set("original_generation_id", a.Origin)
			}
			r.set("active_index", a.Index)
			r.set("active_generation", a.ID)
			r.set("modified", a.Modified)
		}
		r.set("applied", r["activation"] == "registered" && (l.Last == "consumed" || l.Last == "personal" || l.Last == "withdrawn" || l.Last == "history_attempt"))
		r.set("generation_id", l.Claim.Next.ID)
		r.set("consumed_sequence", l.Claim.Grant)
		r.set("current_index", l.Claim.Before.Index)
		r.set("candidate_index", l.Claim.Next.Index)
	}
	return r
}

// Read only the registered endpoint and local intent. Changes to the
// incoming review slots never establish a new activation.
func planStatus(l txn.PublicLedger, head string, e *txn.Engine) map[string]any {
	if l.Claim != nil && !e.PublicReadLock() {
		return cfgErr(codeBusy)
	}
	id := sealedID(e, l.Claim)
	if id == "" || cfgRecoveryPending(e.Env.BackupDir) {
		return lockedStatus(l, head, e)
	}
	slot, err := platform.LockHeavy(cfgDir())
	if err != nil {
		return cfgErr(codeBusy)
	}
	defer slot.Close()
	if !reviewMemory(platform.LoadPaths()) {
		return cfgErr("E_MEMORY")
	}
	current, release := openRegistered(e, head, id)
	if release == nil {
		return lockedStatus(l, head, e)
	}
	defer release()
	out := lockedStatus(l, head, e)
	if current() == nil || out["active_generation"] != id {
		return cfgErr(codeConflict)
	}
	out.set("sealed", true)
	return out
}

// A descriptor selects the verifier. It never proves an endpoint by itself.
func sealedID(e *txn.Engine, claim *txn.PublicClaim) string {
	if claim != nil {
		if m, err := compiler.Applied(compiler.StagingDir(e.Env.StagingDir)); err == nil {
			if a, _ := claim.Endpoint(m); a != nil && a.Seal != "" {
				return a.ID
			}
		}
	}
	return ""
}

func lockedStatus(l txn.PublicLedger, head string, e *txn.Engine) cfgReply {
	out := ledgerResponse(l, head, e)
	out.set("baseline", "unknown")
	if cfgRecoveryPending(e.Env.BackupDir) {
		out.set("activation", "recovery_required")
		out.set("baseline", "recovery_required")
		out.set("applied", false)
		return out
	}
	// An ordinary install may have a local published manifest, but its
	// HTTP caches are not a verified rule generation. Require A/A and a
	// separate unverified-HTTP acknowledgement in activatePlan.
	if l.Claim == nil {
		if _, err := compiler.Applied(compiler.StagingDir(e.Env.StagingDir)); err != nil || !e.PublicReadLock() {
			return out
		}
		if a, state := e.PublicBase(nil); a != nil && state == "unverified_http" {
			out.set("active_generation", a.ID)
		}
	}
	if out["active_generation"] == nil {
		return out
	}
	if out["active_index"] == "" {
		out.set("baseline", "uncontrolled")
		out.set("activation", "unverified_http")
		return out
	}
	m, err := compiler.Applied(compiler.StagingDir(e.Env.StagingDir))
	if err != nil || m.GenerationID != out["active_generation"] {
		return out
	}
	st, sum, err := vault.LoadWithDigest(cfgDir(), true)
	if err != nil {
		return out
	}
	saved, err := intent.Load(cfgDir(), st)
	if err != nil || !saved.Valid || !saved.Present {
		return out
	}
	out.set("saved_revision", saved.Revision)
	out.set("saved_prefix", saved.SHA256[:12])
	out.set("saved_differs", saved.SHA256 != m.IntentSHA256 || sum != m.SecretsSHA256)
	out.set("baseline", "registered")
	if l.Claim == nil {
		out.set("baseline", "ordinary")
	}
	out.set("active_intent_digest", m.IntentSHA256)
	if recipe, _ := out["active_recipe"].(*compiler.PublicRecipe); recipe != nil && recipe.Subgroup != nil {
		h := e.History(&l)
		if h == nil || m.SecretsSHA256 != sum {
			out.set("baseline", "needs_review")
			return out
		}
		doc, ok := e.HistoryIntent(h, m.GenerationID, st)
		if !ok || doc.SHA256 != m.IntentSHA256 {
			out.set("baseline", "needs_review")
			return out
		}
		pos := recipe.EffectivePosition(doc.Doc)
		if pos == nil {
			out.set("baseline", "needs_review")
			return out
		}
		out.set("effective_position", pos)
		out.set("declared_position", recipe.DeclaredPosition(doc.Doc))
	}
	return out
}
