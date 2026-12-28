// SPDX-License-Identifier: GPL-3.0-or-later
//go:build linux

package surface

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/nbsean/HomeNet/internal/platform"
)

func stampedFixture(t *testing.T) (*ruleKeeper, ruleBatch, []string) {
	t.Helper()
	k, b, _ := ruleFixture(t)
	if err := os.Chmod(k.state, 0700); err != nil {
		t.Fatal(err)
	}
	raw := loadRuleTicket(k, b.ID, false)
	dir, _ := os.Stat(k.tree(b.ID))
	var sums []string
	for _, s := range []string{"first", "second"} {
		sum := platform.SHA256Hex([]byte(s))
		sums = append(sums, sum)
		name := filepath.Join(k.tree(b.ID), cutName(sum))
		if os.WriteFile(name, []byte(s), 0600) != nil {
			t.Fatal("text")
		}
		fi, _ := os.Lstat(name)
		path := k.owner(b.ID) + "." + sum
		if os.WriteFile(path, nil, 0600) != nil {
			t.Fatal("new stamp")
		}
		info, _ := os.Lstat(path)
		if os.WriteFile(path, []byte(platform.CutStamp(ruleKey(raw), b.ID, sum, dir, raw.file, info, fi)), 0600) != nil {
			t.Fatal("stamp")
		}
	}
	return k, b, sums
}

func TestRetirementWithCuts(t *testing.T) {
	for _, stop := range []int{0, 1, 2, 3, 4} {
		t.Run(fmt.Sprint(stop), func(t *testing.T) {
			k, b, _ := stampedFixture(t)
			fired := false
			k.afterRemove = func(i int) bool { fired = i == len(b.Files)-1+stop; return fired }
			if retireRuleTree(k, b.ID, false) || !fired {
				t.Fatal("missed interruption")
			}
			k.afterRemove = nil
			r := new(ruleResult)
			if k.resume(map[string]bool{b.ID: true}, r) != "E_RECOVERY" {
				t.Fatal("new pin")
			}
			if code := k.resume(map[string]bool{}, r); code != "" || r.Retired != 1 || !ruleAbsent(k.tree(b.ID)) {
				t.Fatal("restart", code)
			}
			if names, _ := os.ReadDir(k.state); len(names) != 0 {
				t.Fatal("leftover", names)
			}
		})
	}
}

func TestRetirementRefusesUnknown(t *testing.T) {
	for _, kind := range []string{"missing", "manual", "hardlink", "symlink", "identical", "replaced-stamp", "replaced-raw", "swapped", "orphan", "cross", "missing-cut", "interrupted-swap"} {
		t.Run(kind, func(t *testing.T) {
			k, b, sums := stampedFixture(t)
			name := filepath.Join(k.tree(b.ID), cutName(sums[0]))
			stamp := k.owner(b.ID) + "." + sums[0]
			must := func(err error) {
				if err != nil {
					t.Fatal(err)
				}
			}
			replacement := func(name string) {
				raw, err := os.ReadFile(name)
				must(err)
				temp := filepath.Join(k.parent, "other")
				must(os.WriteFile(temp, raw, 0600))
				must(os.Rename(temp, name))
			}
			switch kind {
			case "missing":
				must(os.Remove(stamp))
			case "missing-cut":
				must(os.Remove(name))
			case "manual":
				must(os.WriteFile(filepath.Join(k.tree(b.ID), "private"), []byte("keep"), 0600))
			case "hardlink":
				must(os.Link(name, filepath.Join(k.parent, "foreign")))
			case "symlink":
				must(os.Rename(name, name+".real"))
				must(os.Symlink(name+".real", name))
			case "identical":
				replacement(name)
			case "replaced-stamp":
				replacement(stamp)
			case "replaced-raw":
				replacement(filepath.Join(k.tree(b.ID), b.Files[0].Name))
			case "swapped":
				raw, err := os.ReadFile(k.owner(b.ID) + "." + sums[1])
				must(err)
				must(os.WriteFile(stamp, raw, 0600))
			case "orphan":
				must(os.WriteFile(k.owner(b.ID)+"."+fmt.Sprintf("%064x", 13), []byte("foreign"), 0600))
			case "cross", "interrupted-swap":
				k.afterRemove = func(i int) bool { return i == 0 }
				if retireRuleTree(k, b.ID, false) {
					t.Fatal("stop")
				}
				k.afterRemove = nil
				if kind == "cross" {
					must(os.Rename(stamp, stamp+".dropping"))
					if _, code := retirement(k, true); code != "E_RECOVERY" {
						t.Fatal(code)
					}
				} else {
					replacement(name)
				}
			}
			before, _ := os.ReadDir(k.tree(b.ID))
			if kind == "cross" || kind == "interrupted-swap" {
				if k.resume(map[string]bool{}, new(ruleResult)) != "E_RECOVERY" {
					t.Fatal("resumed")
				}
			} else if retireRuleTree(k, b.ID, false) {
				t.Fatal("removed")
			}
			after, _ := os.ReadDir(k.tree(b.ID))
			if len(before) != len(after) {
				t.Fatal("partial removal")
			}
		})
	}
}

func TestRetirementAfterBothRotated(t *testing.T) {
	k, b, sums := stampedFixture(t)
	for _, s := range sums {
		if os.Remove(filepath.Join(k.tree(b.ID), cutName(s))) != nil || os.Remove(k.owner(b.ID)+"."+s) != nil {
			t.Fatal("prior rotation")
		}
	}
	if !retireRuleTree(k, b.ID, false) {
		t.Fatal("all original input revisions intact")
	}
}

