// SPDX-License-Identifier: Apache-2.0

package jinja

import (
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"math"
	"reflect"
	"slices"
	"strconv"
	"strings"
)

// undefined is the value of a missing variable, key or item; msg says what was missing.
type undefined struct{ msg string }

func need(v any) error {
	if u, ok := v.(undefined); ok {
		return errors.New(u.msg)
	}
	return nil
}

// tooBig is the panic of a buf that grows past maxOutput; Render turns it into an error.
type tooBig struct{}

// buf is a strings.Builder that stops the render once it would hold more than maxOutput bytes.
type buf struct{ strings.Builder }

func (b *buf) str(s string) {
	if b.Len()+len(s) > maxOutput {
		panic(tooBig{})
	}
	b.WriteString(s)
}

type state struct {
	vars   map[string]any
	frames []map[string]any // the template's own variables, innermost loop last
	out    *buf
	steps  int
	line   int // line of the statement being rendered
}

func (s *state) lookup(name string) (any, bool) {
	for i := len(s.frames) - 1; i >= 0; i-- {
		if v, ok := s.frames[i][name]; ok {
			return v, true
		}
	}
	v, ok := s.vars[name]
	return v, ok
}

func (s *state) tick() error {
	if s.steps++; s.steps > maxSteps {
		return fmt.Errorf("the template takes too long: more than %d steps", maxSteps)
	}
	return nil
}

func (s *state) ev(e expr) (any, error) {
	if err := s.tick(); err != nil {
		return nil, err
	}
	return e.eval(s)
}

// value is ev for a value that must be defined.
func (s *state) value(e expr) (any, error) {
	v, err := s.ev(e)
	if err == nil {
		err = need(v)
	}
	return v, err
}

func (s *state) render(nodes []node) error {
	for _, n := range nodes {
		switch n := n.(type) {
		case textNode:
			s.out.str(string(n))
		case *outNode:
			s.line = n.line
			v, err := s.value(n.e)
			if err != nil {
				return at(n.line, err)
			}
			if v != nil {
				s.out.str(str(v))
			}
		case *ifNode:
			body := n.els
			for i, c := range n.conds {
				s.line = n.lines[i]
				v, err := s.value(c)
				if err != nil {
					return at(n.lines[i], err)
				}
				if truth(v) {
					body = n.bodies[i]
					break
				}
			}
			if err := s.render(body); err != nil {
				return err
			}
		case *forNode:
			if err := s.loop(n); err != nil {
				return err
			}
		case *setNode:
			s.line = n.line
			var v any
			if n.e != nil {
				var err error
				if v, err = s.ev(n.e); err != nil {
					return at(n.line, err)
				}
			} else {
				out := s.out
				s.out = &buf{}
				err := s.render(n.body)
				v, s.out = s.out.String(), out
				if err != nil {
					return err
				}
			}
			if err := assign(s.frames[len(s.frames)-1], n.names, v); err != nil {
				return at(n.line, err)
			}
		}
	}
	return nil
}

func assign(frame map[string]any, names []string, v any) error {
	if len(names) == 1 {
		frame[names[0]] = v
		return nil
	}
	if err := need(v); err != nil {
		return err
	}
	l, ok := v.([]any)
	if !ok || len(l) != len(names) {
		return fmt.Errorf("cannot unpack %s into %d names", repr(v), len(names))
	}
	for i, n := range names {
		frame[n] = l[i]
	}
	return nil
}

