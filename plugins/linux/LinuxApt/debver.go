// SPDX-License-Identifier: Apache-2.0

package main

import (
	"strings"
)

// compareVersions orders two Debian package versions as dpkg does, returning -1, 0 or 1. A version is
// [epoch:]upstream[-revision]; the epoch is compared as a number, then the upstream part and the revision
// in turns of text and numbers. In text, ~ sorts before anything (even the end), letters before other signs.
func compareVersions(a, b string) int {
	ea, ua, ra := splitVersion(a)
	eb, ub, rb := splitVersion(b)
	if c := compareNumber(ea, eb); c != 0 {
		return c
	}
	if c := comparePart(ua, ub); c != 0 {
		return c
	}
	return comparePart(ra, rb)
}

// splitVersion cuts a version into epoch (digits, "0" when missing), upstream version and revision.
func splitVersion(v string) (epoch, upstream, revision string) {
	epoch = "0"
	if e, rest, ok := strings.Cut(v, ":"); ok {
		epoch, v = e, rest
	}
	if i := strings.LastIndexByte(v, '-'); i >= 0 {
		return epoch, v[:i], v[i+1:]
	}
	return epoch, v, ""
}

func isDigit(c byte) bool { return '0' <= c && c <= '9' }

// order is the weight of one character in the text turns; a digit or the end of the string weighs 0.
func order(s string) int {
	if s == "" || isDigit(s[0]) {
		return 0
	}
	c := s[0]
	switch {
	case c == '~':
		return -1
	case 'A' <= c && c <= 'Z', 'a' <= c && c <= 'z':
		return int(c)
	}
	return int(c) + 256
}

func comparePart(a, b string) int {
	for a != "" || b != "" {
		for (a != "" && !isDigit(a[0])) || (b != "" && !isDigit(b[0])) {
			if oa, ob := order(a), order(b); oa != ob {
				return sign(oa - ob)
			}
			a, b = a[1:], b[1:] // both are text here: equal weights other than 0 cannot be a digit
		}
		var na, nb string
		na, a = digits(a)
		nb, b = digits(b)
		if c := compareNumber(na, nb); c != 0 {
			return c
		}
	}
	return 0
}

// digits splits s into its leading digits and the rest.
func digits(s string) (string, string) {
	i := 0
	for i < len(s) && isDigit(s[i]) {
		i++
	}
	return s[:i], s[i:]
}

// compareNumber compares two strings of digits of any length as numbers; an empty string is 0.
func compareNumber(a, b string) int {
	a, b = strings.TrimLeft(a, "0"), strings.TrimLeft(b, "0")
	if len(a) != len(b) {
		return sign(len(a) - len(b))
	}
	return strings.Compare(a, b)
}

func sign(n int) int {
	switch {
	case n < 0:
		return -1
	case n > 0:
		return 1
	}
	return 0
}
