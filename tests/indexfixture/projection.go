// SPDX-License-Identifier: GPL-3.0-or-later
package indexfixture

import (
	"fmt"
	"strings"
	"testing"
)

// WithIP adds no-resolve evidence, keeping domain masks unchanged.
func WithIP(t *testing.T, raw []byte, ip string) []byte {
	t.Helper()
	var n int
	if _, err := fmt.Sscanf(string(raw[:8]), "%x", &n); err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(string(raw[8:8+n]), "\n")
	for _, id := range []string{"cn_ip", "telegram_ip"} {
		row := "I\t" + id + "\tgeo/geoip/" + strings.TrimSuffix(id, "_ip") + ".mrs\t" + digest(ip+id) + "\tIP_SCOPE"
		for i := 1; i < len(lines); i++ {
			if strings.HasPrefix(lines[i], "P\t") || strings.Split(lines[i], "\t")[1] > id {
				lines = append(lines[:i], append([]string{row}, lines[i:]...)...)
				break
			}
		}
	}
	// Distinct synthetic lock identity when only the IP bytes changed.
	lines[0] = strings.Replace(lines[0], strings.Split(lines[0], "\t")[1], digest(ip+lines[0]), 1)
	body := strings.Join(lines, "\n")
	return append([]byte(fmt.Sprintf("%08x%s", len(body), body)), raw[8+n:]...)
}
