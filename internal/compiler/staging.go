package compiler

import (
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"time"

	"github.com/nbsean/HomeNet/internal/platform"
)

// Pending generations are volatile on stock OpenWrt. The applied manifest
// stays beside the persistent recovery data. Custom staging roots stay intact.
//
//	v4/active.json                      manifest of the generation awaiting apply
//	v4/applied.json                     manifest of the last applied generation
//	v4/generations/<gen>/HomeNet-v4.yaml
//
// Only Stage writes a generation, and it only accepts a Validated value.
// Every other function here is a read-only query except Promote and
// MarkApplied, which the transaction engine calls under its lock.

// GenerationSchema separates active, applied and snapshot records from
// pre-business builds. Those share the same paths and g4 IDs, but have
// no proof that the intent went through the schema 5 compiler.
const GenerationSchema = 2

const (
	stagingSub  = "v4"
	activeName  = "active.json"
	appliedName = "applied.json"
	maxManifest = 64 << 10
)

var reGen = regexp.MustCompile(`^g4-[0-9]{8}T[0-9]{6}Z-[0-9a-f]{8}$`)

// reTaskID is the task id form (same pattern as task.reTaskID; compiled
// once, not per TaskGeneration call).
var reTaskID = regexp.MustCompile(`^t-[0-9]{8}T[0-9]{6}Z-[0-9a-f]{8}$`)

// ValidGenerationID reports the v4 generation id format.
func ValidGenerationID(s string) bool { return reGen.MatchString(s) }

// CutRecord is data for deterministic reconstruction from a retained
// receipt, never an authorization. Positions are one-based within the
// exact ads_domain stream. No personal hostnames go in the manifest.
type CutRecord struct {
	Sum     string   `json:"sha256"`
	Skipped []uint32 `json:"skipped"`
}

// Manifest is the generation record. It carries digests and structural
// counts only: no credential, no path outside the staging area.
type Manifest struct {
	EditBinding     string     `json:"edit_binding,omitempty"`
	Cut             *CutRecord `json:"public_cut,omitempty"`
	PublicIndex     string     `json:"public_index,omitempty"`
	SchemaVersion   int        `json:"schema_version"`
	GenerationID    string     `json:"generation_id"`
	CompilerVersion string     `json:"compiler_version"`
	CreatedAt       string     `json:"created_at"`
	IntentSHA256    string     `json:"intent_sha256"`
	SecretsSHA256   string     `json:"secrets_sha256"`
	ConfigSHA256    string     `json:"config_sha256"`
	Stats           Stats      `json:"stats"`
	Findings        []Finding  `json:"findings"`
}

// Errors of the generation contract.
var (
	ErrNotValidated = errors.New("not a validated config")
	ErrNoStaging    = errors.New("no active v4 generation")
	ErrStale        = errors.New("stale_generation")
)

// StagingDir is the v4 staging directory under the engine staging dir.
func StagingDir(stagingRoot string) string { return platform.JoinPath(stagingRoot, stagingSub) }

func PendingDir(dir string) string {
	if dir == "/etc/openclash/sec_providers/.staging/v4" {
		return "/var/run/homenet-v4"
	}
	return dir
}

func newGenID(now time.Time) (string, error) {
	var b [4]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	return "g4-" + now.UTC().Format("20060102T150405Z") + "-" + hex.EncodeToString(b[:]), nil
}

// Stage writes v as the new active generation and returns its id. The
// previous active generation (if any) is replaced; its directory removed.
func Stage(dir string, v Validated) (Manifest, error) {
	return stage(dir, v, "", nil)
}

