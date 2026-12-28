// SPDX-License-Identifier: GPL-3.0-or-later
package compiler

import (
	"encoding/hex"
	"math/bits"
	"os"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/nbsean/HomeNet/internal/business"
)

// A proposed local exception never changes the configuration or creates
// a route. Owner identifies the exact winning rule, not a broad category.
type PublicException struct {
	Domain string `json:"domain"`
	Source string `json:"source"`
	Owner  string `json:"owner"`
}

type PublicHit struct {
	Source  string `json:"source"`
	Target  string `json:"target"`
	Kind    string `json:"kind"`
	Owner   string `json:"owner,omitempty"`
	DNSMode string `json:"dns_mode,omitempty"`
	Hidden  string `json:"hidden,omitempty"`
	Unknown string `json:"unknown,omitempty"`
}

type PublicResult struct {
	Traffic PublicHit `json:"traffic"`
	DNS     PublicHit `json:"dns"`
}

type PublicChange struct {
	// Derived from the candidate suffix mask, never inferred from the
	// spelling of a witness. A hint permits a trial, not a correction.
	Trial     string `json:"trial,omitempty"`
	Limit     string `json:"trial_limit,omitempty"`
	Example   bool   `json:"branch_example,omitempty"`
	restored  bool
	Raw       *PublicResult `json:"uncorrected,omitempty"`
	Unordered *PublicResult `json:"before_reorder,omitempty"`
	Domain    string        `json:"domain"`
	Before    PublicResult  `json:"before"`
	After     PublicResult  `json:"after"`
	Risks     []string      `json:"risks,omitempty"`
}
type PublicReport struct {
	PersonalFallback      bool         `json:"-"`
	Retired               bool         `json:"retire_obsolete,omitempty"`
	Withdrawal            *Withdrawal  `json:"withdrawal,omitempty"`
	Overlap               string       `json:"overlap_digest,omitempty"`
	Acknowledged          int          `json:"acknowledged_overlap,omitempty"`
	Continuity            []Continuity `json:"continuity,omitempty"`
	Replay                bool         `json:"replay,omitempty"`
	ScopeChanged          bool         `json:"corrected_scope_changed,omitempty"`
	scope, receipt        string
	guarded               *PublicRecipe
	priorProof, savedFrom string
	Preserve              *PublicPreserve `json:"preserve,omitempty"`
	Downloads             []PublicChange  `json:"download_trials,omitempty"`
	DownloadStatus        string          `json:"download_status,omitempty"`
	indexSum              string
	fileBinding           string
	authorized            bool
	index                 PublicFile
	Correction            *PublicCorrection `json:"correction,omitempty"`
	Evidence              [2]*IndexEvidence `json:"evidence"`
	Total                 int               `json:"change_count"`
	ExistingExample       string            `json:"existing_example,omitempty"`

	CurrentLock       string                    `json:"current_lock,omitempty"`
	CandidateLock     string                    `json:"candidate_lock,omitempty"`
	CurrentRevision   string                    `json:"current_revision,omitempty"`
	CandidateRevision string                    `json:"candidate_revision,omitempty"`
	State             string                    `json:"state"`
	UnprovenPins      []string                  `json:"unproven_pins,omitempty"`
	Missing           []string                  `json:"missing,omitempty"`
	Checked           int                       `json:"checked"`
	Existing          int                       `json:"existing_overlap"`
	Permission        bool                      `json:"requires_permission"`
	Changes           []PublicChange            `json:"changes"`
	Query             *PublicChange             `json:"query,omitempty"`
	Paths             map[string]ConfiguredPath `json:"configured_paths,omitempty"`
	PriorPaths        map[string]ConfiguredPath `json:"prior_configured_paths,omitempty"`
}

func (h *PublicHit) protected() bool {
	switch h.Kind {
	case "service", "fixed", "business", "local":
		return true
	}
	return false
}
func (h *PublicHit) claim() bool {
	switch h.Kind {
	case "ad", "accelerator", "download":
		return true
	}
	return false
}

