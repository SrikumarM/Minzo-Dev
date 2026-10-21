// SPDX-License-Identifier: Apache-2.0

package expr

import (
	"math"
	"strings"
)

// Mode says when an expression is evaluated, which decides the functions it may call.
type Mode uint8

const (
	// CompileTime is ${{ }}: no status functions and no counter.
	CompileTime Mode = iota
	// Runtime is $[ ] and conditions.
	Runtime
)

// DefaultMaxText is the longest string one evaluation may build: the expanded text cap.
const DefaultMaxText = 20 << 20

// MaxItems is the most elements split() may produce: the expanded tree cap.
const MaxItems = 100_000

// Env is what an evaluation can see.
type Env struct {
	Mode Mode
	// Names looks up a named value such as variables or parameters, case-insensitively.
	Names   func(name string) (Value, bool)
	Status  StatusProvider
	Counter CounterProvider
	// MaxText caps the length of any string a function builds; 0 means DefaultMaxText.
	MaxText int
}

// Eval evaluates n. A missing name or property yields an undefined value. Every call is
// checked first, so a branch that and, or or iif skips still has to be valid.
func Eval(n Node, env *Env) (Value, error) {
	if err := Check(n, env.Mode); err != nil {
		return Value{}, err
	}
	max := env.MaxText
	if max == 0 {
		max = DefaultMaxText
	}
	return (&evaluator{env: env, maxText: max}).eval(n)
}

// Check verifies function names, argument counts and the mode of every call in n without
// evaluating anything.
func Check(n Node, mode Mode) error {
	switch n := n.(type) {
	case *Call:
		if _, err := lookupFunction(n, mode); err != nil {
			return err
		}
		for _, a := range n.Args {
			if err := Check(a, mode); err != nil {
				return err
			}
		}
	case *Member:
		return Check(n.Target, mode)
	case *Index:
		if err := Check(n.Target, mode); err != nil {
			return err
		}
		return Check(n.Index, mode)
	case *Wildcard:
		return Check(n.Target, mode)
	}
	return nil
}

type evaluator struct {
	env     *Env
	maxText int
}

func (ev *evaluator) eval(n Node) (Value, error) {
	switch n := n.(type) {
	case *Literal:
		return n.Value, nil
	case *Name:
		// A typo such as parameter.x must not read as an undefined value that ne() calls true.
		if ev.env.Names != nil {
			if v, ok := ev.env.Names(n.Name); ok {
				return v, nil
			}
		}
		return Value{}, errorf(n.At, "unrecognized value '%s'", n.Name)
	case *Member:
		t, err := ev.eval(n.Target)
		if err != nil {
			return Value{}, err
		}
		return member(t, String(n.Key)), nil
	case *Index:
		t, err := ev.eval(n.Target)
		if err != nil {
			return Value{}, err
		}
		k, err := ev.eval(n.Index)
		if err != nil {
			return Value{}, err
		}
		return member(t, k), nil
	case *Wildcard:
		t, err := ev.eval(n.Target)
		if err != nil {
			return Value{}, err
		}
		var elems []Value
		switch t.kind {
		case KindArray:
			elems = append(elems, t.a...)
		case KindObject:
			elems = append(elems, t.o.vals...)
		default:
			return Undefined(), nil
		}
		return Value{kind: KindArray, a: elems, filtered: true}, nil
	case *Call:
		return ev.call(n)
	}
	return Value{}, errorf(n.Pos(), "unknown expression node")
}

// member reads property or index k of t. On a filtered array it reads k of every element.
func member(t, k Value) Value {
	switch t.kind {
	case KindObject:
		key, ok := ToString(k)
		if !ok {
			return Undefined()
		}
		v, _ := t.o.Get(key)
		return v
	case KindArray:
		if t.filtered {
			out := make([]Value, len(t.a))
			for i, e := range t.a {
				out[i] = member(e, k)
			}
			return Value{kind: KindArray, a: out, filtered: true}
		}
		if k.kind != KindNumber || k.n != math.Trunc(k.n) || k.n < 0 || k.n >= float64(len(t.a)) {
			return Undefined()
		}
		return t.a[int(k.n)]
	}
	return Undefined()
}

func (ev *evaluator) call(c *Call) (Value, error) {
	fn, err := lookupFunction(c, ev.env.Mode)
	if err != nil {
		return Value{}, err
	}
	if fn.lazy != nil {
		return fn.lazy(ev, c)
	}
	args := make([]Value, len(c.Args))
	for i, a := range c.Args {
		if args[i], err = ev.eval(a); err != nil {
			return Value{}, err
		}
	}
	return fn.eager(ev, c, args)
}

func lookupFunction(c *Call, mode Mode) (*function, error) {
	fn, ok := functions[strings.ToLower(c.Name)]
	if !ok {
		return nil, errorf(c.At, "unknown function '%s'", c.Name)
	}
	if n := len(c.Args); n < fn.min || fn.max >= 0 && n > fn.max {
		// Every function takes either an exact count or a minimum with no maximum.
		if fn.min == fn.max {
			return nil, errorf(c.At, "%s() takes %d argument%s, not %d", c.Name, fn.min, plural(fn.min), n)
		}
		return nil, errorf(c.At, "%s() takes at least %d argument%s, not %d", c.Name, fn.min, plural(fn.min), n)
	}
	if fn.runtimeOnly && mode == CompileTime {
		return nil, errorf(c.At, "%s() is runtime only; it cannot be used in ${{ }}", c.Name)
	}
	return fn, nil
}

func plural(n int) string {
	if n == 1 {
		return ""
	}
	return "s"
}
