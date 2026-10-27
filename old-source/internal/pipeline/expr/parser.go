// SPDX-License-Identifier: Apache-2.0

package expr

import (
	"strings"
	"unicode/utf8"
)

// MaxLength is the longest expression accepted, in characters.
const MaxLength = 10000

// Parse parses one expression.
func Parse(src string) (Node, error) {
	if n := utf8.RuneCountInString(src); n > MaxLength {
		return nil, errorf(0, "expression is %d characters long; the limit is %d", n, MaxLength)
	}
	toks, err := lex(src)
	if err != nil {
		return nil, err
	}
	p := &parser{toks: toks}
	if p.peek().kind == tEOF {
		return nil, errorf(0, "expression is empty")
	}
	n, err := p.expr()
	if err != nil {
		return nil, err
	}
	if t := p.peek(); t.kind != tEOF {
		return nil, errorf(t.pos, "unexpected %s", t.describe())
	}
	return n, nil
}

type parser struct {
	toks []token
	i    int
}

func (p *parser) peek() token { return p.toks[p.i] }

func (p *parser) next() token {
	t := p.toks[p.i]
	if t.kind != tEOF {
		p.i++
	}
	return t
}

func (p *parser) expect(kind tokKind, what string) (token, error) {
	t := p.next()
	if t.kind != kind {
		return t, errorf(t.pos, "expected %s, found %s", what, t.describe())
	}
	return t, nil
}

// expr parses a primary value followed by any number of '.name', '.*' and '[index]' suffixes.
func (p *parser) expr() (Node, error) {
	n, err := p.primary()
	if err != nil {
		return nil, err
	}
	for {
		switch t := p.peek(); t.kind {
		case tDot:
			p.next()
			k := p.next()
			switch k.kind {
			case tStar:
				n = &Wildcard{At: t.pos, Target: n}
			case tIdent:
				n = &Member{At: k.pos, Target: n, Key: k.text}
			default:
				return nil, errorf(k.pos, "expected a property name after '.', found %s", k.describe())
			}
		case tLBrack:
			p.next()
			idx, err := p.expr()
			if err != nil {
				return nil, err
			}
			if _, err := p.expect(tRBrack, "']'"); err != nil {
				return nil, err
			}
			n = &Index{At: t.pos, Target: n, Index: idx}
		default:
			return n, nil
		}
	}
}

func (p *parser) primary() (Node, error) {
	t := p.next()
	switch t.kind {
	case tString:
		return &Literal{At: t.pos, Value: String(t.text)}, nil
	case tNumber:
		return &Literal{At: t.pos, Value: Number(t.num)}, nil
	case tVersion:
		return &Literal{At: t.pos, Value: Version(t.ver)}, nil
	case tIdent:
		switch strings.ToLower(t.text) {
		case "true":
			return &Literal{At: t.pos, Value: Bool(true)}, nil
		case "false":
			return &Literal{At: t.pos, Value: Bool(false)}, nil
		case "null":
			return &Literal{At: t.pos, Value: Null()}, nil
		}
		if p.peek().kind != tLParen {
			return &Name{At: t.pos, Name: t.text}, nil
		}
		p.next()
		call := &Call{At: t.pos, Name: t.text}
		if p.peek().kind == tRParen {
			p.next()
			return call, nil
		}
		for {
			arg, err := p.expr()
			if err != nil {
				return nil, err
			}
			call.Args = append(call.Args, arg)
			sep := p.next()
			if sep.kind == tRParen {
				return call, nil
			}
			if sep.kind != tComma {
				return nil, errorf(sep.pos, "expected ',' or ')', found %s", sep.describe())
			}
		}
	}
	return nil, errorf(t.pos, "unexpected %s", t.describe())
}
