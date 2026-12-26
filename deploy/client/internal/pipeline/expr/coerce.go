// SPDX-License-Identifier: Apache-2.0

package expr

import (
	"bytes"
	"encoding/json"
	"regexp"
	"strconv"
	"strings"
)

// Truthy follows docs/expressions.md: the empty string, 0, null and undefined are falsy;
// everything else, including the string 'false', is truthy.
func Truthy(v Value) bool {
	switch v.kind {
	case KindUndefined, KindNull:
		return false
	case KindBool:
		return v.b
	case KindNumber:
		return v.n != 0
	case KindString:
		return v.s != ""
	}
	return true
}

var decimal = regexp.MustCompile(`^[+-]?(\d+(\.\d*)?|\.\d+)$`)

// ToNumber converts v to a number. Strings must be decimal; the empty string is 0. Arrays,
// objects and versions do not convert.
func ToNumber(v Value) (float64, bool) {
	switch v.kind {
	case KindUndefined, KindNull:
		return 0, true
	case KindBool:
		if v.b {
			return 1, true
		}
		return 0, true
	case KindNumber:
		return v.n, true
	case KindString:
		s := strings.TrimSpace(v.s)
		if s == "" {
			return 0, true
		}
		if !decimal.MatchString(s) {
			return 0, false
		}
		n, err := strconv.ParseFloat(s, 64)
		return n, err == nil
	}
	return 0, false
}

// ToString converts v to text. Arrays and objects do not convert; use convertToJson.
func ToString(v Value) (string, bool) {
	switch v.kind {
	case KindUndefined, KindNull:
		return "", true
	case KindBool:
		if v.b {
			return "True", true
		}
		return "False", true
	case KindNumber:
		return FormatNumber(v.n), true
	case KindString:
		return v.s, true
	case KindVersion:
		return formatVersion(v.v), true
	}
	return "", false
}

// ToVersion converts v to a version. Only strings of three or four dotted numbers convert.
func ToVersion(v Value) ([]int, bool) {
	switch v.kind {
	case KindVersion:
		return v.v, true
	case KindString:
		return parseVersion(strings.TrimSpace(v.s))
	}
	return nil, false
}

// FormatNumber writes n in the shortest decimal form, with no exponent and no decimal point
// for whole numbers.
func FormatNumber(n float64) string {
	if n == 0 {
		return "0"
	}
	return strconv.FormatFloat(n, 'f', -1, 64)
}

var versionText = regexp.MustCompile(`^\d+(\.\d+){2,3}$`)

func parseVersion(s string) ([]int, bool) {
	if !versionText.MatchString(s) {
		return nil, false
	}
	var parts []int
	for _, p := range strings.Split(s, ".") {
		n, err := strconv.Atoi(p)
		if err != nil {
			return nil, false
		}
		parts = append(parts, n)
	}
	return parts, true
}

func formatVersion(parts []int) string {
	s := make([]string, len(parts))
	for i, p := range parts {
		s[i] = strconv.Itoa(p)
	}
	return strings.Join(s, ".")
}

// compare converts b to a's type and compares them. ok is false when the conversion fails
// or the type has no order.
func compare(a, b Value) (c int, ok bool) {
	switch a.kind {
	case KindString:
		bs, ok := ToString(b)
		if !ok {
			return 0, false
		}
		return strings.Compare(Fold(a.s), Fold(bs)), true
	case KindNumber:
		bn, ok := ToNumber(b)
		if !ok {
			return 0, false
		}
		return cmpFloat(a.n, bn), true
	case KindBool:
		bb := Truthy(b)
		switch {
		case a.b == bb:
			return 0, true
		case bb:
			return -1, true
		}
		return 1, true
	case KindVersion:
		bv, ok := ToVersion(b)
		if !ok {
			return 0, false
		}
		for i := 0; i < 4; i++ {
			if c := cmpInt(part(a.v, i), part(bv, i)); c != 0 {
				return c, true
			}
		}
		return 0, true
	case KindUndefined, KindNull:
		// Only null and '' convert to null, so ne(variables['unset'], '') is false.
		if b.IsNull() || b.kind == KindString && b.s == "" {
			return 0, true
		}
	}
	return 0, false
}

func part(v []int, i int) int {
	if i < len(v) {
		return v[i]
	}
	return 0
}

func cmpFloat(a, b float64) int {
	switch {
	case a < b:
		return -1
	case a > b:
		return 1
	}
	return 0
}

func cmpInt(a, b int) int { return cmpFloat(float64(a), float64(b)) }

// equal is eq: b converts to a's type; a failed conversion is not equal.
func equal(a, b Value) bool {
	if a.kind == KindString {
		// Fold keeps the length, so text of another length is never equal. Checking it first
		// keeps in() and containsValue() from folding one long text once per element.
		bs, ok := ToString(b)
		return ok && len(bs) == len(a.s) && Fold(a.s) == Fold(bs)
	}
	c, ok := compare(a, b)
	return ok && c == 0
}

// writeJSON appends v to b. It stops and returns false once b passes max bytes, so an
// oversized result is never built in full.
func writeJSON(b *bytes.Buffer, v Value, max int) bool {
	switch v.kind {
	case KindUndefined, KindNull:
		b.WriteString("null")
	case KindBool:
		b.WriteString(strconv.FormatBool(v.b))
	case KindNumber:
		b.WriteString(FormatNumber(v.n))
	case KindString:
		return writeJSONString(b, v.s, max)
	case KindVersion:
		return writeJSONString(b, formatVersion(v.v), max)
	case KindArray:
		b.WriteByte('[')
		for i, e := range v.a {
			if i > 0 {
				b.WriteByte(',')
			}
			if !writeJSON(b, e, max) {
				return false
			}
		}
		b.WriteByte(']')
	case KindObject:
		b.WriteByte('{')
		for i, k := range v.o.keys {
			if i > 0 {
				b.WriteByte(',')
			}
			if !writeJSONString(b, k, max) {
				return false
			}
			b.WriteByte(':')
			if !writeJSON(b, v.o.vals[i], max) {
				return false
			}
		}
		b.WriteByte('}')
	}
	return b.Len() <= max
}

func writeJSONString(b *bytes.Buffer, s string, max int) bool {
	if b.Len()+len(s)+2 > max { // escaping only adds characters
		return false
	}
	enc := json.NewEncoder(b)
	enc.SetEscapeHTML(false)
	_ = enc.Encode(s)       // a Go string always encodes
	b.Truncate(b.Len() - 1) // Encode adds a newline
	return b.Len() <= max
}