func (s *state) loop(n *forNode) error {
	s.line = n.line
	v, err := s.value(n.iter)
	if err != nil {
		return at(n.line, err)
	}
	items, err := iterate(v)
	if err != nil {
		return at(n.line, err)
	}
	frame := map[string]any{}
	s.frames = append(s.frames, frame)
	if n.cond != nil {
		var kept []any
		for _, it := range items {
			if err := s.tick(); err != nil {
				return at(n.line, err)
			}
			if err := assign(frame, n.names, it); err != nil {
				return at(n.line, err)
			}
			c, err := s.value(n.cond)
			if err != nil {
				return at(n.line, err)
			}
			if truth(c) {
				kept = append(kept, it)
			}
		}
		items = kept
	}
	for i, it := range items {
		s.line = n.line
		if err := s.tick(); err != nil {
			return at(n.line, err)
		}
		if err := assign(frame, n.names, it); err != nil {
			return at(n.line, err)
		}
		last := len(items) - 1
		lp := map[string]any{"index": int64(i + 1), "index0": int64(i), "revindex": int64(last - i + 1),
			"revindex0": int64(last - i), "first": i == 0, "last": i == last, "length": int64(len(items))}
		if i > 0 {
			lp["previtem"] = items[i-1]
		}
		if i < last {
			lp["nextitem"] = items[i+1]
		}
		frame["loop"] = lp
		if err := s.render(n.body); err != nil {
			return err
		}
	}
	s.frames = s.frames[:len(s.frames)-1]
	if len(items) == 0 {
		return s.render(n.els)
	}
	return nil
}

type expr interface {
	eval(s *state) (any, error)
}

type (
	lit      struct{ v any }
	nameExpr struct {
		line int
		name string
	}
	listExpr struct{ items []expr }
	dictExpr struct{ keys, vals []expr }
	getExpr  struct {
		line     int
		obj, key expr
	}
	methodExpr struct {
		line int
		obj  expr
		name string
		args []expr
	}
	condExpr struct {
		line            int
		then, cond, els expr
	}
	logicExpr struct {
		line int
		or   bool
		a, b expr
	}
	notExpr struct {
		line int
		x    expr
	}
	cmpExpr struct {
		line  int
		first expr
		ops   []string
		rest  []expr
	}
	binExpr struct {
		line int
		op   string
		a, b expr
	}
	negExpr struct {
		line int
		neg  bool
		x    expr
	}
	filterExpr struct {
		line int
		name string
		f    *filter
		x    expr
		pos  []expr
		kw   map[string]expr
	}
	testExpr struct {
		line int
		name string
		t    *test
		neg  bool
		x    expr
		args []expr
	}
)

func (e *lit) eval(*state) (any, error) { return e.v, nil }

func (e *nameExpr) eval(s *state) (any, error) {
	if v, ok := s.lookup(e.name); ok {
		return v, nil
	}
	return undefined{fmt.Sprintf("'%s' is undefined", e.name)}, nil
}

func (s *state) values(es []expr) ([]any, error) {
	out := make([]any, len(es))
	for i, e := range es {
		v, err := s.value(e)
		if err != nil {
			return nil, err
		}
		out[i] = v
	}
	return out, nil
}

func (e *listExpr) eval(s *state) (any, error) { return s.values(e.items) }

func (e *dictExpr) eval(s *state) (any, error) {
	out := make(map[string]any, len(e.keys))
	for i, k := range e.keys {
		kv, err := s.value(k)
		if err != nil {
			return nil, err
		}
		ks, ok := kv.(string)
		if !ok {
			return nil, fmt.Errorf("dictionary keys must be strings, got %s", typeName(kv))
		}
		if out[ks], err = s.value(e.vals[i]); err != nil {
			return nil, err
		}
	}
	return out, nil
}

func (e *getExpr) eval(s *state) (any, error) {
	o, err := s.ev(e.obj)
	if err != nil {
		return nil, err
	}
	if _, ok := o.(undefined); ok {
		return o, nil
	}
	k, err := s.value(e.key)
	if err != nil {
		return nil, at(e.line, err)
	}
	return getItem(o, k), nil
}

// getItem is o.k or o[k], or undefined.
func getItem(o, k any) any {
	switch x := o.(type) {
	case map[string]any:
		if ks, ok := k.(string); ok {
			if v, ok := x[ks]; ok {
				return v
			}
		}
		return undefined{fmt.Sprintf("'dict object' has no attribute %s", repr(k))}
	case []any:
		if i, ok := k.(int64); ok {
			if i < 0 {
				i += int64(len(x))
			}
			if i >= 0 && i < int64(len(x)) {
				return x[i]
			}
		}
		return undefined{fmt.Sprintf("'list object' has no item %s", repr(k))}
	case string:
		if i, ok := k.(int64); ok {
			r := []rune(x)
			if i < 0 {
				i += int64(len(r))
			}
			if i >= 0 && i < int64(len(r)) {
				return string(r[i])
			}
		}
	}
	return undefined{fmt.Sprintf("'%s object' has no attribute %s", typeName(o), repr(k))}
}

