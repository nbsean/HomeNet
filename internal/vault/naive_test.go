// SPDX-License-Identifier: GPL-3.0-or-later
package vault

import (
	"crypto/ed25519"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/json"
	"encoding/pem"
	"maps"
	"math/big"
	"strings"
	"testing"
	"time"
)

func TestNaiveVault(t *testing.T) {
	pub, key, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	certificate := func(ca bool) string {
		c := &x509.Certificate{SerialNumber: big.NewInt(3), Subject: pkix.Name{CommonName: "probe.invalid"}, IsCA: ca, BasicConstraintsValid: true, NotBefore: time.Now(), NotAfter: time.Now().Add(time.Hour)}
		der, err := x509.CreateCertificate(rand.Reader, c, c, pub, key)
		if err != nil {
			t.Fatal(err)
		}
		return string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}))
	}
	root := certificate(true)
	fields := map[string]string{"protocol": "naive", "server": "dial.invalid", "port": "443", "sni": "probe.invalid", "username": "user sentinel", "password": "  pass sentinel  ", "ca_pem": root, "transport": "quic", "uot_version": "2", "backend": "sing-box"}
	c, errs := Validate(TypeNode, nil, fields)
	if len(errs) > 0 || !maps.Equal(fields, c.Fields) {
		t.Fatalf("valid credentials changed: %v", errs)
	}
	s := New()
	if err := s.Put("node", c, ""); err != nil {
		t.Fatal(err)
	}
	raw, err := s.Encode()
	if err != nil {
		t.Fatal(err)
	}
	round, err := Decode(raw)
	if err != nil {
		t.Fatal(err)
	}
	got, _ := round.Cred("node")
	if !maps.Equal(got.Fields, fields) {
		t.Fatal("vault roundtrip")
	}
	meta, _ := json.Marshal(round.MetaList(nil))
	if strings.Contains(string(meta), "sentinel") || strings.Contains(string(meta), "invalid") || strings.Contains(string(meta), "CERTIFICATE") {
		t.Fatal("metadata exposed")
	}
	for k, values := range map[string][]string{
		"ca_pem":   {"path", "-----BEGIN CERTIFICATE-----\nYWJj\n-----END CERTIFICATE-----", certificate(false), "garbage\n" + root, root + "garbage", strings.Repeat(root, 5), strings.Repeat(" ", 8193) + root, strings.ReplaceAll(root, "CERTIFICATE", "PRIVATE KEY")},
		"username": {"", "a:b", "x\n", strings.Repeat("u", 129)}, "password": {"", "a\x7f", "x\n", strings.Repeat("p", 257)},
		"transport": {"http", "h2", "h3"}, "backend": {"caddy", "unknown"}, "uot_version": {"0", "3"}, "skip_cert_verify": {"true"}, "ca_sha256": {"pin"}, "extra_headers": {"header"},
	} {
		for i, value := range values {
			f := maps.Clone(fields)
			f[k] = value
			if _, errs := Validate(TypeNode, nil, f); len(errs) == 0 {
				t.Errorf("%s/%d unexpectedly accepted", k, i)
			}
		}
	}
}
