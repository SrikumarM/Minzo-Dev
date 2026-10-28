// SPDX-License-Identifier: Apache-2.0

package tasks

import (
	"fmt"
	"regexp"
	"slices"
	"strings"
)

// cond is a parsed requiredWhen condition (KTD11): clauses joined by and, those groups joined by
// or. text is the condition as written, without its trailing prose, for messages.
type cond struct {
	text string
	or   [][]clause
}

// clause is "input = value or value…" or, with no values, "input is empty" or, with set,
// "input is not empty".
type clause struct {
	input  string // the manifest name
	values []string
	set    bool
}

// prose is the trailing parenthesised remark some conditions carry, such as "(*extension*)".
var prose = regexp.MustCompile(`\s*\([^()]*\)\s*$`)

// parseCond parses requiredWhen s of an input of a manifest with inputs ins. The grammar is
// `input = words`, `input is empty` and `input is not empty`, joined by and, which binds tighter
// than or; an or followed by bare words adds those words to the value list before it.
func parseCond(s string, ins []Input) (*cond, error) {
	c := &cond{text: strings.TrimSpace(prose.ReplaceAllString(s, ""))}
	for _, group := range split(strings.Fields(c.text), "or") {
		ands := split(group, "and")
		if len(ands) == 1 && len(group) > 0 && len(c.or) > 0 && !slices.Contains(group, "=") && !isEmpty(group) {
			last := c.or[len(c.or)-1]
			if cl := &last[len(last)-1]; cl.values != nil {
				cl.values = append(cl.values, strings.Join(group, " "))
				continue
			}
		}
		var and []clause
		for _, w := range ands {
			var cl clause
			switch {
			case len(w) >= 3 && w[1] == "=":
				cl = clause{input: w[0], values: []string{strings.Join(w[2:], " ")}}
			case isEmpty(w):
				cl = clause{input: w[0]}
			case len(w) == 4 && w[1] == "is" && w[2] == "not" && w[3] == "empty":
				cl = clause{input: w[0], set: true}
			default:
				return nil, fmt.Errorf("requiredWhen '%s': '%s' is not 'input = value', 'input is empty' or 'input is not empty'", s, strings.Join(w, " "))
			}
			in := input(ins, cl.input)
			if in == nil {
				return nil, fmt.Errorf("requiredWhen '%s' reads unknown input '%s'", s, cl.input)
			}
			cl.input = in.Name
			and = append(and, cl)
		}
		c.or = append(c.or, and)
	}
	return c, nil
}

func isEmpty(w []string) bool { return len(w) == 3 && w[1] == "is" && w[2] == "empty" }

// split cuts words at each word sep; a leading, trailing or doubled sep gives an empty part.
func split(words []string, sep string) [][]string {
	out := [][]string{{}}
	for _, w := range words {
		if w == sep {
			out = append(out, []string{})
			continue
		}
		out[len(out)-1] = append(out[len(out)-1], w)
	}
	return out
}

// holds reports whether c holds when value gives each input's value. A condition that reads a
// $( macro is only known at run time, so it does not hold here.
func (c *cond) holds(value func(name string) string) bool {
	for _, and := range c.or {
		for _, cl := range and {
			if strings.Contains(value(cl.input), "$(") {
				return false
			}
		}
	}
	return slices.ContainsFunc(c.or, func(and []clause) bool {
		for _, cl := range and {
			v := value(cl.input)
			if cl.set && v == "" || !cl.set && cl.values == nil && v != "" ||
				cl.values != nil && !slices.ContainsFunc(cl.values, func(x string) bool { return equalFold(x, v) }) {
				return false
			}
		}
		return true
	})
}