func TestBytePressureExistingTarget(t *testing.T) {
	k, b, _ := ruleFixture(t)
	root, etc := t.TempDir(), t.TempDir()
	t.Setenv("HOMENET_ETC", etc)
	providers := filepath.Join(root, "rule_provider")
	owners := filepath.Join(etc, "public-rule-tickets")
	if os.Rename(k.parent, providers) != nil || os.Rename(k.state, owners) != nil || os.Chmod(owners, 0700) != nil {
		t.Fatal("move fixture")
	}
	k.parent, k.state = providers, owners
	data := bytes.Repeat([]byte{'a'}, 2<<20)
	hash := platform.SHA256Hex(data)
	victim := ruleBatch{ID: fmt.Sprintf("%064x", 2), Bytes: int64(len(data)), Files: []rulePart{{"test-" + hash + ".mrs", hash, int64(len(data))}}}
	if k.stage(victim, bytes.NewReader(data)) != "STAGED" {
		t.Fatal("victim")
	}
	other := k.tree(fmt.Sprintf("%064x", 3))
	if os.Mkdir(other, 0700) != nil {
		t.Fatal("foreign")
	}
	f, err := os.Create(filepath.Join(other, "unknown"))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if f.Truncate((62<<20)-b.Bytes-victim.Bytes) != nil {
		t.Fatal("size")
	}
	text := bytes.Repeat([]byte("ads.example\n"), (3<<20)/12)
	if len(text) != 3<<20 {
		t.Fatal("test size")
	}
	sum := platform.SHA256Hex(text)
	tmp := t.TempDir()
	rel := filepath.Join("rule_provider", "hn5-"+b.ID, cutName(sum))
	path := filepath.Join(tmp, rel)
	if os.MkdirAll(filepath.Dir(path), 0700) != nil || os.WriteFile(path, text, 0600) != nil {
		t.Fatal("scratch")
	}
	if platform.InstallDerived(root, tmp, rel, sum, 8) || !ruleAbsent(filepath.Join(root, rel)) {
		t.Fatal("over budget")
	}
	req := ruleBatch{ID: b.ID, Bytes: 3 << 20}
	if code := k.planSpace(req, map[string]bool{victim.ID: true}, new(ruleResult), false); code != "E_PINNED" {
		t.Fatal(code)
	}
	r := new(ruleResult)
	if code := k.planSpace(req, map[string]bool{}, r, false); code != "" || r.Retired != 1 || r.Bytes != 62<<20 || !ruleAbsent(k.tree(victim.ID)) || ruleAbsent(f.Name()) || ruleAbsent(k.tree(b.ID)) {
		t.Fatal(code, r)
	}
	pending := k.owner(b.ID) + "." + hash + ".dropping"
	if os.WriteFile(pending, []byte("unresolved"), 0600) != nil || platform.InstallDerived(root, tmp, rel, sum, 8) || !ruleAbsent(filepath.Join(root, rel)) {
		t.Fatal("interleaved cut")
	}
	if os.Remove(pending) != nil {
		t.Fatal("restore")
	}
	if !platform.InstallDerived(root, tmp, rel, sum, 8) || k.reuse(b) != "REUSED" || !matchesRuleTicket(k, loadRuleTicket(k, b.ID, false), false) {
		t.Fatal("3 MiB retry")
	}
}

func TestProjectionTicketRevalidated(t *testing.T) {
	k, b, _ := stampedFixture(t)
	path := k.owner(b.ID)
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	key := string(raw[:64])
	if k.projectionOwner(b.ID) != key {
		t.Fatal("two stamped cuts")
	}
	// An intact digest prefix does not make noncanonical JSON a valid roster.
	body := append([]byte(" "), raw[64:]...)
	if os.WriteFile(path, append([]byte(platform.SHA256Hex(body)), body...), 0600) != nil ||
		k.projectionOwner(b.ID) != "" {
		t.Fatal("noncanonical ticket")
	}
	if os.WriteFile(path, raw, 0600) != nil || k.projectionOwner(b.ID) != key {
		t.Fatal("retry")
	}
}

func TestRecoveryOwnerMissingCandidate(t *testing.T) {
	k, b, cuts := stampedFixture(t)
	key := k.projectionOwner(b.ID)
	failed := fmt.Sprintf("%064x", 2)
	orphan := k.owner(failed)
	if key == "" || os.WriteFile(orphan, []byte("untouched candidate"), 0600) != nil {
		t.Fatal("fixture")
	}
	if k.projectionOwner(b.ID) != "" || k.checkOwner(b.ID, fmt.Sprintf("%064x", 3)) != "" || k.checkOwner(b.ID, failed) != key {
		t.Fatal("missing tree exemption escaped pending target")
	}
	if _, code := retirement(k, false); code != "E_OWNERSHIP" {
		t.Fatal("maintenance must stop", code)
	}
	if err := os.Rename(orphan, orphan+".retiring"); err != nil || k.checkOwner(b.ID, failed) != "" {
		t.Fatal("unresolved journal")
	}
	if err := os.Rename(orphan+".retiring", orphan); err != nil {
		t.Fatal(err)
	}
	if os.Remove(k.owner(b.ID)+"."+cuts[0]) != nil || k.checkOwner(b.ID, failed) != "" {
		t.Fatal("incomplete target")
	}
	if got, err := os.ReadFile(orphan); err != nil || string(got) != "untouched candidate" {
		t.Fatal("candidate changed")
	}
}
