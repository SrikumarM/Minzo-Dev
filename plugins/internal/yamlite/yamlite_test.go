// SPDX-License-Identifier: Apache-2.0

package yamlite

import (
	"encoding/json"
	"math"
	"reflect"
	"strings"
	"testing"
)

type m = map[string]any
type l = []any

func TestParse(t *testing.T) {
	cases := []struct {
		name, in string
		want     any
	}{
		{"empty", "", nil},
		{"only comments", "# a\n\n  # b\n", nil},
		{"doc start only", "---\n", nil},
		{"doc start and end", "---\na: 1\n...\n", m{"a": int64(1)}},
		{"bom crlf", "\xef\xbb\xbfa: 1\r\nb: two\r\n", m{"a": int64(1), "b": "two"}},
		{"map", "a: 1\nb: x y\n", m{"a": int64(1), "b": "x y"}},
		{"nested map", "a:\n  b:\n    c: 1\n  d: 2\ne: 3\n", m{"a": m{"b": m{"c": int64(1)}, "d": int64(2)}, "e": int64(3)}},
		{"seq", "- a\n- b\n", l{"a", "b"}},
		{"seq under key, same indent", "k:\n- a\n- b\nn: 1\n", m{"k": l{"a", "b"}, "n": int64(1)}},
		{"seq under key, indented", "k:\n  - a\n  - b\n", m{"k": l{"a", "b"}}},
		{"map in seq", "- a: 1\n  b: 2\n- c: 3\n", l{m{"a": int64(1), "b": int64(2)}, m{"c": int64(3)}}},
		{"seq in seq", "- - a\n  - b\n- c\n", l{l{"a", "b"}, "c"}},
		{"empty items", "-\n- \n-   # c\n", l{nil, nil, nil}},
		{"value next line", "a:\n  1\n", m{"a": int64(1)}},
		{"null forms", "a:\nb: ~\nc: null\nd: Null\ne: NULL\nf: \"\"\n", m{"a": nil, "b": nil, "c": nil, "d": nil, "e": nil, "f": ""}},
		{"bools", "a: true\nb: False\nc: TRUE\n", m{"a": true, "b": false, "c": true}},
		{"yaml 1.1 words are strings", "a: yes\nb: no\nc: on\nd: off\ne: y\n", m{"a": "yes", "b": "no", "c": "on", "d": "off", "e": "y"}},
		{"ints", "a: 12\nb: -3\nc: +4\nd: 0o17\ne: 0x1F\nf: 0755\ng: 1_000\n", m{"a": int64(12), "b": int64(-3), "c": int64(4), "d": int64(15), "e": int64(31), "f": int64(755), "g": "1_000"}},
		{"floats", "a: 1.5\nb: -.5\nc: 1e3\nd: 2.\ne: .inf\nf: -.Inf\n", m{"a": 1.5, "b": -0.5, "c": 1000.0, "d": 2.0, "e": math.Inf(1), "f": math.Inf(-1)}},
		{"not numbers", "a: 1.2.3\nb: 0x\nc: 12:30\nd: -0x1\ne: 1e\n", m{"a": "1.2.3", "b": "0x", "c": "12:30", "d": "-0x1", "e": "1e"}},
		{"int64 bounds", "a: 9223372036854775807\nb: -9223372036854775808\n", m{"a": int64(math.MaxInt64), "b": int64(math.MinInt64)}},
		{"keys are text", "1: a\ntrue: b\nnull: c\n\"q k\": d\n'x''y': e\n", m{"1": "a", "true": "b", "null": "c", "q k": "d", "x'y": "e"}},
		{"key space colon", "a : 1\n", m{"a": int64(1)}},
		{"comments", "a: 1 # one\n# full\nb: x#y\nc: http://h/p#frag\nd: 'q' # c\n", m{"a": int64(1), "b": "x#y", "c": "http://h/p#frag", "d": "q"}},
		{"colon in value", "a: b:c\nw: C:\\dir\\x\nu: x :y\n", m{"a": "b:c", "w": "C:\\dir\\x", "u": "x :y"}},
		{"plain indicators inside", "a: -1\nb: ?x\nc: :x\nd: a - b\ne: '-'\n", m{"a": int64(-1), "b": "?x", "c": ":x", "d": "a - b", "e": "-"}},
		{"tab separator", "a:\t1\nb: x\t# c\n", m{"a": int64(1), "b": "x"}},
		{"single quoted", "a: 'it''s # not'\nb: ''\nc: '\\n'\n", m{"a": "it's # not", "b": "", "c": `\n`}},
		{"double escapes", `a: "\0\a\b\t\	\n\v\f\r\e\ \"\/\\\N\_\L\P"` + "\n", m{"a": "\x00\a\b\t\t\n\v\f\r\x1b \"/\\\u0085\u00a0\u2028\u2029"}},
		{"hex escapes", `a: "\x41\u00e9\U0001F600"` + "\n", m{"a": "Aé😀"}},
		{"quoted multi-line", "a: \"one\n  two\n\n  three \"\nb: 'x\n  y'\n", m{"a": "one two\nthree ", "b": "x y"}},
		{"escaped line break", "a: \"ab \\\n   cd\\\n  \\ e\"\n", m{"a": "ab cd e"}},
		{"quoted trims around break", "a: \"x  \n   y\"\n", m{"a": "x y"}},
		{"plain multi-line", "a: one\n  two\n\n  three\nb: 1\n", m{"a": "one two\nthree", "b": int64(1)}},
		{"plain multi-line in seq", "- one\n  two\n- three\n", l{"one two", "three"}},
		{"plain multi-line stops at comment", "a: one # c\n  # d\nb: 2\n", m{"a": "one", "b": int64(2)}},
		{"literal", "a: |\n  one\n    two\n\n  three\nb: 1\n", m{"a": "one\n  two\n\nthree\n", "b": int64(1)}},
		{"literal strip", "a: |-\n  one\n\n\nb: 1\n", m{"a": "one", "b": int64(1)}},
		{"literal keep", "a: |+\n  one\n\n\nb: 1\n", m{"a": "one\n\n\n", "b": int64(1)}},
		{"literal keep at end", "a: |+\n  one\n\n", m{"a": "one\n\n"}},
		{"literal no final break", "a: |\n  one", m{"a": "one"}},
		{"literal indent digit", "a: |2\n    x\n  y\n", m{"a": "  x\ny\n"}},
		{"literal digit and chomp", "a: |-1\n  x\n", m{"a": " x"}},
		{"literal chomp and digit", "a: |1-\n  x\n", m{"a": " x"}},
		{"literal keeps hash", "a: |\n  # not a comment\n# a comment\nb: 1\n", m{"a": "# not a comment\n", "b": int64(1)}},
		{"literal empty", "a: |\nb: 1\n", m{"a": "", "b": int64(1)}},
		{"literal in seq", "- |\n  x\n- y\n", l{"x\n", "y"}},
		{"literal root", "--- |\n  x\n", "x\n"},
		{"folded", "a: >\n  one\n  two\n\n  three\n    more\n  four\n", m{"a": "one two\nthree\n  more\nfour\n"}},
		{"folded strip", "a: >-\n  one\n  two\n", m{"a": "one two"}},
		{"folded leading empty", "a: >\n\n  one\n", m{"a": "\none\n"}},
		{"flow seq", "a: [1, two, 'three', \"four\", [5], {six: 6}]\n", m{"a": l{int64(1), "two", "three", "four", l{int64(5)}, m{"six": int64(6)}}}},
		{"flow empty", "a: []\nb: {}\n", m{"a": l{}, "b": m{}}},
		{"flow trailing comma", "a: [1, 2,]\nb: {x: 1,}\n", m{"a": l{int64(1), int64(2)}, "b": m{"x": int64(1)}}},
		{"flow multi-line", "a: [\n  1, # one\n  2\n]\nb: {\n  x: 1,\n  y: [a,\n b]\n}\n", m{"a": l{int64(1), int64(2)}, "b": m{"x": int64(1), "y": l{"a", "b"}}}},
		{"flow map no value", "a: {x, y: , z: 1}\n", m{"a": m{"x": nil, "y": nil, "z": int64(1)}}},
		{"flow json style", `{"a":1,"b":[true,null,"x"],"c":{"d":-1.5}}` + "\n", m{"a": int64(1), "b": l{true, nil, "x"}, "c": m{"d": -1.5}}},
		{"flow colon in plain", "a: {u: http://x:80/p, k:v}\n", m{"a": m{"u": "http://x:80/p", "k:v": nil}}},
		{"flow root seq", "[a, b]", l{"a", "b"}},
		{"seq item flow", "- [a]\n- {b: 1}\n", l{l{"a"}, m{"b": int64(1)}}},
		{"map on --- line", "--- a: 1\n", m{"a": int64(1)}},
		{"indented root", "  a: 1\n  b: 2\n", m{"a": int64(1), "b": int64(2)}},
		{"value after comment line", "a:\n  # c\n  b: 1\n", m{"a": m{"b": int64(1)}}},
		{"root scalar", "hello world\n", "hello world"},
		{"unicode", "名前: 値\n", m{"名前": "値"}},
		{"nul in value", "a: x\x00y\n", m{"a": "x\x00y"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got, err := Parse([]byte(c.in))
			if err != nil {
				t.Fatalf("Parse(%q): %v", c.in, err)
			}
			if !reflect.DeepEqual(got, c.want) {
				t.Fatalf("Parse(%q)\n got %#v\nwant %#v", c.in, got, c.want)
			}
		})
	}
}

