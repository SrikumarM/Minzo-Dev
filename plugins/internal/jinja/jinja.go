// SPDX-License-Identifier: Apache-2.0

// Package jinja renders text templates written in a subset of the Jinja2 template language. It is our own code,
// written from the language's public behaviour, for the LinuxTemplate and WinTemplate tasks.
//
// Supported: {{ expressions }}, {% if %}/{% elif %}/{% else %}, {% for %} with else, a filter condition and the
// loop variable, {% set %} (also as a block), {# comments #}, {% raw %}, whitespace control with - and +,
// trim blocks, lstrip blocks, custom delimiters and the newline sequence. filters.go lists the filters and tests.
//
// An undefined variable is an error wherever its value is used, but the default filter and the defined and
// undefined tests accept one, and x.y on an undefined x stays undefined. A none value prints as an empty string.
// Dictionaries are walked in sorted key order, and a trailing newline of the template is kept.
//
// shortcut: no macros, call blocks, include, import, extends, block, filter blocks, with, namespace(), global
// functions such as range() or lookup(), slices, "%" string formatting, line statements or autoescape; add one
// when a task needs it.
package jinja

import (
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"unicode/utf8"
)

// Options are the template settings. The zero value uses the standard delimiters, no trimming and "\n".
type Options struct {
	BlockStart, BlockEnd       string // default "{%" and "%}"
	VariableStart, VariableEnd string // default "{{" and "}}"
	CommentStart, CommentEnd   string // default "{#" and "#}"
	// TrimBlocks drops the first newline after a block or comment tag.
	TrimBlocks bool
	// LstripBlocks drops the spaces and tabs before a block or comment tag that starts a line.
	LstripBlocks bool
	// NewlineSequence is written for every newline of the template text: "\n" (the default), "\r\n" or "\r".
	// Newlines inside variable values are kept as they are.
	NewlineSequence string
}

// Error is a template error and the template line it was found on.
type Error struct {
	Line int
	Msg  string
}

func (e *Error) Error() string { return fmt.Sprintf("line %d: %s", e.Line, e.Msg) }

// Limits that stop a bad template from using all memory or time. Tests lower them.
var (
	maxOutput = 32 << 20   // bytes in the output or in one value
	maxItems  = 1 << 20    // items in one list
	maxSteps  = 10_000_000 // expressions evaluated plus loop rounds
)

// maxDepth is how deeply tags and expressions may nest.
const maxDepth = 100

// Render renders src with vars. Values in vars may be nil, bool, numbers, strings, json.Number, slices and maps
// of any element type; map keys become strings. A float64 without a fraction counts as an int, because
// encoding/json decodes every number to float64: pass json.Number to keep 1.0 a float. Every error except a bad
// Options value is an *Error.
func Render(src string, vars map[string]any, opt Options) (out string, err error) {
	if opt, err = opt.check(); err != nil {
		return "", err
	}
	toks, err := lex(src, opt)
	if err != nil {
		return "", err
	}
	nodes, err := parse(toks)
	if err != nil {
		return "", err
	}
	s := &state{vars: make(map[string]any, len(vars)), frames: []map[string]any{{}}, out: &buf{}, line: 1}
	for k, v := range vars {
		s.vars[k] = normalize(v)
	}
	defer func() {
		if r := recover(); r != nil {
			if _, ok := r.(tooBig); !ok {
				panic(r)
			}
			out, err = "", errAt(s.line, "the output is larger than %d bytes", maxOutput)
		}
	}()
	if err := s.render(nodes); err != nil {
		return "", err
	}
	return s.out.String(), nil
}

