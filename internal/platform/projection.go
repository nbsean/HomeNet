// SPDX-License-Identifier: GPL-3.0-or-later
package platform

import "io"

// Projection is an in-process inventory entry. It never conveys ownership
// or permission to install, replace or remove a file.
type Projection struct {
	Source, Rel, Digest string
	Bytes, Terms        int
}

// Scratch includes each authenticated input once. New files in the
// generation are counted separately, never net of a possible eviction.
type ProjectionBudget struct {
	Files                      []Projection
	Scratch                    []int
	YAML, Keep, Ledger, Intent int
	ProofDir                   string
	Proof                      int64
}

// No public operation accepts these inputs. Layout and writer are supplied
// together by the compiler. The keeper must attest the entire tree under
// the same lock as the capacity check and exclusive publication.
type ProjectionPlan interface {
	ProjectionFiles() []Projection
	WriteProjections(string, []io.Writer) (int, bool)
}
