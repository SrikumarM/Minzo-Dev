// SPDX-License-Identifier: Apache-2.0

package jinja

import (
	"fmt"
	"slices"
	"strings"
)

type node any

type textNode string

type outNode struct {
	line int
	e    expr
}

type ifNode struct {
	lines  []int
	conds  []expr
	bodies [][]node
	els    []node
}

type forNode struct {
	line       int
	names      []string
	iter, cond expr
	body, els  []node
}

type setNode struct {
	line  int
	names []string
	e     expr // nil for a set block
	body  []node
}

type parser struct {
	toks  []token
	i     int
	depth int
}

func parse(toks []token) ([]node, error) {
	p := &parser{toks: toks}
	nodes, _, err := p.body()
	return nodes, err
}

func (p *parser) peek() token { return p.toks[p.i] }

func (p *parser) next() token {
	t := p.toks[p.i]
	if t.kind != tEOF {
		p.i++
	}
	return t
}

func (p *parser) op(s string) bool   { t := p.toks[p.i]; return t.kind == tOp && t.s == s }
func (p *parser) name(s string) bool { t := p.toks[p.i]; return t.kind == tName && t.s == s }

// after is the token after the current one; the list always ends with tEOF, so only call it when the current
// token is not tEOF.
func (p *parser) after() token { return p.toks[p.i+1] }

func (p *parser) enter() error {
	p.depth++
	if p.depth > maxDepth {
		return errAt(p.peek().line, "the template is nested too deeply")
	}
	return nil
}

func (p *parser) leave() { p.depth-- }

func describe(t token) string {
	switch t.kind {
	case tEOF:
		return "the end of the template"
	case tEnd:
		return "the end of the tag"
	case tText:
		return "text"
	case tVar, tBlock:
		return "a new tag"
	case tStr:
		return "a string"
	case tInt, tFloat:
		return "a number"
	}
	return fmt.Sprintf("%q", t.s)
}

func (p *parser) fail(format string, a ...any) error { return errAt(p.peek().line, format, a...) }

func (p *parser) expectOp(s string) error {
	if !p.op(s) {
		return p.fail("expected %q, got %s", s, describe(p.peek()))
	}
	p.next()
	return nil
}

func (p *parser) end() error {
	if p.peek().kind != tEnd {
		return p.fail("expected the end of the tag, got %s", describe(p.peek()))
	}
	p.next()
	return nil
}

func (p *parser) ident() (string, error) {
	t := p.peek()
	if t.kind != tName {
		return "", p.fail("expected a name, got %s", describe(t))
	}
	p.next()
	return t.s, nil
}

// body reads nodes up to one of the end tags, and returns which one; the rest of that tag is left unread.
func (p *parser) body(ends ...string) ([]node, string, error) {
	var nodes []node
	for {
		t := p.next()
		switch t.kind {
		case tEOF:
			if len(ends) > 0 {
				return nil, "", errAt(t.line, "the %s tag is missing", ends[len(ends)-1])
			}
			return nodes, "", nil
		case tText:
			nodes = append(nodes, textNode(t.s))
		case tVar:
			e, err := p.expr()
			if err != nil {
				return nil, "", err
			}
			if err := p.end(); err != nil {
				return nil, "", err
			}
			nodes = append(nodes, &outNode{t.line, e})
		case tBlock:
			kw, err := p.ident()
			if err != nil {
				return nil, "", err
			}
			if slices.Contains(ends, kw) {
				return nodes, kw, nil
			}
			n, err := p.stmt(kw, t.line)
			if err != nil {
				return nil, "", err
			}
			nodes = append(nodes, n)
		default:
			return nil, "", errAt(t.line, "unexpected %s", describe(t))
		}
	}
}