func (o Options) check() (Options, error) {
	for _, d := range []struct {
		p   *string
		def string
	}{{&o.BlockStart, "{%"}, {&o.BlockEnd, "%}"}, {&o.VariableStart, "{{"}, {&o.VariableEnd, "}}"},
		{&o.CommentStart, "{#"}, {&o.CommentEnd, "#}"}} {
		if *d.p == "" {
			*d.p = d.def
		}
		if !utf8.ValidString(*d.p) { // lex builds a regexp from the delimiters
			return o, fmt.Errorf("the delimiter %q is not valid UTF-8", *d.p)
		}
	}
	if o.NewlineSequence == "" {
		o.NewlineSequence = "\n"
	}
	if o.NewlineSequence != "\n" && o.NewlineSequence != "\r\n" && o.NewlineSequence != "\r" {
		return o, fmt.Errorf(`the newline sequence must be \n, \r\n or \r, not %q`, o.NewlineSequence)
	}
	if o.BlockStart == o.VariableStart || o.BlockStart == o.CommentStart || o.VariableStart == o.CommentStart {
		return o, errors.New("the block, variable and comment start strings must differ")
	}
	return o, nil
}

func errAt(line int, format string, a ...any) error {
	return &Error{Line: line, Msg: fmt.Sprintf(format, a...)}
}

// at gives err the template line, unless it has one already.
func at(line int, err error) error {
	var e *Error
	if err == nil || errors.As(err, &e) {
		return err
	}
	return &Error{Line: line, Msg: err.Error()}
}

const (
	tEOF   = iota
	tText  // template text
	tVar   // a variable tag starts
	tBlock // a block tag starts
	tEnd   // a tag ends
	tName
	tStr
	tInt
	tFloat
	tOp
)

type token struct {
	kind int
	s    string
	n    int64
	f    float64
	line int
}

// spaces is what "-" trims, as Python's str.strip does for ASCII.
const spaces = " \t\r\n\v\f"

// ops are the operators, two-byte ones first.
var ops = []string{"//", "==", "!=", "<=", ">=", "+", "-", "*", "/", "%", "~", "<", ">", "(", ")", "[", "]",
	"{", "}", ",", ".", ":", "|", "="}

type lexer struct {
	src      string
	o        Options
	pos      int
	line     int
	toks     []token
	trimNext bool      // the last tag ended with "-": drop the whitespace at the start of the next text
	starts   [3]string // variable, block and comment start
	next     [3]int    // cached index of each start at or after pos; -1 when there is none, -2 when unknown
	rawStart *regexp.Regexp
	rawEnd   *regexp.Regexp
	nl       *strings.Replacer
}

func lex(src string, o Options) ([]token, error) {
	q := regexp.QuoteMeta
	l := &lexer{src: src, o: o, line: 1,
		starts:   [3]string{o.VariableStart, o.BlockStart, o.CommentStart},
		next:     [3]int{-2, -2, -2},
		rawStart: regexp.MustCompile(`\A\s*raw\s*(-?)` + q(o.BlockEnd)),
		rawEnd:   regexp.MustCompile(q(o.BlockStart) + `([-+]?)\s*endraw\s*(-?)` + q(o.BlockEnd)),
		nl:       strings.NewReplacer("\r\n", o.NewlineSequence, "\r", o.NewlineSequence, "\n", o.NewlineSequence),
	}
	if err := l.run(); err != nil {
		return nil, err
	}
	return l.toks, nil
}

func (l *lexer) emit(kind int, s string, line int) {
	l.toks = append(l.toks, token{kind: kind, s: s, line: line})
}

func (l *lexer) advance(to int) {
	l.line += strings.Count(l.src[l.pos:to], "\n")
	l.pos = to
}

func (l *lexer) text(s string, line int) {
	if s != "" {
		l.emit(tText, l.nl.Replace(s), line)
	}
}

