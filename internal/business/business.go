// SPDX-License-Identifier: GPL-3.0-or-later

// Package business compiles domain policy into an immutable plan shared by
// inspection, candidate admission and rule emission. It does no I/O.
package business

import (
	"encoding/json"
	"errors"
	"slices"
	"sort"
	"strings"
	"unicode"
	"unicode/utf8"
)

const (
	maxRules      = 256
	maxPartitions = 512
)

var (
	ErrConfig    = errors.New("INVALID_BUSINESS_CONFIG")
	ErrTarget    = errors.New("INVALID_TARGET")
	ErrExit      = errors.New("INVALID_EXIT")
	ErrDNS       = errors.New("INVALID_DNS_EXIT")
	ErrTemplate  = errors.New("UNCONFIRMED_TEMPLATE")
	ErrStrict    = errors.New("INVALID_FIXED_LANDING")
	ErrTie       = errors.New("RULE_TIE_CONFLICT")
	ErrException = errors.New("INVALID_EXCEPTION")
	ErrCoverage  = errors.New("COVERAGE_UNKNOWN")
	ErrDelegate  = errors.New("DELEGATION_UNREPRESENTABLE")
)

type Config struct {
	Preset     string      `json:"preset"`
	Rules      []Rule      `json:"rules"`
	Groups     []Group     `json:"groups,omitempty"`
	Exceptions []Exception `json:"exceptions,omitempty"`
	Standalone []DNS       `json:"standalone,omitempty"`
}

// Group is a personal business, independent of the enabled state or
// ordering of its rules. Rule.Owner refers to Group.ID. The stored Exit
// remains explicit even when a rule inherits the group's default.
type Group struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Icon     string `json:"icon"`
	Exit     string `json:"exit"`
	Disabled bool   `json:"disabled,omitempty"`
}

// Paused never changes the saved switch of a child or a nonpersonal
// declaration sharing the same owner string.
func (c Config) Paused(r *Rule) bool {
	if r.Kind == "personal" {
		for i := range c.Groups {
			if c.Groups[i].ID == r.Owner {
				return c.Groups[i].Disabled
			}
		}
	}
	return false
}

// Owner identifies the business. Rule ID identifies a subgroup or one
// upstream source. Lower layer, then lower priority, takes precedence.
type Rule struct {
	ID            string   `json:"id"`
	Owner         string   `json:"owner"`
	Name          string   `json:"name,omitempty"`
	Kind          string   `json:"kind"`
	Domain        string   `json:"domain"`
	Match         string   `json:"match"`
	Exclude       []string `json:"exclude,omitempty"`
	Layer         int      `json:"layer,omitempty"`
	Priority      int      `json:"priority,omitempty"`
	Enabled       bool     `json:"enabled"`
	Inherit       bool     `json:"inherit,omitempty"`
	Exit          string   `json:"exit"`
	DNS           string   `json:"dns"`
	DedicatedExit string   `json:"dedicated_exit,omitempty"`
	Fixed         bool     `json:"fixed,omitempty"`
	Strict        bool     `json:"strict,omitempty"`
	Fallback      string   `json:"fallback,omitempty"`
	Template      string   `json:"template,omitempty"`
	Confirmed     bool     `json:"confirmed,omitempty"`
}

// Owner here is the exact owning rule ID, never a whole business.
type Exception struct {
	Kind   string `json:"kind"`
	Owner  string `json:"owner"`
	Source string `json:"source"`
	Domain string `json:"domain"`
}

type DNS struct {
	Domain string `json:"domain"`
	Exit   string `json:"exit"`
}

