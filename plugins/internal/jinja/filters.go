// SPDX-License-Identifier: Apache-2.0

package jinja

import (
	"encoding/base64"
	"errors"
	"fmt"
	"math"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Filters: default (d), mandatory, upper, lower, capitalize, title, trim, replace, join, length (count), first,
// last, int, float, string, bool, to_json, to_nice_json, to_yaml, to_nice_yaml, regex_replace, regex_search,
// b64encode, b64decode, basename, dirname, sort, unique, list, dict2items, items2dict, map, select, reject,
// selectattr, rejectattr, quote, indent.
//
// Tests: defined, undefined, none, string, number, integer, float, boolean, mapping, sequence, iterable, true,
// false, even, odd, divisibleby, eq (equalto, ==), ne (!=), lt (<), le (<=), gt (>), ge (>=), in, lower,
// upper, match, search.
//
// shortcut: no other filters (combine, regex_findall, split, dictsort, sum, min, max, round, abs, ...); add
// one when a task needs it.
type filter struct {
	params  []string // the argument names, in order
	more    bool     // takes more positional and any named arguments, and checks them itself
	lenient bool     // also runs on an undefined value
	fn      func(v any, a args) (any, error)
}

type test struct {
	n  int // the number of arguments
	fn func(v any, a []any) (bool, error)
}

var (
	filters map[string]*filter
	tests   map[string]*test
)

// args are a filter's arguments, by position or by name.
type args struct {
	pos   []any
	kw    map[string]any
	names []string
}

func (a args) has(i int) bool {
	if i < len(a.pos) {
		return true
	}
	_, ok := a.kw[a.names[i]]
	return ok
}

// get is argument i, or def when it is missing.
func (a args) get(i int, def any) any {
	if i < len(a.pos) {
		return a.pos[i]
	}
	if v, ok := a.kw[a.names[i]]; ok {
		return v
	}
	return def
}

func (a args) str(i int, def string) (string, error) {
	v := a.get(i, def)
	s, ok := v.(string)
	if !ok {
		return "", fmt.Errorf("argument %s must be a string, got %s", a.names[i], typeName(v))
	}
	return s, nil
}

func (a args) int(i int, def int64) (int64, error) {
	v := a.get(i, def)
	n, ok := v.(int64)
	if !ok {
		return 0, fmt.Errorf("argument %s must be an integer, got %s", a.names[i], typeName(v))
	}
	return n, nil
}

func (a args) required(i int) (string, error) {
	if !a.has(i) {
		return "", fmt.Errorf("argument %s is missing", a.names[i])
	}
	return a.str(i, "")
}

func callFilter(f *filter, v any, pos []any, kw map[string]any) (any, error) {
	if !f.more {
		if len(pos) > len(f.params) {
			return nil, fmt.Errorf("takes at most %d arguments, got %d", len(f.params), len(pos))
		}
		for k := range kw {
			i := slices.Index(f.params, k)
			if i < 0 {
				return nil, fmt.Errorf("has no argument %q", k)
			}
			if i < len(pos) {
				return nil, fmt.Errorf("argument %q is given twice", k)
			}
		}
	}
	return f.fn(v, args{pos, kw, f.params})
}

func runTest(t *test, v any, a []any) (bool, error) {
	if len(a) != t.n {
		return false, fmt.Errorf("takes %d arguments, got %d", t.n, len(a))
	}
	return t.fn(v, a)
}

func init() {
	text := func(f func(string) string) *filter {
		return &filter{fn: func(v any, _ args) (any, error) { return f(str(v)), nil }}
	}
	def := &filter{params: []string{"default_value", "boolean"}, lenient: true, fn: func(v any, a args) (any, error) {
		if _, ok := v.(undefined); ok || (truth(a.get(1, false)) && !truth(v)) {
			return a.get(0, ""), nil
		}
		return v, nil
	}}
	length := &filter{fn: func(v any, _ args) (any, error) {
		switch x := v.(type) {
		case string:
			return int64(utf8.RuneCountInString(x)), nil
		case []any:
			return int64(len(x)), nil
		case map[string]any:
			return int64(len(x)), nil
		}
		return nil, fmt.Errorf("object of type '%s' has no length", typeName(v))
	}}
	pair := []string{"key_name", "value_name"}
	filters = map[string]*filter{
		"default": def,
		"d":       def,
		"mandatory": {params: []string{"msg"}, lenient: true, fn: func(v any, a args) (any, error) {
			if u, ok := v.(undefined); ok {
				if m := a.get(0, nil); m != nil {
					return nil, errors.New(str(m))
				}
				return nil, errors.New(u.msg)
			}
			return v, nil
		}},
		"upper":      text(strings.ToUpper),
		"lower":      text(strings.ToLower),
		"capitalize": text(capitalize),
		"title":      text(title),
		"string":     text(func(s string) string { return s }),
		"basename":   text(basename),
		"dirname":    text(dirname),
		"quote":      text(shellQuote),
		"b64encode":  text(func(s string) string { return base64.StdEncoding.EncodeToString([]byte(s)) }),
		"b64decode": {fn: func(v any, _ args) (any, error) {
			b, err := base64.StdEncoding.DecodeString(strings.Join(strings.Fields(str(v)), ""))
			if err != nil {
				return nil, errors.New("the value is not valid base64")
			}
			return string(b), nil
		}},
		"trim": {params: []string{"chars"}, fn: func(v any, a args) (any, error) {
			if a.get(0, nil) == nil {
				return strings.TrimSpace(str(v)), nil
			}
			chars, err := a.str(0, "")
			return strings.Trim(str(v), chars), err
		}},
		"replace": {params: []string{"old", "new", "count"}, fn: func(v any, a args) (any, error) {
			if !a.has(0) || !a.has(1) {
				return nil, errors.New("needs the old and the new text")
			}
			n := int64(-1)
			if a.get(2, nil) != nil {
				var err error
				if n, err = a.int(2, -1); err != nil {
					return nil, err
				}
			}
			return replace(str(v), str(a.get(0, "")), str(a.get(1, "")), n)
		}},
		"join": {params: []string{"d", "attribute"}, fn: func(v any, a args) (any, error) {
			items, err := iterate(v)
			if err != nil {
				return nil, err
			}
			sep, attr := str(a.get(0, "")), a.get(1, nil)
			var b buf
			for i, it := range items {
				if attr != nil {
					if it = attrPath(it, str(attr)); need(it) != nil {
						return nil, need(it)
					}
				}
				if i > 0 {
					b.str(sep)
				}
				b.str(str(it))
			}
			return b.String(), nil
		}},
		"length": length,
		"count":  length,
		"first":  {fn: func(v any, _ args) (any, error) { return end(v, false) }},
		"last":   {fn: func(v any, _ args) (any, error) { return end(v, true) }},
		"int":    {params: []string{"default", "base"}, fn: toInt},
		"float": {params: []string{"default"}, fn: func(v any, a args) (any, error) {
			switch x := v.(type) {
			case int64:
				return float64(x), nil
			case float64:
				return x, nil
			case bool:
				if x {
					return 1.0, nil
				}
				return 0.0, nil
			case string:
				if f, err := strconv.ParseFloat(strings.TrimSpace(x), 64); err == nil {
					return f, nil
				}
			}
			return a.get(0, 0.0), nil
		}},
		"bool": {fn: func(v any, _ args) (any, error) {
			switch x := v.(type) {
			case bool:
				return x, nil
			case string:
				return slices.Contains([]string{"yes", "on", "1", "true"}, strings.ToLower(strings.TrimSpace(x))), nil
			case int64:
				return x == 1, nil
			case float64:
				return x == 1, nil
			}
			return false, nil
		}},
		// sort_keys is accepted for the same calls to work; keys are always sorted.
		"to_json":       {params: []string{"indent", "sort_keys"}, fn: func(v any, a args) (any, error) { return toJSON(v, a, -1) }},
		"to_nice_json":  {params: []string{"indent", "sort_keys"}, fn: func(v any, a args) (any, error) { return toJSON(v, a, 4) }},
		"to_yaml":       {params: []string{"indent"}, fn: func(v any, a args) (any, error) { return toYAML(v, a, 2) }},
		"to_nice_yaml":  {params: []string{"indent"}, fn: func(v any, a args) (any, error) { return toYAML(v, a, 4) }},
		"regex_replace": {params: []string{"regex", "replace", "ignorecase", "multiline", "count"}, fn: regexReplace},
		"regex_search":  {params: []string{"regex"}, more: true, fn: regexSearch},
		"sort":          {params: []string{"reverse", "case_sensitive", "attribute"}, fn: sortFilter},
		"unique": {params: []string{"case_sensitive", "attribute"}, fn: func(v any, a args) (any, error) {
			items, err := iterate(v)
			if err != nil {
				return nil, err
			}
			seen := map[string]bool{}
			var out []any
			for _, it := range items {
				k, err := sortKey(it, truth(a.get(0, false)), a.get(1, nil))
				if err != nil {
					return nil, err
				}
				if r := repr(k); !seen[r] {
					seen[r] = true
					out = append(out, it)
				}
			}
			return out, nil
		}},
		"list": {fn: func(v any, _ args) (any, error) {
			items, err := iterate(v)
			return slices.Clone(items), err
		}},
		"dict2items": {params: pair, fn: func(v any, a args) (any, error) {
			m, ok := v.(map[string]any)
			if !ok {
				return nil, fmt.Errorf("needs a dictionary, got %s", typeName(v))
			}
			kn, err := a.str(0, "key")
			if err != nil {
				return nil, err
			}
			vn, err := a.str(1, "value")
			if err != nil {
				return nil, err
			}
			out := make([]any, 0, len(m))
			for _, k := range sortedKeys(m) {
				out = append(out, map[string]any{kn: k, vn: m[k]})
			}
			return out, nil
		}},
		"items2dict": {params: pair, fn: func(v any, a args) (any, error) {
			l, ok := v.([]any)
			if !ok {
				return nil, fmt.Errorf("needs a list, got %s", typeName(v))
			}
			kn, err := a.str(0, "key")
			if err != nil {
				return nil, err
			}
			vn, err := a.str(1, "value")
			if err != nil {
				return nil, err
			}
			out := make(map[string]any, len(l))
			for _, it := range l {
				m, ok := it.(map[string]any)
				if !ok {
					return nil, fmt.Errorf("every item must be a dictionary, got %s", typeName(it))
				}
				k, hasK := m[kn]
				val, hasV := m[vn]
				if !hasK || !hasV {
					return nil, fmt.Errorf("an item has no %q or %q key", kn, vn)
				}
				out[str(k)] = val
			}
			return out, nil
		}},
		"map":        {more: true, fn: mapFilter},
		"select":     {more: true, fn: func(v any, a args) (any, error) { return selectFilter(v, a, false, true) }},
		"reject":     {more: true, fn: func(v any, a args) (any, error) { return selectFilter(v, a, false, false) }},
		"selectattr": {more: true, fn: func(v any, a args) (any, error) { return selectFilter(v, a, true, true) }},
		"rejectattr": {more: true, fn: func(v any, a args) (any, error) { return selectFilter(v, a, true, false) }},
		"indent":     {params: []string{"width", "first", "blank"}, fn: indent},
	}

	is := func(f func(v any) bool) *test {
		return &test{fn: func(v any, _ []any) (bool, error) { return f(v), nil }}
	}
	integer := func(f func(n int64) bool) *test {
		return &test{fn: func(v any, _ []any) (bool, error) {
			n, ok := v.(int64)
			if !ok {
				return false, fmt.Errorf("needs an integer, got %s", typeName(v))
			}
			return f(n), nil
		}}
	}
	eq := &test{n: 1, fn: func(v any, a []any) (bool, error) { return equal(v, a[0]), nil }}
	ne := &test{n: 1, fn: func(v any, a []any) (bool, error) { return !equal(v, a[0]), nil }}
	ord := func(op string) *test {
		return &test{n: 1, fn: func(v any, a []any) (bool, error) { return compare(op, v, a[0]) }}
	}
	lt, le, gt, ge := ord("<"), ord("<="), ord(">"), ord(">=")
	re := func(prefix string) *test {
		return &test{n: 1, fn: func(v any, a []any) (bool, error) {
			p, ok := a[0].(string)
			if !ok {
				return false, errors.New("the pattern must be a string")
			}
			r, err := compileRegex(prefix+"(?:"+p+")", false, false)
			if err != nil {
				return false, err
			}
			return r.MatchString(str(v)), nil
		}}
	}
	tests = map[string]*test{
		"defined":   is(func(v any) bool { _, u := v.(undefined); return !u }),
		"undefined": is(func(v any) bool { _, u := v.(undefined); return u }),
		"none":      is(func(v any) bool { return v == nil }),
		"string":    is(func(v any) bool { _, ok := v.(string); return ok }),
		"number":    is(func(v any) bool { _, _, _, ok := number(v); return ok }),
		"integer":   is(func(v any) bool { _, ok := v.(int64); return ok }),
		"float":     is(func(v any) bool { _, ok := v.(float64); return ok }),
		"boolean":   is(func(v any) bool { _, ok := v.(bool); return ok }),
		"mapping":   is(func(v any) bool { _, ok := v.(map[string]any); return ok }),
		"sequence":  is(func(v any) bool { _, err := iterate(v); return err == nil }),
		"iterable":  is(func(v any) bool { _, err := iterate(v); return err == nil }),
		"true":      is(func(v any) bool { return v == true }),
		"false":     is(func(v any) bool { return v == false }),
		"even":      integer(func(n int64) bool { return n%2 == 0 }),
		"odd":       integer(func(n int64) bool { return n%2 != 0 }),
		"divisibleby": {n: 1, fn: func(v any, a []any) (bool, error) {
			n, ok1 := v.(int64)
			d, ok2 := a[0].(int64)
			if !ok1 || !ok2 || d == 0 {
				return false, errors.New("needs integers and a divisor that is not 0")
			}
			return n%d == 0, nil
		}},
		"eq": eq, "equalto": eq, "==": eq,
		"ne": ne, "!=": ne,
		"lt": lt, "<": lt, "le": le, "<=": le, "gt": gt, ">": gt, "ge": ge, ">=": ge,
		"in":     {n: 1, fn: func(v any, a []any) (bool, error) { return contains(a[0], v) }},
		"lower":  is(func(v any) bool { s, ok := v.(string); return ok && s == strings.ToLower(s) }),
		"upper":  is(func(v any) bool { s, ok := v.(string); return ok && s == strings.ToUpper(s) }),
		"match":  re("^"),
		"search": re(""),
	}
}

// replace is Python's str.replace, refused when the result would pass maxOutput.
func replace(s, old, new string, n int64) (any, error) {
	if n < 0 || n > int64(len(s))+1 {
		n = -1
	}
	count := strings.Count(s, old)
	if n >= 0 && int64(count) > n {
		count = int(n)
	}
	if len(s)+count*(len(new)-len(old)) > maxOutput {
		return nil, fmt.Errorf("the value is larger than %d bytes", maxOutput)
	}
	return strings.Replace(s, old, new, int(n)), nil
}

// end is the first or last item of v; undefined when it is empty.
func end(v any, last bool) (any, error) {
	if s, ok := v.(string); ok {
		if s == "" {
			return undefined{"the string is empty"}, nil
		}
		r, _ := utf8.DecodeRuneInString(s)
		if last {
			r, _ = utf8.DecodeLastRuneInString(s)
		}
		return string(r), nil
	}
	items, err := iterate(v)
	if err != nil {
		return nil, err
	}
	if len(items) == 0 {
		return undefined{"the sequence is empty"}, nil
	}
	if last {
		return items[len(items)-1], nil
	}
	return items[0], nil
}

func toInt(v any, a args) (any, error) {
	def := a.get(0, int64(0))
	base, err := a.int(1, 10)
	if err != nil {
		return nil, err
	}
	if base < 2 || base > 36 {
		return nil, errors.New("the base must be from 2 to 36")
	}
	trunc := func(f float64) any {
		if math.IsNaN(f) || f >= math.MaxInt64 || f < math.MinInt64 {
			return def
		}
		return int64(f)
	}
	switch x := v.(type) {
	case int64:
		return x, nil
	case bool:
		if x {
			return int64(1), nil
		}
		return int64(0), nil
	case float64:
		return trunc(x), nil
	case string:
		s := strings.TrimSpace(x)
		if p := map[int64]string{16: "0x", 8: "0o", 2: "0b"}[base]; p != "" {
			s = strings.TrimPrefix(strings.ToLower(s), p)
		}
		if n, err := strconv.ParseInt(s, int(base), 64); err == nil {
			return n, nil
		}
		if f, err := strconv.ParseFloat(strings.TrimSpace(x), 64); err == nil {
			return trunc(f), nil
		}
	}
	return def, nil
}

func capitalize(s string) string {
	r, n := utf8.DecodeRuneInString(s)
	if n == 0 {
		return s
	}
	return string(unicode.ToTitle(r)) + strings.ToLower(s[n:])
}

// title starts each word with a capital and lowers the rest; words start after a space, -, (, {, [ or <.
func title(s string) string {
	var b strings.Builder
	start := true
	for _, r := range s {
		switch {
		case unicode.IsSpace(r) || strings.ContainsRune("-({[<", r):
			b.WriteRune(r)
			start = true
		case start:
			b.WriteRune(unicode.ToTitle(r))
			start = false
		default:
			b.WriteRune(unicode.ToLower(r))
		}
	}
	return b.String()
}

// basename and dirname split a path at its last "/", as Python's posixpath does.
// shortcut: Windows paths with "\" are not split; add a win_basename-style filter when WinTemplate needs one.
func basename(p string) string { return p[strings.LastIndexByte(p, '/')+1:] }

func dirname(p string) string {
	head := p[:strings.LastIndexByte(p, '/')+1]
	if head != strings.Repeat("/", len(head)) {
		head = strings.TrimRight(head, "/")
	}
	return head
}

// shellQuote quotes s for a POSIX shell, as Python's shlex.quote does.
func shellQuote(s string) string {
	if s == "" {
		return "''"
	}
	safe := func(r rune) bool {
		return r < utf8.RuneSelf && (isAlpha(byte(r)) || isDigit(byte(r)) || strings.ContainsRune("@%+=:,./-", r))
	}
	if strings.IndexFunc(s, func(r rune) bool { return !safe(r) }) < 0 {
		return s
	}
	return "'" + strings.ReplaceAll(s, "'", `'"'"'`) + "'"
}

func indent(v any, a args) (any, error) {
	var pad string
	switch w := a.get(0, int64(4)).(type) {
	case int64:
		if w < 0 || w > 1000 {
			return nil, errors.New("the width must be from 0 to 1000")
		}
		pad = strings.Repeat(" ", int(w))
	case string:
		pad = w
	default:
		return nil, fmt.Errorf("the width must be an integer or a string, got %s", typeName(w))
	}
	lines := strings.Split(str(v)+"\n", "\n")
	lines = lines[:len(lines)-1]
	var b buf
	if truth(a.get(1, false)) {
		b.str(pad)
	}
	for i, l := range lines {
		if i > 0 {
			b.str("\n")
			if l != "" && l != "\r" || truth(a.get(2, false)) {
				b.str(pad)
			}
		}
		b.str(l)
	}
	return b.String(), nil
}

// sortKey is what sort and unique compare: the item or its attribute, lowered unless caseSensitive.
func sortKey(it any, caseSensitive bool, attr any) (any, error) {
	if attr != nil {
		if it = attrPath(it, str(attr)); need(it) != nil {
			return nil, need(it)
		}
	}
	if s, ok := it.(string); ok && !caseSensitive {
		return strings.ToLower(s), nil
	}
	return it, nil
}

func sortFilter(v any, a args) (any, error) {
	items, err := iterate(v)
	if err != nil {
		return nil, err
	}
	keys := make([]any, len(items))
	for i, it := range items {
		if keys[i], err = sortKey(it, truth(a.get(1, false)), a.get(2, nil)); err != nil {
			return nil, err
		}
	}
	idx := make([]int, len(items))
	for i := range idx {
		idx[i] = i
	}
	reverse := truth(a.get(0, false))
	sort.SliceStable(idx, func(i, j int) bool {
		c, e := order(keys[idx[i]], keys[idx[j]])
		if e != nil {
			err = e
		}
		if reverse {
			return c > 0
		}
		return c < 0
	})
	if err != nil {
		return nil, err
	}
	out := make([]any, len(items))
	for i, k := range idx {
		out[i] = items[k]
	}
	return out, nil
}

func mapFilter(v any, a args) (any, error) {
	items, err := iterate(v)
	if err != nil {
		return nil, err
	}
	out := make([]any, len(items))
	if attr, ok := a.kw["attribute"]; ok {
		def, hasDef := a.kw["default"]
		for k := range a.kw {
			if k != "attribute" && k != "default" {
				return nil, fmt.Errorf("has no argument %q", k)
			}
		}
		if len(a.pos) > 0 {
			return nil, errors.New("takes a filter name or attribute=, not both")
		}
		for i, it := range items {
			if out[i] = attrPath(it, str(attr)); need(out[i]) != nil {
				if !hasDef {
					return nil, need(out[i])
				}
				out[i] = def
			}
		}
		return out, nil
	}
	if len(a.pos) == 0 {
		return nil, errors.New("needs a filter name or attribute=")
	}
	name, _ := a.pos[0].(string)
	f, ok := filters[name]
	if !ok {
		return nil, fmt.Errorf("unknown filter %q", name)
	}
	for i, it := range items {
		if out[i], err = callFilter(f, it, a.pos[1:], a.kw); err == nil {
			err = checkSize(out[i])
		}
		if err != nil {
			return nil, fmt.Errorf("%s: %w", name, err)
		}
	}
	return out, nil
}

func selectFilter(v any, a args, attr, keep bool) (any, error) {
	items, err := iterate(v)
	if err != nil {
		return nil, err
	}
	if len(a.kw) > 0 {
		return nil, errors.New("takes no named arguments")
	}
	pos, path := a.pos, ""
	if attr {
		if len(pos) == 0 {
			return nil, errors.New("needs an attribute name")
		}
		path, pos = str(pos[0]), pos[1:]
	}
	var t *test
	var name string
	if len(pos) > 0 {
		name, _ = pos[0].(string)
		if t = tests[name]; t == nil {
			return nil, fmt.Errorf("unknown test %q", name)
		}
		pos = pos[1:]
	}
	var out []any
	for _, it := range items {
		x := it
		if attr {
			x = attrPath(it, path)
		}
		var ok bool
		if t == nil {
			ok = truth(x)
		} else {
			if _, u := x.(undefined); u && name != "defined" && name != "undefined" {
				return nil, need(x)
			}
			if ok, err = runTest(t, x, pos); err != nil {
				return nil, fmt.Errorf("test %s: %w", name, err)
			}
		}
		if ok == keep {
			out = append(out, it)
		}
	}
	return out, nil
}

func compileRegex(p string, ignoreCase, multiline bool) (*regexp.Regexp, error) {
	flags := ""
	if ignoreCase {
		flags += "i"
	}
	if multiline {
		flags += "m"
	}
	if flags != "" {
		p = "(?" + flags + ")" + p
	}
	r, err := regexp.Compile(p)
	if err != nil {
		// shortcut: Go's regexp has no look-around or back-references; a pattern that needs them fails here.
		return nil, fmt.Errorf("bad regular expression: %v", err)
	}
	return r, nil
}

// pyReplacement turns a Python replacement (\1, \g<name>) into a Go one (${1}, ${name}).
func pyReplacement(r string) string {
	var b strings.Builder
	for i := 0; i < len(r); i++ {
		c := r[i]
		if c == '$' {
			b.WriteString("$$")
			continue
		}
		if c != '\\' || i+1 >= len(r) {
			b.WriteByte(c)
			continue
		}
		n := r[i+1]
		switch {
		case isDigit(n):
			j := i + 2
			if j < len(r) && isDigit(r[j]) {
				j++
			}
			b.WriteString("${" + r[i+1:j] + "}")
			i = j - 1
		case n == 'g' && i+2 < len(r) && r[i+2] == '<' && strings.IndexByte(r[i+3:], '>') >= 0:
			k := strings.IndexByte(r[i+3:], '>')
			b.WriteString("${" + r[i+3:i+3+k] + "}")
			i += 3 + k
		case n == 'n':
			b.WriteByte('\n')
			i++
		case n == 't':
			b.WriteByte('\t')
			i++
		case n == '\\':
			b.WriteByte('\\')
			i++
		default:
			b.WriteByte('\\')
		}
	}
	return b.String()
}

func regexReplace(v any, a args) (any, error) {
	p, err := a.required(0)
	if err != nil {
		return nil, err
	}
	repl, err := a.str(1, "")
	if err != nil {
		return nil, err
	}
	n, err := a.int(4, 0)
	if err != nil {
		return nil, err
	}
	r, err := compileRegex(p, truth(a.get(2, false)), truth(a.get(3, false)))
	if err != nil {
		return nil, err
	}
	if n <= 0 || n > int64(maxItems) {
		n = int64(maxItems) + 1
	}
	s, tmpl := str(v), pyReplacement(repl)
	matches := r.FindAllStringSubmatchIndex(s, int(n))
	if len(matches) > maxItems {
		return nil, fmt.Errorf("the pattern matches more than %d times", maxItems)
	}
	var b buf
	last := 0
	for _, m := range matches {
		b.str(s[last:m[0]])
		b.str(string(r.ExpandString(nil, tmpl, s, m)))
		last = m[1]
	}
	b.str(s[last:])
	return b.String(), nil
}

func regexSearch(v any, a args) (any, error) {
	p, err := a.required(0)
	if err != nil {
		return nil, err
	}
	for k := range a.kw {
		if k != "regex" && k != "ignorecase" && k != "multiline" {
			return nil, fmt.Errorf("has no argument %q", k)
		}
	}
	r, err := compileRegex(p, truth(a.kw["ignorecase"]), truth(a.kw["multiline"]))
	if err != nil {
		return nil, err
	}
	s := str(v)
	m := r.FindStringSubmatchIndex(s)
	groups := []any{}
	if len(a.pos) > 1 {
		groups = a.pos[1:]
	}
	if m == nil {
		return nil, nil
	}
	if len(groups) == 0 {
		return s[m[0]:m[1]], nil
	}
	out := make([]any, len(groups))
	for i, g := range groups {
		gs, _ := g.(string)
		idx := -1
		if name, ok := strings.CutPrefix(gs, `\g<`); ok && strings.HasSuffix(name, ">") {
			name = strings.TrimSuffix(name, ">")
			if idx = r.SubexpIndex(name); idx < 0 {
				idx, _ = strconv.Atoi(name)
			}
		} else if num, ok := strings.CutPrefix(gs, `\`); ok {
			if n, err := strconv.Atoi(num); err == nil {
				idx = n
			}
		}
		if idx < 0 || idx > r.NumSubexp() {
			return nil, fmt.Errorf("unknown group %s", repr(g))
		}
		if m[2*idx] >= 0 {
			out[i] = s[m[2*idx]:m[2*idx+1]]
		}
	}
	return out, nil
}

func toJSON(v any, a args, def int64) (any, error) {
	ind := def
	if x := a.get(0, nil); x != nil {
		n, ok := x.(int64)
		if !ok || n < 0 || n > 100 {
			return nil, errors.New("indent must be an integer from 0 to 100")
		}
		ind = n
	}
	var b buf
	writeJSON(&b, v, int(ind), 0)
	return b.String(), nil
}

// writeJSON writes v as Python's json.dumps does, with sorted keys; ind < 0 writes it on one line. Text other than
// ASCII is written as UTF-8, not as \u escapes.
func writeJSON(b *buf, v any, ind, level int) {
	newline := func(level int) {
		if ind >= 0 {
			b.str("\n")
			b.str(strings.Repeat(" ", ind*level))
		}
	}
	sep := ", "
	if ind >= 0 {
		sep = ","
	}
	switch x := v.(type) {
	case nil:
		b.str("null")
	case bool:
		b.str(strconv.FormatBool(x))
	case float64:
		switch {
		case math.IsNaN(x):
			b.str("NaN")
		case math.IsInf(x, 1):
			b.str("Infinity")
		case math.IsInf(x, -1):
			b.str("-Infinity")
		default:
			b.str(pyFloat(x))
		}
	case []any:
		if len(x) == 0 {
			b.str("[]")
			return
		}
		b.str("[")
		for i, it := range x {
			if i > 0 {
				b.str(sep)
			}
			newline(level + 1)
			writeJSON(b, it, ind, level+1)
		}
		newline(level)
		b.str("]")
	case map[string]any:
		if len(x) == 0 {
			b.str("{}")
			return
		}
		b.str("{")
		for i, k := range sortedKeys(x) {
			if i > 0 {
				b.str(sep)
			}
			newline(level + 1)
			b.str(jsonQuote(k))
			b.str(": ")
			writeJSON(b, x[k], ind, level+1)
		}
		newline(level)
		b.str("}")
	case string:
		b.str(jsonQuote(x))
	default:
		b.str(str(x))
	}
}

func jsonQuote(s string) string {
	var b strings.Builder
	b.WriteByte('"')
	for _, r := range s {
		switch r {
		case '"', '\\':
			b.WriteByte('\\')
			b.WriteRune(r)
		case '\n':
			b.WriteString(`\n`)
		case '\r':
			b.WriteString(`\r`)
		case '\t':
			b.WriteString(`\t`)
		default:
			if r < 0x20 || r == 0x7f {
				fmt.Fprintf(&b, `\u%04x`, r)
			} else {
				b.WriteRune(r)
			}
		}
	}
	b.WriteByte('"')
	return b.String()
}

// toYAML writes v in block style, with sorted keys and lists not indented under their key.
// shortcut: no line folding at 80 columns and no "..." after a lone scalar; enough for config files.
func toYAML(v any, a args, def int64) (any, error) {
	ind, err := a.int(0, def)
	if err != nil {
		return nil, err
	}
	if ind < 2 || ind > 100 {
		return nil, errors.New("indent must be from 2 to 100")
	}
	var b buf
	if isBlock(v) {
		yamlBlock(&b, v, 0, int(ind), false)
	} else {
		b.str(yamlScalar(v) + "\n")
	}
	return b.String(), nil
}

func isBlock(v any) bool {
	switch x := v.(type) {
	case []any:
		return len(x) > 0
	case map[string]any:
		return len(x) > 0
	}
	return false
}

// yamlBlock writes a list or dictionary at column col; first says its first line's indent is already written.
func yamlBlock(b *buf, v any, col, ind int, first bool) {
	pad := func() {
		if !first {
			b.str(strings.Repeat(" ", col))
		}
		first = false
	}
	child := func(v any, inMap bool) {
		switch {
		case !isBlock(v):
			b.str(" " + yamlScalar(v) + "\n")
		case !inMap:
			b.str(strings.Repeat(" ", ind-1))
			yamlBlock(b, v, col+ind, ind, true)
		default:
			b.str("\n")
			if _, isList := v.([]any); isList {
				yamlBlock(b, v, col, ind, false)
			} else {
				yamlBlock(b, v, col+ind, ind, false)
			}
		}
	}
	switch x := v.(type) {
	case map[string]any:
		for _, k := range sortedKeys(x) {
			pad()
			b.str(yamlScalar(k) + ":")
			child(x[k], true)
		}
	case []any:
		for _, it := range x {
			pad()
			b.str("-")
			child(it, false)
		}
	}
}

func yamlScalar(v any) string {
	switch x := v.(type) {
	case nil:
		return "null"
	case bool:
		return strconv.FormatBool(x)
	case float64:
		switch {
		case math.IsNaN(x):
			return ".nan"
		case math.IsInf(x, 1):
			return ".inf"
		case math.IsInf(x, -1):
			return "-.inf"
		}
		return pyFloat(x)
	case string:
		return yamlString(x)
	case []any:
		return "[]"
	case map[string]any:
		return "{}"
	}
	return str(v)
}

func yamlString(s string) string {
	if s == "" {
		return "''"
	}
	if strings.IndexFunc(s, func(r rune) bool { return r < 0x20 || r == 0x7f || r == utf8.RuneError }) >= 0 {
		return jsonQuote(s)
	}
	plain := !strings.ContainsRune("-?:,[]{}#&*!|>'\"%@` \t", rune(s[0])) &&
		!strings.HasSuffix(s, " ") && !strings.HasSuffix(s, ":") &&
		!strings.Contains(s, ": ") && !strings.Contains(s, " #") &&
		!slices.Contains([]string{"true", "false", "yes", "no", "on", "off", "null", "~", "y", "n"}, strings.ToLower(s)) &&
		!looksNumeric(s) && !strings.HasPrefix(strings.ToLower(s), ".inf") && !strings.HasPrefix(strings.ToLower(s), ".nan")
	if plain {
		return s
	}
	return "'" + strings.ReplaceAll(s, "'", "''") + "'"
}

// looksNumeric says whether a YAML reader could take s for a number, so it must be quoted.
func looksNumeric(s string) bool {
	t := strings.ReplaceAll(s, "_", "")
	if _, err := strconv.ParseFloat(t, 64); err == nil {
		return true
	}
	if _, err := strconv.ParseInt(t, 0, 64); err == nil {
		return true
	}
	return strings.Trim(s, "0123456789:.+-") == ""
}