func (l *lexer) run() error {
	for {
		idx, kind := -1, 0
		for i, s := range l.starts {
			if l.next[i] == -2 || (l.next[i] >= 0 && l.next[i] < l.pos) {
				l.next[i] = -1
				if j := strings.Index(l.src[l.pos:], s); j >= 0 {
					l.next[i] = l.pos + j
				}
			}
			if n := l.next[i]; n >= 0 && (idx < 0 || n < idx || (n == idx && len(s) > len(l.starts[kind]))) {
				idx, kind = n, i
			}
		}
		end := idx
		if idx < 0 {
			end = len(l.src)
		}
		text, start, line := l.src[l.pos:end], l.pos, l.line
		if l.trimNext {
			text, l.trimNext = strings.TrimLeft(text, spaces), false
		}
		if idx < 0 {
			l.text(text, line)
			l.advance(end)
			l.emit(tEOF, "", l.line)
			return nil
		}
		after := idx + len(l.starts[kind])
		mod := byte(0)
		if after < len(l.src) && (l.src[after] == '-' || (l.src[after] == '+' && kind != 0)) {
			mod = l.src[after]
			after++
		}
		switch {
		case mod == '-':
			text = strings.TrimRight(text, spaces)
		case mod != '+' && kind != 0 && l.o.LstripBlocks:
			text = lstripLine(text, start == 0 || l.src[start-1] == '\n')
		}
		l.text(text, line)
		l.advance(after)
		var err error
		switch kind {
		case 0:
			err = l.tag(tVar, l.o.VariableEnd)
		case 1:
			err = l.block()
		default:
			err = l.comment()
		}
		if err != nil {
			return err
		}
	}
}

// lstripLine drops the spaces and tabs at the end of s when only they stand between the start of the line and
// the tag that follows; atLineStart says whether s itself starts a line.
func lstripLine(s string, atLineStart bool) string {
	k := len(s)
	for k > 0 && (s[k-1] == ' ' || s[k-1] == '\t') {
		k--
	}
	if (k == 0 && atLineStart) || (k > 0 && s[k-1] == '\n') {
		return s[:k]
	}
	return s
}

// cutNewline drops one leading "\n" or "\r\n".
func cutNewline(s string) string {
	if strings.HasPrefix(s, "\r\n") {
		return s[2:]
	}
	return strings.TrimPrefix(s, "\n")
}

// afterTag applies the end modifier of a tag, or trim blocks.
func (l *lexer) afterTag(mod byte, block bool) {
	switch {
	case mod == '-':
		l.trimNext = true
	case mod != '+' && block && l.o.TrimBlocks:
		rest := l.src[l.pos:]
		l.advance(l.pos + len(rest) - len(cutNewline(rest)))
	}
}

func (l *lexer) comment() error {
	line := l.line
	j := strings.Index(l.src[l.pos:], l.o.CommentEnd)
	if j < 0 {
		return errAt(line, "the comment is not closed with %q", l.o.CommentEnd)
	}
	end := l.pos + j
	mod := byte(0)
	if j > 0 && (l.src[end-1] == '-' || l.src[end-1] == '+') {
		mod = l.src[end-1]
	}
	l.advance(end + len(l.o.CommentEnd))
	l.afterTag(mod, true)
	return nil
}

func (l *lexer) block() error {
	line := l.line
	m := l.rawStart.FindStringSubmatchIndex(l.src[l.pos:])
	if m == nil {
		return l.tag(tBlock, l.o.BlockEnd)
	}
	bodyStart := l.pos + m[1]
	e := l.rawEnd.FindStringSubmatchIndex(l.src[bodyStart:])
	if e == nil {
		return errAt(line, "the raw block has no endraw tag")
	}
	body, atStart := l.src[bodyStart:bodyStart+e[0]], false
	if m[3] > m[2] {
		body = strings.TrimLeft(body, spaces)
	} else if l.o.TrimBlocks {
		cut := cutNewline(body)
		body, atStart = cut, len(cut) < len(body)
	}
	switch l.src[bodyStart+e[2] : bodyStart+e[3]] {
	case "-":
		body = strings.TrimRight(body, spaces)
	case "":
		if l.o.LstripBlocks {
			body = lstripLine(body, atStart)
		}
	}
	l.advance(bodyStart)
	l.text(body, l.line)
	l.advance(bodyStart + e[1])
	mod := byte(0)
	if e[5] > e[4] {
		mod = '-'
	}
	l.afterTag(mod, true)
	return nil
}

