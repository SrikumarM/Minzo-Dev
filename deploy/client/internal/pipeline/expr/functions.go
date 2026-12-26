// SPDX-License-Identifier: Apache-2.0

package expr

import (
	"bytes"
	"strings"
	"unicode/utf8"
)

// function describes one built-in. max < 0 means no upper limit. A lazy function evaluates
// its own arguments (and, or, iif); an eager one receives them evaluated.
type function struct {
	min, max    int
	runtimeOnly bool
	lazy        func(ev *evaluator, c *Call) (Value, error)
	eager       func(ev *evaluator, c *Call, args []Value) (Value, error)
}

var functions map[string]*function

func init() {
	functions = map[string]*function{
		"and":           {min: 2, max: -1, lazy: fnAnd},
		"or":            {min: 2, max: -1, lazy: fnOr},
		"not":           {min: 1, max: 1, eager: func(_ *evaluator, _ *Call, a []Value) (Value, error) { return Bool(!Truthy(a[0])), nil }},
		"xor":           {min: 2, max: 2, eager: func(_ *evaluator, _ *Call, a []Value) (Value, error) { return Bool(Truthy(a[0]) != Truthy(a[1])), nil }},
		"eq":            {min: 2, max: 2, eager: func(_ *evaluator, _ *Call, a []Value) (Value, error) { return Bool(equal(a[0], a[1])), nil }},
		"ne":            {min: 2, max: 2, eager: func(_ *evaluator, _ *Call, a []Value) (Value, error) { return Bool(!equal(a[0], a[1])), nil }},
		"gt":            {min: 2, max: 2, eager: ordering(func(c int) bool { return c > 0 })},
		"ge":            {min: 2, max: 2, eager: ordering(func(c int) bool { return c >= 0 })},
		"lt":            {min: 2, max: 2, eager: ordering(func(c int) bool { return c < 0 })},
		"le":            {min: 2, max: 2, eager: ordering(func(c int) bool { return c <= 0 })},
		"in":            {min: 2, max: -1, eager: func(_ *evaluator, _ *Call, a []Value) (Value, error) { return Bool(in(a)), nil }},
		"notin":         {min: 2, max: -1, eager: func(_ *evaluator, _ *Call, a []Value) (Value, error) { return Bool(!in(a)), nil }},
		"contains":      {min: 2, max: 2, eager: textTest(strings.Contains)},
		"containsvalue": {min: 2, max: 2, eager: fnContainsValue},
		"startswith":    {min: 2, max: 2, eager: textTest(strings.HasPrefix)},
		"endswith":      {min: 2, max: 2, eager: textTest(strings.HasSuffix)},
		"lower":         {min: 1, max: 1, eager: textMap(strings.ToLower)},
		"upper":         {min: 1, max: 1, eager: textMap(strings.ToUpper)},
		"trim":          {min: 1, max: 1, eager: textMap(strings.TrimSpace)},
		"replace":       {min: 3, max: 3, eager: fnReplace},
		"split":         {min: 2, max: 2, eager: fnSplit},
		"join":          {min: 2, max: 2, eager: fnJoin},
		"format":        {min: 1, max: -1, eager: fnFormat},
		"length":        {min: 1, max: 1, eager: fnLength},
		"coalesce":      {min: 1, max: -1, eager: fnCoalesce},
		"converttojson": {min: 1, max: 1, eager: fnConvertToJSON},
		"iif":           {min: 3, max: 3, lazy: fnIif},
		"counter":       {min: 2, max: 2, runtimeOnly: true, eager: fnCounter},
	}
	for _, name := range []string{"succeeded", "failed", "succeededOrFailed", "always", "canceled"} {
		functions[strings.ToLower(name)] = &function{min: 0, max: -1, runtimeOnly: true, eager: status(name)}
	}
}

func fnAnd(ev *evaluator, c *Call) (Value, error) {
	for _, a := range c.Args {
		v, err := ev.eval(a)
		if err != nil {
			return Value{}, err
		}
		if !Truthy(v) {
			return Bool(false), nil
		}
	}
	return Bool(true), nil
}

func fnOr(ev *evaluator, c *Call) (Value, error) {
	for _, a := range c.Args {
		v, err := ev.eval(a)
		if err != nil {
			return Value{}, err
		}
		if Truthy(v) {
			return Bool(true), nil
		}
	}
	return Bool(false), nil
}

func fnIif(ev *evaluator, c *Call) (Value, error) {
	cond, err := ev.eval(c.Args[0])
	if err != nil {
		return Value{}, err
	}
	if Truthy(cond) {
		return ev.eval(c.Args[1])
	}
	return ev.eval(c.Args[2])
}

