// SPDX-License-Identifier: GPL-3.0-or-later
package surface

import (
	"context"
	"encoding/json"
	"net/netip"
	"time"

	"github.com/nbsean/HomeNet/internal/platform"
)

// access_status is a separate read ACL. Never call manage, even for "status":
// management may reconcile interrupted installs and remove temporary files.
func runAccessStatus(_ map[string]any) map[string]any {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	out := cfgReply(readAccessStatus(ctx))
	out.set("source", "tailscale_local")
	out.set("observed_at", nowUTC())
	return out
}

// Only query local daemon snapshots. Discard stderr, peer data, identifiers,
// route destinations and preferences. Missing evidence is never false.
func readAccessStatus(ctx context.Context) map[string]any {
	bin := platform.LookPath("tailscale")
	if bin == "" {
		return map[string]any{"state": "missing"}
	}
	out := cfgReply{"state": "unknown"}
	raw, ok := platform.LocalAccessOutput(ctx, bin, false)
	var st struct {
		BackendState string
		Self         struct {
			Online         *bool
			ExitNodeOption *bool
		}
	}
	if !ok || json.Unmarshal(raw, &st) != nil {
		return out
	}
	switch st.BackendState {
	case "NeedsLogin", "NeedsMachineAuth":
		out.set("state", "login")
		return out
	case "Stopped", "Starting":
		out.set("state", "stopped")
		return out
	case "Running":
		if st.Self.Online == nil {
			return out
		}
		if !*st.Self.Online {
			out.set("state", "offline")
			return out
		}
		out.set("state", "running")
	default:
		return out
	}
	raw, ok = platform.LocalAccessOutput(ctx, bin, true)
	if !ok {
		return map[string]any{"state": "unknown"}
	}
	var pref struct{ AdvertiseRoutes []netip.Prefix }
	if json.Unmarshal(raw, &pref) != nil || pref.AdvertiseRoutes == nil {
		return out
	}
	var v4, v6 bool
	for _, route := range pref.AdvertiseRoutes {
		if !route.IsValid() || route.Masked() != route {
			return out
		}
		if route.Bits() == 0 {
			v4 = v4 || route.Addr().Is4()
			v6 = v6 || route.Addr().Is6()
		}
	}
	// A partial advertisement or inconsistent samples cannot establish
	// approval. In particular, don't label a single-stack exit unpublished.
	if v4 != v6 || (!v4 && st.Self.ExitNodeOption != nil && *st.Self.ExitNodeOption) {
		return out
	}
	out.set("advertised", v4)
	if v4 && st.Self.ExitNodeOption != nil {
		out.set("approved", *st.Self.ExitNodeOption)
	}
	return out
}