func (o *publicOrder) lookup(g *generation, name string, x PublicException) PublicResult {
	var result PublicResult
	var selected business.Result
	for lane, dst := range []*PublicHit{&result.Traffic, &result.DNS} {
		matchedBusiness := false
		for _, r := range o.lanes[lane] {
			if x.Domain == name && x.Source == r.id {
				continue
			}
			hit, known := g.matches(r, name)
			if !known {
				if dst.Source == "" {
					dst.Unknown = r.id
					break
				}
				continue
			}
			if !hit {
				continue
			}
			h := PublicHit{Source: r.id, Target: r.target, Kind: r.kind}
			if r.kind == "business" {
				// Multiple projected predicates can represent one original rule.
				if matchedBusiness {
					continue
				}
				matchedBusiness = true
				if selected.First == "" {
					selected, _ = o.policy.Query(name)
				}
				// Never attach a selected child to an emitted parent target.
				want := selected.Exit
				if lane == 1 {
					want = selected.DNS
					if dnsDirectFirst(resolveRuleTarget(want)) {
						want = "DIRECT"
					}
				}
				if selected.Action == "reject" {
					want = "REJECT"
					if lane == 1 {
						want = "BLOCK"
					}
				}
				if selected.First == "" || h.Target != want {
					dst.Unknown = "business"
					break
				}
				h.Source = "rule:" + selected.First
				h.Owner = selected.Owner
				if lane == 1 {
					h.DNSMode = selected.DNSSource
				}
			}
			if dst.Source == "" {
				*dst = h
				if !h.protected() && !h.claim() {
					break
				}
				continue
			}
			// Preserve all different covered services, not just the first one.
			// A projected business can lie on either side of a provider.
			if dst.claim() && h.protected() || dst.protected() && h.claim() {
				if dst.Hidden != "" {
					dst.Hidden += ","
				}
				dst.Hidden += h.Source
			}
		}
	}
	return result
}

type ConfiguredPath struct {
	Action    string         `json:"action"`
	Path      *business.Path `json:"path,omitempty"`
	Selection string         `json:"selection,omitempty"`
}

// A private declaration can be absent in the other verified document.
// Only the two real fallbacks qualify. A provider, different rule, hidden
// claim or unknown lane is still an ownership conflict.
func (o *publicOrder) personalFallback(c *PublicChange) bool {
	a, b := &c.Before, &c.After
	if o.from == nil || a.Traffic.Kind != "business" || a.DNS.Kind != "business" ||
		a.Traffic.Source != a.DNS.Source || a.Traffic.Hidden != "" || a.DNS.Hidden != "" ||
		a.Traffic.Unknown != "" || a.DNS.Unknown != "" || b.Traffic.Unknown != "" || b.DNS.Unknown != "" ||
		b.Traffic.Kind != "default" || b.DNS.Kind != "default" || b.Traffic.Hidden != "" || b.DNS.Hidden != "" {
		return false
	}
	old, err := o.from.policy.Query(c.Domain)
	return err == nil && old.Kind == "personal" && "rule:"+old.First == a.Traffic.Source
}

func (o *publicOrder) compare(name string, a, b *generation, x PublicException) PublicChange {
	c := PublicChange{Domain: name}
	prevResources := o.resources
	if o.from != nil {
		c.Before = o.from.previous(a, name)
		c.After = o.previous(b, name)
		prevResources = o.from.resources
		c.restored = o.withdraw.restores(&c)
	} else {
		c.Before = o.previous(a, name)
		c.After = o.lookup(b, name, x)
		o.applyOrder(&c, b, x)
		c.restored = o.withdraw.restores(&c)
	}
	resume := false
	if o.pause != nil && c.Before != c.After && (c.Before.Traffic.Hidden != "" || c.Before.DNS.Hidden != "" ||
		c.After.Traffic.Hidden != "" || c.After.DNS.Hidden != "") {
		if o.checkPause(&c, a) {
			o.pause.seen = true
			resume = o.pause.resume
		} else {
			appendMember(&c.Risks, "OVERLAP_CHANGED")
		}
	}
	var fallback bool
	for i, next := range []*PublicHit{&c.After.Traffic, &c.After.DNS} {
		prev, prefix, denied := &c.Before.Traffic, "", "REJECT"
		if i == 1 {
			prev, prefix, denied = &c.Before.DNS, "DNS_", "BLOCK"
		}
		if next.Unknown != "" || prev.Unknown != "" {
			continue
		}
		if !c.restored && !resume && *next != *prev && (next.Hidden != "" || next.claim() && prev.protected()) {
			code := "BUSINESS_HIDDEN"
			if next.protected() {
				code = "SOURCE_HIDDEN"
			}
			appendMember(&c.Risks, prefix+code)
		}
		// Disappearing membership can remove the evidence from the new
		// hidden set. Preceding system safeguards retain their precedence.
		if !c.restored && prev.protected() && prev.Source != next.Source && next.Kind != "system" {
			if i == 0 {
				fallback = o.personalFallback(&c)
			}
			if fallback {
				appendMember(&c.Risks, prefix+"PERSONAL_FALLBACK")
			} else {
				appendMember(&c.Risks, prefix+"OWNER_LOST")
			}
		}
		if prev.Target == denied && next.Target != denied {
			appendMember(&c.Risks, prefix+"RELEASE")
		} else if (o.from != nil || next.Target != prev.Target) && next.Target != denied && business.Expands(prevResources, o.resources, prev.Target, next.Target) {
			appendMember(&c.Risks, prefix+"EXPAND")
		}
	}
	if c.restored {
		if c.After.Traffic.Kind == "ad" {
			appendMember(&c.Risks, "RESTORE_REJECT_BLOCK")
		} else {
			appendMember(&c.Risks, "RESTORE_DOWNLOAD")
		}
	}
	if c.After.Traffic.Target == "REJECT" && c.After.DNS.Unknown == "" && c.After.DNS.Target != "BLOCK" {
		appendMember(&c.Risks, "UNSAFE_DNS")
	}
	if c.After.Traffic.Unknown == "" && c.After.Traffic.Target != "REJECT" && c.After.DNS.Target == "BLOCK" {
		appendMember(&c.Risks, "DNS_BLOCKS_TRAFFIC")
	}
	if x.Domain != "" && name == x.Domain && (c.After.Traffic.Source != x.Owner || c.After.DNS.Source != c.Before.DNS.Source) {
		appendMember(&c.Risks, "EXCEPTION_DESTINATION")
	}
	return c
}