func (p *parser) stmt(kw string, line int) (node, error) {
	if err := p.enter(); err != nil {
		return nil, err
	}
	defer p.leave()
	var err error
	switch kw {
	case "if":
		n := &ifNode{}
		for {
			c, err := p.expr()
			if err != nil {
				return nil, err
			}
			if err := p.end(); err != nil {
				return nil, err
			}
			b, end, err := p.body("elif", "else", "endif")
			if err != nil {
				return nil, err
			}
			n.lines, n.conds, n.bodies = append(n.lines, line), append(n.conds, c), append(n.bodies, b)
			switch end {
			case "elif":
				line = p.toks[p.i-1].line
				continue
			case "else":
				if err := p.end(); err != nil {
					return nil, err
				}
				if n.els, _, err = p.body("endif"); err != nil {
					return nil, err
				}
			}
			return n, p.end()
		}
	case "for":
		n := &forNode{line: line}
		if n.names, err = p.targets(); err != nil {
			return nil, err
		}
		if !p.name("in") {
			return nil, p.fail("expected 'in', got %s", describe(p.peek()))
		}
		p.next()
		if n.iter, err = p.or(); err != nil {
			return nil, err
		}
		if p.name("if") {
			p.next()
			if n.cond, err = p.expr(); err != nil {
				return nil, err
			}
		}
		if p.name("recursive") {
			return nil, p.fail("recursive loops are not supported")
		}
		if err := p.end(); err != nil {
			return nil, err
		}
		var end string
		if n.body, end, err = p.body("else", "endfor"); err != nil {
			return nil, err
		}
		if end == "else" {
			if err := p.end(); err != nil {
				return nil, err
			}
			if n.els, _, err = p.body("endfor"); err != nil {
				return nil, err
			}
		}
		return n, p.end()
	case "set":
		n := &setNode{line: line}
		if n.names, err = p.targets(); err != nil {
			return nil, err
		}
		if p.op("=") {
			p.next()
			if n.e, err = p.expr(); err != nil {
				return nil, err
			}
			return n, p.end()
		}
		if len(n.names) != 1 {
			return nil, p.fail("a set block takes one name")
		}
		if err := p.end(); err != nil {
			return nil, err
		}
		if n.body, _, err = p.body("endset"); err != nil {
			return nil, err
		}
		return n, p.end()
	case "macro", "call", "include", "import", "from", "extends", "block", "filter", "with", "autoescape", "do",
		"break", "continue", "trans":
		return nil, errAt(line, "the %s tag is not supported", kw)
	}
	if kw == "elif" || kw == "else" || strings.HasPrefix(kw, "end") {
		return nil, errAt(line, "unexpected %s tag", kw)
	}
	return nil, errAt(line, "unknown tag %q", kw)
}

func (p *parser) targets() ([]string, error) {
	var names []string
	for {
		n, err := p.ident()
		if err != nil {
			return nil, err
		}
		names = append(names, n)
		if !p.op(",") {
			return names, nil
		}
		p.next()
	}
}

// expr reads a full expression: x, or x if c else y.
func (p *parser) expr() (expr, error) {
	if err := p.enter(); err != nil {
		return nil, err
	}
	defer p.leave()
	a, err := p.or()
	if err != nil || !p.name("if") {
		return a, err
	}
	line := p.next().line
	c, err := p.or()
	if err != nil {
		return nil, err
	}
	var b expr
	if p.name("else") {
		p.next()
		if b, err = p.expr(); err != nil {
			return nil, err
		}
	}
	return &condExpr{line: line, then: a, cond: c, els: b}, nil
}

func (p *parser) logic(word string, next func() (expr, error)) (expr, error) {
	a, err := next()
	for err == nil && p.name(word) {
		line := p.next().line
		var b expr
		if b, err = next(); err == nil {
			a = &logicExpr{line: line, or: word == "or", a: a, b: b}
		}
	}
	if err != nil {
		return nil, err
	}
	return a, nil
}

func (p *parser) or() (expr, error)  { return p.logic("or", p.and) }
func (p *parser) and() (expr, error) { return p.logic("and", p.not) }

func (p *parser) not() (expr, error) {
	if !p.name("not") {
		return p.compare()
	}
	if err := p.enter(); err != nil {
		return nil, err
	}
	defer p.leave()
	line := p.next().line
	x, err := p.not()
	if err != nil {
		return nil, err
	}
	return &notExpr{line: line, x: x}, nil
}

