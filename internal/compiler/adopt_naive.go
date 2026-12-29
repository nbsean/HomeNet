// SPDX-License-Identifier: GPL-3.0-or-later
package compiler

import (
	"strings"

	"github.com/nbsean/HomeNet/internal/policy"
	"github.com/nbsean/HomeNet/internal/vault"
)

// Project only the closed set the real emitter can reproduce. The source
// itself stays immutable for confirmation and drift detection.
func naiveFields(it *policy.BoundedNode) (map[string]string, string) {
	f := map[string]string{"protocol": "naive", "transport": "https", "uot_version": "off"}
	n := &policy.BoundedNode{Kind: policy.YMap}
	add := func(k, v string) {
		n.Keys = append(n.Keys, k)
		n.Vals = append(n.Vals, &policy.BoundedNode{Kind: policy.YScalar, Value: v})
	}
	for i, k := range it.Keys {
		field := it.Vals[i]
		s := scalar(field)
		if (k == "username" || k == "password") && strings.TrimSpace(s) == "" {
			return nil, "naive_auth"
		}
		if field.Kind != policy.YScalar || s == "" || field.Tag == "!!null" {
			return nil, "naive_field"
		}
		switch k {
		case "name", "dialer-proxy", "type":
		case "server", "port", "sni", "username", "password":
			if k != "port" && field.Tag != "!!str" {
				return nil, "naive_field"
			}
			f[k] = s
		case "ca":
			f["ca_pem"] = s
		case "protocol":
			if s != "https" && s != "quic" {
				return nil, "naive_tls"
			}
			f["transport"] = s
			continue
		case "udp", "udp-over-tcp":
			if s != "true" && s != "false" {
				return nil, "naive_udp"
			}
			continue
		case "udp-over-tcp-version":
			continue
		case "skip-cert-verify", "tls":
			return nil, "naive_tls"
		default:
			return nil, "naive_field"
		}
		add(k, s)
	}
	add("protocol", f["transport"])
	udp, uot := scalar(get(it, "udp")) == "true", scalar(get(it, "udp-over-tcp")) == "true"
	v := scalar(get(it, "udp-over-tcp-version"))
	if udp != uot || !uot && v != "" {
		return nil, "naive_udp"
	}
	if uot {
		if v == "" || v == "0" {
			v = "1"
		}
		if v != "1" && v != "2" {
			return nil, "naive_udp"
		}
		f["uot_version"] = v
		add("udp", "true")
		add("udp-over-tcp", "true")
		add("udp-over-tcp-version", v)
	}
	c, errs := vault.Validate(vault.TypeNode, nil, f)
	if len(errs) > 0 {
		switch strings.TrimPrefix(errs[0].Path, "fields.") {
		case "username", "password":
			return nil, "naive_auth"
		case "ca_pem", "sni":
			return nil, "naive_tls"
		}
		return nil, "naive_field"
	}
	if !endpointMatches(n, scalar(get(it, "name")), scalar(get(it, "dialer-proxy")), c.Fields, false) {
		return nil, "naive_field"
	}
	return c.Fields, ""
}