// attrPath follows a dotted path such as "a.b.0" from o.
func attrPath(o any, path string) any {
	for _, part := range strings.Split(path, ".") {
		if _, ok := o.(undefined); ok {
			return o
		}
		var k any = part
		if n, err := strconv.ParseInt(part, 10, 64); err == nil {
			if _, ok := o.(map[string]any); !ok {
				k = n
			}
		}
		o = getItem(o, k)
	}
	return o
}

func (e *methodExpr) eval(s *state) (any, error) {
	o, err := s.value(e.obj)
	if err != nil {
		return nil, at(e.line, err)
	}
	a, err := s.values(e.args)
	if err != nil {
		return nil, at(e.line, err)
	}
	v, err := method(o, e.name, a)
	if err == nil {
		err = checkSize(v)
	}
	return v, at(e.line, err)
}

// method runs one of the few dictionary and string methods templates use.
func method(o any, name string, a []any) (any, error) {
	argc := func(min, max int) error {
		if len(a) < min || len(a) > max {
			return fmt.Errorf("%s() takes %d to %d arguments, got %d", name, min, max, len(a))
		}
		return nil
	}
	sarg := func(i int) (string, error) {
		s, ok := a[i].(string)
		if !ok {
			return "", fmt.Errorf("%s() needs a string, got %s", name, typeName(a[i]))
		}
		return s, nil
	}
	switch x := o.(type) {
	case map[string]any:
		switch name {
		case "items", "keys", "values":
			if err := argc(0, 0); err != nil {
				return nil, err
			}
			keys := sortedKeys(x)
			out := make([]any, len(keys))
			for i, k := range keys {
				switch name {
				case "items":
					out[i] = []any{k, x[k]}
				case "keys":
					out[i] = k
				default:
					out[i] = x[k]
				}
			}
			return out, nil
		case "get":
			if err := argc(1, 2); err != nil {
				return nil, err
			}
			if k, ok := a[0].(string); ok {
				if v, ok := x[k]; ok {
					return v, nil
				}
			}
			if len(a) == 2 {
				return a[1], nil
			}
			return nil, nil
		}
	case string:
		switch name {
		case "upper", "lower":
			if err := argc(0, 0); err != nil {
				return nil, err
			}
			if name == "upper" {
				return strings.ToUpper(x), nil
			}
			return strings.ToLower(x), nil
		case "strip", "lstrip", "rstrip":
			if err := argc(0, 1); err != nil {
				return nil, err
			}
			chars := spaces
			if len(a) == 1 {
				var err error
				if chars, err = sarg(0); err != nil {
					return nil, err
				}
			}
			switch name {
			case "lstrip":
				return strings.TrimLeft(x, chars), nil
			case "rstrip":
				return strings.TrimRight(x, chars), nil
			}
			return strings.Trim(x, chars), nil
		case "startswith", "endswith":
			if err := argc(1, 1); err != nil {
				return nil, err
			}
			p, err := sarg(0)
			if err != nil {
				return nil, err
			}
			if name == "startswith" {
				return strings.HasPrefix(x, p), nil
			}
			return strings.HasSuffix(x, p), nil
		case "split":
			if err := argc(0, 2); err != nil {
				return nil, err
			}
			var parts []string
			if len(a) == 0 || a[0] == nil {
				parts = strings.Fields(x)
			} else {
				sep, err := sarg(0)
				if err != nil {
					return nil, err
				}
				if sep == "" {
					return nil, errors.New("split() needs a separator that is not empty")
				}
				n := -1
				if len(a) == 2 {
					m, ok := a[1].(int64)
					if !ok {
						return nil, errors.New("split() needs an integer count")
					}
					if m >= 0 && m < int64(maxItems) {
						n = int(m) + 1
					}
				}
				parts = strings.SplitN(x, sep, n)
			}
			out := make([]any, len(parts))
			for i, p := range parts {
				out[i] = p
			}
			return out, nil
		case "replace":
			if err := argc(2, 2); err != nil {
				return nil, err
			}
			return replace(x, str(a[0]), str(a[1]), -1)
		}
	}
	return nil, fmt.Errorf("'%s' object has no method %s()", typeName(o), name)
}

