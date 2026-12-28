// SPDX-License-Identifier: GPL-3.0-or-later

package txn

import (
	"context"
	"slices"
	"strings"
	"testing"
)

const (
	adoptCacheBackup = "openclash.config.dnsmasq_cachesize"
	adoptCacheLive   = "dhcp.@dnsmasq[0].cachesize"
)

// Model the imported configuration, then the one uncommitted UCI change
// that OpenClash will consume when it saves the original and installs zero.
type adoptCacheUCI struct {
	uciRec
	mutations []string
	failWrite bool
	failRead  string
}

func (u *adoptCacheUCI) Run(ctx context.Context, name string, args []string, in []byte) ([]byte, []byte, int, error) {
	out, stderr, rc, err := u.uciRec.Run(ctx, name, args, in)
	if name == "uci" && len(args) == 3 && args[0] == "-q" && (args[1] == "get" || args[1] == "show") {
		if args[1] == u.failRead {
			return out, stderr, 1, nil // even partial output is not evidence
		}
		return out, stderr, rc, err
	}
	if len(args) > 0 && args[0] == "-q" {
		args = args[1:]
	}
	u.mutations = append(u.mutations, name+" "+strings.Join(args, " "))
	if u.failWrite || name != "uci" || len(args) != 2 {
		return nil, nil, 1, nil
	}
	switch {
	case args[0] == "set" && strings.HasPrefix(args[1], adoptCacheLive+"="):
		u.vals[adoptCacheLive] = strings.TrimPrefix(args[1], adoptCacheLive+"=")
	case args[0] == "delete" && args[1] == adoptCacheLive:
		delete(u.vals, adoptCacheLive)
	default:
		return nil, nil, 1, nil
	}
	return nil, nil, 0, nil
}

func importedAdoptCache(previous string) (*Engine, *adoptCacheUCI) {
	u := &adoptCacheUCI{}
	u.vals = map[string]string{
		"openclash.config.enable_redirect_dns": "1",
		"openclash.config.redirect_dns":        "1",
		"openclash.config.cachesize_dns":       "1",
		adoptCacheLive:                         "0",
	}
	if previous != "" {
		u.vals[adoptCacheBackup] = previous
	}
	return &Engine{Run: u}, u
}

func TestAdoptCacheRestore(t *testing.T) {
	ctx := context.Background()
	for _, tc := range []struct {
		name, original string
		want           []string
	}{
		{"default", "", []string{"uci delete " + adoptCacheLive}},
		{"zero", "0", nil},
		{"normal", "150", []string{"uci set " + adoptCacheLive + "=150"}},
		{"large", "10000", []string{"uci set " + adoptCacheLive + "=10000"}},
		{"limit", "2147483647", []string{"uci set " + adoptCacheLive + "=2147483647"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e, u := importedAdoptCache(tc.original)
			previous, ok := e.prepareAdoptCache(ctx)
			stage, present := u.vals[adoptCacheLive]
			if !ok || previous != tc.original || stage != previous || present != (previous != "") || !slices.Equal(u.mutations, tc.want) {
				t.Fatalf("original=%q ok=%v stage=%q present=%v calls=%v", previous, ok, stage, present, u.calls)
			}
			// Simulate the normal start script, without running a service.
			u.vals[adoptCacheLive] = "0"
			if !e.adoptCacheRestored(ctx, previous) {
				t.Fatalf("valid restore refused: %v", u.calls)
			}
			for _, key := range []string{adoptCacheBackup, adoptCacheLive, "openclash.config.cachesize_dns"} {
				saved, exists := u.vals[key]
				u.vals[key] = "37"
				if e.adoptCacheRestored(ctx, previous) {
					t.Fatalf("accepted drift of %s", key)
				}
				delete(u.vals, key)
				if exists {
					if e.adoptCacheRestored(ctx, previous) {
						t.Fatalf("accepted missing %s", key)
					}
					u.vals[key] = saved
				}
			}
			if !e.adoptCacheRestored(ctx, previous) || !slices.Equal(u.mutations, tc.want) {
				t.Fatalf("readback failed or wrote UCI: %v", u.calls)
			}
		})
	}
}

func TestAdoptCacheOtherModes(t *testing.T) {
	ctx := context.Background()
	for _, key := range []string{"enable_redirect_dns", "redirect_dns", "cachesize_dns"} {
		e, u := importedAdoptCache("invalid")
		u.vals["openclash.config."+key] = "0"
		if key == "enable_redirect_dns" {
			u.vals["openclash.config."+key] = "2"
		}
		previous, ok := e.prepareAdoptCache(ctx)
		calls := len(u.calls)
		if !ok || previous != "-" || !e.adoptCacheRestored(ctx, previous) || len(u.calls) != calls || len(u.mutations) != 0 {
			t.Fatalf("%s: previous=%q ok=%v calls=%v", key, previous, ok, u.calls)
		}
	}
}

func TestAdoptCacheRefusesInvalidOrChanged(t *testing.T) {
	ctx := context.Background()
	for _, bad := range []string{"-", "-1", "+1", "1.5", "0x10", "150 ", "2147483648", "99999999999999999999"} {
		e, u := importedAdoptCache(bad)
		if _, ok := e.prepareAdoptCache(ctx); ok || len(u.mutations) != 0 {
			t.Fatalf("accepted invalid backup %q: %v", bad, u.calls)
		}
	}
	// Even a concurrent value equal to the backup is not the imported zero.
	for _, changed := range []string{"", "150", "237"} {
		e, u := importedAdoptCache("150")
		if changed == "" {
			delete(u.vals, adoptCacheLive)
		} else {
			u.vals[adoptCacheLive] = changed
		}
		if _, ok := e.prepareAdoptCache(ctx); ok || len(u.mutations) != 0 {
			t.Fatalf("overwrote concurrent value %q: %v", changed, u.calls)
		}
	}
}

func TestAdoptCacheWriteFailureAndRetry(t *testing.T) {
	ctx := context.Background()
	for _, original := range []string{"", "150"} {
		e, u := importedAdoptCache(original)
		u.failWrite = true
		if _, ok := e.prepareAdoptCache(ctx); ok || len(u.mutations) != 1 || u.vals[adoptCacheLive] != "0" {
			t.Fatalf("failed write accepted or repeated: %v", u.calls)
		}
		u.failWrite = false
		previous, ok := e.prepareAdoptCache(ctx)
		if !ok || previous != original || len(u.mutations) != 2 || u.mutations[0] != u.mutations[1] {
			t.Fatalf("explicit retry failed: %v", u.calls)
		}
	}
}

func TestAdoptCacheReadFailure(t *testing.T) {
	for _, failure := range []string{"show", "get"} {
		e, u := importedAdoptCache("")
		u.failRead = failure
		if _, ok := e.prepareAdoptCache(t.Context()); ok || len(u.mutations) != 0 || e.adoptCacheRestored(t.Context(), "") {
			t.Fatal("treated a failed read as an absent default")
		}
	}
	for _, key := range []string{"enable_redirect_dns", "redirect_dns", "cachesize_dns"} {
		e, u := importedAdoptCache("731")
		delete(u.vals, "openclash.config."+key)
		if _, ok := e.prepareAdoptCache(t.Context()); ok || len(u.mutations) != 0 {
			t.Fatalf("treated missing %s as not applicable", key)
		}
	}
}
