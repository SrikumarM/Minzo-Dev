// SPDX-License-Identifier: Apache-2.0

package jinja

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"
)

var testVars = map[string]any{
	"name":  "web",
	"n":     3,
	"f":     1.5,
	"t":     true,
	"none":  nil,
	"empty": "",
	"l":     []any{"a", "b"},
	"nums":  []any{3, 1, 2},
	"d":     map[string]any{"b": 2, "a": 1},
	"x":     map[string]any{"y": map[string]any{"z": "deep"}},
	"users": []any{map[string]any{"name": "ann", "on": true}, map[string]any{"name": "bob", "on": false}},
}

type tcase struct {
	src  string
	want string
	err  string // part of the error; empty when the render must work
	opt  Options
}

var cases = []tcase{
	// text, output and literals
	{src: "hello", want: "hello"},
	{src: "a\n", want: "a\n"},
	{src: "{{ name }}", want: "web"},
	{src: "{{ 1 + 2 * 3 }}|{{ 7 / 2 }}|{{ 7 // 2 }}|{{ -7 // 2 }}|{{ -7 % 3 }}|{{ 4 / 2 }}", want: "7|3.5|3|-4|2|2.0"},
	{src: "{{ 1.0 }} {{ 0.1 + 0.2 }} {{ 1e20 }} {{ 1.5e-7 }} {{ f * 2 }}", want: "1.0 0.30000000000000004 1e+20 1.5e-07 3.0"},
	{src: "{{ 'a' ~ 1 ~ true ~ none }}", want: "a1TrueNone"},
	{src: "[{{ none }}]", want: "[]"},
	{src: "{{ [1, 'a', none, true, 2.5] }}", want: "[1, 'a', None, True, 2.5]"},
	{src: "{{ {'b': 1, 'a': [true]} }}", want: "{'a': [True], 'b': 1}"},
	{src: "{{ (1, 2) }} {{ () }} {{ [1,] }}", want: "[1, 2] [] [1]"},
	{src: `{{ 'a\nb' }}|{{ "it's" }}|{{ 'x' "y" }}|{{ '\d' }}|{{ "\u00e9\x41" }}`, want: "a\nb|it's|xy|\\d|éA"},
	{src: "{{ '}}' }}", want: "}}"},
	{src: "{{ {'a': {'b': 1}}.a.b }}", want: "1"},
	// variables
	{src: "{{ x.y.z }} {{ x['y'].z }} {{ l[0] }}{{ l[-1] }}{{ l.1 }} {{ d.a }}", want: "deep deep abb 1"},
	{src: "{{ name[0] }}", want: "w"},
	// operators
	{src: "{{ 1 < 2 < 3 }} {{ 3 < 2 < 4 }} {{ 'b' in 'abc' }} {{ 2 not in [1] }} {{ not t }} {{ 1 == 1.0 }}", want: "True False True True False True"},
	{src: "{{ 'a' in d }} {{ 'b' == 'b' }} {{ [1, 2] == [1, 2] }} {{ 'a' != 'a' }} {{ 'a' < 'b' }}", want: "True True True False True"},
	{src: "{{ 0 or 'x' }} {{ 1 and 2 }} {{ empty or 'e' }} {{ none and 1 }}", want: "x 2 e "},
	{src: "{{ 'y' if t else 'n' }} {{ 'y' if not t else 'n' }}", want: "y n"},
	{src: "{{ [1] + [2] }} {{ 'a' + 'b' }} {{ -n }} {{ +f }} {{ n - 5 }}", want: "[1, 2] ab -3 1.5 -2"},
	{src: "{{ 1 + 2 ~ 3 }}", err: "unsupported operand"},
	// tests
	{src: "{{ missing is defined }} {{ missing is undefined }} {{ name is defined }} {{ missing is not defined }}", want: "False True True True"},
	{src: "{{ none is none }} {{ 4 is divisibleby 2 }} {{ 3 is odd }} {{ 3 is even }} {{ 'ab' is string }} {{ n is number }}", want: "True True True False True True"},
	{src: "{{ d is mapping }} {{ l is sequence }} {{ t is true }} {{ 3 is eq(3) }} {{ 2 is in [1, 2] }} {{ 'ab' is lower }}", want: "True True True True True True"},
	{src: "{{ 'abc' is match('b') }} {{ 'abc' is search('b') }} {{ 5 is gt 3 }} {{ x.y.q is defined }} {{ missing.q is defined }}", want: "False True True False False"},
	// if
	{src: "{% if n > 5 %}big{% elif n > 2 %}mid{% else %}small{% endif %}", want: "mid"},
	{src: "{% if false %}a{% elif false %}b{% else %}c{% endif %}", want: "c"},
	{src: "{% if empty %}a{% endif %}", want: ""},
	// for
	{src: "{% for x in l %}{{ loop.index }}{{ x }}{% if not loop.last %},{% endif %}{% endfor %}", want: "1a,2b"},
	{src: "{% for x in l %}{{ loop.index0 }}{{ loop.revindex }}{{ loop.revindex0 }}{{ loop.first }}{{ loop.length }};{% endfor %}", want: "021True2;110False2;"},
	{src: "{% for x in l %}{{ loop.previtem | default('-') }}{{ loop.nextitem | default('-') }}{% endfor %}", want: "-ba-"},
	{src: "{% for k, v in d.items() %}{{ k }}={{ v }};{% endfor %}", want: "a=1;b=2;"},
	{src: "{% for k in d %}{{ k }}{% endfor %} {% for c in 'hé' %}[{{ c }}]{% endfor %}", want: "ab [h][é]"},
	{src: "{% for x in [] %}x{% else %}empty{% endfor %}", want: "empty"},
	{src: "{% for x in [1, 2, 3, 4] if x is even %}{{ x }}{{ loop.length }}{% endfor %}", want: "2242"},
	{src: "{% for a in [1, 2] %}{% for b in [3] %}{{ a }}{{ b }}{{ loop.index }}{% endfor %}{{ loop.index }}{% endfor %}", want: "13112312"},
	{src: "{% for a, b in [[1, 2], [3, 4]] %}{{ a + b }}{% endfor %}", want: "37"},
	{src: "{% for a, b in [1] %}{% endfor %}", err: "cannot unpack"},
	// set
	{src: "{% set a = 3 %}{{ a * 2 }}", want: "6"},
	{src: "{% set a = 1 %}{% for x in [1] %}{% set a = 2 %}{{ a }}{% endfor %}{{ a }}", want: "21"},
	{src: "{% if true %}{% set a = 2 %}{% endif %}{{ a }}", want: "2"},
	{src: "{% set a, b = [1, 2] %}{{ b }}{{ a }}", want: "21"},
	{src: "{% set b %}hi {{ name }}{% endset %}[{{ b }}]", want: "[hi web]"},
	{src: "{% set name = 'other' %}{{ name }}", want: "other"},
	{src: "{% set u = missing %}{{ u is defined }}", want: "False"},
	// comments and raw
	{src: "a{# c #}b{# {{ x }} #}c", want: "abc"},
	{src: "{% raw %}{{ x }}{% if %}{% endraw %}", want: "{{ x }}{% if %}"},
	{src: "a {%- raw -%} b {%- endraw -%} c", want: "abc"},
	// whitespace control
	{src: "a  {%- if true -%}  b  {%- endif -%}  c", want: "abc"},
	{src: "a {{- ' x ' -}} b", want: "a x b"},
	{src: "a {#- c -#} b", want: "ab"},
	{src: "{% if true %}\nx\n{% endif %}\ny", want: "\nx\n\ny"},
	{src: "{% if true %}\nx\n{% endif %}\ny", want: "x\ny", opt: Options{TrimBlocks: true}},
	{src: "{% if true %}\r\nx\r\n{% endif %}\r\ny", want: "x\r\ny", opt: Options{TrimBlocks: true, NewlineSequence: "\r\n"}},
	{src: "{# c #}\nx", want: "x", opt: Options{TrimBlocks: true}},
	{src: "{{ 'v' }}\nx", want: "v\nx", opt: Options{TrimBlocks: true}},
	{src: "  {% if true %}\n  x\n  {% endif %}\n", want: "  x\n", opt: Options{TrimBlocks: true, LstripBlocks: true}},
	{src: "  {% if true %}x{% endif %}", want: "x", opt: Options{LstripBlocks: true}},
	{src: "a  {% if true %}x{% endif %}", want: "a  x", opt: Options{LstripBlocks: true}},
	{src: "  {%+ if true %}x{% endif %}", want: "  x", opt: Options{LstripBlocks: true}},
	{src: "{% if true +%}\nx{% endif %}", want: "\nx", opt: Options{TrimBlocks: true}},
	{src: "  {{ 'v' }}", want: "  v", opt: Options{LstripBlocks: true}},
	// delimiters and newlines
	{src: "[% if name %][[ name ]][[ l[0] ]][% endif %] {{ x }} <# c #>", want: "weba {{ x }} ",
		opt: Options{BlockStart: "[%", BlockEnd: "%]", VariableStart: "[[", VariableEnd: "]]", CommentStart: "<#", CommentEnd: "#>"}},
	{src: "a\nb{{ 'c\nd' }}", want: "a\r\nbc\nd", opt: Options{NewlineSequence: "\r\n"}},
	{src: "a\r\nb\rc", want: "a\nb\nc"},
	// methods
	{src: "{{ d.keys() }} {{ d.values() }} {{ d.get('a') }} {{ d.get('q', 9) }} {{ d.get('q') }}", want: "['a', 'b'] [1, 2] 1 9 "},
	{src: "{{ 'a,b'.split(',') }} {{ ' a b '.split() }} {{ ' x '.strip() }} {{ 'ab'.startswith('a') }} {{ 'ab'.upper() }}", want: "['a', 'b'] ['a', 'b'] x True AB"},
	// filters
	{src: "{{ missing | default('d') }} {{ missing | d('d') }} {{ '' | default('d', true) }}[{{ '' | default('d') }}] {{ name | default('d') }}", want: "d d d[] web"},
	{src: "{{ missing.a.b | default('chain') }} {{ x.nope | default('k') }}", want: "chain k"},
	{src: "{{ 'hello wORLD-foo' | title }} {{ 'hELLO' | capitalize }} {{ 'a' | upper }} {{ 'B' | lower }}", want: "Hello World-Foo Hello A b"},
	{src: "{{ 'aaa' | replace('a', 'b', 2) }} {{ 'abc' | replace('b', '') }}", want: "bba ac"},
	{src: "{{ [1, 2] | join(', ') }} {{ users | join(',', attribute='name') }} {{ l | join }}", want: "1, 2 ann,bob ab"},
	{src: "{{ 'héllo' | length }} {{ l | count }} {{ d | length }}", want: "5 2 2"},
	{src: "{{ l | first }}{{ l | last }} {{ 'xy' | first }} {{ [] | first | default('none') }}", want: "ab x none"},
	{src: "{{ '42' | int + 1 }} {{ 'x' | int }} {{ 'x' | int(7) }} {{ '3.9' | int }} {{ 'ff' | int(base=16) }} {{ '0x1F' | int(0, 16) }} {{ 2.7 | int }}", want: "43 0 7 3 255 31 2"},
	{src: "{{ '1.5' | float }} {{ 2 | float }} {{ 'x' | float }}", want: "1.5 2.0 0.0"},
	{src: "{{ 1 | string ~ 'a' }} {{ 'yes' | bool }} {{ 'No' | bool }} {{ 1 | bool }}", want: "1a True False True"},
	{src: "[{{ '  a  ' | trim }}] {{ 'xxaxx' | trim('x') }}", want: "[a] a"},
	{src: `{{ {'b': [1, 2.5, none, true], 'a': 'x"y'} | to_json }}`, want: `{"a": "x\"y", "b": [1, 2.5, null, true]}`},
	{src: "{{ {'a': [1], 'b': {}} | to_nice_json }}", want: "{\n    \"a\": [\n        1\n    ],\n    \"b\": {}\n}"},
	{src: "{{ [1] | to_json(indent=2) }}", want: "[\n  1\n]"},
	{src: "{{ {'a': [1, 'b'], 'c': {'d': 'yes'}, 'e': [], 'f': '', 'g': none, 'h': '1.5', 'i': 'a: b'} | to_yaml }}",
		want: "a:\n- 1\n- b\nc:\n  d: 'yes'\ne: []\nf: ''\ng: null\nh: '1.5'\ni: 'a: b'\n"},
	{src: "{{ [{'a': 1, 'b': 2}, [3, 4]] | to_yaml }}", want: "- a: 1\n  b: 2\n- - 3\n  - 4\n"},
	{src: "{{ [{'a': 1, 'b': 2}] | to_nice_yaml }}", want: "-   a: 1\n    b: 2\n"},
	{src: "{{ 'x\ny' | to_yaml }}", want: "\"x\\ny\"\n"},
	{src: "{{ 'abc123' | regex_replace('[0-9]+', 'N') }}", want: "abcN"},
	{src: `{{ 'k=v' | regex_replace('^(\\w+)=(\\w+)$', '\\2=\\1') }}`, want: "v=k"},
	{src: `{{ 'k=v' | regex_replace('(?P<a>\\w)=', '\\g<a>$') }}`, want: "k$v"},
	{src: "{{ 'AbA' | regex_replace('a', 'x', ignorecase=true) }} {{ 'aaa' | regex_replace('a', 'b', count=1) }}", want: "xbx baa"},
	{src: "{{ 'ab12' | regex_search('[0-9]+') }}|{{ 'ab' | regex_search('[0-9]') }}|{{ 'ab12' | regex_search('(a)(b)', '\\\\2') }}", want: "12||['b']"},
	{src: "{{ 'AB' | regex_search('b', ignorecase=true) }}", want: "B"},
	{src: "{{ 'hi' | b64encode }} {{ 'aGk=' | b64decode }}", want: "aGk= hi"},
	{src: "{{ '/a/b/c.txt' | basename }} {{ '/a/b/c.txt' | dirname }} [{{ '/a/' | basename }}] {{ '/a/' | dirname }} {{ '/' | dirname }} [{{ 'f' | dirname }}]", want: "c.txt /a/b [] /a / []"},
	{src: "{{ nums | sort }} {{ nums | sort(reverse=true) }} {{ ['b', 'A', 'c'] | sort }} {{ ['b', 'A'] | sort(case_sensitive=true) }}", want: "[1, 2, 3] [3, 2, 1] ['A', 'b', 'c'] ['A', 'b']"},
	{src: "{{ users | sort(attribute='name', reverse=true) | map(attribute='name') | list }}", want: "['bob', 'ann']"},
	{src: "{{ [1, 2, 1, 'a', 'A'] | unique }} {{ ['a', 'A'] | unique(case_sensitive=true) }}", want: "[1, 2, 'a'] ['a', 'A']"},
	{src: "{{ 'ab' | list }} {{ d | list }}", want: "['a', 'b'] ['a', 'b']"},
	{src: "{{ {'a': 1} | dict2items }} {{ {'a': 1} | dict2items('k', 'v') }}", want: "[{'key': 'a', 'value': 1}] [{'k': 'a', 'v': 1}]"},
	{src: "{{ [{'key': 'a', 'value': 1}] | items2dict }} {{ {'a': 1} | dict2items | items2dict }}", want: "{'a': 1} {'a': 1}"},
	{src: "{{ users | map(attribute='name') | join(',') }} {{ l | map('upper') | list }} {{ users | map(attribute='x', default=0) | list }}", want: "ann,bob ['A', 'B'] [0, 0]"},
	{src: "{{ ['a,b'] | map('replace', ',', ';') | first }}", want: "a;b"},
	{src: "{{ [1, 2, 3, 4] | select('even') | list }} {{ [0, 1, ''] | select | list }} {{ [1, 2, 3] | reject('odd') | list }} {{ [1, 5, 10] | select('gt', 3) | list }}", want: "[2, 4] [1] [2] [5, 10]"},
	{src: "{{ users | selectattr('on') | map(attribute='name') | list }} {{ users | rejectattr('name', 'eq', 'ann') | map(attribute='name') | list }}", want: "['ann'] ['bob']"},
	{src: "{{ users | selectattr('nope', 'defined') | list }}", want: "[]"},
	{src: `{{ "it's" | quote }} {{ 'abc' | quote }} {{ '' | quote }} {{ 'a b' | quote }}`, want: `'it'"'"'s' abc '' 'a b'`},
	{src: "{{ 'a\nb\n\nc' | indent(2) }}|{{ 'a\nb' | indent(2, true) }}|{{ 'a\n\nb' | indent('>', blank=true) }}", want: "a\n  b\n\n  c|  a\n  b|a\n>\n>b"},
	{src: "{{ 1 | mandatory }}", want: "1"},
	// errors and their lines
	{src: "a\n{{ missing }}", err: "line 2: 'missing' is undefined"},
	{src: "{{ x.nope }}", err: "line 1: 'dict object' has no attribute 'nope'"},
	{src: "{{ missing.a.b }}", err: "'missing' is undefined"},
	{src: "{{ missing | mandatory }}", err: "mandatory: 'missing' is undefined"},
	{src: "{{ missing | mandatory('set it') }}", err: "set it"},
	{src: "{{ missing | upper }}", err: "'missing' is undefined"},
	{src: "\n{% if missing %}{% endif %}", err: "line 2: 'missing' is undefined"},
	{src: "{% for x in missing %}{% endfor %}", err: "'missing' is undefined"},
	{src: "{% for x in 3 %}{% endfor %}", err: "'int' object is not iterable"},
	{src: "{{ [] | first }}", err: "the sequence is empty"},
	{src: "{{ 'a' if false }}", err: "no else part"},
	{src: "{{ 1 + 'a' }}", err: "unsupported operand types for +: 'int' and 'str'"},
	{src: "{{ 1 / 0 }}", err: "division by zero"},
	{src: "{{ 1 % 0 }}", err: "division by zero"},
	{src: "{{ 1.0 // 0 }}", err: "division by zero"},
	{src: "{{ 9223372036854775807 + 1 }}", err: "too big"},
	{src: "{{ 99999999999999999999 }}", err: "too big"},
	{src: "{{ 'a' < 1 }}", err: "cannot order"},
	{src: "{{ 1 in 'a' }}", err: "needs a string"},
	{src: "{% if x %}", err: "line 1: the endif tag is missing"},
	{src: "{% for x in l %}\n{% if x %}{% endfor %}", err: "line 2: unexpected endfor tag"},
	{src: "{% endif %}", err: "unexpected endif tag"},
	{src: "{% else %}", err: "unexpected else tag"},
	{src: "{% bogus %}", err: "unknown tag \"bogus\""},
	{src: "{{ x", err: "line 1: the tag is not closed"},
	{src: "{% if x", err: "the tag is not closed"},
	{src: "a\n{# x", err: "line 2: the comment is not closed"},
	{src: "{{ 'abc }}", err: "the string is not closed"},
	{src: "{{ }}", err: "expected a value, got the end of the tag"},
	{src: "{{ x | nofilter }}", err: "unknown filter \"nofilter\""},
	{src: "{{ x is nothing }}", err: "unknown test \"nothing\""},
	{src: "{{ 1 is divisibleby(1, 2) }}", err: "takes 1 arguments"},
	{src: "{% include 'a' %}", err: "the include tag is not supported"},
	{src: "{% macro m() %}{% endmacro %}", err: "the macro tag is not supported"},
	{src: "{% extends 'a' %}", err: "not supported"},
	{src: "{{ range(3) }}", err: "range() is not supported"},
	{src: "{{ l[1:2] }}", err: "slices are not supported"},
	{src: "{{ l[:2] }}", err: "slices are not supported"},
	{src: "{{ (1 }}", err: "unexpected \"}\""},
	{src: "{{ 1 ) }}", err: "unexpected \")\""},
	{src: "{{ 1 2 }}", err: "expected the end of the tag"},
	{src: "{{ $ }}", err: "unexpected character"},
	{src: "{% raw %}x", err: "no endraw tag"},
	{src: "{% for x in l recursive %}{% endfor %}", err: "recursive loops are not supported"},
	{src: "{% set a, b %}{% endset %}", err: "a set block takes one name"},
	{src: "{{ 'a' | replace('a') }}", err: "replace: needs the old and the new text"},
	{src: "{{ 'a' | upper(1) }}", err: "upper: takes at most 0 arguments, got 1"},
	{src: "{{ 'a' | join(x=1) }}", err: "join: has no argument \"x\""},
	{src: "{{ 'a' | join(',', d=',') }}", err: "given twice"},
	{src: "{{ 'a' | b64decode }}", err: "not valid base64"},
	{src: "{{ 'a' | regex_replace('(') }}", err: "bad regular expression"},
	{src: "{{ 'a' | regex_replace }}", err: "argument regex is missing"},
	{src: "{{ 'a' | regex_search('a', '\\\\3') }}", err: "unknown group"},
	{src: "{{ 'a' | int(base=1) }}", err: "base must be"},
	{src: "{{ 'a' | indent(100000) }}", err: "width must be"},
	{src: "{{ 1 | to_json(indent=1000) }}", err: "indent must be"},
	{src: "{{ 1 | dict2items }}", err: "needs a dictionary"},
	{src: "{{ [1] | items2dict }}", err: "must be a dictionary"},
	{src: "{{ [{'key': 1}] | items2dict }}", err: "has no"},
	{src: "{{ users | map(attribute='x') | list }}", err: "has no attribute 'x'"},
	{src: "{{ [1] | map('nofilter') | list }}", err: "unknown filter"},
	{src: "{{ [1] | select('nothing') | list }}", err: "unknown test"},
	{src: "{{ [1, 'a'] | sort }}", err: "cannot order"},
	{src: "{{ {1: 2} }}", err: "dictionary keys must be strings"},
	{src: "{{ d.nope() }}", err: "has no method nope()"},
	{src: "{{ d.items(1) }}", err: "items() takes 0 to 0 arguments"},
	{src: "{{ 1 is even(2) }}", err: "takes 0 arguments"},
	{src: "{{ 'a' is even }}", err: "needs an integer"},
	{src: "{{\n\n 1 + 'a' }}", err: "line 3: unsupported"},
	{src: "{{ x |\n upper(\n1) }}", err: "line 1: upper:"},
	{src: "{{" + strings.Repeat("(", 200) + "1" + strings.Repeat(")", 200) + "}}", err: "nested too deeply"},
	{src: strings.Repeat("{% if true %}", 200), err: "nested too deeply"},
	{src: "{{" + strings.Repeat("not ", 200) + "1 }}", err: "nested too deeply"},
	{src: "{{" + strings.Repeat("-", 200) + "1 }}", err: "nested too deeply"},
}

