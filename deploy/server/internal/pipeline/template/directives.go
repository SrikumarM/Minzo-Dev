// SPDX-License-Identifier: Apache-2.0

package template

import (
	"errors"
	"regexp"
	"strings"
)

// segment is a run of literal text or one ${{ }} expression.
type segment struct {
	text   string // literal text, or the expression inside ${{ }}
	isExpr bool
}

// segments splits text at its ${{ }} expressions. $${{ is a literal ${{ and loses one $. A
// '}}' inside a quoted string does not end an expression.
func segments(s string) ([]segment, error) {
	var out []segment
	var lit strings.Builder
	for i := 0; i < len(s); {
		j := strings.Index(s[i:], "${{")
		if j < 0 {
			lit.WriteString(s[i:])
			break
		}
		j += i
		if j > i && s[j-1] == '$' {
			lit.WriteString(s[i:j-1] + "${{")
			i = j + 3
			continue
		}
		lit.WriteString(s[i:j])
		end, quoted := -1, false
		for k := j + 3; k < len(s); k++ {
			if s[k] == '\'' {
				quoted = !quoted
			} else if !quoted && strings.HasPrefix(s[k:], "}}") {
				end = k
				break
			}
		}
		if end < 0 {
			return nil, errors.New("'${{' has no closing '}}'")
		}
		if lit.Len() > 0 {
			out = append(out, segment{text: lit.String()})
			lit.Reset()
		}
		out = append(out, segment{text: s[j+3 : end], isExpr: true})
		i = end + 2
	}
	if lit.Len() > 0 {
		out = append(out, segment{text: lit.String()})
	}
	return out, nil
}

type dirKind uint8

const (
	dNone dirKind = iota
	dIf
	dElseif
	dElse
	dEach
	dInsert
)

// directive is a key such as ${{ if cond }} or ${{ each env in list }}.
type directive struct {
	kind dirKind
	expr string // the condition, or the collection of each
	name string // the loop variable of each
}

var eachForm = regexp.MustCompile(`(?s)^each\s+([A-Za-z_][A-Za-z0-9_]*)\s+in\s+(.+)$`)

// parseDirective reads a mapping key. Anything that is not one whole directive is dNone.
func parseDirective(key string) directive {
	segs, err := segments(strings.TrimSpace(key))
	if err != nil || len(segs) != 1 || !segs[0].isExpr {
		return directive{}
	}
	inner := strings.TrimSpace(segs[0].text)
	switch {
	case inner == "else":
		return directive{kind: dElse}
	case inner == "insert":
		return directive{kind: dInsert}
	case keyword(inner, "if"):
		return directive{kind: dIf, expr: inner[2:]}
	case keyword(inner, "elseif"):
		return directive{kind: dElseif, expr: inner[6:]}
	}
	if m := eachForm.FindStringSubmatch(inner); m != nil {
		return directive{kind: dEach, name: m[1], expr: m[2]}
	}
	return directive{}
}

// keyword reports whether s starts with the word w, followed by a space or '('.
func keyword(s, w string) bool {
	return strings.HasPrefix(s, w) && len(s) > len(w) && strings.ContainsRune(" \t\n(", rune(s[len(w)]))
}

// chain tracks an if / elseif / else sequence among the entries of one mapping or list.
type chain struct {
	open  bool // an if or elseif came just before
	taken bool // a branch of the open chain already ran
}