// Decode reads the JSON-compatible object supplied by intent. Check the
// wire keys explicitly: encoding/json accepts case aliases and scalar nulls.
func Decode(raw any) (Config, error) {
	var cfg Config
	b, err := json.Marshal(raw)
	if err != nil || len(b) > 1<<20 || json.Unmarshal(b, &cfg) != nil {
		return Config{}, ErrConfig
	}
	var obj map[string]any
	if json.Unmarshal(b, &obj) != nil || !fields(obj, "preset rules", "groups exceptions standalone") {
		return Config{}, ErrConfig
	}
	for _, key := range []string{"rules", "groups", "exceptions", "standalone"} {
		if list, ok := obj[key].([]any); ok {
			if len(list) > maxRules {
				return Config{}, ErrConfig
			}
			for _, rawItem := range list {
				m, _ := rawItem.(map[string]any)
				switch key {
				case "rules":
					if !fields(m, "id owner kind domain match exit dns enabled", "name priority layer exclude dedicated_exit fixed strict fallback template confirmed inherit") ||
						m["inherit"] != nil && m["kind"] != "personal" {
						return Config{}, ErrConfig
					}
				case "groups":
					if !fields(m, "id name icon exit", "disabled") {
						return Config{}, ErrConfig
					}
				case "exceptions":
					if !fields(m, "kind owner source domain", "") {
						return Config{}, ErrConfig
					}
				case "standalone":
					if !fields(m, "domain exit", "") {
						return Config{}, ErrConfig
					}
				}
			}
		}
	}
	return cfg, nil
}

func fields(m map[string]any, required, optional string) bool {
	for _, k := range strings.Fields(required) {
		if m[k] == nil {
			return false
		}
	}
	allowed := strings.Fields(required + " " + optional)
	for k, v := range m {
		if v == nil || !slices.Contains(allowed, k) {
			return false
		}
	}
	return true
}

func validID(s string) bool {
	if len(s) == 0 || len(s) > 64 {
		return false
	}
	for _, c := range s {
		if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || strings.ContainsRune("_.:-", c)) {
			return false
		}
	}
	return true
}

// Accept only ASCII DNS labels, including already encoded A-labels. Avoid
// interpreting IP literals, regexps or another provider syntax as suffixes.
func domain(s string) (string, error) {
	if len(s) > 254 {
		return "", ErrTarget
	}
	for i := 0; i < len(s); i++ {
		if s[i] >= 128 {
			return "", ErrTarget
		}
	}
	s = strings.ToLower(strings.TrimSuffix(s, "."))
	if !CanonicalDomain(s) {
		return "", ErrTarget
	}
	return s, nil
}

// CanonicalDomain checks normalized ASCII predicates directly. Public
// indexes can contain hundreds of thousands of names. Avoid normalizing
// these again or allocating a slice of labels for each row.
func CanonicalDomain(name string) bool {
	if len(name) > 253 || !strings.Contains(name, ".") {
		return false
	}
	for {
		label, rest, more := strings.Cut(name, ".")
		if len(label) == 0 || len(label) > 63 || label[0] == '-' || label[len(label)-1] == '-' {
			return false
		}
		alpha := false
		for i := 0; i < len(label); i++ {
			c := label[i]
			if c >= 'a' && c <= 'z' {
				alpha = true
			} else if c != '-' && (c < '0' || c > '9') {
				return false
			}
		}
		if !more {
			return alpha
		}
		name = rest
	}
}

func subtree(name, root string) bool { return name == root || strings.HasSuffix(name, "."+root) }

// Reserved empty-template markers never become active policy, even if a
// caller removes the template field. Match only the final two DNS labels.
func placeholder(name string) bool {
	stem, ok := strings.CutSuffix(name, ".example")
	return ok && strings.HasPrefix(stem[strings.LastIndexByte(stem, '.')+1:], "tpl-")
}

func (r *Rule) public() bool { return r.Kind != "builtin" && r.Kind != "personal" }
func (r *Rule) matches(name string) bool {
	if name != r.Domain && (r.Match != "suffix" || !subtree(name, r.Domain)) {
		return false
	}
	for _, ex := range r.Exclude {
		if subtree(name, ex) {
			return false
		}
	}
	return true
}

func (r *Rule) dnsTarget() string {
	if r.DNS == "follow" {
		return r.Exit
	}
	return r.DNS
}

func validName(name string) bool {
	return len(name) <= 256 && utf8.ValidString(name) && strings.IndexFunc(name, unicode.IsControl) < 0
}

