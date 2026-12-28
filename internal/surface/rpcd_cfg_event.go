// SPDX-License-Identifier: GPL-3.0-or-later
package surface

import (
	"os"
	"path/filepath"

	"github.com/nbsean/HomeNet/internal/compiler"
	"github.com/nbsean/HomeNet/internal/intent"
	"github.com/nbsean/HomeNet/internal/platform"
	"github.com/nbsean/HomeNet/internal/vault"
)

// Registration is independent of proposal edits. Restoring A after A/B
// creates a new registration even when all the manifest bytes are equal.
func eventStamp(dir string, env platform.CLIEnv, m *compiler.Manifest, a *compiler.PublicGeneration) string {
	info, err := os.Lstat(platform.JoinPath(compiler.StagingDir(env.StagingDir), "applied.json"))
	if err != nil || !info.Mode().IsRegular() {
		return ""
	}
	var secret any
	if fi, err := os.Lstat(vault.Path(dir)); err == nil && fi.Mode().IsRegular() {
		secret = platform.RevisionKey(fi)
	} else if !os.IsNotExist(err) {
		return ""
	}
	return businessDigest([]any{compiler.Version, compiler.PublicCatalog, m, a, platform.RevisionKey(info), secret})
}

// Only called on the rpcd edit boundary. Comparisons inside history and
// saved-plan review already hold their locks and pass explicit documents.
func (tx *cfgTx) bindEvent(preview bool) string {
	env := platform.LoadCLIEnv()
	if cfgRecoveryPending(env.BackupDir) {
		tx.event = "pending" // read-only preview; writes are already fenced
		return ""
	}
	l, key := compiler.ReadPublicLedger(platform.JoinPath(tx.dir, "public-plan"))
	if key == "" {
		return codeConflict
	}
	dir := compiler.StagingDir(env.StagingDir)
	m, err := compiler.Applied(dir)
	if err != nil {
		_, err = os.Lstat(platform.JoinPath(dir, "applied.json"))
		if l.Claim == nil && os.IsNotExist(err) {
			return ""
		}
		return codeConflict
	}
	a, _ := l.Claim.Endpoint(m)
	if a == nil || (m.EditBinding != "") != (a.Seal != "") {
		return codeConflict
	}
	var registered string
	if a.Seal != "" {
		registered = eventStamp(tx.dir, env, &m, a)
		if registered == "" || m.SecretsSHA256 != tx.vaultSum || platform.Upgrading() {
			return codeConflict
		}
		// Confirm already holds both locks. Never recover a journal or
		// create a lock file while previewing a registered edit.
		if preview {
			for _, path := range []string{platform.JoinPath(tx.dir, intent.LockName), platform.JoinPath(env.BackupDir, ".homenet.lock")} {
				lock, err := platform.TryExistingLock(path)
				if err != nil {
					if err == platform.ErrLocked {
						return codeBusy
					}
					return codeConflict
				}
				defer lock.Close()
			}
			if _, now := compiler.ReadPublicLedger(platform.JoinPath(tx.dir, "public-plan")); now != key || cfgRecoveryPending(env.BackupDir) {
				return codeConflict
			}
		}
		slot, err := platform.LockHeavy(tx.dir)
		if err != nil {
			return codeBusy
		}
		defer slot.Close()
		if !reviewMemory(platform.LoadPaths()) {
			return codeBusy
		}
		var busy bool
		tx.recipe, busy = l.EditOrder(&m, env, tx.dir)
		if busy {
			return codeBusy
		}
		if tx.recipe == nil {
			return codeConflict
		}
	} else if l.Claim != nil {
		var ok bool
		tx.recipe, ok = l.Claim.Recipe(a)
		if !ok {
			return codeConflict
		}
	}
	// Sealed edits have already verified these exact bytes.
	if a.Seal == "" {
		sum, err := platform.RegularSHA256(compiler.ConfigPath(env.ConfigDir), 8<<20)
		if err != nil || sum != m.ConfigSHA256 {
			return codeConflict
		}
	}
	if a.Index != "" && (len(a.Proof) != 64 || filepath.Base(a.Proof) != a.Proof || !platform.PrivateDigestMatches(platform.JoinPath(tx.dir, a.ProofName()), a.Proof, compiler.PublicIndexBytes)) {
		return codeConflict
	}
	if a.Index != "" {
		tx.active = m.GenerationID
	}
	tx.event = eventStamp(tx.dir, env, &m, a)
	if a.Index != "" && tx.vaultSum == m.SecretsSHA256 {
		tx.aligned = platform.PrivateDigestMatches(intent.Path(tx.dir), m.IntentSHA256, intent.MaxFileBytes)
	}
	if tx.event == "" || registered != "" && registered != tx.event {
		return codeConflict
	}
	return ""
}

// This one optional local receipt can only suppress a duplicate question.
// Loss, replacement or a different active event always requires fresh consent.
func permissionNote(dir, event, sum, digest string, save bool) bool {
	info, err := os.Lstat(intent.Path(dir))
	if err != nil || !info.Mode().IsRegular() || event == "" {
		return false
	}
	path := platform.JoinPath(dir, "personal-consent")
	key := businessDigest([]any{event, sum, digest, platform.RevisionKey(info)})
	if key == "" {
		return false
	}
	if save {
		return platform.WritePrivateFile(path, []byte(key)) == nil
	}
	return platform.MatchesPrivateFile(path, []byte(key))
}
