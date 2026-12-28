// SPDX-License-Identifier: GPL-3.0-or-later

package platform

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// TransactionState distinguishes a missing state file from an unreadable
// one. The empty map is a present marker without a usable target.
func TransactionState(path string) map[string]any {
	b, err := ReadRegularFile(path, 4096)
	if os.IsNotExist(err) {
		return nil
	}
	var m map[string]any
	if err != nil || json.Unmarshal(b, &m) != nil || m == nil {
		return map[string]any{}
	}
	return m
}

// RecoveryRetry binds one status observation, never an authorization. Only
// read small markers here. The worker verifies the full archive or closed
// adoption manifest before stopping the service.
func RecoveryRetry(pending string, state map[string]any) string {
	b, st, err := ReadRegularFileInfo(pending, 4096)
	var id any
	ref, _ := state["snapshot"].(string)
	if err == nil {
		if state != nil && string(b) != ref+"\n" {
			return ""
		}
		ref = strings.TrimSuffix(string(b), "\n")
		id = RevisionKey(st)
	} else if !os.IsNotExist(err) || state == nil {
		return ""
	}
	// The legacy implicit selector strips whitespace. Do not bind a
	// different filename than the one the worker would open.
	if strings.Contains(ref, " ") {
		return ""
	}
	base := filepath.Dir(pending)
	target := JoinPath(base, ref)
	method := "rollback:"
	proof := target + ".sha256"
	if !RollbackSnapshotNameOK(ref) {
		if _, err := time.Parse("adopt-20060102T150405.000000000Z", ref); err != nil || state != nil {
			return ""
		}
		last, err := ReadRegularFile(JoinPath(base, "adopt-last"), 256)
		if err != nil || !bytes.Equal(last, b) {
			return ""
		}
		proof = JoinPath(target, "MANIFEST.sha256")
		method = "adopt_restore:"
	}
	fi, err := os.Lstat(target)
	if err != nil || (method == "rollback:" && !fi.Mode().IsRegular()) || (method == "adopt_restore:" && !fi.IsDir()) {
		return ""
	}
	sum, err := ReadRegularFile(proof, 1024)
	if err != nil || len(sum) < 64 {
		return ""
	}
	key, _ := json.Marshal([]any{target, id, state, sum})
	return method + SHA256Hex(key)
}