func ordering(ok func(int) bool) func(*evaluator, *Call, []Value) (Value, error) {
	return func(_ *evaluator, c *Call, a []Value) (Value, error) {
		cmp, comparable := compare(a[0], a[1])
		if !comparable {
			return Value{}, errorf(c.At, "%s() cannot compare %s with %s", c.Name, describe(a[0]), describe(a[1]))
		}
		return Bool(ok(cmp)), nil
	}
}

// describe names a value for an error message.
func describe(v Value) string {
	if s, ok := ToString(v); ok && v.kind != KindUndefined && v.kind != KindNull {
		return v.kind.String() + " '" + s + "'"
	}
	return v.kind.String()
}

func in(a []Value) bool {
	for _, c := range a[1:] {
		if equal(a[0], c) {
			return true
		}
	}
	return false
}

// text converts argument i to a string, or fails with an error naming the function.
func text(c *Call, a []Value, i int) (string, error) {
	s, ok := ToString(a[i])
	if !ok {
		return "", errorf(c.At, "%s() needs text for argument %d, not %s", c.Name, i+1, a[i].kind)
	}
	return s, nil
}

// textTest compares two strings case-insensitively with test.
func textTest(test func(s, part string) bool) func(*evaluator, *Call, []Value) (Value, error) {
	return func(_ *evaluator, c *Call, a []Value) (Value, error) {
		s, err := text(c, a, 0)
		if err != nil {
			return Value{}, err
		}
		part, err := text(c, a, 1)
		if err != nil {
			return Value{}, err
		}
		return Bool(test(Fold(s), Fold(part))), nil
	}
}

func textMap(f func(string) string) func(*evaluator, *Call, []Value) (Value, error) {
	return func(ev *evaluator, c *Call, a []Value) (Value, error) {
		s, err := text(c, a, 0)
		if err != nil {
			return Value{}, err
		}
		// Upper- and lower-casing can lengthen non-ASCII text by half, so check the result.
		out := f(s)
		if err := ev.checkText(c, len(out)); err != nil {
			return Value{}, err
		}
		return String(out), nil
	}
}

// checkText fails when a function is about to build a string longer than the text budget left.
func (ev *evaluator) checkText(c *Call, n int) error {
	if n > ev.maxText {
		err := errorf(c.At, "%s() would build %d characters, more than the %d left under the expanded text limit", c.Name, n, ev.maxText)
		ev.maxText = 0 // as spend does
		return err
	}
	return nil
}

func fnContainsValue(_ *evaluator, _ *Call, a []Value) (Value, error) {
	var elems []Value
	switch a[0].kind {
	case KindArray:
		elems = a[0].a
	case KindObject:
		elems = a[0].o.vals
	}
	// Each element converts a[1] to its own type: convert it once, not a long text once per
	// number or version element.
	num, isNum := ToNumber(a[1])
	ver, isVer := ToVersion(a[1])
	for _, e := range elems {
		b := a[1]
		switch e.kind {
		case KindNumber:
			if !isNum {
				continue
			}
			b = Number(num)
		case KindVersion:
			if !isVer {
				continue
			}
			b = Version(ver)
		}
		if equal(e, b) {
			return Bool(true), nil
		}
	}
	return Bool(false), nil
}

// fnReplace replaces every occurrence of old with new, case-sensitively.
func fnReplace(ev *evaluator, c *Call, a []Value) (Value, error) {
	var s [3]string
	for i := range s {
		var err error
		if s[i], err = text(c, a, i); err != nil {
			return Value{}, err
		}
	}
	if s[1] == "" {
		return String(s[0]), nil
	}
	n := strings.Count(s[0], s[1])
	if err := ev.checkText(c, len(s[0])+n*(len(s[2])-len(s[1]))); err != nil {
		return Value{}, err
	}
	return String(strings.ReplaceAll(s[0], s[1], s[2])), nil
}

func fnSplit(_ *evaluator, c *Call, a []Value) (Value, error) {
	s, err := text(c, a, 0)
	if err != nil {
		return Value{}, err
	}
	sep, err := text(c, a, 1)
	if err != nil {
		return Value{}, err
	}
	if sep == "" {
		return Array(String(s)), nil
	}
	if n := strings.Count(s, sep) + 1; n > MaxItems {
		return Value{}, errorf(c.At, "split() would make %d items; the limit is %d", n, MaxItems)
	}
	parts := strings.Split(s, sep)
	out := make([]Value, len(parts))
	for i, p := range parts {
		out[i] = String(p)
	}
	return Array(out...), nil
}

func fnJoin(ev *evaluator, c *Call, a []Value) (Value, error) {
	sep, err := text(c, a, 0)
	if err != nil {
		return Value{}, err
	}
	if a[1].kind != KindArray {
		s, err := text(c, a, 1)
		return String(s), err
	}
	parts := make([]string, len(a[1].a))
	size := 0
	for i, e := range a[1].a {
		s, ok := ToString(e)
		if !ok {
			return Value{}, errorf(c.At, "join() cannot join element %d, a %s", i, e.kind)
		}
		parts[i] = s
		size += len(s)
		if i > 0 {
			size += len(sep)
		}
	}
	if err := ev.checkText(c, size); err != nil {
		return Value{}, err
	}
	return String(strings.Join(parts, sep)), nil
}

