// SPDX-License-Identifier: GPL-3.0-or-later
package compiler

import (
	"crypto/sha256"
	"encoding/hex"
	"hash"
	"io"

	"github.com/nbsean/HomeNet/internal/platform"
)

// PublicCorrection describes the materialization, not permission or activation.
// Only a unique, controlled ad rule can be edited. Removing its last term
// removes that single empty rule and re-derives DNS instead of emitting an
// invalid empty domain provider.
type PublicCorrection struct {
	record CutRecord
	PublicException
	Additional []PublicException `json:"additional,omitempty"`
	Form       string            `json:"form"`
	Digest     string            `json:"sha256,omitempty"`
	Bytes      int               `json:"bytes,omitempty"`
	Terms      int               `json:"terms,omitempty"`
}

type correctionWriter struct {
	PublicCorrection
	bit      uint64
	removed  int
	position uint32
	cuts     []PublicException
	sum      hash.Hash
	dst      io.Writer
	lineBuf  []byte
}

func newCorrection(g *generation, x PublicException, dst io.Writer) *correctionWriter {
	return batchCorrection(g, []PublicException{x}, dst)
}

func batchCorrection(g *generation, cuts []PublicException, dst io.Writer) *correctionWriter {
	x := cuts[0]
	w := &correctionWriter{cuts: cuts, PublicCorrection: PublicCorrection{PublicException: x, Additional: cuts[1:], Form: "unsupported_source"}}
	for _, item := range cuts {
		if item.Source != "ads_domain" {
			return w
		}
	}
	for _, s := range g.evidence.Sources {
		if s.ID == x.Source && s.Status == "META" && s.Count > 0 {
			w.start(g, dst)
		}
	}
	return w
}

func (w *correctionWriter) start(g *generation, dst io.Writer) {
	w.bit = g.bits[w.Source]
	w.sum = sha256.New()
	w.dst = w.sum
	if dst != nil {
		w.dst = io.MultiWriter(w.sum, dst)
	}
	w.Form = "text"
}

// Feed only authenticated rows. The normalized public predicates are
// canonical ASCII exact or '+.' suffix names. Keep both bits independently.
func (w *correctionWriter) row(r predicate) {
	if w.Form != "text" || (r.exact|r.suffix)&w.bit == 0 {
		return
	}
	name := sweepName(r.key)
	if w.Source == "sk_download_extra" {
		if r.exact&w.bit != 0 {
			w.line("DOMAIN,", name)
		}
		if r.suffix&w.bit != 0 {
			w.line("DOMAIN-SUFFIX,", name)
		}
		return
	}
	if r.suffix&w.bit != 0 {
		for _, item := range w.cuts {
			if termHit("+."+name, item.Domain) {
				w.Form = "suffix_coverage"
				return
			}
		}
	}
	if r.exact&w.bit != 0 {
		w.position++
		if exactAt(w.cuts, name).Domain != "" {
			w.record.Skipped = append(w.record.Skipped, w.position)
			w.removed++
		} else {
			w.line("", name)
		}
	}
	if r.suffix&w.bit != 0 {
		w.line("+.", name)
	}
}

func (w *correctionWriter) line(prefix, s string) {
	if w.Form != "text" {
		return
	}
	n := len(prefix) + len(s) + 1
	if w.Bytes+n > 8<<20 {
		w.Form = "budget"
		return
	}
	w.lineBuf = append(w.lineBuf[:0], prefix...)
	w.lineBuf = append(w.lineBuf, s...)
	w.lineBuf = append(w.lineBuf, '\n')
	if got, e := w.dst.Write(w.lineBuf); e != nil || got != n {
		w.Form = "write_failed"
		return
	}
	w.Bytes += n
	w.Terms++
}

func (w *correctionWriter) result() PublicCorrection {
	v := w.PublicCorrection
	if v.Form == "text" {
		if w.removed != len(w.cuts) {
			v.Form = "missing_term"
		} else if v.Terms == 0 {
			v.Form = "omit_empty"
		} else {
			v.Digest = hex.EncodeToString(w.sum.Sum(nil))
			v.record.Sum = v.Digest
			return v
		}
	}
	v.Terms, v.Bytes = 0, 0
	return v
}

// Preflight authorization lives only in this invocation. No RPC payload
// can supply the private binding or a reader, even after a successful trial.
func (r *PublicReport) PermitCorrection(confirmed, permission bool) bool {
	return r.PermitPlan(confirmed, permission, false)
}
func (r *PublicReport) PermitPlan(confirmed, permission, orderPermission bool) bool {
	return r.PermitUpdate(confirmed, permission, orderPermission, false)
}

func (r *PublicReport) PermitUpdate(confirmed, permission, orderPermission, retire bool) bool {
	r.authorized = false
	if r.guarded == nil && r.Withdrawal == nil && confirmed && retire == r.Retired && permission == r.Permission && r.fileBinding != "" && (retire || r.Correction != nil || r.Preserve != nil) && (r.Preserve != nil) == orderPermission && r.State == "reviewable" {
		r.authorized = true
	}
	return r.authorized
}

func (v *PublicPreview) Derived() (string, string, int) {
	return v.rel, v.cut.Digest, v.cut.Bytes
}

// Reopen the exact reviewed directory on the same local handle and validate
// every page and source projection again while writing a bounded private copy.
func (v *PublicPreview) WriteDerived(dst io.Writer) bool {
	if len(v.batch) != 0 || v.cut.Source != "ads_domain" || v.rel == "" || dst == nil {
		return false
	}
	_, ok := v.writeTexts([]platform.Projection{v.adFile()}, []io.Writer{dst})
	return ok
}

// Emit from the same authenticated pass, regardless of the number of
// selected domains. No caller may use partial output on failure.
func streamCorrections(g *generation, writers []*correctionWriter) bool {
	var mask uint64
	for _, w := range writers {
		mask |= w.bit
	}
	s := newStream(g)
	for !g.evidence.Complete {
		if !s.advance() {
			return false
		}
		for _, r := range s.rows {
			if (r.exact|r.suffix)&mask == 0 {
				continue
			}
			for _, w := range writers {
				w.row(r)
				if w.Form != "text" {
					return false
				}
			}
		}
		s.rows = nil
	}
	return true
}

func (o *publicOrder) uniqueAd(id string) bool {
	for i, lane := range o.lanes {
		n := 0
		for _, r := range lane {
			if r.id == id {
				if r.kind != "ad" || i == 0 && r.target != "REJECT" || i == 1 && r.target != "BLOCK" {
					return false
				}
				n++
			}
		}
		if n != 1 {
			return false
		}
	}
	return true
}