func stage(dir string, v Validated, index string, cut *CutRecord) (Manifest, error) {
	// Normal validated and reviewed file-backed generations have disjoint staging contracts.
	if v.ok != (index == "") || len(v.text) == 0 {
		return Manifest{}, ErrNotValidated
	}
	old, err := Active(dir)
	if err != nil && err != ErrNoStaging {
		return Manifest{}, err
	}
	if err := platform.EnsurePrivateDir(dir); err != nil {
		return Manifest{}, err
	}
	dir = PendingDir(dir)
	gens := platform.JoinPath(dir, "generations")
	for _, d := range []string{dir, gens} {
		if err := platform.EnsurePrivateDir(d); err != nil {
			return Manifest{}, err
		}
	}
	id, err := newGenID(time.Now())
	if err != nil {
		return Manifest{}, err
	}
	gdir := platform.JoinPath(gens, id)
	if err := os.Mkdir(gdir, 0o700); err != nil {
		return Manifest{}, err
	}
	published := false
	defer func() {
		if !published {
			_ = os.RemoveAll(gdir)
		}
	}()
	if err := platform.WritePrivateFile(platform.JoinPath(gdir, ConfigName), v.text); err != nil {
		return Manifest{}, err
	}
	man := Manifest{Cut: cut, PublicIndex: index, SchemaVersion: GenerationSchema, GenerationID: id, CompilerVersion: Version, CreatedAt: time.Now().UTC().Format(time.RFC3339),
		IntentSHA256: v.intentSHA256, SecretsSHA256: v.secretsSHA256, ConfigSHA256: sha256Hex(v.text), Stats: v.stats, Findings: v.Findings()}
	if man.Findings == nil {
		man.Findings = []Finding{}
	}
	if err := writeManifest(platform.JoinPath(dir, activeName), man); err != nil {
		return Manifest{}, err
	}
	if old.GenerationID != "" {
		retireConfig(dir, &old)
	}
	published = true
	return man, nil
}

func writeManifest(path string, m Manifest) error {
	b, err := json.Marshal(m)
	if err != nil {
		return err
	}
	b = append(b, '\n')
	if err := platform.WritePrivateIfChanged(path, b); err != nil {
		return err
	}
	// Both apply and rollback must see the exact durable record before
	// retiring the transaction's recovery marker.
	if filepath.Base(path) == appliedName && !platform.MatchesPrivateFile(path, b) {
		return ErrStale
	}
	return nil
}

func readManifest(path string, snapshot bool) (Manifest, error) {
	var m Manifest
	b, err := platform.ReadRegularFile(path, maxManifest)
	if os.IsNotExist(err) {
		return m, ErrNoStaging
	}
	if err != nil {
		return m, ErrStale
	}
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.DisallowUnknownFields()
	var extra json.RawMessage
	if dec.Decode(&m) != nil || dec.Decode(&extra) != io.EOF || m.SchemaVersion != GenerationSchema ||
		m.CompilerVersion != Version || !ValidGenerationID(m.GenerationID) ||
		!hexID(m.ConfigSHA256, 64) || !hexID(m.IntentSHA256, 64) || m.SecretsSHA256 != "" && !hexID(m.SecretsSHA256, 64) {
		return Manifest{}, ErrStale
	}
	// Only compiler-written, canonical records may carry a sealed binding.
	// The snapshot companion must also be canonical for safe retirement.
	if snapshot || m.EditBinding != "" {
		data, err := json.Marshal(m)
		if err != nil || !bytes.Equal(b, append(data, '\n')) || m.EditBinding != "" && (m.PublicIndex == "" || !platform.MatchesPrivateFile(path, b)) {
			return Manifest{}, ErrStale
		}
	}
	return m, nil
}

// Active is the read-only query of the active generation.
func Active(dir string) (Manifest, error) {
	return readManifest(platform.JoinPath(PendingDir(dir), activeName), false)
}

// Applied is the read-only query of the last applied generation.
func Applied(dir string) (Manifest, error) {
	return readManifest(platform.JoinPath(dir, appliedName), false)
}

// The first publish may coexist with an unrelated OpenClash profile.
// A same-name source or running copy cannot identify its own generation.
func vacant(path string) bool {
	_, err := os.Lstat(path)
	return os.IsNotExist(err)
}

func (p Paths) emptyPair() bool {
	return vacant(ConfigPath(p.ConfigDir)) && vacant(ConfigPath(p.OpenClashDir))
}

func (p Paths) CanInitialize() bool {
	return p.emptyPair() && vacant(platform.JoinPath(p.Staging, appliedName)) &&
		vacant(platform.JoinPath(PendingDir(p.Staging), activeName))
}

