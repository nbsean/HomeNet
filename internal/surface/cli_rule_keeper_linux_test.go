// SPDX-License-Identifier: GPL-3.0-or-later
//go:build linux

package surface

import (
	"bytes"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"testing"

	"github.com/nbsean/HomeNet/internal/platform"
)

func ruleFixture(t *testing.T) (*ruleKeeper, ruleBatch, []byte) {
	t.Helper()
	k := &ruleKeeper{parent: t.TempDir(), state: t.TempDir()}
	fi, _ := os.Stat(k.parent)
	k.parentID = ruleIdentity(fi)
	var buf bytes.Buffer
	b := ruleBatch{ID: fmt.Sprintf("%064x", 1)}
	for _, id := range ruleSources() {
		sum := platform.SHA256Hex([]byte(id))
		b.Files = append(b.Files, rulePart{id + "-" + sum + ".mrs", sum, int64(len(id))})
		b.Bytes += int64(len(id))
		buf.WriteString(id)
	}
	if code := k.stage(b, bytes.NewReader(buf.Bytes())); code != "STAGED" {
		t.Fatal(code)
	}
	return k, b, buf.Bytes()
}

func TestRetirementRestart(t *testing.T) {
	for _, failure := range []string{"first", "last", "replacement", "unaccounted", "journal", "missing"} {
		t.Run(failure, func(t *testing.T) {
			k, b, _ := ruleFixture(t)
			k.afterRemove = func(i int) bool { return i == 0 && failure != "last" || i == len(b.Files)-1 }
			if retireRuleTree(k, b.ID, false) {
				t.Fatal("interruption ignored")
			}
			k.afterRemove = nil
			r := new(ruleResult)
			if code := k.resume(map[string]bool{b.ID: true}, r); code != "E_RECOVERY" {
				t.Fatal("re-pinned generation removed")
			}
			path := filepath.Join(k.tree(b.ID), b.Files[4].Name)
			switch failure {
			case "replacement":
				old, err := os.ReadFile(path)
				if err != nil || os.Remove(path) != nil || os.WriteFile(path, old, 0600) != nil {
					t.Fatal("replace")
				}
			case "missing":
				if os.Remove(path) != nil {
					t.Fatal("missing")
				}
			case "unaccounted":
				if os.WriteFile(filepath.Join(k.tree(b.ID), "manual"), []byte("private"), 0600) != nil {
					t.Fatal("manual")
				}
			case "journal":
				if os.WriteFile(k.owner(b.ID)+".retiring", []byte("{}"), 0600) != nil {
					t.Fatal("journal")
				}
			}
			code := k.resume(map[string]bool{}, r)
			if failure == "first" || failure == "last" {
				if code != "" || r.Retired != 1 || !ruleAbsent(k.tree(b.ID)) || !ruleAbsent(k.owner(b.ID)+".retiring") {
					t.Fatal("failed to resume", code)
				}
			} else if code != "E_RECOVERY" || ruleAbsent(k.tree(b.ID)) {
				t.Fatal("changed journal or tree", code)
			}
		})
	}
}

func TestBytePressure(t *testing.T) {
	k, b, _ := ruleFixture(t)
	next := ruleBatch{ID: fmt.Sprintf("%064x", 2), Bytes: 8 << 20}
	other := filepath.Join(k.parent, "hn5-manual")
	if os.Mkdir(other, 0700) != nil {
		t.Fatal("mkdir")
	}
	f, err := os.Create(filepath.Join(other, "foreign"))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	n := int64(64<<20) - b.Bytes - next.Bytes
	for _, v := range []struct {
		extra int64
		pins  map[string]bool
		want  string
	}{
		{0, nil, ""}, {1, nil, "E_NEED_ROOM"}, {1, map[string]bool{b.ID: true}, "E_PINNED"},
		{b.Bytes + 1, map[string]bool{}, "E_PINNED"}, {1, map[string]bool{}, ""},
	} {
		if f.Truncate(n+v.extra) != nil {
			t.Fatal("fixture size")
		}
		r := new(ruleResult)
		if code := k.plan(next, v.pins, r); code != v.want {
			t.Fatal(code, v.want)
		}
		if (v.extra == 0 || v.want != "") && ruleAbsent(k.tree(b.ID)) {
			t.Fatal("premature removal")
		}
	}
	if !ruleAbsent(k.tree(b.ID)) || ruleAbsent(f.Name()) {
		t.Fatal("wrong victim")
	}
}

func TestUnknownNeverAdopted(t *testing.T) {
	k, b, _ := ruleFixture(t)
	if os.Remove(k.owner(b.ID)) != nil || k.reuse(b) != "REUSED" || !ruleAbsent(k.owner(b.ID)) || retireRuleTree(k, b.ID, false) {
		t.Fatal("adopted foreign tree")
	}
}

