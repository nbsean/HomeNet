// SPDX-License-Identifier: GPL-3.0-or-later
package compiler

import "io"

// A failed activation has no snapshot record of its own. Reconstruct
// its frozen recipe alongside any distinct retained snapshot descriptors.
// At most two passes over HND2, even when many archives share its pages.
func ProveCuts(file PublicFile, sum string, p *PublicRecipe, records map[string]*CutRecord) bool {
	if p == nil || p.Receipt != file.Receipt || len(p.Cuts) == 0 || len(p.Cuts) > PublicMaxExceptions || len(records) > PublicMaxExceptions {
		return false
	}
	cuts := p.Cuts
	if p.downloads() {
		if !p.registeredKeeps() {
			return false
		}
		cuts = adItems(cuts)
		if len(cuts) == 0 {
			return false
		}
	}
	jobs := []cutJob{{sum: sum, cuts: cuts}}
	for key, r := range records {
		if r == nil || key != r.Sum {
			return false
		}
		jobs = append(jobs, cutJob{sum: key, record: r})
	}
	return checkCuts(file, jobs)
}

// RebuildCut reconstructs a retained text without authorizing it.
// Callers must discard the output on failure.
func RebuildCut(file PublicFile, record *CutRecord, dst io.Writer) bool {
	return record != nil && dst != nil && checkCuts(file, []cutJob{{record: record, sum: record.Sum, out: dst}})
}

type cutJob struct {
	sum    string
	record *CutRecord
	cuts   []PublicException
	out    io.Writer
}

func checkCuts(file PublicFile, jobs []cutJob) bool {
	for _, j := range jobs {
		if !hexID(j.sum, 64) || j.record != nil && (len(j.record.Skipped) == 0 || len(j.record.Skipped) > PublicMaxExceptions) {
			return false
		}
	}
	g, reason := readIndex(file)
	if reason != "" {
		return false
	}
	mask := g.bits["ads_domain"]
	if mask == 0 {
		return false
	}
	var ordinal uint32
	s := newStream(g)
	for !g.evidence.Complete {
		if !s.advance() {
			return false
		}
		for _, row := range s.rows {
			if row.exact&mask == 0 {
				continue
			}
			ordinal++
			for i := range jobs {
				j := &jobs[i]
				if j.record == nil {
					continue
				}
				skip := j.record.Skipped
				if len(j.cuts) < len(skip) && ordinal == skip[len(j.cuts)] {
					j.cuts = append(j.cuts, PublicException{Domain: sweepName(row.key), Source: "ads_domain"})
				}
			}
		}
		s.rows = nil
	}
	g, reason = readIndex(file)
	if reason != "" {
		return false
	}
	writers := make([]*correctionWriter, len(jobs))
	for i := range jobs {
		j := &jobs[i]
		if j.record != nil && len(j.cuts) != len(j.record.Skipped) {
			return false
		}
		writers[i] = batchCorrection(g, j.cuts, j.out)
	}
	if !streamCorrections(g, writers) {
		return false
	}
	for i, j := range jobs {
		got := writers[i].result()
		if got.Form != "text" || got.Digest != j.sum {
			return false
		}
	}
	return true
}