func TestNaN(t *testing.T) {
	for _, s := range []string{".nan", ".NaN", ".NAN"} {
		v, err := Parse([]byte("a: " + s))
		if f, ok := v.(map[string]any)["a"].(float64); err != nil || !ok || !math.IsNaN(f) {
			t.Errorf("%s: %v, %v", s, v, err)
		}
	}
}

func TestErrors(t *testing.T) {
	cases := []struct{ name, in, want string }{
		{"anchor", "a: &x 1\n", "anchors"},
		{"alias", "a: *x\n", "anchors"},
		{"anchor in seq", "- &a x\n", "anchors"},
		{"anchor in flow", "a: [&x 1]\n", "anchors"},
		{"tag", "a: !!str 1\n", "tags"},
		{"custom tag", "a: !vault |\n  x\n", "tags"},
		{"complex key", "? a\n: b\n", "complex keys"},
		{"directive", "%YAML 1.2\n---\na: 1\n", "directives"},
		{"two docs", "a: 1\n---\nb: 2\n", "second document"},
		{"two docs after end", "a: 1\n...\n---\nb: 2\n", "second document"},
		{"text after end", "a: 1\n...\nb: 2\n", "unexpected text"},
		{"dup key", "a: 1\nb: 2\na: 3\n", `"a" is there twice`},
		{"dup key flow", "a: {x: 1, x: 2}\n", "twice"},
		{"dup key quoted", "a: 1\n'a': 2\n", "twice"},
		{"tab indent", "a:\n\tb: 1\n", "tab"},
		{"bad indent", "a:\n    b: 1\n  c: 2\n", "bad indentation"},
		{"bad indent deeper", "a: 1\n  b: 2\n", "mapping is not allowed"},
		{"map on key line", "a: b: c\n", "mapping"},
		{"seq on key line", "a: - b\n", "sequence cannot start"},
		{"seq item in map", "a: 1\n- b\n", "sequence item is not allowed"},
		{"key without colon", "a: 1\nb\n", "expected ':'"},
		{"missing key", ": x\n", "key is missing"},
		{"int overflow", "a: 9223372036854775808\n", "out of range"},
		{"hex overflow", "a: 0xFFFFFFFFFFFFFFFF\n", "out of range"},
		{"float overflow", "a: 1e400\n", "out of range"},
		{"unclosed double", "a: \"x\nb: 1\n", "not closed"},
		{"unclosed single", "a: 'x\n", "not closed"},
		{"unclosed flow", "a: [1, 2\n", "not closed"},
		{"unclosed flow map", "a: {x: 1\n", "not closed"},
		{"flow pair in seq", "a: [x: 1]\n", "inside [ ]"},
		{"flow no comma", "a: [1 2, {x: 1} y]\n", "expected , or ]"},
		{"flow empty entry", "a: [1,,2]\n", "empty entry"},
		{"flow complex key", "a: {[x]: 1}\n", "key is not supported"},
		{"flow key at block", "{a: 1}: x\n", "key is not supported"},
		{"flow dash", "a: [- x]\n", "not allowed inside"},
		{"flow block scalar", "a: [|]\n", "block scalar"},
		{"text after flow", "a: [1] x\n", "unexpected text"},
		{"text after quote", "a: 'x' y\n", "unexpected text"},
		{"quote then hash", "a: 'x'#y\n", "unexpected text"},
		{"bad escape", `a: "\q"` + "\n", "unknown escape"},
		{"short hex escape", `a: "\x4"`, "hex digits"},
		{"bad unicode escape", `a: "\uZZZZ"` + "\n", "hex digits"},
		{"surrogate escape", `a: "\uD800"` + "\n", "valid character"},
		{"bad block header", "a: |x\n  y\n", "block scalar header"},
		{"text after block header", "a: | x\n  y\n", "after the block scalar header"},
		{"marker in quote", "a: \"x\n---\n\"\n", "document marker"},
		{"marker in flow", "a: [1,\n---\n]\n", "document marker"},
		{"reserved at", "a: @x\n", "cannot start with @"},
		{"reserved backtick", "a: `x`\n", "cannot start with `"},
		{"stray bracket", "a: ]\n", "unexpected ]"},
		{"invalid utf8", "a: \xff\n", "UTF-8"},
		{"multi-line key", "\"a\nb\": 1\n", "mapping is not allowed"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			v, err := Parse([]byte(c.in))
			if err == nil {
				t.Fatalf("Parse(%q) = %#v, want an error with %q", c.in, v, c.want)
			}
			if !strings.Contains(err.Error(), c.want) || !strings.HasPrefix(err.Error(), "line ") {
				t.Fatalf("Parse(%q): error %q, want it to name the line and contain %q", c.in, err, c.want)
			}
		})
	}
}