func TestSplitDevices(t *testing.T) {
	fs := platform.FsSpace{AvailableBytes: 100 << 20, BlockSize: 4096}
	meta := platform.FsSpace{AvailableBytes: 10 << 20, BlockSize: 4096}
	r := new(ruleResult)
	if !ruleFits(fs, meta, false, 6<<20, 21, 8, r) || ruleFits(fs, meta, true, 6<<20, 21, 8, r) {
		t.Fatal("shared accounting")
	}
	meta.AvailableBytes = 8<<20 + 32<<10 + 10*4096
	if !ruleFits(fs, meta, false, 6<<20, 21, 8, r) {
		t.Fatal("ticket exact fit")
	}
	meta.AvailableBytes--
	if ruleFits(fs, meta, false, 6<<20, 21, 8, r) {
		t.Fatal("short ticket")
	}
	fs.AvailableBytes = 8<<20 + uint64(r.Reserved)
	if !ruleFits(fs, fs, true, 6<<20, 21, 8, r) {
		t.Fatal("exact fit")
	}
	fs.AvailableBytes--
	if ruleFits(fs, fs, true, 6<<20, 21, 8, r) {
		t.Fatal("short volume")
	}
}

func TestHistoricalRoster(t *testing.T) {
	k, b, _ := ruleFixture(t)
	// Simulate the creator linked against a shorter historical catalog.
	if os.Remove(k.owner(b.ID)) != nil || os.Remove(filepath.Join(k.tree(b.ID), b.Files[0].Name)) != nil {
		t.Fatal("fixture")
	}
	b.Bytes -= b.Files[0].Size
	b.Files = b.Files[1:]
	made := map[string]os.FileInfo{}
	for _, f := range b.Files {
		made[f.Name], _ = os.Stat(filepath.Join(k.tree(b.ID), f.Name))
	}
	if !recordRuleTicket(k, b, made) || !retireRuleTree(k, b.ID, false) {
		t.Fatal("retained roster not used")
	}
}

func TestFourLargeGenerations(t *testing.T) {
	k, b, _ := ruleFixture(t)
	// An unreferenced ownership ticket alone must not retain an obsolete set.
	// Three of the four 13 MiB directories are still required.
	pins := map[string]bool{b.ID: true}
	buf := bytes.Repeat([]byte("x"), 1<<20)
	sum := platform.SHA256Hex(buf)
	next := ruleBatch{Bytes: 13 << 20}
	var inputs []io.Reader
	for i := 0; i < 13; i++ {
		next.Files = append(next.Files, rulePart{fmt.Sprintf("sample_%02d-%s.mrs", i, sum), sum, 1 << 20})
		inputs = append(inputs, bytes.NewReader(buf))
	}
	next.ID = fmt.Sprintf("%064x", 2)
	if k.stage(next, io.MultiReader(inputs...)) != "STAGED" {
		t.Fatal("populate")
	}
	for i := 3; i <= 5; i++ {
		id := fmt.Sprintf("%064x", i)
		pins[id] = true
		path := k.tree(id)
		if os.Mkdir(path, 0700) != nil {
			t.Fatal("mkdir")
		}
		f, err := os.Create(filepath.Join(path, "archive"))
		if err != nil || f.Truncate(13<<20) != nil || f.Close() != nil {
			t.Fatal("fixture")
		}
	}
	old := next.ID
	next.ID = fmt.Sprintf("%064x", 6)
	pins[old] = true
	if k.plan(next, pins, new(ruleResult)) != "E_PINNED" {
		t.Fatal("must retain referenced history")
	}
	delete(pins, old)
	r := new(ruleResult)
	if k.plan(next, pins, r) != "" || r.Retired != 1 || !ruleAbsent(k.tree(old)) {
		t.Fatal("pressure", r)
	}
	for id := range pins {
		if ruleAbsent(k.tree(id)) {
			t.Fatal("lost reference")
		}
	}
}

// A second pathname with the right bytes does not acquire ownership.
// Test before planning, between selection and rename, and after a crash.
func TestRuleRetirementTicketIdentity(t *testing.T) {
	for _, phase := range []string{"scan", "selected", "resume"} {
		t.Run(phase, func(t *testing.T) {
			k, b, _ := ruleFixture(t)
			key := k.owner(b.ID)
			selected := loadRuleTicket(k, b.ID, false)
			if phase == "resume" {
				k.afterRemove = func(int) bool { return true }
				if retireRuleTree(k, b.ID, false) {
					t.Fatal("did not interrupt")
				}
				k.afterRemove = nil
				key += ".retiring"
			}
			data, err := os.ReadFile(key)
			if err != nil || os.WriteFile(key+".new", data, 0600) != nil || os.Rename(key+".new", key) != nil {
				t.Fatal("fixture")
			}
			if phase == "selected" && retireSelected(k, selected, false) {
				t.Fatal("borrowed ticket")
			}
			if retireRuleTree(k, b.ID, phase == "resume") || ruleAbsent(key) || ruleAbsent(filepath.Join(k.tree(b.ID), b.Files[1].Name)) {
				t.Fatal("removed replaced ticket or payload")
			}
		})
	}
}

func TestRuleRetentionChangesDuringUnlink(t *testing.T) {
	k, b, _ := ruleFixture(t)
	current := true
	k.valid = func() bool { return current }
	k.afterRemove = func(int) bool { current = false; return false }
	if retireRuleTree(k, b.ID, false) || ruleAbsent(filepath.Join(k.tree(b.ID), b.Files[1].Name)) || ruleAbsent(k.owner(b.ID)+".retiring") {
		t.Fatal("continued after change")
	}
	k.afterRemove = nil
	current = true
	if k.resume(map[string]bool{b.ID: true}, new(ruleResult)) != "E_RECOVERY" || k.resume(map[string]bool{}, new(ruleResult)) != "" || !ruleAbsent(k.tree(b.ID)) {
		t.Fatal("resume must recheck pins")
	}
}
