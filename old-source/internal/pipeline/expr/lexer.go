// SPDX-License-Identifier: Apache-2.0

// Package expr parses and evaluates the pipeline expression language described in
// docs/expressions.md. One parser serves ${{ }}, $[ ] and conditions; the evaluation mode
// decides which functions are allowed.
package expr

import (
	"strconv"
	"strings"
	"unicode"
)

type tokKind uint8

const (
	tEOF tokKind = iota
	tString
	tNumber
	tVersion
	tIdent
	tLBrack
	tRBrack
	tLParen
	tRParen
	tDot
	tComma
	tStar
)

var punct = map[rune]tokKind{'[': tLBrack, ']': tRBrack, '(': tLParen, ')': tRParen, '.': tDot, ',': tComma, '*': tStar}

type token struct {
	kind tokKind
	pos  int
	text string // string contents, identifier or literal text
	num  float64
	ver  []int
}

func (t token) describe() string {
	switch t.kind {
	case tEOF:
		return "end of expression"
	case tString:
		return "string '" + t.text + "'"
	}
	return "'" + t.text + "'"
}

func isDigit(r rune) bool      { return r >= '0' && r <= '9' }
func isIdentStart(r rune) bool { return r == '_' || r < unicode.MaxASCII && unicode.IsLetter(r) }
func isIdentPart(r rune) bool  { return isIdentStart(r) || isDigit(r) || r == '-' }

// lex splits an expression into tokens. Positions are character offsets.
func lex(src string) ([]token, error) {
	rs := []rune(src)
	var toks []token
	for i := 0; i < len(rs); {
		c := rs[i]
		switch {
		case unicode.IsSpace(c):
			i++
		case c == '\'':
			start := i
			var b strings.Builder
			for i++; ; i++ {
				if i >= len(rs) {
					return nil, errorf(start, "string is not closed")
				}
				if rs[i] == '\'' {
					if i+1 < len(rs) && rs[i+1] == '\'' {
						b.WriteRune('\'')
						i++
						continue
					}
					i++
					break
				}
				b.WriteRune(rs[i])
			}
			toks = append(toks, token{kind: tString, pos: start, text: b.String()})
		case isDigit(c) || c == '-' && i+1 < len(rs) && isDigit(rs[i+1]):
			start := i
			i++
			parts := 1
			for i < len(rs) && isDigit(rs[i]) {
				i++
			}
			for i+1 < len(rs) && rs[i] == '.' && isDigit(rs[i+1]) {
				parts++
				for i++; i < len(rs) && isDigit(rs[i]); i++ {
				}
			}
			text := string(rs[start:i])
			if i < len(rs) && (isIdentPart(rs[i]) || rs[i] == '.') {
				return nil, errorf(start, "invalid number '%s'", string(rs[start:i+1]))
			}
			tok, err := numberToken(text, start, parts)
			if err != nil {
				return nil, err
			}
			toks = append(toks, tok)
		case isIdentStart(c):
			start := i
			for i < len(rs) && isIdentPart(rs[i]) {
				i++
			}
			toks = append(toks, token{kind: tIdent, pos: start, text: string(rs[start:i])})
		default:
			kind, ok := punct[c]
			if !ok {
				return nil, errorf(i, "unexpected character '%c'", c)
			}
			toks = append(toks, token{kind: kind, pos: i, text: string(c)})
			i++
		}
	}
	return append(toks, token{kind: tEOF, pos: len(rs)}), nil
}

// numberToken makes a number (one or two parts) or a version (three or four parts).
func numberToken(text string, pos, parts int) (token, error) {
	switch {
	case parts <= 2:
		n, err := strconv.ParseFloat(text, 64)
		if err != nil {
			return token{}, errorf(pos, "invalid number '%s'", text)
		}
		return token{kind: tNumber, pos: pos, text: text, num: n}, nil
	case parts <= 4 && text[0] != '-':
		v, ok := parseVersion(text)
		if !ok {
			return token{}, errorf(pos, "invalid version '%s'", text)
		}
		return token{kind: tVersion, pos: pos, text: text, ver: v}, nil
	}
	return token{}, errorf(pos, "invalid version '%s'", text)
}
