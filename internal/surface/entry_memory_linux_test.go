// SPDX-License-Identifier: GPL-3.0-or-later
package surface

import (
	"os"
	"runtime"
	"runtime/debug"
	"testing"
)

func TestSmallHost(t *testing.T) {
	for _, tc := range []struct {
		kib    int64
		v2, v1 string
		small  bool
	}{
		{377932, "max", "", true},
		{512 << 10, "", "", true},
		{513 << 10, "", "", false},
		{1 << 24, "268435456\n", "", true},
		{1 << 24, "", "536870912", true},
		{0, "", "536870913", false},
		{0, "max", "", false},
		{0, "-1", "", false},
		{0, "", "", false},
	} {
		read := func(path string) ([]byte, error) {
			value := tc.v2
			if path == "/sys/fs/cgroup/memory/memory.limit_in_bytes" {
				value = tc.v1
			}
			if value == "" {
				return nil, os.ErrNotExist
			}
			return []byte(value), nil
		}
		if smallHost(tc.kib, read) != tc.small {
			t.Fatal(tc)
		}
	}
}

func TestProcessMemoryRespectsExplicitLimits(t *testing.T) {
	t.Setenv("GOGC", "90")
	t.Setenv("GOMAXPROCS", "2")
	t.Setenv("GOMEMLIMIT", "16MiB")
	defer runtime.GOMAXPROCS(runtime.GOMAXPROCS(2))
	defer debug.SetGCPercent(debug.SetGCPercent(90))
	defer debug.SetMemoryLimit(debug.SetMemoryLimit(16 << 20))
	processMemory(64 << 20)
	if runtime.GOMAXPROCS(0) != 2 || debug.SetGCPercent(90) != 90 || debug.SetMemoryLimit(-1) != 16<<20 {
		t.Fatal("explicit limits lost")
	}
	debug.SetMemoryLimit(64 << 20)
	processMemory(24 << 20)
	if debug.SetMemoryLimit(-1) != 24<<20 {
		t.Fatal("rpcd limit raised")
	}
}
