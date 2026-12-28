// SPDX-License-Identifier: GPL-3.0-or-later
//go:build !linux

package surface

import (
	"github.com/nbsean/HomeNet/internal/compiler"
	"github.com/nbsean/HomeNet/internal/txn"
)

func newProjectionReview(*txn.Engine, map[string]any) *projectionReview { return nil }
func openRegistered(*txn.Engine, string, string) (func() *compiler.PublicGeneration, func()) {
	return nil, nil
}
func resumeSealed(*txn.Engine) (int, bool) { return txn.ExitErr, true }