// Only the same service still matching beneath this exact new claim
// qualifies. A second claim remains subject to its original precedence.
func (o *publicOrder) validException(a, b *generation, x PublicException) bool {
	if !business.CanonicalDomain(x.Domain) || x.Source == "" || x.Owner == "" {
		return false
	}
	prev := o.previous(a, x.Domain).Traffic
	next := o.lookup(b, x.Domain, PublicException{}).Traffic
	return prev.protected() && prev.Source == x.Owner && next.claim() && next.Source == x.Source && slices.Contains(strings.Split(next.Hidden, ","), x.Owner)
}

func (o *publicOrder) queryPaths(sides ...*PublicResult) map[string]ConfiguredPath {
	paths := map[string]ConfiguredPath{}
	for _, side := range sides {
		if side == nil {
			continue
		}
		for _, h := range []*PublicHit{&side.Traffic, &side.DNS} {
			if _, seen := paths[h.Target]; seen {
				continue
			}
			if v, err := o.policy.ProviderResult("provider", h.Target); err == nil {
				paths[h.Target] = ConfiguredPath{v.Action, v.Path, v.PathSelection}
			}
		}
	}
	return paths
}

// ReviewPublicFiles checks two independent projections. Even a complete
// snapshot of a floating provider grants no control over future downloads.
const PublicPage = 6

func ReviewPublicFiles(doc map[string]any, files [2]PublicFile, query string, x PublicException, offset int, lookupOnly bool) PublicReport {
	return ReviewPublicPlan(doc, files, query, x, PublicException{}, offset, lookupOnly)
}

// ReviewPublicPlan is the same full review for an optional service move.
// No provider order or numeric rank comes from a caller.
func ReviewPublicPlan(doc map[string]any, files [2]PublicFile, query string, x, move PublicException, offset int, lookupOnly bool) PublicReport {
	var items []PublicException
	if x != (PublicException{}) {
		items = []PublicException{x}
	}
	return ReviewPublicBatch(doc, files, query, items, move, offset, lookupOnly)
}

// All entries belong to a single proposal. The complete list, not a union
// of standalone approvals, is verified against both generations.
const PublicMaxExceptions = 8

func exactAt(items []PublicException, name string) PublicException {
	for _, item := range items {
		if item.Domain == name {
			return item
		}
	}
	return PublicException{}
}

func ReviewPublicBatch(doc map[string]any, files [2]PublicFile, query string, items []PublicException, move PublicException, offset int, lookupOnly bool) PublicReport {
	return reviewBatch(doc, files, query, items, move, offset, lookupOnly, reviewBase{})
}

type reviewBase struct {
	recipe         *PublicRecipe
	update, retire bool
	withdraw       *Withdrawal
}

