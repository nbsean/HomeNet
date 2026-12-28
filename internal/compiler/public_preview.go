// SPDX-License-Identifier: GPL-3.0-or-later
package compiler

import (
	"encoding/json"
	"strings"

	"github.com/nbsean/HomeNet/internal/platform"
)

const managedPrefix = "./rule_provider/hn5-"

// A file descriptor is derived only from the validated catalog and HND2
// identities. Never infer a source from a cache filename supplied by a caller.
type ruleShape struct{ typ, behavior, format, path, urlSum, interval, payloadSum string }

func fileDigest(name string, s ruleShape) string {
	spec, ok := providerSource(name)
	if !ok || spec[0] != "domain" || indexPath(name) == "" || !strings.HasSuffix(indexPath(name), ".mrs") || s.typ != "file" || s.behavior != "domain" {
		return ""
	}
	path, present := strings.CutPrefix(s.path, managedPrefix)
	dir, leaf, found := strings.Cut(path, "/")
	prefix, ext := name+"-", ".mrs"
	if s.format == "text" && name == "ads_domain" {
		prefix, ext = name+"-cut-", ".txt"
	} else if s.format != "mrs" {
		return ""
	}
	hash := strings.TrimSuffix(strings.TrimPrefix(leaf, prefix), ext)
	if !present || !found || !hexID(dir, 64) || !hexID(hash, 64) || leaf != prefix+hash+ext {
		return ""
	}
	return hash
}

func (m *model) verifyFiles(root string) bool {
	generation := ""
	left := 16 << 20
	for id, s := range m.ruleShapes {
		if s.typ != "file" {
			continue
		}
		want := fileDigest(id, s)
		if root == "" || want == "" {
			return false
		}
		dir := s.path[:len(managedPrefix)+64]
		if generation != "" && dir != generation {
			return false
		}
		generation = dir
		got, n := platform.AssetDigest(root, s.path[2:], "", min(left, 8<<20))
		if got != want {
			return false
		}
		left -= n
	}
	return true
}

// IP-only rows remain outside domain matching. Disagreement for the same
// pinned release must nevertheless prevent use of its caches for preflight.
func consistentIPs(a, b *generation) bool {
	if a.revision != b.revision {
		return true
	}
	for _, s := range a.evidence.Sources {
		if s.Status != "IP_SCOPE" {
			continue
		}
		for _, t := range b.evidence.Sources {
			if t.ID == s.ID && t.Status == "IP_SCOPE" && t.Digest != s.Digest {
				return false
			}
		}
	}
	return true
}

// This private in-process proof is never reconstructed from an RPC reply.
// Recompute it from the current document and evidence, not cached Mode digests.
func (r *PublicReport) binding(doc map[string]any, receipt string) string {
	parts := []any{doc, receipt, r}
	if r.guarded != nil {
		parts = append(parts, r.priorProof, r.guarded.Key(), r.scope, r.indexSum)
	}
	b, err := json.Marshal(parts)
	if err != nil {
		return ""
	}
	return sha256Hex(b)
}

func (c *PublicCorrection) path(receipt string) string {
	return managedPrefix[2:] + receipt + "/" + c.Source + "-cut-" + c.Digest + ".txt"
}
func (r *PublicReport) DerivedFull(root string) bool {
	c := r.Correction
	return c != nil && c.Form == "text" && platform.DerivedFull(root, c.path(r.receipt), c.Digest)
}

func (v *PublicPreview) adFile() platform.Projection {
	c := &v.cut
	return platform.Projection{Source: c.Source, Rel: v.rel, Digest: c.Digest, Bytes: c.Bytes, Terms: c.Terms}
}

type previewFiles struct {
	downloads   []PublicChange
	preserve    *PublicPreserve
	paths       map[string]string
	omitEmptyAd bool
}

// Only a private preview is exposed. The one-shot apply path stages its
// validated bytes outside the normal sync/apply slot after preflight.
type PublicPreview struct {
	publishedFiles  []string
	dnsVia          map[string]string // exact DNS bindings rechecked during the rendered round trip
	validated       Validated
	receipt         string
	index           PublicFile
	cut             PublicCorrection
	rel             string
	projectionBytes int
	batch           []platform.Projection
	YAML            []byte
	Assets          map[string]string // private relative path -> required digest, or "" for unowned dependencies
}

func CompilePublic(md Mode, skeleton []byte, env Env, receipt string, report PublicReport) (PublicPreview, error) {
	return report.Compile(md, skeleton, env, receipt)
}

func (report *PublicReport) Compile(md Mode, skeleton []byte, env Env, receipt string) (PublicPreview, error) {
	if report.guarded != nil || len(report.Downloads) != 0 || report.DownloadStatus != "" {
		return PublicPreview{}, ErrInvalidIntent
	}
	if !report.authorized && (report.Retired || report.Withdrawal != nil || report.Correction != nil || report.Preserve != nil) {
		return PublicPreview{}, ErrInvalidIntent
	}
	return publicLayout(md, skeleton, env, receipt, report)
}

// PublicInventory exposes only the names and expected hashes of inputs,
// never a rendered config, materializer or transaction. Only CompilePublic
// can release a corrected preview after explicit consent.
func PublicInventory(md Mode, skeleton []byte, env Env, receipt string, report *PublicReport) (map[string]string, string, int) {
	v := report.Inventory(md, skeleton, env, receipt)
	return v.Assets, v.Sum, v.Reserve
}

// Only the guarded trial exposes its planned batch to local space checks.
// No bytes, writer or public staging handle leave the compiler here.
type PublicInputs struct {
	Assets             map[string]string
	Sum                string
	Reserve, YAMLBytes int
	IndexBytes         int64
	IndexSum           string
	Batch              []platform.Projection
}

