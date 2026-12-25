package agycommon

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"strings"
)

// MaxJSONDepth enforces the same nesting depth limit as rust/agy-common.
const MaxJSONDepth = 64

// CheckJSONDepth verifies that JSON nesting depth never exceeds maxDepth.
func CheckJSONDepth(data []byte, maxDepth int) error {
	depth := 0
	inStr := false
	escaped := false
	for _, b := range data {
		if inStr {
			if escaped {
				escaped = false
				continue
			}
			if b == '\\' {
				escaped = true
				continue
			}
			if b == '"' {
				inStr = false
			}
			continue
		}
		switch b {
		case '"':
			inStr = true
		case '[', '{':
			depth++
			if depth > maxDepth {
				return fmt.Errorf("JSON nesting depth exceeded maximum (%d)", maxDepth)
			}
		case ']', '}':
			if depth > 0 {
				depth--
			}
		}
	}
	return nil
}

// ParseJSON validates depth <= MaxJSONDepth and decodes a single JSON value with no trailing data.
func ParseJSON(input string) (any, error) {
	raw := []byte(input)
	if err := CheckJSONDepth(raw, MaxJSONDepth); err != nil {
		return nil, err
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	var val any
	if err := dec.Decode(&val); err != nil {
		return nil, err
	}
	var extra any
	if err := dec.Decode(&extra); err != io.EOF {
		return nil, errors.New("trailing characters after JSON value")
	}
	return val, nil
}

// MarshalCompactJSON encodes v compactly without HTML escaping.
func MarshalCompactJSON(v any) (string, error) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		return "", err
	}
	return strings.TrimSuffix(buf.String(), "\n"), nil
}

// MarshalPrettyJSON encodes v with 2-space indentation and no HTML escaping.
func MarshalPrettyJSON(v any) (string, error) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	if err := enc.Encode(v); err != nil {
		return "", err
	}
	return strings.TrimSuffix(buf.String(), "\n"), nil
}

// EscapeJSONString formats s as a quoted JSON string.
func EscapeJSONString(s string) string {
	out, err := MarshalCompactJSON(s)
	if err != nil {
		return `""`
	}
	return out
}

// FiniteInt64 converts a JSON float64 strictly within [MinInt64, 2^63).
func FiniteInt64(n float64) (int64, bool) {
	if math.IsNaN(n) || math.IsInf(n, 0) {
		return 0, false
	}
	if n >= float64(math.MinInt64) && n < 9223372036854775808.0 {
		return int64(n), true
	}
	return 0, false
}

// FiniteUint64 converts a JSON float64 strictly within [0, 2^64).
func FiniteUint64(n float64) (uint64, bool) {
	if math.IsNaN(n) || math.IsInf(n, 0) {
		return 0, false
	}
	if n >= 0 && n < 18446744073709551616.0 {
		return uint64(n), true
	}
	return 0, false
}