// An owner without a group only has explicit bindings. Equal targets
// never imply inheritance. Validate the default even with all rules fixed
// or disabled so resource removal cannot leave a dangling reference.
func (c Config) checkGroups(res Resources) error {
	if len(c.Groups) > len(c.Rules) {
		return ErrConfig
	}
	defaults := make(map[string]string, len(c.Groups))
	for _, g := range c.Groups {
		if !validID(g.ID) || defaults[g.ID] != "" || !validName(g.Name) || strings.TrimSpace(g.Name) == "" ||
			!slices.Contains([]string{"person", "game", "voice", "wallet", "download", "shield", "ai", "video", "music", "globe"}, g.Icon) {
			return ErrConfig
		}
		if g.Exit == "" || !res[g.Exit].valid(false) {
			return ErrExit
		}
		defaults[g.ID] = g.Exit
	}
	used := make(map[string]bool, len(c.Groups))
	for i := range c.Rules {
		r := &c.Rules[i]
		exit, ok := defaults[r.Owner]
		if r.Inherit && (!ok || r.Kind != "personal" || r.Exit != exit) {
			return ErrConfig
		}
		if ok && r.Kind == "personal" {
			used[r.Owner] = true
		}
	}
	if len(used) != len(defaults) {
		return ErrConfig
	}
	return nil
}

func (r *Rule) normalize() error {
	if !validID(r.ID) || !validID(r.Owner) || !validName(r.Name) ||
		r.Priority < 0 || r.Priority > 65535 || len(r.Exclude) > 32 || (r.Match != "exact" && r.Match != "suffix") {
		return ErrConfig
	}
	layer := 0
	switch r.Kind {
	case "builtin":
		layer = 11
	case "personal":
		layer = 9
		if r.Layer == 2 || r.Layer == 6 {
			layer = r.Layer
		}
	case "ad":
		layer = 5
	case "accelerator":
		layer = 7
	case "download":
		layer = 8
	default:
		return ErrConfig
	}
	if r.Layer != 0 && r.Layer != layer || r.Kind != "builtin" && (r.Fixed || r.DedicatedExit != "") {
		return ErrConfig
	}
	r.Layer = layer
	if r.Template != "" {
		if r.Kind != "personal" || !slices.Contains([]string{"game", "payment", "call", "service", "download"}, r.Template) {
			return ErrConfig
		}
		if !r.Enabled {
			r.Confirmed = false
		}
		if r.Enabled && (!r.Confirmed || r.Domain == "" || r.DNS == "" || r.Exit == "") {
			return ErrTemplate
		}
	} else if r.Confirmed {
		return ErrConfig
	}
	if r.Fallback == "" {
		r.Fallback = "REJECT"
	}
	if r.Domain == "" && !r.Enabled && r.Template != "" && len(r.Exclude) == 0 {
		return nil
	}
	var err error
	r.Domain, err = domain(r.Domain)
	if err != nil {
		return err
	}
	if r.Enabled && placeholder(r.Domain) {
		return ErrTemplate
	}
	for i, s := range r.Exclude {
		x, e := domain(s)
		if e != nil || r.Enabled && subtree(r.Domain, x) || slices.Contains(r.Exclude[:i], x) {
			return ErrTarget
		}
		r.Exclude[i] = x
	}
	return nil
}

type Plan struct {
	firstInstall bool
	cfg          Config
	rules        []Rule
	res          Resources
	exceptions   map[string]map[string]bool
	dns          map[string]string
}

// Unconfigured is a baseline for the first installation only. Callers
// must establish absence separately. A failed read or decode cannot stand
// in for a missing configuration, and this plan is never a write target.
func Unconfigured() *Plan { return &Plan{firstInstall: true} }

func cloneRules(in []Rule) []Rule {
	out := slices.Clone(in)
	for i := range out {
		out[i].Exclude = slices.Clone(out[i].Exclude)
	}
	return out
}

// Rules returns the enabled rules after resolving the active preset, with
// exclusions retained. Consumers generating wire rules must use Emit.
func (p *Plan) Rules() []Rule { return cloneRules(p.rules) }

// Config preserves normalized declarations, including disabled templates
// and unselected preset targets. It is independent of the execution plan.
func (p *Plan) Config() Config {
	return p.cfg.clone()
}

func (c Config) clone() Config {
	c.Rules = cloneRules(c.Rules)
	c.Groups = slices.Clone(c.Groups)
	c.Standalone = slices.Clone(c.Standalone)
	c.Exceptions = slices.Clone(c.Exceptions)
	return c
}