func TestErrorLine(t *testing.T) {
	_, err := Parse([]byte("a: 1\nb: 2\n\nc: &x 3\n"))
	if e, ok := err.(*Error); !ok || e.Line != 4 {
		t.Fatalf("err = %v, want line 4", err)
	}
}

func TestDepth(t *testing.T) {
	ok := strings.Repeat("[", MaxDepth) + strings.Repeat("]", MaxDepth)
	if _, err := Parse([]byte(ok)); err != nil {
		t.Fatalf("depth %d: %v", MaxDepth, err)
	}
	for name, in := range map[string]string{
		"flow seq":  strings.Repeat("[", 100000),
		"flow map":  strings.Repeat("{a: ", 100000),
		"block map": deepBlock(MaxDepth + 1),
		"block seq": strings.Repeat("- ", 100000) + "x\n",
	} {
		if _, err := Parse([]byte(in)); err == nil || !strings.Contains(err.Error(), "deeper than") {
			t.Errorf("%s: err = %v, want the depth error", name, err)
		}
	}
	if _, err := Parse([]byte(deepBlock(MaxDepth))); err != nil {
		t.Errorf("block depth %d: %v", MaxDepth, err)
	}
}

func deepBlock(n int) string {
	var b strings.Builder
	for i := range n {
		b.WriteString(strings.Repeat(" ", i) + "k:\n")
	}
	b.WriteString(strings.Repeat(" ", n) + "v\n")
	return b.String()
}