func reviewBatch(doc map[string]any, files [2]PublicFile, query string, items []PublicException, move PublicException, offset int, lookupOnly bool, base reviewBase) PublicReport {
	var r preparedReview
	r.prepare(doc, files, query, items, move, offset, lookupOnly, base)
	if r.plan != nil {
		r.finish(walkSweeps(r.a, r.b, time.Now().Add(5*time.Second), r.plan))
	}
	return r.out
}

// Keep all partial reports internal until the complete stream is checked.
// For saved edits a and b are the same authenticated input. Otherwise
// prepare reads each index independently, including equal receipts.
type preparedReview struct {
	queryHits uint64
	a, b      *generation
	order     *publicOrder
	plan      *sweepPlan
	finish    func(string)
	out       PublicReport
}

func (r *preparedReview) prepare(doc map[string]any, files [2]PublicFile, query string, items []PublicException, move PublicException, offset int, lookupOnly bool, base reviewBase) {
	replay, withdraw, update := base.recipe, base.withdraw, base.update
	out := &r.out
	// A trial or a JSON recipe alone is not proof of a prior keep.
	if replay.downloads() {
		if !replay.registeredKeeps() {
			out.State = "invalid_replay"
			return
		}
		// A withdrawal is evidence for the verified endpoint only. Never
		// retire it from a proposal or infer registration from a recipe.
		if base.retire || update && replay.Overlap != "" && replay.endpoint == "" {
			out.State = "runtime_guard_required"
			return
		}
	}
	if replay != nil && !update {
		out.Replay = true
		if replay.Receipt != files[0].Receipt || files[0].Receipt != files[1].Receipt || replay.Scope == "" || lookupOnly || !replay.Adjusted() && replay.Overlap == "" {
			out.State = "invalid_replay"
			return
		}
		if withdraw == nil {
			items = replay.Cuts
			if replay.Order != nil {
				move = *replay.Order
			}
		} else {
			var ok bool
			items, move, ok = withdraw.remaining(replay)
			if !ok {
				out.State = "invalid_withdrawal"
				return
			}
			out.Withdrawal = withdraw
		}
	}
	if len(items) > PublicMaxExceptions {
		out.State = "invalid_exception"
		return
	}

	a, b := r.a, r.b
	if a == nil {
		var reason string
		a, reason = readIndex(files[0])
		if reason != "" {
			out.State = reason
			return
		}
		// Only a single open handle can share a verified pass. Distinct
		// files with identical declared receipts must still be checked.
		if f, ok := files[0].Reader.(*os.File); ok && f != nil && files[1].Reader == f && files[0].Size == files[1].Size && files[0].Receipt == files[1].Receipt {
			b = a
		} else {
			b, reason = readIndex(files[1])
			if reason != "" {
				out.State = reason
				return
			}
		}
		r.a, r.b = a, b
	}
	out.receipt = files[1].Receipt
	out.CurrentLock, out.CandidateLock = a.version, b.version
	out.CurrentRevision, out.CandidateRevision = a.revision, b.revision
	out.Evidence = [2]*IndexEvidence{a.evidence, b.evidence}
	out.State = "invalid_index"
	if a.version == b.version && a.file.Receipt != b.file.Receipt {
		return
	}
	for _, s := range a.order {
		if mask := b.bits[s.ID]; mask != 0 {
			n := b.order[bits.TrailingZeros64(mask)]
			if s.Count == 0 || n.Count == 0 {
				continue
			}
			if s.Digest == n.Digest && s.Projection != n.Projection ||
				s.Digest != n.Digest && a.revision == b.revision && s.Status == "META" {
				return
			}
		}
	}
	rawDoc := doc
	var prior *PublicPreserve
	if replay != nil && replay.Order != nil {
		s, pos, why := subgroupPosition(doc, *replay.Order, replay.Subgroup, move != *replay.Order && (withdraw != nil || base.retire))
		if why != "" {
			out.State = why
			return
		}
		prior = &PublicPreserve{PublicException: *replay.Order, Subgroup: s, Effective: pos}
		if s != nil {
			rawDoc = s.at(doc, s.From)
		}
	}
	o, ok := publicSequence(rawDoc)
	if !ok {
		out.State = "unsupported"
		return
	}
	if replay.downloads() && o.downloadOwners(replay.Cuts) != replay.DownloadOwners {
		out.State = "invalid_replay"
		return
	}
	o.replay = replay
	o.withdraw = withdraw
	if lookupOnly && query == "" || query != "" && !business.CanonicalDomain(query) {
		out.State = "invalid_query"
		return
	}
	for _, g := range []*generation{a, b} {
		for i := range g.evidence.Sources {
			src := &g.evidence.Sources[i]
			src.Active = o.active[src.ID]
			src.Pinned = o.pinned[src.ID]
		}
	}
	for id := range o.active {
		pin := false
		for _, g := range []*generation{a, b} {
			if o.pinned[id] && g.revision != strings.TrimSpace(serviceRevision) {
				g.bits[id] = 0
				pin = true
			}
		}
		if pin {
			out.UnprovenPins = append(out.UnprovenPins, id)
		}
		if a.allow&a.bits[id] == 0 || b.allow&b.bits[id] == 0 {
			out.Missing = append(out.Missing, id)
		}
	}
	sort.Strings(out.Missing)
	sort.Strings(out.UnprovenPins)
	if replay != nil && replay.Order != nil {
		o.priorOrder, ok = publicSequenceFor(doc, prior)
		if !ok {
			out.State = "unsupported_order"
			return
		}
	}
	if update && len(out.Missing) == 0 && !o.continuity(a, b, items, move, out, base.retire) {
		out.State = "correction_recheck_required"
		if query != "" && a.point(query) && b.point(query) {
			// Show the uncorrected candidate only, never claim an invalid
			// adjustment has been materialized.
			change := o.compare(query, a, b, PublicException{})
			out.Query = &change
			out.Paths = o.queryPaths(&change.Before, &change.After)
		}
		return
	}
	var replaced []string
	var cuts []PublicException
	var masks []uint64
	var points []PublicException
	if len(out.Missing) > 0 {
		items = nil
	} else if move != (PublicException{}) {
		o.move = &PublicPreserve{PublicException: move}
		if lookupOnly || !business.CanonicalDomain(move.Domain) || move.Owner == "" || move.Source == "" {
			out.State = "invalid_order"
			return
		}
		if replay != nil && replay.Order != nil && move == *replay.Order {
			o.move = prior
			o.reordered = o.priorOrder
		} else {
			s, pos, why := subgroupPosition(doc, move, nil, false)
			if why != "" {
				out.State = why
				return
			}
			o.move.Subgroup, o.move.Effective = s, pos
			o.reordered, ok = publicSequenceFor(doc, o.move)
		}
		if !ok {
			out.State = "unsupported_order"
			return
		}
		if reason := o.orderWitness(a, b, move.Domain, true); reason != "" {
			out.State = reason
			return
		}
		out.Preserve = o.move
	}
	for i, x := range items {
		if !business.CanonicalDomain(x.Domain) || exactAt(items[:i], x.Domain).Domain != "" {
			out.State = "invalid_exception"
			return
		}
		if !a.point(x.Domain) || a != b && !b.point(x.Domain) {
			out.State = "integrity"
			return
		}
		if !o.validException(a, b, x) {
			out.State = "invalid_exception"
			return
		}
		if out.Preserve != nil && move.Owner == x.Owner && move.Source == x.Source {
			// A group move can replace a new draft keep, never a registered one.
			if replay != nil && exactAt(replay.Cuts, x.Domain) == x {
				out.State = "correction_recheck_required"
				return
			}
			if reason := o.orderWitness(a, b, x.Domain, false); reason != "" {
				out.State = reason
				return
			}
			replaced = append(replaced, x.Domain)
		} else {
			if downloadSource(x.Source) {
				c, reason := o.downloadTrial(a, b, x)
				if reason != "" {
					out.DownloadStatus = reason
				} else {
					out.Downloads = append(out.Downloads, c)
					points = append(points, x)
					masks = append(masks, b.hits)
				}
				continue
			}
			cuts = append(cuts, x)
		}
	}
	// Admit the download projection as a unit, before both point and
	// full-batch comparisons. A failed keep must not erase a real claim.
	if len(points) > 0 {
		switch {
		case out.DownloadStatus != "":
			// Another download in this proposal could not be proven.
		case !consistentIPs(a, b) || !hexID(a.evidence.Converter, 64) || !hexID(b.evidence.Converter, 64):
			out.DownloadStatus = "unproven_inputs"
		case !out.proveDownloads(doc, b, masks):
			out.DownloadStatus = "unproven_order"
		default:
			cuts = append(cuts, points...)
		}
		if out.DownloadStatus != "" {
			out.Downloads = nil
		}
	}
	if query != "" {
		if !a.point(query) || a != b && !b.point(query) {
			out.State = "integrity"
			return
		}
		r.queryHits = b.hits
		c := o.compare(query, a, b, exactAt(cuts, query))
		if replay != nil || len(items) > 0 || out.Preserve != nil {
			raw := o.lookup(b, query, PublicException{})
			c.Raw = &raw
		}
		out.Query = &c
		out.Paths = o.queryPaths(&c.Before, &c.After, c.Raw, c.Unordered)
	}
	if len(out.Missing) > 0 {
		out.State = "incomplete"
		return
	}
	if lookupOnly {
		out.State = "lookup"
		return
	}
	// A point answer is scoped to the separately authenticated pages it
	// used. Never issue a batch decision on a partial or timed-out scan.
	out.State = "reviewable"
	out.Permission = len(cuts) != 0 || out.Preserve != nil

	r.order = o
	r.plan = o.planSweep(a, b, cuts, offset, out)
	r.plan.verifyPrior = update && replay.downloads() && len(r.plan.downloads) != 0
	r.finish = func(err string) {
		if err == "" && r.plan.reduced && !r.plan.allowPause && out.scope != replay.Scope {
			err = "overlap_recheck_required"
		}
		if err != "" {
			out.State = err
			out.Downloads = nil
			out.Total = 0
			out.Changes = nil
			if err == "integrity" || len(r.plan.downloads) != 0 {
				out.Query = nil
				out.Paths = nil
			}
		} else if out.Existing > 0 {
			out.State = "blocked"
		} else if out.State == "reviewable" {
			consistent := consistentIPs(a, b)
			if p := out.Preserve; p != nil && (p.Restored == 0 || !consistent || !hexID(a.evidence.Converter, 64) || !hexID(b.evidence.Converter, 64)) {
				out.State = "blocked"
				return
			}
			if cut := out.Correction; cut != nil {
				if !consistent || !hexID(a.evidence.Converter, 64) || !hexID(b.evidence.Converter, 64) {
					cut.Form = "unproven_inputs"
				}
				if cut.Form != "text" && cut.Form != "omit_empty" {
					out.State = "blocked"
					return
				}
				out.index = files[1]
			}
			if len(r.plan.downloads) > 0 || out.DownloadStatus != "" {
				out.State = "blocked"
				if out.DownloadStatus != "" {
					return
				}
				out.DownloadStatus = "runtime_guard_required"
				out.index = files[1]
			}
			if consistent {
				if len(replaced) > 0 {
					out.Preserve.Replaced = replaced[0]
					out.Preserve.OtherReplaced = replaced[1:]
				}
				if replay != nil {
					if !update && len(replaced) > 0 || out.scope == "" {
						out.State = "invalid_replay"
						return
					}
					out.ScopeChanged = out.Retired || out.scope != replay.Scope
				}
				if len(r.plan.downloads) > 0 {
					p := out.recipe(cuts)
					p.DownloadOwners = o.downloadOwners(cuts)
					if p.DownloadOwners == "" || p.Scope == "" {
						out.State = "invalid_replay"
						return
					}
					// Bind both receipts and any prior scope, including ad-only
					// baselines that acquire their first exact download.
					out.priorProof = files[0].Receipt
					if replay != nil {
						out.priorProof += replay.Key() + replay.Scope
						if r.plan.verifyPrior {
							out.priorProof += hex.EncodeToString(a.prefix.Sum(nil)) + replay.endpoint
						}
					}
					out.guarded = p
				}
				out.fileBinding = out.binding(doc, files[1].Receipt)
			}
		}
	}
}

func (out *PublicReport) include(c PublicChange, offset int) {
	out.Checked++
	if c.Before == c.After && len(c.Risks) == 0 {
		if c.After.Traffic.Hidden != "" || c.After.DNS.Hidden != "" {
			out.Existing++
			if out.ExistingExample == "" {
				out.ExistingExample = c.Domain
			}
		}
		if c.Unordered == nil {
			return
		}
		out.Preserve.Restored++
	}
	for _, code := range c.Risks {
		if c.restored && (code == "RESTORE_REJECT_BLOCK" || code == "RESTORE_DOWNLOAD") {
			continue
		}
		if code == "PERSONAL_FALLBACK" || code == "DNS_PERSONAL_FALLBACK" {
			out.PersonalFallback, out.Permission = true, true
		} else if strings.HasSuffix(code, "RELEASE") || strings.HasSuffix(code, "EXPAND") {
			out.Permission = true
		} else {
			out.State = "blocked"
		}
	}
	if out.Total >= offset && len(out.Changes) < PublicPage {
		out.Changes = append(out.Changes, c)
	}
	out.Total++
}
