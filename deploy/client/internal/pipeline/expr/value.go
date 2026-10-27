// SPDX-License-Identifier: Apache-2.0

package expr

// Kind is the type of a Value.
type Kind uint8

const (
	// KindUndefined is a missing property or name. It acts as null and renders as the empty
	// string.
	KindUndefined Kind = iota
	KindNull
	KindBool
	KindNumber
	KindString
	KindArray
	KindObject
	KindVersion
)

func (k Kind) String() string {
	return [...]string{"undefined", "null", "boolean", "number", "string", "array", "object", "version"}[k]
}

// Value is an expression value. The zero Value is undefined.
type Value struct {
	kind     Kind
	b        bool
	n        float64
	s        string
	a        []Value
	o        *Object
	v        []int
	filtered bool // an array produced by '.*'; property access maps over its elements
}

func Undefined() Value          { return Value{} }
func Null() Value               { return Value{kind: KindNull} }
func Bool(b bool) Value         { return Value{kind: KindBool, b: b} }
func Number(n float64) Value    { return Value{kind: KindNumber, n: n} }
func String(s string) Value     { return Value{kind: KindString, s: s} }
func Array(vs ...Value) Value   { return Value{kind: KindArray, a: vs} }
func ObjectOf(o *Object) Value  { return Value{kind: KindObject, o: o} }
func Version(parts []int) Value { return Value{kind: KindVersion, v: parts} }

func (v Value) Kind() Kind { return v.kind }

// IsNull reports whether v is null or undefined.
func (v Value) IsNull() bool { return v.kind == KindUndefined || v.kind == KindNull }

// BoolValue, NumberValue, StringValue, Elems, Object and VersionParts return the raw payload;
// they are meaningful only for the matching Kind.
func (v Value) BoolValue() bool      { return v.b }
func (v Value) NumberValue() float64 { return v.n }
func (v Value) StringValue() string  { return v.s }
func (v Value) Elems() []Value       { return v.a }
func (v Value) Object() *Object      { return v.o }
func (v Value) VersionParts() []int  { return v.v }

// Object is a mapping that keeps its keys in insertion order and looks them up
// case-insensitively.
type Object struct {
	keys  []string
	vals  []Value
	index map[string]int
}

func NewObject() *Object { return &Object{index: map[string]int{}} }

// Set adds key, or replaces the value of an existing key that differs only in case.
func (o *Object) Set(key string, v Value) {
	fk := Fold(key)
	if i, ok := o.index[fk]; ok {
		o.vals[i] = v
		return
	}
	o.index[fk] = len(o.keys)
	o.keys = append(o.keys, key)
	o.vals = append(o.vals, v)
}

// Get looks key up case-insensitively.
func (o *Object) Get(key string) (Value, bool) {
	i, ok := o.index[Fold(key)]
	if !ok {
		return Value{}, false
	}
	return o.vals[i], true
}

// Fold upper-cases the ASCII letters of s and leaves every other byte alone. Every
// case-insensitive comparison of names and strings goes through it, so a lookalike such as
// 'maın' (dotless i) never equals 'main'.
func Fold(s string) string {
	b := []byte(s)
	for i, c := range b {
		if 'a' <= c && c <= 'z' {
			b[i] = c - ('a' - 'A')
		}
	}
	return string(b)
}

func (o *Object) Len() int        { return len(o.keys) }
func (o *Object) Keys() []string  { return o.keys }
func (o *Object) Values() []Value { return o.vals }