func (r *PublicReport) Inventory(md Mode, skeleton []byte, env Env, receipt string) PublicInputs {
	p, err := publicLayout(md, skeleton, env, receipt, r)
	if err != nil {
		return PublicInputs{}
	}
	return p.inputs(r.indexSum)
}

func (p *PublicPreview) inputs(indexSum string) PublicInputs {
	return PublicInputs{Assets: p.Assets, Sum: sha256Hex(p.YAML), Reserve: p.cut.Bytes + p.projectionBytes,
		YAMLBytes: len(p.YAML), IndexBytes: p.index.Size, IndexSum: indexSum, Batch: p.batch}
}

func publicLayout(md Mode, skeleton []byte, env Env, receipt string, report *PublicReport) (PublicPreview, error) {
	var out PublicPreview
	evidence := report.Evidence[1]
	if !hexID(receipt, 64) || report.State != "reviewable" && !report.DownloadPreview() || evidence == nil || !evidence.Complete || !hexID(evidence.Converter, 64) || report.fileBinding == "" || report.fileBinding != report.binding(md.Intent.Doc, receipt) {
		return out, ErrInvalidIntent
	}
	files := map[string]string{}
	assets := map[string]string{}
	refs := map[string]string{}
	for _, src := range evidence.Sources {
		if src.Status == "META" && src.Active {
			if src.Pinned && report.CandidateRevision != strings.TrimSpace(serviceRevision) {
				return out, ErrInvalidIntent
			}
			files[src.ID] = managedPrefix + receipt + "/" + src.ID + "-" + src.Digest + ".mrs"
			assets[files[src.ID][2:]] = src.Digest
		} else if report.DownloadPreview() && src.Active && downloadSource(src.ID) {
			if src.Status != "FLOATING_REFERENCE" || !hexID(src.TextSHA, 64) || src.TextBytes <= 0 {
				return out, ErrInvalidIntent
			}
			files[src.ID] = managedPrefix + receipt + "/" + src.ID + "-local-" + src.TextSHA + ".txt"
			// Inventory the actual cache even though the private model
			// uses only its local text projection. Never edit that cache.
			assets[cachePath(src.ID)] = src.Digest
			out.projectionBytes += src.TextBytes
			out.batch = append(out.batch, platform.Projection{Source: src.ID, Rel: files[src.ID][2:], Digest: src.TextSHA, Bytes: src.TextBytes, Terms: src.Count})
		} else if src.Status == "IP_SCOPE" || src.Status == "FLOATING_REFERENCE" {
			refs[src.ID] = src.Digest
		}
	}
	if len(files) == 0 {
		return out, ErrInvalidIntent
	}
	if cut := report.Correction; cut != nil {
		if cut.Source != "ads_domain" || files[cut.Source] == "" || report.index.Receipt != receipt {
			return out, ErrInvalidIntent
		}
		out.index, out.cut = report.index, *cut
		out.cut.Additional = append([]PublicException(nil), cut.Additional...)
		if cut.Form == "omit_empty" {
			delete(files, cut.Source)
		} else if cut.Form == "text" {
			out.rel = cut.path(receipt)
			files[cut.Source] = "./" + out.rel
		} else {
			return out, ErrInvalidIntent
		}
	}
	parsed := auditParse{}
	if report.DownloadPreview() {
		if len(out.batch) == 0 || len(out.batch) > 2 || report.index.Receipt != receipt {
			return out, ErrInvalidIntent
		}
		out.index = report.index
		if out.rel != "" {
			out.batch = append(out.batch, out.adFile())
		}
		parsed.trial = files
	}
	v, err := compileModel(md, skeleton, env, &parsed, &previewFiles{downloads: report.Downloads, preserve: report.Preserve, paths: files, omitEmptyAd: out.cut.Form == "omit_empty"})
	if err != nil {
		return out, err
	}
	m := parsed.view

	for id, s := range m.ruleShapes {
		switch s.typ {
		case "inline":
			continue
		case "file":
			if files[id] != s.path || (fileDigest(id, s) == "" && !trialFile(files, id, s)) {
				return out, ErrInvalidIntent
			}

			if len(out.batch) != 0 {
				out.publishedFiles = append(out.publishedFiles, s.path[2:])
			}
			delete(files, id)
		case "http":
			if report.DownloadPreview() && downloadSource(id) {
				return out, ErrInvalidIntent
			}
			if refs[id] == "" || !strings.HasPrefix(s.path, "./rule_provider/") || strings.Contains(s.path[len("./rule_provider/"):], "/") {
				return out, ErrInvalidIntent
			}
			assets[s.path[2:]] = refs[id]
		default:
			return out, ErrInvalidIntent
		}
	}
	if len(files) != 0 {
		return out, ErrInvalidIntent
	}
	for id := range m.providers {
		assets["proxy_provider/"+id+".yaml"] = ""
	}
	for _, r := range m.rules {
		if strings.HasPrefix(r, "GEOSITE,") {
			assets["GeoSite.dat"] = ""
		}
	}
	out.dnsVia = m.dnsVia
	out.validated = v
	if !report.DownloadPreview() {
		out.receipt = receipt
	}
	out.YAML, out.Assets = v.text, assets
	return out, nil
}

// StageChecked binds the reviewed index and the exact prechecked output.
func (p *PublicPreview) StageChecked(dir, sum string) (Manifest, error) {
	if !hexID(p.receipt, 64) || sha256Hex(p.validated.text) != sum {
		return Manifest{}, ErrStale
	}
	var record *CutRecord
	if p.rel != "" {
		record = &p.cut.record
	}
	return stage(dir, p.validated, p.receipt, record)
}
