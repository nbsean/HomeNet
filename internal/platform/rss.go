package platform

import (
	"bytes"
	"os"
	"strconv"
	"strings"
)

// PairedRSSKiB samples two resident sets in the same interval. This is
// neither a sum of independent high-water marks nor a measure of unique
// pages. A short-lived child or unavailable procfs may yield no sample.
func PairedRSSKiB(pid int) int {
	rss := func(path string) int {
		b, err := os.ReadFile(path)
		if err != nil {
			return 0
		}
		_, rest, _ := bytes.Cut(b, []byte(" "))
		field, _, _ := bytes.Cut(rest, []byte(" "))
		n, err := strconv.Atoi(string(field))
		if err != nil || n <= 0 {
			return 0
		}
		return n * (os.Getpagesize() / 1024)
	}
	child := rss("/proc/" + strconv.Itoa(pid) + "/statm")
	parent := rss("/proc/self/statm")
	if child <= 0 || parent <= 0 {
		return -1
	}
	return child + parent
}

// PeakRSSKiB is this process image's peak resident set size (VmHWM from
// /proc/self/status, -1 if unavailable): the blueprint §1.3 memory evidence.
// VmHWM belongs to the current mm, unlike getrusage ru_maxrss which is
// preserved across fork+execve and would include the parent's peak.
func PeakRSSKiB() int64 {
	b, err := os.ReadFile("/proc/self/status")
	if err != nil {
		return -1
	}
	for _, ln := range strings.Split(string(b), "\n") {
		if rest, ok := strings.CutPrefix(ln, "VmHWM:"); ok {
			f := strings.Fields(rest)
			if len(f) > 0 {
				if n, err := strconv.ParseInt(f[0], 10, 64); err == nil {
					return n
				}
			}
		}
	}
	return -1
}
