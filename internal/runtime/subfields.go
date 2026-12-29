// SPDX-License-Identifier: GPL-3.0-or-later
package runtime

import (
	"encoding/json"
	"strings"
	"unicode/utf8"
)

// subJSON holds slices of a complete, validated controller response.
// json.Valid owns the grammar (including commas, escapes and trailing data).
// Walk only container boundaries and the fields needed by subscription
// status. Unknown histories never become a Go object tree.
type subJSON string

func subscriptionObject(body string) (subJSON, bool) {
	if len(body) > controllerLimit("GET", "/providers/proxies") || !utf8.ValidString(body) || !json.Valid([]byte(body)) {
		return "", false
	}
	var root [1]subJSON
	if !subJSON(strings.TrimSpace(body)).fields(root[:], "providers") || !root[0].starts('{') {
		return "", false
	}
	return root[0], true
}

func (v subJSON) starts(c byte) bool { return len(v) > 0 && v[0] == c }

func (v subJSON) text() (string, bool) {
	if !v.starts('"') {
		return "", false
	}
	s := string(v[1 : len(v)-1])
	if !strings.Contains(s, `\`) {
		return s, true
	}
	// Delegate escape processing (including paired UTF-16) to encoding/json.
	// An unpaired surrogate must not alias a real member via replacement.
	var decoded string
	if json.Unmarshal([]byte(v), &decoded) != nil || strings.ContainsRune(decoded, utf8.RuneError) {
		return "", false
	}
	return decoded, true
}

// split consumes one validated JSON value and the following separator.
// Every nesting path, including ignored fields, is subject to the same cap.
func (v *subJSON) split() subJSON {
	s := *v
	depth := 0
	for i := 0; i < len(s); i++ {
		switch s[i] {
		case '"':
			for i++; i < len(s) && s[i] != '"'; i++ {
				if s[i] == '\\' {
					i++
				}
			}
		case '{', '[':
			depth++
			if depth > 127 {
				*v = ""
				return ""
			}
		case '}', ']', ',', ':':
			if depth == 0 {
				*v = subJSON(strings.TrimLeft(string(s[i+1:]), " \t\r\n"))
				return subJSON(strings.TrimRight(string(s[:i]), " \t\r\n"))
			}
			if s[i] != ':' && s[i] != ',' {
				depth--
			}
		}
	}
	*v = ""
	return ""
}

// each visits an object or array in wire order. A callback can refuse
// incomplete evidence, but can never see a syntactically invalid value.
func (v subJSON) each(lead byte, visit func(string, subJSON) bool) bool {
	if !v.starts(lead) {
		return false
	}
	rest := subJSON(strings.TrimLeft(string(v[1:]), " \t\r\n"))
	for len(rest) > 1 {
		var key string
		if lead == '{' {
			k, ok := rest.split().text()
			if !ok {
				return false
			}
			key = k
		}
		value := rest.split()
		if len(value) == 0 || !visit(key, value) {
			return false
		}
	}
	return true
}

// keys are exact, even after unescaping. Reject a duplicate or a case
// alias of a control field rather than accepting the last occurrence.
func (v subJSON) fields(dst []subJSON, keys ...string) bool {
	return v.each('{', func(k string, raw subJSON) bool {
		for i, key := range keys {
			if k == key {
				if dst[i] != "" {
					return false
				}
				dst[i] = raw
				return true
			}
			if strings.EqualFold(k, key) {
				return false
			}
		}
		return true
	})
}
