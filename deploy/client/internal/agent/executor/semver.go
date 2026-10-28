// SPDX-License-Identifier: Apache-2.0

package executor

import (
	"cmp"
	"strconv"
	"strings"
)

// semver is a release number major.minor.patch with an optional pre-release part after -.
type semver struct {
	major, minor, patch int
	pre                 string
}

// parseSemver reads v, with or without a leading v. Missing minor and patch parts read as 0 and
// are counted in parts; a part of x or * ends the number there.
func parseSemver(v string) (sv semver, parts int, ok bool) {
	v = strings.TrimPrefix(strings.TrimSpace(v), "v")
	v, sv.pre, _ = strings.Cut(v, "-")
	if i := strings.IndexByte(v, '+'); i >= 0 {
		v = v[:i]
	}
	if i := strings.IndexByte(sv.pre, '+'); i >= 0 {
		sv.pre = sv.pre[:i]
	}
	nums := []*int{&sv.major, &sv.minor, &sv.patch}
	for i, p := range strings.Split(v, ".") {
		if p == "x" || p == "X" || p == "*" {
			break
		}
		n, err := strconv.Atoi(p)
		if i >= 3 || err != nil || n < 0 {
			return semver{}, 0, false
		}
		*nums[i], parts = n, i+1
	}
	return sv, parts, parts > 0
}

// compare orders a and b; a pre-release sorts before its release.
func (a semver) compare(b semver) int {
	if c := cmp.Or(cmp.Compare(a.major, b.major), cmp.Compare(a.minor, b.minor), cmp.Compare(a.patch, b.patch)); c != 0 {
		return c
	}
	switch {
	case a.pre == b.pre:
		return 0
	case a.pre == "":
		return 1
	case b.pre == "":
		return -1
	}
	as, bs := strings.Split(a.pre, "."), strings.Split(b.pre, ".")
	for i := range min(len(as), len(bs)) {
		an, aerr := strconv.Atoi(as[i])
		bn, berr := strconv.Atoi(bs[i])
		var c int
		switch {
		case aerr == nil && berr == nil:
			c = cmp.Compare(an, bn)
		case aerr == nil:
			c = -1 // numeric identifiers sort first
		case berr == nil:
			c = 1
		default:
			c = strings.Compare(as[i], bs[i])
		}
		if c != 0 {
			return c
		}
	}
	return cmp.Compare(len(as), len(bs))
}

func (a semver) same(b semver) bool {
	return a.major == b.major && a.minor == b.minor && a.patch == b.patch
}

// bound is one side of a comparator: v, and whether v itself is inside.
type bound struct {
	v         semver
	inclusive bool
}

// comparator is the closed or open range one word of a range spec stands for.
type comparator struct {
	lo, hi *bound
	pre    *semver // the version the word named, when it named a pre-release
}

// zeroPre is the lowest pre-release, so x.y.z-0 is below every pre-release of x.y.z.
const zeroPre = "0"

// bump is the first version past a partial version of parts parts.
func bump(v semver, parts int) semver {
	switch parts {
	case 1:
		return semver{major: v.major + 1, pre: zeroPre}
	case 2:
		return semver{major: v.major, minor: v.minor + 1, pre: zeroPre}
	}
	return v
}

// parseComparator reads one word: [op]version with op one of >= > <= < = ~ ^, the version
// partial or ending in x.
func parseComparator(w string) (comparator, bool) {
	op := ""
	for _, o := range []string{">=", "<=", ">", "<", "=", "~", "^"} {
		if rest, ok := strings.CutPrefix(w, o); ok {
			op, w = o, rest
			break
		}
	}
	if w == "" || w == "x" || w == "X" || w == "*" {
		return comparator{}, op == "" || op == "="
	}
	v, parts, ok := parseSemver(w)
	if !ok {
		return comparator{}, false
	}
	c := comparator{}
	if v.pre != "" {
		c.pre = &v
	}
	exact := parts == 3
	switch op {
	case "", "=":
		c.lo = &bound{v, true}
		if exact {
			c.hi = &bound{v, true}
		} else {
			c.hi = &bound{bump(v, parts), false}
		}
	case ">=":
		c.lo = &bound{v, true}
	case ">":
		if exact {
			c.lo = &bound{v, false}
		} else {
			c.lo = &bound{bump(v, parts), true}
		}
	case "<":
		c.hi = &bound{semver{v.major, v.minor, v.patch, cmp.Or(v.pre, zeroPre)}, false}
	case "<=":
		if exact {
			c.hi = &bound{v, true}
		} else {
			c.hi = &bound{bump(v, parts), false}
		}
	case "~":
		c.lo = &bound{v, true}
		c.hi = &bound{bump(v, min(parts, 2)), false}
	case "^":
		c.lo = &bound{v, true}
		switch {
		case v.major > 0 || parts == 1:
			c.hi = &bound{bump(v, 1), false}
		case v.minor > 0 || parts == 2:
			c.hi = &bound{bump(v, 2), false}
		default:
			c.hi = &bound{semver{0, 0, v.patch + 1, zeroPre}, false}
		}
	}
	return c, true
}

func (c comparator) holds(v semver) bool {
	if c.lo != nil {
		if d := v.compare(c.lo.v); d < 0 || d == 0 && !c.lo.inclusive {
			return false
		}
	}
	if c.hi != nil {
		if d := v.compare(c.hi.v); d > 0 || d == 0 && !c.hi.inclusive {
			return false
		}
	}
	return true
}

// semverRange is a parsed range spec: alternatives joined by ||, each a list of comparators
// that must all hold.
type semverRange [][]comparator

// parseRange reads spec, such as 22.x, 3.12, >=3.10 <3.13, ^1.2.3 or 6.x || 5.11.x. An empty
// spec matches every release.
func parseRange(spec string) (semverRange, bool) {
	var r semverRange
	for _, alt := range strings.Split(spec, "||") {
		var and []comparator
		words := strings.Fields(alt)
		for i := 0; i < len(words); i++ {
			w := words[i]
			// An operator may stand apart from its version, as in >= 2.4.
			if strings.Trim(w, "<>=~^") == "" && i+1 < len(words) {
				i++
				w += words[i]
			}
			c, ok := parseComparator(w)
			if !ok {
				return nil, false
			}
			and = append(and, c)
		}
		r = append(r, and)
	}
	return r, true
}

// match says whether v is in the range. A pre-release matches only with pre, or when a word of
// its alternative names a pre-release of the same major.minor.patch.
func (r semverRange) match(v semver, pre bool) bool {
	for _, and := range r {
		ok := v.pre == "" || pre
		for _, c := range and {
			if c.pre != nil && c.pre.same(v) {
				ok = true
			}
		}
		for _, c := range and {
			ok = ok && c.holds(v)
		}
		if ok {
			return true
		}
	}
	return false
}

// newestMatch is the newest of versions in range spec, or "" when none is or spec cannot be
// read.
func newestMatch(spec string, versions []string, pre bool) string {
	r, ok := parseRange(spec)
	if !ok {
		return ""
	}
	best, bestV := "", semver{}
	for _, s := range versions {
		v, _, ok := parseSemver(s)
		if ok && r.match(v, pre) && (best == "" || v.compare(bestV) > 0) {
			best, bestV = s, v
		}
	}
	return best
}
