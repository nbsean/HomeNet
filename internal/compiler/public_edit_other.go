// SPDX-License-Identifier: GPL-3.0-or-later
//go:build !linux

package compiler

import (
	"github.com/nbsean/HomeNet/internal/platform"
	"github.com/nbsean/HomeNet/internal/policy"
)

func (*FrozenProjections) MatchesRegistration(*PublicGeneration, *Manifest, string, string) bool {
	return false
}

func (*PublicLedger) auditDownloads(*Manifest, string, string, *policy.BoundedNode) map[string]string {
	return nil
}

func (*PublicGeneration) EditBinding(*Manifest, platform.CLIEnv, string) (string, bool) {
	return "", false
}

func (*PublicLedger) EditOrder(*Manifest, platform.CLIEnv, string) (*PublicRecipe, bool) {
	return nil, false
}
