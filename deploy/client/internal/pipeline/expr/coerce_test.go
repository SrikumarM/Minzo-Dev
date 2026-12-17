// SPDX-License-Identifier: Apache-2.0

package expr

import (
	"bytes"
	"math"
	"testing"
)

// TestConversions covers each cell of the conversion table in docs/expressions.md, with the
// KTD13 defaults for its TBD cells.
func TestConversions(t *testing.T) {
	arr, ob, ver := strs("a"), obj("k", String("v")), Version([]int{1, 2, 3})
	type conv struct {
		name string
		got  func() (string, bool)
		want string
		ok   bool
	}
	num := func(v Value) func() (string, bool) {
		return func() (string, bool) { n, ok := ToNumber(v); return FormatNumber(n), ok }
	}
	str := func(v Value) func() (string, bool) { return func() (string, bool) { return ToString(v) } }
	ver2 := func(v Value) func() (string, bool) {
		return func() (string, bool) { p, ok := ToVersion(v); return formatVersion(p), ok }
	}
	tests := []conv{
		{"string to number", num(String("42")), "42", true},
		{"string with spaces to number", num(String(" 2.5 ")), "2.5", true},
		{"padded string to number", num(String("01")), "1", true},
		{"empty string to number is 0", num(String("")), "0", true},
		{"text to number fails", num(String("abc")), "0", false},
		{"exponent string to number fails", num(String("1e3")), "0", false},
		{"hex string to number fails", num(String("0x10")), "0", false},
		{"true to number", num(Bool(true)), "1", true},
		{"false to number", num(Bool(false)), "0", true},
		{"null to number", num(Null()), "0", true},
		{"array to number fails", num(arr), "0", false},
		{"object to number fails", num(ob), "0", false},
		{"version to number fails", num(ver), "0", false},
		{"whole number to string", str(Number(10)), "10", true},
		{"fraction to string", str(Number(2.5)), "2.5", true},
		{"negative to string", str(Number(-3)), "-3", true},
		{"large number has no exponent", str(Number(1e21)), "1000000000000000000000", true},
		{"true to string", str(Bool(true)), "True", true},
		{"false to string", str(Bool(false)), "False", true},
		{"null to string", str(Null()), "", true},
		{"undefined to string", str(Undefined()), "", true},
		{"array to string fails", str(arr), "", false},
		{"object to string fails", str(ob), "", false},
		{"version to string", str(ver), "1.2.3", true},
		{"string to version", ver2(String("1.2.3")), "1.2.3", true},
		{"four-part string to version", ver2(String("1.2.3.4")), "1.2.3.4", true},
		{"two-part string to version fails", ver2(String("1.2")), "", false},
		{"number to version fails", ver2(Number(1)), "", false},
		{"boolean to version fails", ver2(Bool(true)), "", false},
		{"null to version fails", ver2(Null()), "", false},
		{"version to version", ver2(ver), "1.2.3", true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, ok := tt.got()
			if ok != tt.ok || ok && got != tt.want {
				t.Fatalf("got %q, %v; want %q, %v", got, ok, tt.want, tt.ok)
			}
		})
	}
}

func TestTruthy(t *testing.T) {
	tests := []struct {
		v    Value
		want bool
	}{
		{String(""), false},
		{Number(0), false},
		{Null(), false},
		{Undefined(), false},
		{Bool(false), false},
		{String("false"), true},
		{String("0"), true},
		{Number(-1), true},
		{Bool(true), true},
		{strs(), true},
		{ObjectOf(NewObject()), true},
		{Version([]int{0, 0, 0}), true},
	}
	for _, tt := range tests {
		t.Run(render(tt.v), func(t *testing.T) {
			if got := Truthy(tt.v); got != tt.want {
				t.Fatalf("Truthy(%s) = %v, want %v", render(tt.v), got, tt.want)
			}
		})
	}
}

func TestObjectKeepsOrderAndIgnoresCase(t *testing.T) {
	o := NewObject()
	o.Set("Zeta", Number(1))
	o.Set("alpha", Number(2))
	o.Set("ZETA", Number(3))
	if got := render(ObjectOf(o)); got != "{Zeta: n:3, alpha: n:2}" {
		t.Fatalf("got %s", got)
	}
	if v, ok := o.Get("ALPHA"); !ok || render(v) != "n:2" {
		t.Fatalf("Get(ALPHA) = %s, %v", render(v), ok)
	}
}

func TestWriteJSON(t *testing.T) {
	v := obj("b", Number(1), "a", Array(String("x<y"), Bool(true), Null()), "v", Version([]int{1, 2, 3}))
	want := `{"b":1,"a":["x<y",true,null],"v":"1.2.3"}`
	var b bytes.Buffer
	writeJSON(&b, v, math.MaxInt)
	if got := b.String(); got != want {
		t.Fatalf("got %s, want %s", got, want)
	}
}
