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

// DefaultMaxText is the most text the functions of one evaluation may read and build: the
// expanded text cap.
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
	// MaxText caps the text the functions of one evaluation may read and build, summed over
	// every argument they take and every string they return; 0 means DefaultMaxText.
	MaxText int
	// Built is set by Eval to the text its functions read and built, so a caller can carry one
	// budget across evaluations.
	Built int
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
	ev := &evaluator{env: env, maxText: max}
	v, err := ev.eval(n)
	env.Built = max - ev.maxText
	return v, err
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
		k := String(n.Key)
		if err := ev.spendFiltered(n.At, t, k); err != nil {
			return Value{}, err
		}
		return member(t, k), nil
	case *Index:
		t, err := ev.eval(n.Target)
		if err != nil {
			return Value{}, err
		}
		k, err := ev.eval(n.Index)
		if err != nil {
			return Value{}, err
		}
		// A computed key is folded for the lookup, and it can be as long as any value.
		if err := ev.spend(n.At, len(k.s), "'[ ]'"); err != nil {
			return Value{}, err
		}
		if err := ev.spendFiltered(n.At, t, k); err != nil {
			return Value{}, err
		}
		return member(t, k), nil
	case *Wildcard:
		t, err := ev.eval(n.Target)
		if err != nil {
			return Value{}, err
		}
		// The filter shares the elements instead of copying them: nothing changes an array, or
		// calls Set on an object, while an evaluation runs.
		var elems []Value
		switch t.kind {
		case KindArray:
			elems = t.a
		case KindObject:
			elems = t.o.vals
		default:
			return Undefined(), nil
		}
		if err := ev.spend(n.At, len(elems), "'.*'"); err != nil {
			return Value{}, err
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
	// Reading spends the budget as building does, so an expression evaluated many times over a
	// long value cannot scan text for free.
	if err := ev.spend(c.At, size(args, ev.maxText), c.Name+"()"); err != nil {
		return Value{}, err
	}
	v, err := fn.eager(ev, c, args)
	if err == nil && v.kind == KindString {
		ev.maxText = max(0, ev.maxText-len(v.s)) // every built string spends the budget
	}
	return v, err
}

// spend takes n from the text budget. When less is left it fails and empties the budget, so a
// caller that carries the budget on, such as an each loop, cannot retry the same work for free.
func (ev *evaluator) spend(at, n int, what string) error {
	if n > ev.maxText {
		left := ev.maxText
		ev.maxText = 0
		return errorf(at, "%s would read more than the %d characters left under the expanded text limit", what, left)
	}
	ev.maxText -= n
	return nil
}

// spendFiltered charges a property read on a filtered array, which reads the key of every
// element: one per element plus the key's length.
func (ev *evaluator) spendFiltered(at int, t, k Value) error {
	if t.kind != KindArray || !t.filtered {
		return nil
	}
	return ev.spend(at, len(t.a)*(1+len(k.s)), "property access after '.*'")
}

// size measures the text in vs: one per value plus the length of every string and key. It
// stops once the total passes limit, so measuring costs no more than the budget it checks.
func size(vs []Value, limit int) int {
	n := 0
	for _, v := range vs {
		if n > limit {
			return n
		}
		n++
		switch v.kind {
		case KindString:
			n += len(v.s)
		case KindArray:
			n += size(v.a, limit-n)
		case KindObject:
			if v.o == nil {
				break
			}
			for i, k := range v.o.keys {
				if n += len(k) + size(v.o.vals[i:i+1], limit-n-len(k)); n > limit {
					return n
				}
			}
		}
	}
	return n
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
