// SPDX-License-Identifier: GPL-3.0-or-later

package apk

import (
	"bufio"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
)

type Driver struct{}

func (Driver) Format() string { return "apk" }
func (Driver) Suffix() string { return ".apk" }
func db(root string) string   { return filepath.Join(root, "/lib/apk/db/installed") }
func (Driver) Present(root string) bool {
	s, e := os.Lstat(db(root))
	return e == nil && s.Mode().IsRegular()
}

var native = sync.OnceValue(func() *regexp.Regexp { return regexp.MustCompile(`^[0-9]+(\.[0-9]+){1,3}(_rc[1-9][0-9]*)?-r[0-9]+$`) })

// Diagnostic snapshots read the installed database once, without spawning
// one package manager per dependency. Mutating actions always query apk.
func (Driver) Metadata(root string, names []string) (map[string]string, bool) {
	f, e := os.Open(db(root))
	if e != nil {
		return nil, false
	}
	defer f.Close()
	s := bufio.NewScanner(f)
	result := make(map[string]string)
	var key, val string
	flush := func() bool {
		if key == "" {
			return true
		}
		if _, dup := result[key]; dup || val == "" || key == "homenet" && !native().MatchString(val) {
			return false
		}
		result[key] = val
		key = ""
		val = ""
		return true
	}
	for s.Scan() {
		b := s.Bytes()
		if len(b) == 0 {
			if !flush() {
				return nil, false
			}
			continue
		}
		if len(b) < 2 || b[1] != ':' {
			continue
		}
		if b[0] == 'P' {
			if !flush() {
				return nil, false
			}
			for _, n := range names {
				if string(b[2:]) == n {
					key = n
					break
				}
			}
		} else if key != "" {
			switch b[0] {
			case 'V':
				if val != "" {
					return nil, false
				}
				val = string(b[2:])
			case 'f':
				// OpenWrt APK v3 records f:S on healthy packages as well.
				// Do not mask additional broken-file or broken-script flags.
				if string(b) != "f:S" {
					return nil, false
				}
			}
		}
	}
	return result, s.Err() == nil && flush()
}

func (Driver) Installed(name string, q func(string, ...string) (string, bool)) (string, string, bool) {
	raw, ok := q("apk", "--no-network", "--repositories-file", "/dev/null", "query", "--installed", "--format", "json", "--fields", "name,version,arch,status", name)
	var records []struct {
		Name, Version, Arch string
		Status              []string
	}
	if !ok || len(raw) > 8192 || json.Unmarshal([]byte(raw), &records) != nil || records == nil {
		return "", "", false
	}
	if len(records) == 0 {
		return "", "", true
	}
	r := records[0]
	if len(records) != 1 || r.Name != name || len(r.Status) != 1 || r.Status[0] != "installed" || r.Arch == "" || r.Version == "" {
		return "", "", false
	}
	return r.Version, r.Arch, true
}
func (Driver) Match(v, release, rev, arch, file string) bool {
	return v == strings.Replace(release, "-rc.", "_rc", 1)+"-r"+rev && file == "homenet-access-"+v+"-"+arch+".apk"
}
func opts(keys string) []string {
	return []string{"--no-network", "--repositories-file", "/dev/null", "--keys-dir", keys}
}

// apk trusts every key in --keys-dir. Do not let a leftover test key
// authorize a package downloaded by the Access installer.
func releaseKeys(keys string) bool {
	st, e := os.Lstat(keys)
	if e != nil || !st.IsDir() || st.Mode().Perm()&0022 != 0 {
		return false
	}
	entries, e := os.ReadDir(keys)
	if e != nil || len(entries) != 1 || entries[0].Name() != "homenet.pub" {
		return false
	}
	path := filepath.Join(keys, "homenet.pub")
	st, e = os.Lstat(path)
	if e != nil || !st.Mode().IsRegular() || st.Mode().Perm()&0022 != 0 || st.Size() > 4096 {
		return false
	}
	key, e := os.ReadFile(path)
	sum := sha256.Sum256(key)
	return e == nil && hex.EncodeToString(sum[:]) == "2b9d3ca5296e156fd4d6e2fd977ffc379792f44b249d469995dc0a9ea8c836b3"
}

func (Driver) Preflight(p, keys string, q func(string, ...string) (string, bool)) bool {
	if !releaseKeys(keys) {
		return false
	}
	if _, ok := q("apk", append(opts(keys), "verify", p)...); !ok {
		return false
	}
	_, ok := q("apk", append(opts(keys), "add", "--simulate", p)...)
	return ok
}
func (Driver) Command(p, keys string) (string, []string) { return "apk", append(opts(keys), "add", p) }
