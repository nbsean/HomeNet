// SPDX-License-Identifier: GPL-3.0-or-later
package redact

import (
	"strings"
	"testing"
)

func TestNaiveRedaction(t *testing.T) {
	for _, s := range []string{"naive+https" + "://sentinel", "naive" + "://sentinel", "username: \"test sentinel\"", "password: \"s sentinel\"", "ca_pem: sentinel"} {
		if strings.Contains(Redact(s), "sentinel") {
			t.Error("credential leaked")
		}
	}
	var out strings.Builder
	w := NewWriter(&out)
	w.Write([]byte("-----BEGIN CERTIFICATE-----\nsentinel\n-----END CERTIFICATE-----\n"))
	if strings.Contains(out.String(), "sentinel") {
		t.Error("PEM leak")
	}
}
