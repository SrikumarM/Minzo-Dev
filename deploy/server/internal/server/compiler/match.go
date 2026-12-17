// SPDX-License-Identifier: Apache-2.0

package compiler

import (
	"strings"

	"minzo.dev/minzo/internal/pipeline/schema"
)

// MatchRef reports whether a push of ref starts a run under a `trigger` or `pr` rule. ref is a
// branch, short (main) or full (refs/heads/main), or a tag as refs/tags/<name>. A nil t is an
// absent key and matches every branch. A tag matches only through tags.include.
func MatchRef(t *schema.Trigger, ref string) bool {
	if strings.HasPrefix(ref, "refs/tags/") {
		return t != nil && !t.None && len(t.Tags.Include) > 0 && matchFilter(t.Tags, ref)
	}
	return t == nil || !t.None && MatchBranch(t.Branches, ref)
}

// MatchBranch reports whether a branch, short or full, passes a branch filter. An empty
// include list means every branch, and exclude wins over include.
func MatchBranch(f schema.Filter, branch string) bool {
	if len(f.Include) == 0 {
		f.Include = []string{"*"}
	}
	return matchFilter(f, branch)
}

func matchFilter(f schema.Filter, ref string) bool {
	return matchAny(f.Include, ref, true) && !matchAny(f.Exclude, ref, true)
}

// MatchPaths reports whether changed paths pass a path filter: at least one path is included,
// and not every path is excluded. An empty include list means every path; an empty filter
// matches whatever changed.
func MatchPaths(f schema.Filter, paths []string) bool {
	if len(f.Include) == 0 && len(f.Exclude) == 0 {
		return true
	}
	included, allExcluded := false, true
	for _, p := range paths {
		included = included || len(f.Include) == 0 || matchAny(f.Include, p, false)
		allExcluded = allExcluded && matchAny(f.Exclude, p, false)
	}
	return included && !allExcluded
}

func matchAny(patterns []string, name string, ref bool) bool {
	if ref {
		name = shortRef(name)
	}
	for _, p := range patterns {
		if ref {
			p = shortRef(p)
		}
		if Glob(p, name) {
			return true
		}
	}
	return false
}

func shortRef(s string) string {
	if rest, ok := strings.CutPrefix(s, "refs/heads/"); ok {
		return rest
	}
	return strings.TrimPrefix(s, "refs/tags/")
}

// Glob matches name against a pattern where * is any run of characters, / included, and ? is
// one character. It backtracks only to the last *, so the work is at most pattern × name.
func Glob(pattern, name string) bool {
	p, s := []rune(pattern), []rune(name)
	pi, si, star, mark := 0, 0, -1, 0
	for si < len(s) {
		switch {
		case pi < len(p) && p[pi] == '*':
			star, mark = pi, si
			pi++
		case pi < len(p) && (p[pi] == '?' || p[pi] == s[si]):
			pi++
			si++
		case star >= 0:
			mark++
			pi, si = star+1, mark
		default:
			return false
		}
	}
	for pi < len(p) && p[pi] == '*' {
		pi++
	}
	return pi == len(p)
}

// FullRef writes a short branch name as refs/heads/<name>; a full ref stays as it is.
func FullRef(ref string) string {
	if strings.HasPrefix(ref, "refs/") {
		return ref
	}
	return "refs/heads/" + ref
}