func (p *parser) compare() (expr, error) {
	a, err := p.math1()
	if err != nil {
		return nil, err
	}
	n := &cmpExpr{line: p.peek().line, first: a}
	for {
		var op string
		t := p.peek()
		switch {
		case t.kind == tOp && slices.Contains([]string{"==", "!=", "<", "<=", ">", ">="}, t.s):
			op = t.s
			p.next()
		case p.name("in"):
			op = "in"
			p.next()
		case p.name("not") && p.after().kind == tName && p.after().s == "in":
			op = "not in"
			p.i += 2
		default:
			if len(n.ops) == 0 {
				return a, nil
			}
			return n, nil
		}
		b, err := p.math1()
		if err != nil {
			return nil, err
		}
		n.ops, n.rest = append(n.ops, op), append(n.rest, b)
	}
}

func (p *parser) binary(next func() (expr, error), ops ...string) (expr, error) {
	a, err := next()
	for err == nil {
		t := p.peek()
		if t.kind != tOp || !slices.Contains(ops, t.s) {
			break
		}
		p.next()
		var b expr
		if b, err = next(); err == nil {
			a = &binExpr{line: t.line, op: t.s, a: a, b: b}
		}
	}
	if err != nil {
		return nil, err
	}
	return a, nil
}

func (p *parser) math1() (expr, error)  { return p.binary(p.concat, "+", "-") }
func (p *parser) concat() (expr, error) { return p.binary(p.math2, "~") }
func (p *parser) math2() (expr, error) {
	return p.binary(func() (expr, error) { return p.unary(true) }, "*", "/", "//", "%")
}

func (p *parser) unary(filters bool) (expr, error) {
	if err := p.enter(); err != nil {
		return nil, err
	}
	defer p.leave()
	var x expr
	var err error
	if t := p.peek(); t.kind == tOp && (t.s == "-" || t.s == "+") {
		p.next()
		if x, err = p.unary(false); err != nil {
			return nil, err
		}
		x = &negExpr{line: t.line, neg: t.s == "-", x: x}
	} else if x, err = p.primary(); err != nil {
		return nil, err
	}
	if x, err = p.postfix(x); err != nil {
		return nil, err
	}
	if filters {
		return p.filters(x)
	}
	return x, nil
}

func (p *parser) primary() (expr, error) {
	t := p.next()
	switch t.kind {
	case tName:
		switch t.s {
		case "true", "True":
			return &lit{true}, nil
		case "false", "False":
			return &lit{false}, nil
		case "none", "None":
			return &lit{nil}, nil
		}
		return &nameExpr{line: t.line, name: t.s}, nil
	case tStr:
		s := t.s
		for p.peek().kind == tStr {
			s += p.next().s
		}
		return &lit{s}, nil
	case tInt:
		return &lit{t.n}, nil
	case tFloat:
		return &lit{t.f}, nil
	case tOp:
		switch t.s {
		case "(":
			if p.op(")") {
				p.next()
				return &listExpr{}, nil
			}
			e, err := p.expr()
			if err != nil {
				return nil, err
			}
			if !p.op(",") {
				return e, p.expectOp(")")
			}
			items, err := p.items(")", e)
			return &listExpr{items: items}, err
		case "[":
			items, err := p.items("]")
			return &listExpr{items: items}, err
		case "{":
			d := &dictExpr{}
			for !p.op("}") {
				if len(d.keys) > 0 {
					if err := p.expectOp(","); err != nil {
						return nil, err
					}
					if p.op("}") {
						break
					}
				}
				k, err := p.expr()
				if err != nil {
					return nil, err
				}
				if err := p.expectOp(":"); err != nil {
					return nil, err
				}
				v, err := p.expr()
				if err != nil {
					return nil, err
				}
				d.keys, d.vals = append(d.keys, k), append(d.vals, v)
			}
			p.next()
			return d, nil
		}
	}
	return nil, errAt(t.line, "expected a value, got %s", describe(t))
}

// items reads expressions separated by commas up to close, which it reads too.
func (p *parser) items(close string, first ...expr) ([]expr, error) {
	items := first
	for !p.op(close) {
		if len(items) > 0 {
			if err := p.expectOp(","); err != nil {
				return nil, err
			}
			if p.op(close) {
				break
			}
		}
		e, err := p.expr()
		if err != nil {
			return nil, err
		}
		items = append(items, e)
	}
	p.next()
	return items, nil
}

