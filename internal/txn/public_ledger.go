// SPDX-License-Identifier: GPL-3.0-or-later
package txn

import (
	"crypto/rand"
	"encoding/hex"
	"os"
	"path/filepath"

	"github.com/nbsean/HomeNet/internal/compiler"
	"github.com/nbsean/HomeNet/internal/platform"
)

const ledgerLimit = compiler.PublicLedgerLimit

type PublicLedger compiler.PublicLedger
type PublicProposal = compiler.PublicProposal

func ReadLedger(dir string) (PublicLedger, string) {
	l, h := compiler.ReadPublicLedger(dir)
	return PublicLedger(l), h
}

// Publish and sync the successor before retiring the old record. In a crash
// window two heads (or a temporary file) require explicit recovery. A missing
// record in a previously created directory is never a fresh installation.
func (l *PublicLedger) Commit(dir, head string) string {
	if _, current := ReadLedger(dir); head == "" || current != head || l.Sequence >= 1<<53-1 {
		return ""
	}
	l.Sequence++
	var nonce [16]byte
	rand.Read(nonce[:])
	l.Nonce = hex.EncodeToString(nonce[:])
	b := (*compiler.PublicLedger)(l).Encode()
	if len(b) == 0 {
		return ""
	}
	if head == "empty" && (os.Mkdir(dir, 0700) != nil || platform.SyncDirectory(filepath.Dir(dir)) != nil) {
		return ""
	}
	key := platform.SHA256Hex(b)
	if platform.WritePrivateFile(platform.JoinPath(dir, key), b) != nil || platform.SyncDirectory(dir) != nil {
		return ""
	}
	if head != "empty" && (os.Remove(platform.JoinPath(dir, head)) != nil || platform.SyncDirectory(dir) != nil) {
		return ""
	}
	if _, current := ReadLedger(dir); current != key {
		return ""
	}
	return key
}
