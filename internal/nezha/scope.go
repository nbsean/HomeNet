package nezha

// Warning codes (structured, never carry token content).
const (
	WarnScopeExcessive = "pat_scope_excessive"
	WarnFileWrite      = "pat_file_write" // fs.read now needs real server write authority
	WarnScopeUnknown   = "pat_scope_unknown"
	WarnExtraServers   = "pat_scope_extra_servers"
	WarnScopeUnbounded = "pat_scope_unbounded" // the token is not limited to a server list
	WarnNotVisible     = "vps_not_visible"     // a whitelisted VPS is outside the token's server list
)

// Warning is one structured warning; VPSID is 0 when it is token-wide.
type Warning struct {
	Code  string `json:"code"`
	VPSID int    `json:"vps_id,omitempty"`
}

// whoami is the meta.whoami structuredContent subset.
type whoami struct {
	IsAdmin   bool     `json:"is_admin"`
	Scopes    []string `json:"scopes"`
	ServerIDs []int    `json:"server_ids"`
}

const scopeInventory = "nezha:inventory:read"

// scopeWarnings is the R4 check: warn only, the pull continues read-only.
func scopeWarnings(w whoami, whitelist []int, files bool) []Warning {
	var out []Warning
	excessive := w.IsAdmin
	var read, write, inventory bool
	for _, s := range w.Scopes {
		switch s {
		case scopeRead:
			read = true
		case scopeWrite:
			write = true
		case scopeInventory:
			inventory = true
		default:
			// Never downgrade wildcards, other resources or unfamiliar forms.
			excessive = true
		}
	}
	switch {
	case excessive || write && !(files && inventory && read):
		out = append(out, Warning{Code: WarnScopeExcessive})
	case write:
		out = append(out, Warning{Code: WarnFileWrite})
	case len(w.Scopes) == 0:
		out = append(out, Warning{Code: WarnScopeUnknown})
	}
	if len(w.ServerIDs) == 0 {
		return append(out, Warning{Code: WarnScopeUnbounded})
	}
	for _, id := range whitelist {
		if !hasInt(w.ServerIDs, id) {
			out = append(out, Warning{Code: WarnNotVisible, VPSID: id})
		}
	}
	for _, id := range w.ServerIDs {
		if !hasInt(whitelist, id) {
			out = append(out, Warning{Code: WarnExtraServers})
			break
		}
	}
	return out
}

func hasInt(xs []int, x int) bool {
	for _, v := range xs {
		if v == x {
			return true
		}
	}
	return false
}