// OrdinaryBase binds a previous publish to its source. The saved document
// can already contain later edits. Never require it to match the old one.
func (p Paths) OrdinaryBase() (Stats, bool) {
	m, err := Applied(p.Staging)
	if err == ErrNoStaging {
		return m.Stats, p.emptyPair()
	}
	return m.Stats, err == nil && m.PublicIndex == "" &&
		platform.PrivateDigestMatches(ConfigPath(p.ConfigDir), m.ConfigSHA256, 4<<20)
}

func SnapshotRecord(path string) (Manifest, error) {
	return readManifest(path, true)
}

// SaveAppliedRecord keeps only metadata for a managed snapshot, never the draft or secrets.
func SaveAppliedRecord(dir, cfg, record string) error {
	m, err := Applied(dir)
	if err == ErrNoStaging {
		return nil
	}
	if err != nil || !platform.PrivateDigestMatches(cfg, m.ConfigSHA256, 4<<20) {
		return ErrStale
	}
	return writeManifest(record, m)
}

// ForgetApplied invalidates the previous identity after restoring a
// snapshot with no generation companion. Never follow an unexpected link.
func ForgetApplied(dir string) error {
	path := platform.JoinPath(dir, appliedName)
	exists, err := platform.RegularFileExists(path)
	if err != nil || !exists {
		return err
	}
	if err := os.Remove(path); err != nil {
		return err
	}
	return platform.SyncDirectory(dir)
}

// RestoreAppliedRecord accepts only the canonical companion of a healthy restore.
func RestoreAppliedRecord(dir, cfg, record string) error {
	return ReconcileApplied(dir, cfg, record, nil)
}

// ReconcileApplied verifies the original snapshot and the actual restored
// YAML before allowing a fresh revision of the same saved intent.
func ReconcileApplied(dir, cfg, record string, revision func(Manifest) (string, string, bool)) error {
	m, err := SnapshotRecord(record)
	if err != nil {
		return err
	}
	raw, err := platform.ReadRegularFile(cfg, 4<<20)
	if err != nil || sha256Hex(raw) != m.ConfigSHA256 {
		return ErrStale
	}
	if revision != nil {
		sum, binding, ok := revision(m)
		if !ok {
			return ErrStale
		}
		m.IntentSHA256, m.EditBinding = sum, binding
	}
	return writeManifest(platform.JoinPath(dir, appliedName), m)
}

// GroupNames is the read-only set of proxy-group names of the applied
// (live) generation and the active (staged) one, from their manifests'
// structural stats (B1: task_start_probe groups validation). ok=false
// when neither manifest exists. An unreadable or foreign registration
// provides no trusted names and must not enable the unrestricted fallback.
func GroupNames(dir string) (map[string]bool, bool) {
	out, ok := map[string]bool{}, false
	for _, f := range []func(string) (Manifest, error){Applied, Active} {
		if m, err := f(dir); err == nil {
			ok = true
			for g := range m.Stats.Groups {
				out[g] = true
			}
		} else if err != ErrNoStaging {
			return nil, true
		}
	}
	return out, ok
}

// applyCandidate reads a fresh copy for report, admission and locked apply.
// Unknown severities block like fail without escaping the report enum. Keep
// Active itself lossless for diagnostics, recovery and maintenance.
func applyCandidate(dir string) (Manifest, error) {
	m, err := Active(dir)
	stale := Finding{"stale_generation", sevFail, "generation"}
	if err == nil && m.Findings == nil {
		// Stage always emits an array, including when there are no findings.
		m.Findings = []Finding{stale}
	}
	for i, f := range m.Findings {
		switch f.Severity {
		case sevInfo, sevWarn, sevFail:
		default:
			m.Findings[i] = stale
		}
	}
	return m, err
}

// CheckGeneration is the apply entry check (read-only): the active
// generation must exist and carry want.
func CheckGeneration(dir, want string) error {
	m, err := applyCandidate(dir)
	if err != nil {
		return err
	}
	if m.GenerationID != want || hasFail(m.Findings) {
		return ErrStale
	}
	return nil
}

// Staged is the verified active generation handed to Promote.
type Staged struct {
	Manifest Manifest
	Config   string // absolute staged config path
}

// MatchesInputs compares the two saved inputs. Callers separately
// verify the mode, generation and published configuration where required.
func (m *Manifest) MatchesInputs(md *Mode) bool {
	return m.IntentSHA256 == md.IntentSHA256 && m.SecretsSHA256 == md.SecretsSHA256
}

