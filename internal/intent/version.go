// SPDX-License-Identifier: GPL-3.0-or-later

package intent

import (
	"bytes"
	"encoding/json"
	"io"
	"os"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/nbsean/HomeNet/internal/platform"
	"github.com/nbsean/HomeNet/internal/vault"
)

// DecodeJSON reads a single value with exact numbers. Reading tokens avoids
// encoding/json's last-key-wins behavior, including inside RPC intent,
// initial and draft objects and for keys with escaped characters.
func DecodeJSON(b []byte) (any, error) {
	if !utf8.Valid(b) {
		return nil, ErrCorrupt
	}
	d := json.NewDecoder(bytes.NewReader(b))
	d.UseNumber()
	v, err := readValue(d, 0)
	if err != nil {
		return nil, err
	}
	if _, err = d.Token(); err != io.EOF {
		return nil, ErrCorrupt
	}
	return v, nil
}

func readValue(d *json.Decoder, depth int) (any, error) {
	if depth > 128 {
		return nil, ErrCorrupt
	}
	token, err := d.Token()
	if err != nil {
		return nil, ErrCorrupt
	}
	var result any
	switch token {
	case json.Delim('{'):
		obj := map[string]any{}
		for d.More() {
			k, err := d.Token()
			key, ok := k.(string)
			if err != nil || !ok {
				return nil, ErrCorrupt
			}
			if _, exists := obj[key]; exists {
				if key == "schema_version" {
					return nil, ErrSchemaUnsupported
				}
				return nil, ErrCorrupt
			}
			obj[key], err = readValue(d, depth+1)
			if err != nil {
				return nil, err
			}
		}
		result = obj
	case json.Delim('['):
		items := []any{}
		for d.More() {
			item, err := readValue(d, depth+1)
			if err != nil {
				return nil, err
			}
			items = append(items, item)
		}
		result = items
	default:
		return token, nil
	}
	// Decoder.Token checks that closing delimiters match.
	if _, err := d.Token(); err != nil {
		return nil, ErrCorrupt
	}
	return result, nil
}

// Validate both the decoded wire representation and normalized Go documents.
// Never coerce e.g. "5", 5.0 or 5e0 into an integer.
func versionIssue(m map[string]any) string {
	x, present := m["schema_version"]
	if !present {
		return vault.CodeRequired
	}
	for key := range m {
		if key != "schema_version" && strings.EqualFold(key, "schema_version") {
			return vault.CodeDuplicate
		}
	}
	switch n := x.(type) {
	case json.Number:
		i, err := n.Int64()
		if err != nil || strconv.FormatInt(i, 10) != n.String() {
			return vault.CodeType
		}
		if i != SchemaVersion {
			return vault.CodeRange
		}
	case int:
		if n != SchemaVersion {
			return vault.CodeRange
		}
	case int64:
		if n != SchemaVersion {
			return vault.CodeRange
		}
	default:
		return vault.CodeType
	}
	return ""
}

func decodeDocument(raw []byte) (map[string]any, error) {
	if len(raw) > MaxFileBytes {
		return nil, ErrTooLarge
	}
	v, err := DecodeJSON(raw)
	if err != nil {
		return nil, err
	}
	m, ok := v.(map[string]any)
	if !ok {
		return nil, ErrCorrupt
	}
	if versionIssue(m) != "" {
		return nil, ErrSchemaUnsupported
	}
	return m, nil
}

// CheckVersion is the guard for intent bytes at the two-file commit and
// crash recovery boundary. The matching vault may still be in the journal.
func CheckVersion(raw []byte) error {
	_, err := decodeDocument(raw)
	return err
}

// CheckStoredVersion distinguishes a new installation from an unreadable
// or incompatible configuration. A caller about to write holds .cfg.lock.
func CheckStoredVersion(dir string) error {
	raw, err := platform.ReadRegularFile(Path(dir), MaxFileBytes)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return ErrCorrupt
	}
	return CheckVersion(raw)
}