func Compile(cfg Config, resources Resources) (*Plan, error) {
	if !slices.Contains([]string{"balanced", "dedicated", "blank"}, cfg.Preset) ||
		len(cfg.Rules) > maxRules || len(cfg.Exceptions) > maxRules || len(cfg.Standalone) > maxRules {
		return nil, ErrConfig
	}
	if err := cfg.checkGroups(resources); err != nil {
		return nil, err
	}
	cfg = cfg.clone()
	p := &Plan{cfg: cfg, res: cloneResources(resources), exceptions: map[string]map[string]bool{}, dns: map[string]string{}}
	ids := map[string]bool{}
	var paused []*Rule
	for i := range cfg.Rules {
		if err := cfg.Rules[i].normalize(); err != nil {
			return nil, err
		}
		r := cfg.Rules[i]
		if ids[r.ID] {
			return nil, ErrConfig
		}
		ids[r.ID] = true
		if !r.Enabled {
			continue
		}
		if err := p.checkExit(&r); err != nil {
			return nil, err
		}
		if cfg.Paused(&r) {
			paused = append(paused, &cfg.Rules[i])
			continue
		}
		if r.Kind == "builtin" {
			// Validate even an inactive preset binding before permitting
			// removal of a resource it still references.
			if r.DedicatedExit != "" {
				alt := r
				alt.Exit = r.DedicatedExit
				if err := p.checkExit(&alt); err != nil {
					return nil, err
				}
			}
			if !r.Fixed {
				if cfg.Preset == "blank" {
					continue
				}
				if cfg.Preset == "dedicated" && r.DedicatedExit != "" {
					r.Exit = r.DedicatedExit
				}
			}
		}
		p.rules = append(p.rules, r)
	}
	sort.SliceStable(p.rules, func(i, j int) bool {
		a, b := &p.rules[i], &p.rules[j]
		if a.Layer != b.Layer {
			return a.Layer < b.Layer
		}
		if a.Priority != b.Priority {
			return a.Priority < b.Priority
		}
		return a.ID < b.ID
	})
	for i := range p.rules {
		r := &p.rules[i]
		for j := i + 1; j < len(p.rules); j++ {
			other := &p.rules[j]
			if other.Layer != r.Layer || other.Priority != r.Priority {
				break
			}
			if r.Exit == other.Exit && r.dnsTarget() == other.dnsTarget() && r.Fallback == other.Fallback {
				continue
			}
			// Enabled rules always include their own root. The narrower
			// root witnesses every possible exact/suffix intersection.
			if r.matches(other.Domain) || other.matches(r.Domain) {
				return nil, ErrTie
			}
		}
	}
	for i, d := range cfg.Standalone {
		name, err := domain(d.Domain)
		if err != nil || placeholder(name) || !p.res.dnsExit(d.Exit) || p.dns[name] != "" {
			return nil, ErrDNS
		}
		cfg.Standalone[i].Domain = name
		p.dns[name] = d.Exit
	}
	// Exact DNS is shared by domain. Keep its declaration and validate
	// duplicates as usual, but suspend it if only paused services cover it.
	// An unrelated orphan still fails Emit.
	if len(paused) != 0 {
		for name := range p.dns {
			if _, owner := p.selectRules(name); owner == nil {
				for _, r := range paused {
					if r.matches(name) {
						delete(p.dns, name)
						break
					}
				}
			}
		}
	}
	for i, e := range cfg.Exceptions {
		name, err := domain(e.Domain)
		if err != nil || placeholder(name) || !p.scoped(e, name) || p.exceptions[name][e.Source] {
			return nil, ErrException
		}
		cfg.Exceptions[i].Domain = name
		if p.exceptions[name] == nil {
			p.exceptions[name] = map[string]bool{}
		}
		p.exceptions[name][e.Source] = true
	}
	return p, nil
}

func (p *Plan) scoped(e Exception, name string) bool {
	var owner, source *Rule
	for i := range p.rules {
		r := &p.rules[i]
		if !r.matches(name) {
			continue
		}
		if r.public() {
			if r.ID == e.Source {
				source = r
			}
		} else if owner == nil {
			owner = r
		}
	}
	if owner == nil || source == nil || owner.ID != e.Owner || source.Layer >= owner.Layer {
		return false
	}
	return e.Kind == "ads" && source.Kind == "ad" || e.Kind == "keep" && (source.Kind == "download" || source.Kind == "accelerator")
}