// VerifyStaged is the locked re-check before any side effect: the active
// generation exists, matches the requested generation, its config digest is
// intact and the current intent/secrets digests are the ones it was
// compiled from. Any mismatch is ErrStale.
func VerifyStaged(dir, want string, md Mode) (Staged, error) {
	m, err := applyCandidate(dir)
	if err != nil {
		return Staged{}, err
	}
	cfg := filepath.Join(PendingDir(dir), "generations", m.GenerationID, ConfigName)
	b, err := platform.ReadRegularFile(cfg, 4<<20)
	switch {
	case err != nil:
		return Staged{}, ErrNoStaging
	case m.GenerationID != want, hasFail(m.Findings),
		!md.V4(), !m.MatchesInputs(&md),
		sha256Hex(b) != m.ConfigSHA256:
		return Staged{}, ErrStale
	}
	return Staged{Manifest: m, Config: cfg}, nil
}

// Promote installs the staged config at target (atomic, 0600).
func Promote(s Staged, target string) error {
	b, err := platform.ReadRegularFile(s.Config, 4<<20)
	if err != nil || sha256Hex(b) != s.Manifest.ConfigSHA256 {
		return ErrStale
	}
	if err := platform.EnsurePrivateDir(filepath.Dir(target)); err != nil {
		return err
	}
	return platform.WritePrivateIfChanged(target, b)
}

// ErrAppliedCleanup means the record is durable. Retiring the staged copy
// failed, so repeating the apply just to clean up would be misleading.
var ErrAppliedCleanup = errors.New("applied, staging cleanup incomplete")

// MarkApplied records the generation as applied and retires its staging.
func MarkApplied(dir string, s Staged) error {
	if err := writeManifest(platform.JoinPath(dir, appliedName), s.Manifest); err != nil {
		return err
	}
	if !Discard(dir, &s.Manifest) {
		return ErrAppliedCleanup
	}
	return nil
}

// Discard invalidates only the exact staging slot. A public switch stages
// separately, so a different active generation must remain available.
func Discard(dir string, m *Manifest) bool {
	cur, err := Active(dir)
	if err != nil {
		return err == ErrNoStaging
	}
	if cur.GenerationID != m.GenerationID {
		return true
	}
	dir = PendingDir(dir)
	name := platform.JoinPath(dir, activeName)
	data, err := json.Marshal(m)
	if err != nil || !platform.MatchesPrivateFile(name, append(data, '\n')) || platform.RemoveRegularFile(name) != nil {
		return false
	}
	return retireConfig(dir, &cur)
}

// Never recursively remove a published directory. A replacement or extra
// file stays on disk and a committed apply reports incomplete cleanup.
func retireConfig(dir string, m *Manifest) bool {
	gens := platform.JoinPath(dir, "generations")
	prior := platform.JoinPath(gens, m.GenerationID)
	for _, path := range []string{dir, gens, prior} {
		if st, err := os.Lstat(path); err != nil || !platform.PrivateCacheDirectory(st) {
			return false
		}
	}
	cfg := platform.JoinPath(prior, ConfigName)
	return platform.PrivateDigestMatches(cfg, m.ConfigSHA256, 4<<20) &&
		os.Remove(cfg) == nil && os.Remove(prior) == nil
}

// TaskGeneration reads generation_id from a task record (read-only), so
// render_report can bind a task_id without importing the task package.
func TaskGeneration(runDir, taskID string) (string, bool) {
	if !reTaskID.MatchString(taskID) {
		return "", false
	}
	b, err := platform.ReadRegularFile(filepath.Join(runDir, "tasks", taskID+".json"), 64<<10)
	if err != nil {
		return "", false
	}
	var rec struct {
		GenerationID string `json:"generation_id"`
	}
	if json.Unmarshal(b, &rec) != nil {
		return "", false
	}
	return rec.GenerationID, true
}

// UCIIPv6 is the A10 derivation of ipv6_enable / ipv6_dns.
func UCIIPv6(md Mode) string {
	if md.V4() && asMap(md.Intent.Doc["general"])["ipv6"] == false {
		return "0"
	}
	return "1"
}