func (e *condExpr) eval(s *state) (any, error) {
	c, err := s.value(e.cond)
	if err != nil {
		return nil, at(e.line, err)
	}
	if truth(c) {
		return s.ev(e.then)
	}
	if e.els != nil {
		return s.ev(e.els)
	}
	return undefined{"the inline if expression is false and has no else part"}, nil
}

func (e *logicExpr) eval(s *state) (any, error) {
	a, err := s.value(e.a)
	if err != nil {
		return nil, at(e.line, err)
	}
	if truth(a) == e.or {
		return a, nil
	}
	b, err := s.value(e.b)
	return b, at(e.line, err)
}

func (e *notExpr) eval(s *state) (any, error) {
	v, err := s.value(e.x)
	if err != nil {
		return nil, at(e.line, err)
	}
	return !truth(v), nil
}

func (e *cmpExpr) eval(s *state) (any, error) {
	a, err := s.value(e.first)
	if err != nil {
		return nil, at(e.line, err)
	}
	for i, op := range e.ops {
		b, err := s.value(e.rest[i])
		if err != nil {
			return nil, at(e.line, err)
		}
		ok, err := compare(op, a, b)
		if err != nil {
			return nil, at(e.line, err)
		}
		if !ok {
			return false, nil
		}
		a = b
	}
	return true, nil
}

func (e *binExpr) eval(s *state) (any, error) {
	a, err := s.value(e.a)
	if err != nil {
		return nil, at(e.line, err)
	}
	b, err := s.value(e.b)
	if err != nil {
		return nil, at(e.line, err)
	}
	v, err := binary(e.op, a, b)
	return v, at(e.line, err)
}

func (e *negExpr) eval(s *state) (any, error) {
	v, err := s.value(e.x)
	if err != nil {
		return nil, at(e.line, err)
	}
	switch n := v.(type) {
	case int64:
		if !e.neg {
			return n, nil
		}
		if n == math.MinInt64 {
			return nil, errAt(e.line, "the integer is too big")
		}
		return -n, nil
	case float64:
		if e.neg {
			return -n, nil
		}
		return n, nil
	}
	op := "+"
	if e.neg {
		op = "-"
	}
	return nil, errAt(e.line, "bad operand type for unary %s: '%s'", op, typeName(v))
}

func (e *filterExpr) eval(s *state) (any, error) {
	v, err := s.ev(e.x)
	if err == nil && !e.f.lenient {
		err = need(v)
	}
	if err != nil {
		return nil, at(e.line, err)
	}
	pos, err := s.values(e.pos)
	if err != nil {
		return nil, at(e.line, err)
	}
	kw := make(map[string]any, len(e.kw))
	for k, x := range e.kw {
		if kw[k], err = s.value(x); err != nil {
			return nil, at(e.line, err)
		}
	}
	r, err := callFilter(e.f, v, pos, kw)
	if err == nil {
		err = checkSize(r)
	}
	if err != nil {
		var pe *Error
		if errors.As(err, &pe) {
			return nil, err
		}
		return nil, errAt(e.line, "%s: %v", e.name, err)
	}
	return r, nil
}

func (e *testExpr) eval(s *state) (any, error) {
	v, err := s.ev(e.x)
	if err == nil && e.name != "defined" && e.name != "undefined" {
		err = need(v)
	}
	if err != nil {
		return nil, at(e.line, err)
	}
	a, err := s.values(e.args)
	if err != nil {
		return nil, at(e.line, err)
	}
	ok, err := runTest(e.t, v, a)
	if err != nil {
		return nil, errAt(e.line, "test %s: %v", e.name, err)
	}
	return ok != e.neg, nil
}