func FuzzParse(f *testing.F) {
	for _, s := range []string{
		"a: 1\nb: [x, {y: z}]\nc: |\n  t\n", "- a: 1\n  b: 'q''q'\n", "k:\n- a\n- b\n",
		`{"a": "\u00e9\x41", "b": [1.5, -2, null]}`, "a: >-\n  x\n\n  y\n", "a: \"x\\\n  y\"\n",
		"--- a\n...\n", strings.Repeat("[", 10000), strings.Repeat("- ", 1000), "a: &x 1\n", "? a\n",
		"a:\n\tb\n", "a: 'x\n", "a: [1,\n#c\n 2]\n", "a: |+2\n   x\n\n",
	} {
		f.Add([]byte(s))
	}
	f.Fuzz(func(t *testing.T, b []byte) {
		v, err := Parse(b)
		if err != nil {
			if _, ok := err.(*Error); !ok {
				t.Fatalf("error of type %T: %v", err, err)
			}
			return
		}
		if depth(v) > MaxDepth {
			t.Fatalf("nesting %d past MaxDepth", depth(v))
		}
		if !hasNonFinite(v) {
			if _, err := json.Marshal(v); err != nil {
				t.Fatalf("result does not encode as JSON: %v", err)
			}
		}
	})
}

func depth(v any) int {
	d := 0
	switch v := v.(type) {
	case []any:
		for _, e := range v {
			d = max(d, depth(e))
		}
		return d + 1
	case map[string]any:
		for _, e := range v {
			d = max(d, depth(e))
		}
		return d + 1
	}
	return 0
}

func hasNonFinite(v any) bool {
	switch v := v.(type) {
	case float64:
		return math.IsInf(v, 0) || math.IsNaN(v)
	case []any:
		for _, e := range v {
			if hasNonFinite(e) {
				return true
			}
		}
	case map[string]any:
		for _, e := range v {
			if hasNonFinite(e) {
				return true
			}
		}
	}
	return false
}