// tag reads the tokens of a variable or block tag up to its end string, outside any brackets.
func (l *lexer) tag(kind int, end string) error {
	line := l.line
	l.emit(kind, "", line)
	var open []byte
	for {
		for l.pos < len(l.src) && strings.IndexByte(spaces, l.src[l.pos]) >= 0 {
			l.advance(l.pos + 1)
		}
		if l.pos >= len(l.src) {
			return errAt(line, "the tag is not closed with %q", end)
		}
		rest := l.src[l.pos:]
		if len(open) == 0 {
			mod := byte(0)
			if (rest[0] == '-' || (rest[0] == '+' && kind == tBlock)) && strings.HasPrefix(rest[1:], end) {
				mod = rest[0]
				rest = rest[1:]
			}
			if strings.HasPrefix(rest, end) {
				l.advance(len(l.src) - len(rest) + len(end))
				l.emit(tEnd, "", l.line)
				l.afterTag(mod, kind == tBlock)
				return nil
			}
		}
		if err := l.token(rest, &open); err != nil {
			return err
		}
	}
}

func isDigit(c byte) bool { return c >= '0' && c <= '9' }
func isAlpha(c byte) bool { return c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c == '_' }

// token reads one token at the start of rest.
func (l *lexer) token(rest string, open *[]byte) error {
	line := l.line
	c := rest[0]
	switch {
	case isAlpha(c):
		n := 1
		for n < len(rest) && (isAlpha(rest[n]) || isDigit(rest[n])) {
			n++
		}
		l.emit(tName, rest[:n], line)
		l.advance(l.pos + n)
	case isDigit(c):
		n, float := 0, false
		digits := func() {
			for n < len(rest) && (isDigit(rest[n]) || rest[n] == '_') {
				n++
			}
		}
		digits()
		if n+1 < len(rest) && rest[n] == '.' && isDigit(rest[n+1]) {
			n++
			digits()
			float = true
		}
		if n < len(rest) && (rest[n] == 'e' || rest[n] == 'E') {
			m := n + 1
			if m < len(rest) && (rest[m] == '+' || rest[m] == '-') {
				m++
			}
			if m < len(rest) && isDigit(rest[m]) {
				n = m
				digits()
				float = true
			}
		}
		lit := strings.ReplaceAll(rest[:n], "_", "")
		t := token{kind: tInt, line: line}
		var err error
		if float {
			t.kind = tFloat
			t.f, err = strconv.ParseFloat(lit, 64)
		} else {
			t.n, err = strconv.ParseInt(lit, 10, 64)
		}
		if err != nil {
			return errAt(line, "the number %s is too big", rest[:n])
		}
		l.toks = append(l.toks, t)
		l.advance(l.pos + n)
	case c == '\'' || c == '"':
		var b strings.Builder
		i := 1
		for {
			if i >= len(rest) {
				return errAt(line, "the string is not closed")
			}
			ch := rest[i]
			if ch == c {
				i++
				break
			}
			if ch != '\\' || i+1 >= len(rest) {
				b.WriteByte(ch)
				i++
				continue
			}
			if e := rest[i+1]; e == '\'' || e == '"' || e == '\\' {
				b.WriteByte(e)
				i += 2
				continue
			}
			if r, _, tail, err := strconv.UnquoteChar(rest[i:], 0); err == nil {
				b.WriteRune(r)
				i = len(rest) - len(tail)
				continue
			}
			b.WriteByte('\\') // an unknown escape stays as it is, as in Python
			i++
		}
		l.emit(tStr, b.String(), line)
		l.advance(l.pos + i)
	default:
		for _, op := range ops {
			if !strings.HasPrefix(rest, op) {
				continue
			}
			switch op {
			case "(", "[", "{":
				*open = append(*open, op[0])
			case ")", "]", "}":
				want := map[string]byte{")": '(', "]": '[', "}": '{'}[op]
				if len(*open) == 0 || (*open)[len(*open)-1] != want {
					return errAt(line, "unexpected %q", op)
				}
				*open = (*open)[:len(*open)-1]
			}
			l.emit(tOp, op, line)
			l.advance(l.pos + len(op))
			return nil
		}
		return errAt(line, "unexpected character %q", c)
	}
	return nil
}
