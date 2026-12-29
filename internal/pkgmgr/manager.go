// SPDX-License-Identifier: GPL-3.0-or-later

// Package pkgmgr keeps host metadata and installation syntax outside the
// business layer. Never select another database after a query has failed.
package pkgmgr

import (
	"path/filepath"
	"strings"
)

type Query func(string, ...string) (string, bool)
type Backend interface {
	Format() string
	Present(root string) bool
	Metadata(root string, names []string) (map[string]string, bool)
	Installed(name string, query func(string, ...string) (string, bool)) (version, arch string, known bool)
	Match(version, release, rev, arch, file string) bool
	Preflight(path, keys string, query func(string, ...string) (string, bool)) bool
	Command(path, keys string) (string, []string)
	Suffix() string
}

func Detect(root string) Backend {
	var chosen Backend
	for _, driver := range drivers {
		if driver.Present(root) {
			if chosen != nil {
				return nil
			}
			chosen = driver
		}
	}
	return chosen
}

// Installed names only. Versions are never printed as diagnostics.
func Metadata(root string, names []string) (map[string]string, bool) {
	b := Detect(root)
	if b == nil {
		return nil, false
	}
	return b.Metadata(root, names)
}

// Selected validates the native database before Access touches the network.
// Missing or ambiguous ownership (including half-installed packages) fails closed.
func Selected(query Query) Backend {
	var selected Backend
	for _, b := range drivers {
		if !b.Present("") {
			continue
		}
		v, a, ok := b.Installed("homenet", query)
		if !ok {
			return nil
		}
		if v == "" {
			continue
		}
		if a == "" || selected != nil {
			return nil
		}
		selected = b
	}
	return selected
}

func Keys(etc string) string { return filepath.Join(etc, "keys.d") }

func Version(root string) string {
	data, ok := Metadata(root, []string{"homenet"})
	if !ok {
		return ""
	}
	return strings.TrimSpace(data["homenet"])
}