// checkSize stops one value from growing past the limits.
func checkSize(v any) error {
	switch x := v.(type) {
	case string:
		if len(x) > maxOutput {
			return fmt.Errorf("the value is larger than %d bytes", maxOutput)
		}
	case []any:
		if len(x) > maxItems {
			return fmt.Errorf("the list has more than %d items", maxItems)
		}
	}
	return nil
}

func truth(v any) bool {
	switch x := v.(type) {
	case nil:
		return false
	case bool:
		return x
	case int64:
		return x != 0
	case float64:
		return x != 0
	case string:
		return x != ""
	case []any:
		return len(x) > 0
	case map[string]any:
		return len(x) > 0
	case undefined:
		return false
	}
	return true
}

func number(v any) (i int64, f float64, isInt, ok bool) {
	switch x := v.(type) {
	case int64:
		return x, float64(x), true, true
	case float64:
		return 0, x, false, true
	}
	return 0, 0, false, false
}

func binary(op string, a, b any) (any, error) {
	if op == "~" {
		as, bs := str(a), str(b)
		if len(as)+len(bs) > maxOutput {
			return nil, fmt.Errorf("the value is larger than %d bytes", maxOutput)
		}
		return as + bs, nil
	}
	ai, af, aInt, aNum := number(a)
	bi, bf, bInt, bNum := number(b)
	switch {
	case aNum && bNum && aInt && bInt:
		return intOp(op, ai, bi)
	case aNum && bNum:
		return floatOp(op, af, bf)
	case op == "+":
		switch x := a.(type) {
		case string:
			if y, ok := b.(string); ok {
				if len(x)+len(y) > maxOutput {
					return nil, fmt.Errorf("the value is larger than %d bytes", maxOutput)
				}
				return x + y, nil
			}
		case []any:
			if y, ok := b.([]any); ok {
				if len(x)+len(y) > maxItems {
					return nil, fmt.Errorf("the list has more than %d items", maxItems)
				}
				return slices.Concat(x, y), nil
			}
		}
	}
	return nil, fmt.Errorf("unsupported operand types for %s: '%s' and '%s'", op, typeName(a), typeName(b))
}

// shortcut: integers are int64, so a result outside it is an error where Python would grow the number; use
// math/big when a template needs bigger numbers.
var errIntBig = errors.New("the integer result is too big")

func intOp(op string, a, b int64) (any, error) {
	switch op {
	case "+":
		r := a + b
		if (b > 0 && r < a) || (b < 0 && r > a) {
			return nil, errIntBig
		}
		return r, nil
	case "-":
		r := a - b
		if (b > 0 && r > a) || (b < 0 && r < a) {
			return nil, errIntBig
		}
		return r, nil
	case "*":
		r := a * b
		if a != 0 && (r/a != b || (a == -1 && b == math.MinInt64) || (b == -1 && a == math.MinInt64)) {
			return nil, errIntBig
		}
		return r, nil
	case "/":
		if b == 0 {
			return nil, errors.New("division by zero")
		}
		return float64(a) / float64(b), nil
	case "//":
		if b == 0 {
			return nil, errors.New("division by zero")
		}
		if a == math.MinInt64 && b == -1 {
			return nil, errIntBig
		}
		q := a / b
		if a%b != 0 && (a < 0) != (b < 0) {
			q--
		}
		return q, nil
	case "%":
		if b == 0 {
			return nil, errors.New("division by zero")
		}
		m := a % b
		if m != 0 && (m < 0) != (b < 0) {
			m += b
		}
		return m, nil
	}
	return nil, fmt.Errorf("unknown operator %s", op)
}

func floatOp(op string, a, b float64) (any, error) {
	switch op {
	case "+":
		return a + b, nil
	case "-":
		return a - b, nil
	case "*":
		return a * b, nil
	}
	if b == 0 {
		return nil, errors.New("division by zero")
	}
	switch op {
	case "/":
		return a / b, nil
	case "//":
		return math.Floor(a / b), nil
	case "%":
		m := math.Mod(a, b)
		if m != 0 && (m < 0) != (b < 0) {
			m += b
		}
		return m, nil
	}
	return nil, fmt.Errorf("unknown operator %s", op)
}

