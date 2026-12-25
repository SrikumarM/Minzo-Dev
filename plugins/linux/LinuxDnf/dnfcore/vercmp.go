// SPDX-License-Identifier: Apache-2.0

package dnfcore

import (
	"strconv"
	"strings"
)

// evr is an epoch, version and release, as rpm orders packages by them.
type evr struct {
	epoch            int
	version, release string
}

// parseEVR reads "[epoch:]version[-release]". A missing epoch is 0; a missing release is empty.
func parseEVR(s string) (evr, bool) {
	var e evr
	if i := strings.IndexByte(s, ':'); i >= 0 {
		n, err := strconv.Atoi(s[:i])
		if err != nil || n < 0 {
			return e, false
		}
		e.epoch, s = n, s[i+1:]
	}
	if i := strings.LastIndexByte(s, '-'); i >= 0 {
		e.version, e.release = s[:i], s[i+1:]
	} else {
		e.version = s
	}
	return e, e.version != ""
}

// compareEVR orders a against b as rpm does: epoch, then version, then release. The release is only
// compared when both have one, so "1.0" matches every release of version 1.0.
func compareEVR(a, b evr) int {
	if a.epoch != b.epoch {
		if a.epoch < b.epoch {
			return -1
		}
		return 1
	}
	if c := vercmp(a.version, b.version); c != 0 {
		return c
	}
	if a.release == "" || b.release == "" {
		return 0
	}
	return vercmp(a.release, b.release)
}

func isAlnum(c byte) bool { return isDigit(c) || 'a' <= c && c <= 'z' || 'A' <= c && c <= 'Z' }
func isDigit(c byte) bool { return '0' <= c && c <= '9' }

// separator is every character that only separates runs: all but ASCII letters and digits, ~ and ^.
func separator(r rune) bool { return !(r < 128 && isAlnum(byte(r))) && r != '~' && r != '^' }

// vercmp orders two version or release strings the way rpm does. The strings are cut into runs of
// digits and runs of letters; other bytes only separate runs. Digit runs compare as numbers, letter
// runs as text, and a digit run is newer than a letter run. A '~' sorts before everything, even the
// end of the string (1.0~rc1 is older than 1.0); a '^' sorts after the end of the string but before
// anything else (1.0^git1 is newer than 1.0, older than 1.0.1).
func vercmp(a, b string) int {
	if a == b {
		return 0
	}
	for len(a) > 0 || len(b) > 0 {
		a, b = strings.TrimLeftFunc(a, separator), strings.TrimLeftFunc(b, separator)
		at, bt := strings.HasPrefix(a, "~"), strings.HasPrefix(b, "~")
		if at || bt {
			switch {
			case !at:
				return 1
			case !bt:
				return -1
			}
			a, b = a[1:], b[1:]
			continue
		}
		ac, bc := strings.HasPrefix(a, "^"), strings.HasPrefix(b, "^")
		if ac || bc {
			switch {
			case a == "":
				return -1
			case b == "":
				return 1
			case !ac:
				return 1
			case !bc:
				return -1
			}
			a, b = a[1:], b[1:]
			continue
		}
		if a == "" || b == "" {
			break
		}
		num := isDigit(a[0])
		run := func(s string) (string, string) {
			i := 0
			for i < len(s) && (num && isDigit(s[i]) || !num && isAlnum(s[i]) && !isDigit(s[i])) {
				i++
			}
			return s[:i], s[i:]
		}
		var x, y string
		x, a = run(a)
		y, b = run(b)
		if y == "" {
			// The runs are of different kinds: a number is newer than letters.
			if num {
				return 1
			}
			return -1
		}
		if num {
			x, y = strings.TrimLeft(x, "0"), strings.TrimLeft(y, "0")
			if len(x) != len(y) {
				if len(x) < len(y) {
					return -1
				}
				return 1
			}
		}
		if c := strings.Compare(x, y); c != 0 {
			return c
		}
	}
	switch {
	case a == "" && b == "":
		return 0
	case a == "":
		return -1
	}
	return 1
}
