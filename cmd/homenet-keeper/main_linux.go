// SPDX-License-Identifier: GPL-3.0-or-later
//go:build linux

package main

import (
	"os"

	"github.com/nbsean/HomeNet/internal/surface"
)

func main() { os.Exit(surface.RunRuleKeeper(os.Args)) }