func TestRender(t *testing.T) {
	for _, c := range cases {
		got, err := Render(c.src, testVars, c.opt)
		if c.err != "" {
			if err == nil || !strings.Contains(err.Error(), c.err) {
				t.Errorf("Render(%q) error = %v, want one with %q (output %q)", c.src, err, c.err, got)
			}
			var e *Error
			if err != nil && !errors.As(err, &e) {
				t.Errorf("Render(%q) error %v is not an *Error", c.src, err)
			}
			continue
		}
		if err != nil || got != c.want {
			t.Errorf("Render(%q) = %q, %v; want %q", c.src, got, err, c.want)
		}
	}
}

func TestOptions(t *testing.T) {
	for _, o := range []Options{{NewlineSequence: "x"}, {VariableStart: "{%"}, {CommentStart: "{{"}, {BlockEnd: "\xff"}} {
		if _, err := Render("a", nil, o); err == nil {
			t.Errorf("Render with %+v worked, want an error", o)
		}
	}
}

func TestErrorLine(t *testing.T) {
	_, err := Render("a\nb\n{% for x in l %}\n{{ x + 1 }}\n{% endfor %}", testVars, Options{})
	var e *Error
	if !errors.As(err, &e) || e.Line != 4 {
		t.Fatalf("error = %v, want an *Error on line 4", err)
	}
}

