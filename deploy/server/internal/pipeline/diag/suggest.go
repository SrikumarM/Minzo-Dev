// SPDX-License-Identifier: Apache-2.0

package diag

import (
	"sort"
	"strings"
	"unicode"
)

// maxSuggest bounds the names Suggest compares. The edit distance is quadratic, and the names
// come from untrusted pipeline files.
const maxSuggest = 64

// Suggest returns the candidate a misspelled word most likely meant, or "" when none is close.
// A candidate matches when it differs only in case, when it has the same camelCase words in
// another order (CopyFile for FileCopy), or when it is a few edits away.
func Suggest(word string, candidates []string) string {
	if len(word) > maxSuggest {
		return ""
	}
	lw, bag := strings.ToLower(word), wordBag(word)
	best, bestDist := "", max(2, len(lw)/3)+1 // within about one edit per three characters
	for _, c := range candidates {
		if len(c) > maxSuggest {
			continue
		}
		lc := strings.ToLower(c)
		switch {
		case lc == lw:
			return c
		case bag != "" && wordBag(c) == bag:
			return c
		case abs(len(lw)-len(lc)) >= bestDist: // the length difference is a lower bound on the distance
			continue
		}
		if d := editDistance(lw, lc); d < bestDist {
			best, bestDist = c, d
		}
	}
	return best
}

// wordBag splits a camelCase name into lower-case words without a plural s, sorted, so word
// order does not matter. Names of one word give "", since order cannot differ.
func wordBag(s string) string {
	var words []string
	start := 0
	rs := []rune(s)
	for i := 1; i <= len(rs); i++ {
		if i == len(rs) || unicode.IsUpper(rs[i]) || !unicode.IsLetter(rs[i]) {
			if w := strings.TrimSuffix(strings.ToLower(string(rs[start:i])), "s"); w != "" {
				words = append(words, w)
			}
			start = i
			if i < len(rs) && !unicode.IsLetter(rs[i]) {
				start = i + 1
			}
		}
	}
	if len(words) < 2 {
		return ""
	}
	sort.Strings(words)
	return strings.Join(words, " ")
}

func abs(n int) int {
	if n < 0 {
		return -n
	}
	return n
}

// editDistance is the Levenshtein distance between a and b, in bytes.
func editDistance(a, b string) int {
	prev := make([]int, len(b)+1)
	cur := make([]int, len(b)+1)
	for j := range prev {
		prev[j] = j
	}
	for i := 1; i <= len(a); i++ {
		cur[0] = i
		for j := 1; j <= len(b); j++ {
			cost := 1
			if a[i-1] == b[j-1] {
				cost = 0
			}
			cur[j] = min(prev[j]+1, cur[j-1]+1, prev[j-1]+cost)
		}
		prev, cur = cur, prev
	}
	return prev[len(b)]
}

// DidYouMean is the end of an "unknown name" message: the closest candidate, or "" when none is close.
func DidYouMean(word string, candidates []string) string {
	if s := Suggest(word, candidates); s != "" {
		return "; did you mean '" + s + "'?"
	}
	return ""
}
