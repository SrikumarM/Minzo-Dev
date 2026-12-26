// SPDX-License-Identifier: Apache-2.0

package expr

import (
	"runtime"
	"strings"
	"testing"
	"time"
)

// evalWith parses src and evaluates it at runtime with names.
func evalWith(t *testing.T, src string, names map[string]Value) (Value, error) {
	t.Helper()
	n, err := Parse(src)
	if err != nil {
		t.Fatal(err)
	}
	return Eval(n, &Env{Mode: Runtime, Names: func(name string) (Value, bool) {
		v, ok := names[strings.ToLower(name)]
		return v, ok
	}})
}

func manyStrings(n int, s string) Value {
	vs := make([]Value, n)
	for i := range vs {
		vs[i] = String(s)
	}
	return Array(vs...)
}

// TestWildcardSpendsTheBudget: each '.*' and each property read after it costs one per element,
// so a short chain over a long list stops at the text limit instead of copying the list per link.
func TestWildcardSpendsTheBudget(t *testing.T) {
	names := map[string]Value{"l": manyStrings(100_000, "a")}
	for _, src := range []string{
		"l" + strings.Repeat(".a", 300),
		"l" + strings.Repeat(".*", 300),
		"l" + strings.Repeat("[0]", 300),
	} {
		src = strings.Replace(src, "l", "l.*", 1)
		if _, err := evalWith(t, src, names); err == nil || !strings.Contains(err.Error(), "left under the expanded text limit") {
			t.Errorf("%.20s...: got %v, want the expanded text limit error", src, err)
		}
	}
	// Honest use still works, and a filter over an object still sees its values.
	o := NewObject()
	o.Set("x", obj("name", String("one")))
	o.Set("y", obj("name", String("two")))
	names = map[string]Value{"l": Array(obj("name", String("a")), obj("name", String("b"))), "o": ObjectOf(o)}
	for src, want := range map[string]string{
		"join(',', l.*.name)":                   "a,b",
		"join(',', o.*.name)":                   "one,two",
		"containsValue(l.*.name, 'B')":          "True",
		"length(l.*)":                           "2",
		"join(',', split('a,b', ',').*)":        "a,b",
		"join(',', o.*[format('na{0}', 'me')])": "one,two",
	} {
		v, err := evalWith(t, src, names)
		if err != nil {
			t.Errorf("%s: %v", src, err)
			continue
		}
		if got, _ := ToString(v); got != want {
			t.Errorf("%s: got %q, want %q", src, got, want)
		}
	}
}

// TestComputedKeySpendsTheBudget: an index key computed from a long value costs its length.
func TestComputedKeySpendsTheBudget(t *testing.T) {
	names := map[string]Value{"k": String(strings.Repeat("k", 1000)), "o": obj("a", String("1"))}
	n, _ := Parse("o[k]")
	if _, err := Eval(n, &Env{Names: func(name string) (Value, bool) { v, ok := names[name]; return v, ok }, MaxText: 999}); err == nil ||
		!strings.Contains(err.Error(), "'[ ]' would read more than the 999 characters left") {
		t.Fatalf("got %v, want the computed key to pass the budget", err)
	}
}

// TestSpentBudgetStaysSpent: a call that passes the budget empties it, so a caller that carries
// the budget on cannot have the next evaluation walk the same long argument again for free.
func TestSpentBudgetStaysSpent(t *testing.T) {
	names := func(n string) (Value, bool) { return String(strings.Repeat("a", 5000)), n == "x" }
	n, _ := Parse("contains(x, 'b')")
	env := &Env{Names: names, MaxText: 1000}
	if _, err := Eval(n, env); err == nil || env.Built != 1000 {
		t.Fatalf("got %v, built %d; want an error and the whole budget spent", err, env.Built)
	}
}

// TestMembershipDoesNotRepeatWork: in(), notIn() and containsValue() compare one long text with
// many elements without folding or parsing it once per element.
func TestMembershipDoesNotRepeatWork(t *testing.T) {
	long := String(strings.Repeat("a", 1<<20))
	names := map[string]Value{"s": long, "l": manyStrings(200, "a"), "lb": manyStrings(10, strings.Repeat("A", 1<<20-1)+"b")}
	for _, src := range []string{
		"containsValue(l, s)",
		"in(s" + strings.Repeat(", 'a'", 200) + ")",
		"notIn(s" + strings.Repeat(", 'a'", 200) + ")",
	} {
		var before, after runtime.MemStats
		runtime.ReadMemStats(&before)
		if _, err := evalWith(t, src, names); err != nil {
			t.Fatalf("%.30s: %v", src, err)
		}
		runtime.ReadMemStats(&after)
		// Folding the 1 MB text per element would allocate 200 MB.
		if got := after.TotalAlloc - before.TotalAlloc; got > 20<<20 {
			t.Errorf("%.30s allocated %d MB", src, got>>20)
		}
	}
	// Equal lengths still compare in full, case-insensitively.
	v, err := evalWith(t, "containsValue(lb, s)", names)
	if err != nil || v.BoolValue() {
		t.Fatalf("got %v %v, want false", v.BoolValue(), err)
	}
	names["s"] = String(strings.Repeat("a", 1<<20-1) + "B")
	if v, err := evalWith(t, "containsValue(lb, s)", names); err != nil || !v.BoolValue() {
		t.Fatalf("got %v %v, want true", v.BoolValue(), err)
	}

	// A list of numbers parses a long text once, not once per number.
	nums := make([]Value, 2000)
	for i := range nums {
		nums[i] = Number(float64(i))
	}
	names = map[string]Value{"n": Array(nums...), "s": String(strings.Repeat("1", 1<<20))}
	start := time.Now()
	if v, err := evalWith(t, "containsValue(n, s)", names); err != nil || v.BoolValue() {
		t.Fatalf("got %v %v, want false", v.BoolValue(), err)
	}
	if d := time.Since(start); d > time.Second {
		t.Errorf("containsValue over 2,000 numbers took %v", d)
	}
	names["s"] = String(" 1999 ")
	if v, err := evalWith(t, "containsValue(n, s)", names); err != nil || !v.BoolValue() {
		t.Fatalf("got %v %v, want true", v.BoolValue(), err)
	}
	names["v"], names["s"] = Array(Version([]int{1, 2, 3})), String("1.2.3")
	if v, err := evalWith(t, "containsValue(v, s)", names); err != nil || !v.BoolValue() {
		t.Fatalf("version: got %v %v, want true", v.BoolValue(), err)
	}
}

// TestExpandMacrosCap: a short text that names a long value many times is returned as written.
func TestExpandMacrosCap(t *testing.T) {
	v := strings.Repeat("x", 1<<20)
	lookup := func(name string) (string, bool) { return v, name == "v" }
	in := strings.Repeat("$(v)", 30) // 30 MB expanded
	if got := ExpandMacros(in, lookup); got != in {
		t.Fatalf("got %d characters, want the text as written", len(got))
	}
	in = strings.Repeat("$(v)", 15)
	if got := ExpandMacros(in, lookup); len(got) != 15<<20 {
		t.Fatalf("got %d characters, want 15 MB under the cap", len(got))
	}
}