func TestVars(t *testing.T) {
	type name string
	vars := map[string]any{"port": float64(8080), "ratio": 0.5, "num": json.Number("2"), "fl": json.Number("1.0"),
		"i": 3, "u": uint8(4), "s": []string{"a"}, "m": map[string]int{"k": 1}, "nm": name("n"), "p": new(int)}
	got, err := Render("{{ port }} {{ ratio }} {{ num }} {{ fl }} {{ i + u }} {{ s }} {{ m }} {{ nm }} {{ p }}"+
		"{% set port = 1 %}", vars, Options{})
	if want := "8080 0.5 2 1.0 7 ['a'] {'k': 1} n 0"; err != nil || got != want {
		t.Fatalf("got %q, %v; want %q", got, err, want)
	}
	if vars["port"] != float64(8080) {
		t.Fatalf("set changed the caller's map: %v", vars["port"])
	}
}

func TestLimits(t *testing.T) {
	defer func(o, s, i int) { maxOutput, maxSteps, maxItems = o, s, i }(maxOutput, maxSteps, maxItems)
	maxOutput, maxSteps, maxItems = 1000, 10000, 100
	for _, c := range []tcase{
		{src: "{% for a in l %}{% for b in l %}{% for c in l %}{{ name * 100 }}{% endfor %}{% endfor %}{% endfor %}", err: "unsupported operand"},
		{src: "{% set l = [1,2,3,4,5,6,7,8,9,10] %}{% for a in l %}{% for b in l %}{% for c in l %}xxxxxxxxxx{% endfor %}{% endfor %}{% endfor %}", err: "larger than 1000 bytes"},
		{src: "{% set l = [1,2,3,4,5,6,7,8,9,10] %}{% for a in l %}{% for b in l %}{% for c in l %}{% for d in l %}{% endfor %}{% endfor %}{% endfor %}{% endfor %}", err: "takes too long"},
		{src: "{% set s = 'aaaaaaaaaa' %}{% for a in [1,2,3,4,5,6,7] %}{% set s = s ~ s %}{% endfor %}", err: "larger than 1000 bytes"},
		{src: "{% set s = 'aaaaaaaaaa' %}{% for a in [1,2,3,4,5,6,7] %}{% set s = s + s %}{% endfor %}", err: "larger than 1000 bytes"},
		{src: "{% set s = [1] %}{% for a in [1,2,3,4,5,6,7,8] %}{% set s = s + s %}{% endfor %}", err: "more than 100 items"},
		{src: "{{ 'aaaaaaaaaa' | replace('a', '" + strings.Repeat("a", 110) + "') }}", err: "larger than 1000 bytes"},
		{src: "{% set s = '" + strings.Repeat("a", 100) + "' %}{{ [s, s, s, s, s, s, s, s, s, s, s] | join }}", err: "larger than 1000 bytes"},
		{src: "{% set b %}{% for a in [1,2,3,4,5,6,7,8,9,10] %}" + strings.Repeat("x", 110) + "{% endfor %}{% endset %}", err: "larger than 1000 bytes"},
	} {
		_, err := Render(c.src, testVars, Options{})
		var e *Error
		if err == nil || !strings.Contains(err.Error(), c.err) || !errors.As(err, &e) {
			t.Errorf("Render(%q) error = %v, want an *Error with %q", c.src, err, c.err)
		}
	}
}