func (p *parser) postfix(x expr) (expr, error) {
	for {
		t := p.peek()
		switch {
		case p.op("."):
			p.next()
			k := p.next()
			switch k.kind {
			case tName:
				if !p.op("(") {
					x = &getExpr{line: k.line, obj: x, key: &lit{k.s}}
					continue
				}
				p.next()
				args, err := p.items(")")
				if err != nil {
					return nil, err
				}
				x = &methodExpr{line: k.line, obj: x, name: k.s, args: args}
			case tInt:
				x = &getExpr{line: k.line, obj: x, key: &lit{k.n}}
			default:
				return nil, errAt(k.line, "expected a name after '.', got %s", describe(k))
			}
		case p.op("["):
			p.next()
			if p.op(":") {
				return nil, p.fail("slices are not supported")
			}
			k, err := p.expr()
			if err != nil {
				return nil, err
			}
			if p.op(":") {
				return nil, p.fail("slices are not supported")
			}
			if err := p.expectOp("]"); err != nil {
				return nil, err
			}
			x = &getExpr{line: t.line, obj: x, key: k}
		case p.op("("):
			if n, ok := x.(*nameExpr); ok {
				return nil, errAt(t.line, "%s() is not supported: there are no global functions", n.name)
			}
			return nil, errAt(t.line, "this value cannot be called")
		default:
			return x, nil
		}
	}
}

func (p *parser) filters(x expr) (expr, error) {
	for {
		switch {
		case p.op("|"):
			line := p.next().line
			name, err := p.ident()
			if err != nil {
				return nil, err
			}
			f, ok := filters[name]
			if !ok {
				return nil, errAt(line, "unknown filter %q", name)
			}
			n := &filterExpr{line: line, name: name, f: f, x: x}
			if p.op("(") {
				p.next()
				if n.pos, n.kw, err = p.callArgs(); err != nil {
					return nil, err
				}
			}
			x = n
		case p.name("is"):
			line := p.next().line
			neg := p.name("not")
			if neg {
				p.next()
			}
			name, err := p.ident()
			if err != nil {
				return nil, err
			}
			t, ok := tests[name]
			if !ok {
				return nil, errAt(line, "unknown test %q", name)
			}
			n := &testExpr{line: line, name: name, t: t, neg: neg, x: x}
			if p.op("(") {
				p.next()
				var kw map[string]expr
				if n.args, kw, err = p.callArgs(); err != nil {
					return nil, err
				}
				if len(kw) > 0 {
					return nil, errAt(line, "tests take no named arguments")
				}
			} else if p.argStart() {
				a, err := p.primary()
				if err == nil {
					a, err = p.postfix(a)
				}
				if err != nil {
					return nil, err
				}
				n.args = []expr{a}
			}
			x = n
		default:
			return x, nil
		}
	}
}

// argStart says whether the next token starts the one argument of a test written without parentheses.
func (p *parser) argStart() bool {
	t := p.peek()
	switch t.kind {
	case tStr, tInt, tFloat:
		return true
	case tName:
		return !slices.Contains([]string{"and", "or", "else", "if", "is", "in", "not"}, t.s)
	case tOp:
		return t.s == "[" || t.s == "{"
	}
	return false
}

func (p *parser) callArgs() ([]expr, map[string]expr, error) {
	var pos []expr
	kw := map[string]expr{}
	for !p.op(")") {
		if len(pos)+len(kw) > 0 {
			if err := p.expectOp(","); err != nil {
				return nil, nil, err
			}
			if p.op(")") {
				break
			}
		}
		if t := p.peek(); t.kind == tName && p.after().kind == tOp && p.after().s == "=" {
			p.i += 2
			if _, dup := kw[t.s]; dup {
				return nil, nil, errAt(t.line, "argument %q is given twice", t.s)
			}
			e, err := p.expr()
			if err != nil {
				return nil, nil, err
			}
			kw[t.s] = e
			continue
		}
		e, err := p.expr()
		if err != nil {
			return nil, nil, err
		}
		pos = append(pos, e)
	}
	p.next()
	return pos, kw, nil
}