func compare(op string, a, b any) (bool, error) {
	switch op {
	case "==":
		return equal(a, b), nil
	case "!=":
		return !equal(a, b), nil
	case "in":
		return contains(b, a)
	case "not in":
		ok, err := contains(b, a)
		return !ok, err
	}
	c, err := order(a, b)
	switch op {
	case "<":
		return c < 0, err
	case "<=":
		return c <= 0, err
	case ">":
		return c > 0, err
	}
	return c >= 0, err
}

func order(a, b any) (int, error) {
	ai, af, aInt, aNum := number(a)
	bi, bf, bInt, bNum := number(b)
	if aNum && bNum {
		if aInt && bInt {
			return cmp.Compare(ai, bi), nil
		}
		return cmp.Compare(af, bf), nil
	}
	if x, ok := a.(string); ok {
		if y, ok := b.(string); ok {
			return strings.Compare(x, y), nil
		}
	}
	return 0, fmt.Errorf("cannot order '%s' and '%s'", typeName(a), typeName(b))
}

func equal(a, b any) bool {
	ai, af, aInt, aNum := number(a)
	bi, bf, bInt, bNum := number(b)
	if aNum || bNum {
		if aInt && bInt {
			return ai == bi
		}
		return aNum && bNum && af == bf
	}
	switch x := a.(type) {
	case []any:
		y, ok := b.([]any)
		return ok && slices.EqualFunc(x, y, equal)
	case map[string]any:
		y, ok := b.(map[string]any)
		return ok && maps.EqualFunc(x, y, equal)
	}
	if _, ok := b.([]any); ok {
		return false
	}
	if _, ok := b.(map[string]any); ok {
		return false
	}
	return a == b
}

func contains(container, item any) (bool, error) {
	switch c := container.(type) {
	case string:
		s, ok := item.(string)
		if !ok {
			return false, fmt.Errorf("'in <string>' needs a string on the left, got '%s'", typeName(item))
		}
		return strings.Contains(c, s), nil
	case []any:
		return slices.ContainsFunc(c, func(x any) bool { return equal(x, item) }), nil
	case map[string]any:
		k, ok := item.(string)
		_, has := c[k]
		return ok && has, nil
	}
	return false, fmt.Errorf("argument of type '%s' is not iterable", typeName(container))
}

// iterate is what a for loop walks: a list's items, a dictionary's sorted keys or a string's characters.
func iterate(v any) ([]any, error) {
	switch x := v.(type) {
	case []any:
		return x, nil
	case map[string]any:
		keys := sortedKeys(x)
		out := make([]any, len(keys))
		for i, k := range keys {
			out[i] = k
		}
		return out, nil
	case string:
		if len(x) > maxItems {
			return nil, fmt.Errorf("the string is longer than %d characters", maxItems)
		}
		out := make([]any, 0, len(x))
		for _, r := range x {
			out = append(out, string(r))
		}
		return out, nil
	}
	return nil, fmt.Errorf("'%s' object is not iterable", typeName(v))
}

// shortcut: a Go map keeps no insertion order, so dictionaries are walked in sorted key order; keep an ordered
// map when a task needs the order the data was written in.
func sortedKeys(m map[string]any) []string { return slices.Sorted(maps.Keys(m)) }

func typeName(v any) string {
	switch v.(type) {
	case nil:
		return "NoneType"
	case bool:
		return "bool"
	case int64:
		return "int"
	case float64:
		return "float"
	case string:
		return "str"
	case []any:
		return "list"
	case map[string]any:
		return "dict"
	case undefined:
		return "undefined"
	}
	return fmt.Sprintf("%T", v)
}

// str is Python's str() of v.
func str(v any) string {
	switch x := v.(type) {
	case string:
		return x
	case nil:
		return "None"
	case bool:
		if x {
			return "True"
		}
		return "False"
	case int64:
		return strconv.FormatInt(x, 10)
	case float64:
		return pyFloat(x)
	case []any, map[string]any:
		return repr(x)
	case undefined:
		return ""
	}
	return fmt.Sprint(v)
}

