package intent

import (
	"encoding/json"
	"errors"
	"os"
	"sort"
	"strconv"

	"github.com/nbsean/HomeNet/internal/platform"
	"github.com/nbsean/HomeNet/internal/vault"
)

const (
	// FileName is the intent document inside the configuration directory.
	FileName = "intent.json"
	// MaxFileBytes caps intent.json on read and write.
	MaxFileBytes = 48 << 10
	// MaxRevision is also enforced on the final revision assigned by a writer.
	MaxRevision = 1 << 30
	// LockName is the configuration write lock inside the directory.
	LockName = ".cfg.lock"
)

// Store errors.
var (
	ErrSchemaUnsupported = errors.New("intent schema version unsupported")
	ErrCorrupt           = errors.New("intent file invalid")
	ErrConflict          = errors.New("revision conflict")
	ErrTooLarge          = errors.New("intent too large")
)

// Path is the intent path inside dir.
func Path(dir string) string { return platform.JoinPath(dir, FileName) }

// Loaded is the read view of intent.json.
type Loaded struct {
	Present  bool
	Valid    bool
	Revision int
	SHA256   string // full hex digest of the file bytes ("" when absent)
	Doc      map[string]any
	Errors   vault.ValidationErrors
	Uses     []RefUse
}

// Load reads and validates intent.json in dir (zero writes). A missing file
// is Present=false. An unsupported schema never yields a usable document.
func Load(dir string, lookup RefLookup) (Loaded, error) {
	var l Loaded
	b, err := platform.ReadRegularFile(Path(dir), MaxFileBytes)
	if os.IsNotExist(err) {
		l.Valid, l.Errors = true, vault.ValidationErrors{}
		return l, nil
	}
	l.Present = true
	if err != nil {
		return l, ErrCorrupt
	}
	return LoadBytes(b, lookup)
}

// LoadBytes applies the same schema and reference checks to a retained local document.
func LoadBytes(b []byte, lookup RefLookup) (Loaded, error) {
	l := Loaded{Present: true}
	if len(b) > MaxFileBytes {
		return l, ErrTooLarge
	}
	l.SHA256 = platform.SHA256Hex(b)
	m, err := decodeDocument(b)
	if err != nil {
		return l, err
	}
	if rv, ok := m["revision"].(json.Number); ok {
		l.Revision, _ = strconv.Atoi(rv.String())
	}
	res := Validate(m, lookup)
	l.Errors, l.Uses = res.Errors, res.Uses
	l.Valid = len(res.Errors) == 0
	if l.Valid {
		l.Doc = res.Doc
		l.Doc["revision"] = l.Revision
	}
	return l, nil
}

// Encode renders the normalized document with schema_version and revision.
func Encode(doc map[string]any, revision int) ([]byte, error) {
	if versionIssue(doc) != "" {
		return nil, ErrSchemaUnsupported
	}
	// Recheck direct writers as well as RPC drafts. Never serialize a
	// mutated business declaration against a stale or invalid resource set.
	res := Validate(doc, nil)
	if len(res.Errors) != 0 {
		if b, err := json.Marshal(doc); err == nil && len(b) > MaxFileBytes {
			return nil, ErrTooLarge
		}
		return nil, res.Errors
	}
	if revision < 0 || revision > MaxRevision {
		return nil, errors.New("intent revision out of range")
	}
	out := res.Doc
	out["revision"] = revision
	b, err := json.MarshalIndent(out, "", "  ")
	if err != nil {
		return nil, err
	}
	b = append(b, '\n')
	if len(b) > MaxFileBytes {
		return nil, ErrTooLarge
	}
	return b, nil
}

// Unchanged compares the normalized document at the current revision.
// Never skip a rewrite needed to repair the file's owner, links or mode.
func Unchanged(dir string, doc map[string]any, revision int) bool {
	b, err := Encode(doc, revision)
	return err == nil && platform.MatchesPrivateFile(Path(dir), b)
}

// Save writes doc as revision atomically (0600) into dir.
func Save(dir string, doc map[string]any, revision int) error {
	_, err := SaveWithDigest(dir, doc, revision)
	return err
}

// SaveWithDigest returns the digest of exactly the bytes written. Only the
// public change token prefix may be returned to the RPC caller.
func SaveWithDigest(dir string, doc map[string]any, revision int) (string, error) {
	b, err := Encode(doc, revision)
	if err != nil {
		return "", err
	}
	if err := CheckStoredVersion(dir); err != nil {
		return "", err
	}
	if err := platform.WritePrivateFile(Path(dir), b); err != nil {
		return "", err
	}
	return platform.SHA256Hex(b), nil
}

// InUse maps each credential reference to the sorted intent paths that use
// it.
func InUse(uses []RefUse) map[string][]string {
	out := map[string][]string{}
	for _, u := range uses {
		out[u.Ref] = append(out[u.Ref], u.Path)
	}
	for k := range out {
		sort.Strings(out[k])
	}
	return out
}

// ScanRefs collects references from a stored intent file without the vault
// cross-check, so a deletion can be refused even if the intent is otherwise
// invalid. A missing file yields no references.
func ScanRefs(dir string) ([]RefUse, error) {
	b, err := platform.ReadRegularFile(Path(dir), MaxFileBytes)
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, ErrCorrupt
	}
	raw, err := decodeDocument(b)
	if err != nil {
		return nil, err
	}
	return Validate(raw, nil).Uses, nil
}

// Lock takes the non-blocking configuration write lock in dir. The caller
// must have created dir. platform.ErrLocked means another writer holds it.
func Lock(dir string) (func(), error) {
	f, err := platform.TryLockFileNoFollow(platform.JoinPath(dir, LockName))
	if err != nil {
		return nil, err
	}
	if err := recoverLocked(dir); err != nil {
		_ = f.Close()
		return nil, err
	}
	return func() { _ = f.Close() }, nil
}

// NewCred is one credential an adoption creates (stored before the intent).
type NewCred struct {
	Ref  string
	Cred vault.Cred
}