// fnFormat replaces {0}, {1}, ... with the arguments; {{ and }} are literal braces.
func fnFormat(ev *evaluator, c *Call, a []Value) (Value, error) {
	pattern, err := text(c, a, 0)
	if err != nil {
		return Value{}, err
	}
	args := a[1:]
	var b strings.Builder
	for i := 0; i < len(pattern); {
		switch ch := pattern[i]; {
		case ch == '{' && strings.HasPrefix(pattern[i:], "{{"):
			b.WriteByte('{')
			i += 2
		case ch == '}' && strings.HasPrefix(pattern[i:], "}}"):
			b.WriteByte('}')
			i += 2
		case ch == '{':
			end := strings.IndexByte(pattern[i:], '}')
			if end < 0 {
				return Value{}, errorf(c.At, "format() pattern has '{' with no closing '}'")
			}
			idx := 0
			digits := pattern[i+1 : i+end]
			if digits == "" {
				return Value{}, errorf(c.At, "format() pattern has an empty placeholder '{}'")
			}
			for _, d := range digits {
				if d < '0' || d > '9' {
					return Value{}, errorf(c.At, "format() placeholder '{%s}' is not a number", digits)
				}
				idx = idx*10 + int(d-'0')
				if idx > len(args) {
					break
				}
			}
			if idx >= len(args) {
				return Value{}, errorf(c.At, "format() placeholder '{%s}' has no argument", digits)
			}
			s, ok := ToString(args[idx])
			if !ok {
				return Value{}, errorf(c.At, "format() cannot insert a %s; use convertToJson", args[idx].kind)
			}
			if err := ev.checkText(c, b.Len()+len(s)); err != nil {
				return Value{}, err
			}
			b.WriteString(s)
			i += end + 1
		case ch == '}':
			return Value{}, errorf(c.At, "format() pattern has '}' with no opening '{'; write '}}' for a brace")
		default:
			b.WriteByte(ch)
			i++
		}
		if err := ev.checkText(c, b.Len()); err != nil {
			return Value{}, err
		}
	}
	return String(b.String()), nil
}

func fnLength(_ *evaluator, c *Call, a []Value) (Value, error) {
	switch v := a[0]; v.kind {
	case KindString:
		return Number(float64(utf8.RuneCountInString(v.s))), nil
	case KindArray:
		return Number(float64(len(v.a))), nil
	case KindObject:
		return Number(float64(v.o.Len())), nil
	case KindUndefined, KindNull:
		return Number(0), nil
	default:
		return Value{}, errorf(c.At, "length() needs a string, array or object, not %s", v.kind)
	}
}

func fnCoalesce(_ *evaluator, _ *Call, a []Value) (Value, error) {
	for _, v := range a {
		if !v.IsNull() && !(v.kind == KindString && v.s == "") {
			return v, nil
		}
	}
	return String(""), nil
}

func fnConvertToJSON(ev *evaluator, c *Call, a []Value) (Value, error) {
	var b bytes.Buffer
	if !writeJSON(&b, a[0], ev.maxText) {
		err := errorf(c.At, "%s() would build more than the %d characters left under the expanded text limit", c.Name, ev.maxText)
		ev.maxText = 0 // as spend does
		return Value{}, err
	}
	return String(b.String()), nil
}

func fnCounter(ev *evaluator, c *Call, a []Value) (Value, error) {
	if ev.env.Counter == nil {
		return Value{}, errorf(c.At, "counter() is not available here")
	}
	prefix, err := text(c, a, 0)
	if err != nil {
		return Value{}, err
	}
	seed, ok := ToNumber(a[1])
	if !ok {
		return Value{}, errorf(c.At, "counter() needs a number seed, not %s", describe(a[1]))
	}
	n, err := ev.env.Counter.Counter(prefix, seed)
	if err != nil {
		return Value{}, errorf(c.At, "counter(): %v", err)
	}
	return Number(n), nil
}

func status(name string) func(*evaluator, *Call, []Value) (Value, error) {
	return func(ev *evaluator, c *Call, a []Value) (Value, error) {
		if ev.env.Status == nil {
			return Value{}, errorf(c.At, "%s() is not available here", c.Name)
		}
		names := make([]string, len(a))
		for i := range a {
			var err error
			if names[i], err = text(c, a, i); err != nil {
				return Value{}, err
			}
		}
		ok, err := ev.env.Status.Status(name, names)
		if err != nil {
			return Value{}, errorf(c.At, "%s(): %v", c.Name, err)
		}
		return Bool(ok), nil
	}
}