// repr is Python's repr() of v.
func repr(v any) string {
	var b buf
	writeRepr(&b, v)
	return b.String()
}

func writeRepr(b *buf, v any) {
	switch x := v.(type) {
	case string:
		b.str(pyQuote(x))
	case []any:
		b.str("[")
		for i, it := range x {
			if i > 0 {
				b.str(", ")
			}
			writeRepr(b, it)
		}
		b.str("]")
	case map[string]any:
		b.str("{")
		for i, k := range sortedKeys(x) {
			if i > 0 {
				b.str(", ")
			}
			b.str(pyQuote(k))
			b.str(": ")
			writeRepr(b, x[k])
		}
		b.str("}")
	default:
		b.str(str(v))
	}
}

func pyQuote(s string) string {
	q := '\''
	if strings.ContainsRune(s, '\'') && !strings.ContainsRune(s, '"') {
		q = '"'
	}
	var b strings.Builder
	b.WriteRune(q)
	for _, r := range s {
		switch {
		case r == q || r == '\\':
			b.WriteByte('\\')
			b.WriteRune(r)
		case r == '\n':
			b.WriteString(`\n`)
		case r == '\r':
			b.WriteString(`\r`)
		case r == '\t':
			b.WriteString(`\t`)
		case r < 0x20 || r == 0x7f:
			fmt.Fprintf(&b, `\x%02x`, r)
		default:
			b.WriteRune(r)
		}
	}
	b.WriteRune(q)
	return b.String()
}

// pyFloat writes f as Python does: 1.0, 0.5, 1e+16, 1e-05.
func pyFloat(f float64) string {
	switch {
	case math.IsNaN(f):
		return "nan"
	case math.IsInf(f, 1):
		return "inf"
	case math.IsInf(f, -1):
		return "-inf"
	}
	e := strconv.FormatFloat(f, 'e', -1, 64)
	x, _ := strconv.Atoi(e[strings.LastIndexByte(e, 'e')+1:])
	if f != 0 && (x < -4 || x >= 16) {
		return e
	}
	s := strconv.FormatFloat(f, 'f', -1, 64)
	if !strings.ContainsRune(s, '.') {
		s += ".0"
	}
	return s
}

// normalize turns a caller's value into the few types the template works with.
func normalize(v any) any {
	switch x := v.(type) {
	case nil, bool, string, int64:
		return x
	case float64:
		if x == math.Trunc(x) && math.Abs(x) < 1<<53 {
			return int64(x)
		}
		return x
	case json.Number:
		if i, err := x.Int64(); err == nil {
			return i
		}
		if f, err := x.Float64(); err == nil {
			return f
		}
		return string(x)
	case []any:
		out := make([]any, len(x))
		for i, e := range x {
			out[i] = normalize(e)
		}
		return out
	case map[string]any:
		out := make(map[string]any, len(x))
		for k, e := range x {
			out[k] = normalize(e)
		}
		return out
	}
	rv := reflect.ValueOf(v)
	switch rv.Kind() {
	case reflect.Bool:
		return rv.Bool()
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		return rv.Int()
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64, reflect.Uintptr:
		if u := rv.Uint(); u <= math.MaxInt64 {
			return int64(u)
		}
		return float64(rv.Uint())
	case reflect.Float32, reflect.Float64:
		return normalize(rv.Float())
	case reflect.String:
		return rv.String()
	case reflect.Slice, reflect.Array:
		out := make([]any, rv.Len())
		for i := range out {
			out[i] = normalize(rv.Index(i).Interface())
		}
		return out
	case reflect.Map:
		out := make(map[string]any, rv.Len())
		for it := rv.MapRange(); it.Next(); {
			out[str(normalize(it.Key().Interface()))] = normalize(it.Value().Interface())
		}
		return out
	case reflect.Pointer, reflect.Interface:
		if rv.IsNil() {
			return nil
		}
		return normalize(rv.Elem().Interface())
	}
	return fmt.Sprint(v)
}