func FuzzRender(f *testing.F) {
	for _, c := range cases {
		f.Add(c.src)
	}
	for _, s := range []string{"{%- raw +%}{{%}}{%- endraw -%}", "{{ {'a': [1, {'b': (2,)}]} | to_nice_yaml }}",
		"{% for k, v in d.items() if v > 1 %}{{ loop.index }}{% else %}e{% endfor %}", "{#- {{ #}{{ '\\u00' }}",
		"{{ users | selectattr('on') | map(attribute='name') | sort | unique | join(' ') | indent(2, true) }}"} {
		f.Add(s)
	}
	defer func(o, s int) { maxOutput, maxSteps = o, s }(maxOutput, maxSteps)
	maxOutput, maxSteps = 1<<16, 1<<16
	opts := []Options{{}, {TrimBlocks: true, LstripBlocks: true},
		{VariableStart: "[[", VariableEnd: "]]", BlockStart: "<%", BlockEnd: "%>", NewlineSequence: "\r\n"}}
	f.Fuzz(func(t *testing.T, src string) {
		lines := strings.Count(src, "\n") + 1
		for _, o := range opts {
			out, err := Render(src, testVars, o)
			if err == nil {
				if len(out) > maxOutput {
					t.Fatalf("output of %d bytes passed the limit", len(out))
				}
				continue
			}
			var e *Error
			if !errors.As(err, &e) || e.Line < 1 || e.Line > lines {
				t.Fatalf("Render(%q) error %v: want an *Error with a line from 1 to %d", src, err, lines)
			}
		}
	})
}
