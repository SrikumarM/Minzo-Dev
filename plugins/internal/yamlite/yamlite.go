// SPDX-License-Identifier: Apache-2.0

// Package yamlite reads one YAML document of a common subset, for task inputs and variable files.
//
// Supported: block mappings and sequences (a sequence may sit at its key's indent), flow [ ] and { }
// over several lines, plain, single-quoted and double-quoted scalars (with every YAML escape) over
// several lines, | and > block scalars with chomping (- +) and indent digits, comments, a leading
// --- and a closing ..., and the YAML 1.2 core schema: null (null, ~, empty), true/false, integers
// (decimal, 0o octal, 0x hex) and floats (with .inf and .nan). As in YAML 1.2, yes/no/on/off and
// 0755 are not booleans or octal: they are the string "yes" and the integer 755.
//
// Refused with an error that names the line: anchors and aliases, tags, ? complex keys, directives,
// a second document, duplicate keys, tabs in indentation, integers past int64, nesting past MaxDepth.
package yamlite

import (
	"bytes"
	"fmt"
	"math"
	"regexp"
	"strconv"
	"strings"
	"unicode/utf8"
)

// MaxDepth is the deepest nesting of mappings and sequences Parse accepts.
const MaxDepth = 64

// Error is a parse error at a 1-based line.
type Error struct {
	Line int
	Msg  string
}

func (e *Error) Error() string { return fmt.Sprintf("line %d: %s", e.Line, e.Msg) }

// Parse reads one YAML document. The result is nil, string, bool, int64, float64, []any or
// map[string]any; mapping keys are always strings (a plain key keeps its text, so 1: is "1").
// An empty document is nil. float64 may be ±Inf or NaN (.inf, .nan), which encoding/json refuses.
func Parse(data []byte) (any, error) {
	data = bytes.TrimPrefix(data, []byte("\xef\xbb\xbf"))
	if !utf8.Valid(data) {
		return nil, &Error{Line: 1, Msg: "the text is not valid UTF-8"}
	}
	data = bytes.ReplaceAll(data, []byte("\r\n"), []byte("\n"))
	data = bytes.ReplaceAll(data, []byte("\r"), []byte("\n"))
	p := &parser{src: data, line: 1}
	if err := p.skipToContent(); err != nil {
		return nil, err
	}
	if p.col() == 0 && p.peek() == '%' {
		return nil, p.errf("directives (%%) are not supported")
	}
	var v any
	var err error
	switch {
	case p.eof():
	case p.marker("---"):
		p.pos += 3
		v, err = p.value(-1, true) // like after a -, a mapping may start on the --- line
	case p.marker("..."):
	default:
		v, err = p.block(-1)
	}
	if err != nil {
		return nil, err
	}
	if err := p.skipToContent(); err != nil {
		return nil, err
	}
	if p.marker("...") {
		p.pos += 3
		if err := p.skipToContent(); err != nil {
			return nil, err
		}
	}
	switch {
	case p.eof():
		return v, nil
	case p.marker("---"):
		return nil, p.errf("a second document (---) is not supported: use one document per file")
	default:
		return nil, p.errf("unexpected text %q: check the indentation", p.lineRest())
	}
}

type parser struct {
	src       []byte
	pos       int
	line      int // line of pos, from 1
	lineStart int // offset of the line's first byte
	depth     int
}

type state struct{ pos, line, lineStart int }

func (p *parser) save() state     { return state{p.pos, p.line, p.lineStart} }
func (p *parser) restore(s state) { p.pos, p.line, p.lineStart = s.pos, s.line, s.lineStart }

func (p *parser) errf(format string, a ...any) error {
	return &Error{Line: p.line, Msg: fmt.Sprintf(format, a...)}
}

func (p *parser) eof() bool { return p.pos >= len(p.src) }
func (p *parser) col() int  { return p.pos - p.lineStart }

// at is the byte off bytes ahead, 0 past the end.
func (p *parser) at(off int) byte {
	if i := p.pos + off; i < len(p.src) {
		return p.src[i]
	}
	return 0
}

func (p *parser) peek() byte { return p.at(0) }

// blank reports whether the byte off ahead ends a token: space, tab, line break or the end.
func (p *parser) blank(off int) bool {
	c := p.at(off)
	return c == 0 && p.pos+off >= len(p.src) || c == ' ' || c == '\t' || c == '\n'
}

func (p *parser) newline() {
	p.pos++
	p.line++
	p.lineStart = p.pos
}

func (p *parser) lineEnd() bool { return p.eof() || p.peek() == '\n' }

func (p *parser) lineRest() string {
	end := bytes.IndexByte(p.src[p.pos:], '\n')
	if end < 0 {
		end = len(p.src) - p.pos
	}
	return string(p.src[p.pos : p.pos+min(end, 40)])
}

// marker reports whether a document marker (--- or ...) starts the line at pos.
func (p *parser) marker(m string) bool {
	return p.col() == 0 && bytes.HasPrefix(p.src[p.pos:], []byte(m)) && p.blank(3)
}

// skipInline skips spaces, tabs and a comment up to the line break.
func (p *parser) skipInline() {
	for !p.eof() {
		switch c := p.peek(); {
		case c == ' ' || c == '\t':
			p.pos++
		case c == '#' && (p.pos == p.lineStart || p.src[p.pos-1] == ' ' || p.src[p.pos-1] == '\t'):
			for !p.lineEnd() {
				p.pos++
			}
		default:
			return
		}
	}
}

// skipToContent skips blank lines and comments to the next content, refusing tab indentation.
func (p *parser) skipToContent() error {
	for {
		if p.pos == p.lineStart {
			for p.peek() == ' ' {
				p.pos++
			}
			if p.peek() == '\t' {
				s := p.pos
				for p.peek() == ' ' || p.peek() == '\t' {
					p.pos++
				}
				if !p.lineEnd() && p.peek() != '#' {
					p.pos = s
					return p.errf("a tab is used for indentation: indent with spaces")
				}
			}
		}
		p.skipInline()
		if p.eof() || p.peek() != '\n' {
			return nil
		}
		p.newline()
	}
}

func (p *parser) enter() error {
	if p.depth++; p.depth > MaxDepth {
		return p.errf("the nesting is deeper than %d levels", MaxDepth)
	}
	return nil
}

// value parses the node after an indicator (key:, - or ---) at pos on the same line. parent is
// the indent of the mapping or sequence the indicator belongs to; dash says it is a sequence's -.
func (p *parser) value(parent int, dash bool) (any, error) {
	p.skipInline()
	if !p.lineEnd() {
		return p.inline(parent, dash)
	}
	if err := p.skipToContent(); err != nil {
		return nil, err
	}
	if p.eof() || p.marker("---") || p.marker("...") {
		return nil, nil
	}
	switch c := p.col(); {
	case c > parent:
		return p.block(parent)
	case c == parent && !dash && p.peek() == '-' && p.blank(1):
		return p.seq(c) // a sequence may sit at its key's indent
	}
	return nil, nil
}

// block parses a node that starts a line, at an indent above parent.
func (p *parser) block(parent int) (any, error) {
	n := p.col()
	switch c := p.peek(); {
	case c == '-' && p.blank(1):
		return p.seq(n)
	case c == '[' || c == '{':
		return p.flowLine()
	case c == '|' || c == '>':
		return p.blockScalar(parent)
	}
	if err := p.checkStart(); err != nil {
		return nil, err
	}
	if p.keyAhead() {
		return p.mapping(n)
	}
	return p.scalar(parent)
}

// inline parses a node on the same line as its indicator.
func (p *parser) inline(parent int, dash bool) (any, error) {
	n := p.col()
	switch c := p.peek(); {
	case c == '-' && p.blank(1):
		if !dash {
			return nil, p.errf("a sequence cannot start on the line of its key: put it on the next line")
		}
		return p.seq(n)
	case c == '[' || c == '{':
		return p.flowLine()
	case c == '|' || c == '>':
		return p.blockScalar(parent)
	}
	if err := p.checkStart(); err != nil {
		return nil, err
	}
	if p.keyAhead() {
		if !dash {
			return nil, p.errf("a mapping cannot start on the line of its key (a: b: c): put it on the next line or quote the value")
		}
		return p.mapping(n)
	}
	return p.scalar(parent)
}

// checkStart refuses the node starts this package does not read.
func (p *parser) checkStart() error {
	switch c := p.peek(); c {
	case '&', '*':
		return p.errf("anchors and aliases (& and *) are not supported: write the value out")
	case '!':
		return p.errf("tags (!) are not supported: quote the value to make it a string")
	case '%', '@', '`':
		return p.errf("a plain value cannot start with %c: quote it", c)
	case ',', ']', '}':
		return p.errf("unexpected %c", c)
	case '?':
		if p.blank(1) {
			return p.errf("complex keys (?) are not supported")
		}
	case ':':
		if p.blank(1) {
			return p.errf("a key is missing before ':'")
		}
	}
	return nil
}

// keyAhead reports whether a one-line scalar followed by ': ' starts at pos.
func (p *parser) keyAhead() bool {
	s := p.save()
	defer p.restore(s)
	if c := p.peek(); c == '\'' || c == '"' {
		if _, err := p.quoted(); err != nil || p.line != s.line {
			return false
		}
		for p.peek() == ' ' || p.peek() == '\t' {
			p.pos++
		}
	} else {
		p.plainLine(false)
	}
	return p.peek() == ':' && p.blank(1)
}

func (p *parser) mapping(n int) (any, error) {
	if err := p.enter(); err != nil {
		return nil, err
	}
	defer func() { p.depth-- }()
	m := map[string]any{}
	for {
		line := p.line
		k, err := p.key()
		if err != nil {
			return nil, err
		}
		if _, dup := m[k]; dup {
			return nil, &Error{Line: line, Msg: fmt.Sprintf("the key %q is there twice", k)}
		}
		if m[k], err = p.value(n, false); err != nil {
			return nil, err
		}
		if err := p.skipToContent(); err != nil {
			return nil, err
		}
		if p.eof() || p.marker("---") || p.marker("...") || p.col() < n {
			return m, nil
		}
		if p.col() > n {
			return nil, p.errf("bad indentation: expected a key at column %d", n+1)
		}
	}
}

// key reads a block mapping key and its ':'.
func (p *parser) key() (string, error) {
	switch c := p.peek(); {
	case c == '-' && p.blank(1):
		return "", p.errf("a sequence item is not allowed here: check the indentation")
	case c == '[' || c == '{':
		return "", p.errf("a [ ] or { } key is not supported")
	}
	if err := p.checkStart(); err != nil {
		return "", err
	}
	var k string
	line := p.line
	if c := p.peek(); c == '\'' || c == '"' {
		var err error
		if k, err = p.quoted(); err != nil {
			return "", err
		}
		if p.line != line {
			return "", p.errf("a key must be on one line")
		}
		for p.peek() == ' ' || p.peek() == '\t' {
			p.pos++
		}
	} else if k = p.plainLine(false); k == "" {
		return "", p.errf("a key is missing")
	}
	if p.peek() != ':' || !p.blank(1) {
		return "", p.errf("expected ':' after the key %q", k)
	}
	p.pos++
	return k, nil
}

func (p *parser) seq(n int) (any, error) {
	if err := p.enter(); err != nil {
		return nil, err
	}
	defer func() { p.depth-- }()
	s := []any{}
	for {
		p.pos++ // the -
		v, err := p.value(n, true)
		if err != nil {
			return nil, err
		}
		s = append(s, v)
		if err := p.skipToContent(); err != nil {
			return nil, err
		}
		if p.eof() || p.marker("---") || p.marker("...") || p.col() < n {
			return s, nil
		}
		if p.col() > n {
			return nil, p.errf("bad indentation: expected - at column %d", n+1)
		}
		if p.peek() != '-' || !p.blank(1) {
			return s, nil // the key after a sequence at its key's indent
		}
	}
}

// scalar reads a quoted or plain scalar that must end its line; plain lines may continue above parent.
func (p *parser) scalar(parent int) (any, error) {
	var v any
	if c := p.peek(); c == '\'' || c == '"' {
		s, err := p.quoted()
		if err != nil {
			return nil, err
		}
		v = s
	} else {
		s, err := p.plainBlock(parent)
		if err != nil {
			return nil, err
		}
		if v, err = p.resolve(s); err != nil {
			return nil, err
		}
	}
	p.skipInline()
	if !p.lineEnd() {
		if p.peek() == ':' {
			return nil, p.errf("a mapping is not allowed here (a: b: c): quote the value")
		}
		return nil, p.errf("unexpected text %q after the value", p.lineRest())
	}
	return v, nil
}

// plainLine reads plain text to the end of the line, ': ', ' #' or, in flow, a flow indicator.
// The text has no trailing spaces; pos stays at the byte that ended it.
func (p *parser) plainLine(flow bool) string {
	start, end := p.pos, p.pos
	for !p.lineEnd() {
		c := p.peek()
		if c == ':' && (p.blank(1) || flow && strings.IndexByte(",[]{}", p.at(1)) >= 0) {
			break
		}
		if flow && strings.IndexByte(",[]{}", c) >= 0 {
			break
		}
		if c == '#' && p.pos > start && (p.src[p.pos-1] == ' ' || p.src[p.pos-1] == '\t') {
			break
		}
		p.pos++
		if c != ' ' && c != '\t' {
			end = p.pos
		}
	}
	return string(p.src[start:end])
}

// plainBlock reads a plain scalar in block context; lines indented above parent continue it.
func (p *parser) plainBlock(parent int) (string, error) {
	text := p.plainLine(false)
	if text == "" {
		return "", p.errf("a value is missing")
	}
	// plainLine stopped at a line break, ': ', a comment or the end; only a line break may continue.
	for p.peek() == '\n' {
		s := p.save()
		breaks := 0
		for {
			p.newline()
			for p.peek() == ' ' || p.peek() == '\t' {
				p.pos++
			}
			if p.peek() != '\n' {
				break
			}
			breaks++
		}
		if p.eof() || p.indent() <= parent || p.peek() == '#' || p.marker("---") || p.marker("...") {
			p.restore(s)
			return text, nil
		}
		next := p.plainLine(false)
		if next == "" {
			p.restore(s)
			return text, nil
		}
		if breaks == 0 {
			text += " " + next
		} else {
			text += strings.Repeat("\n", breaks) + next
		}
	}
	return text, nil
}

// indent is the count of spaces at the start of pos's line.
func (p *parser) indent() int {
	i := p.lineStart
	for i < len(p.src) && p.src[i] == ' ' {
		i++
	}
	return i - p.lineStart
}

// quoted reads a single- or double-quoted scalar, which may span lines.
func (p *parser) quoted() (string, error) {
	q := p.peek()
	line := p.line
	p.pos++
	var b []byte
	keep := 0 // bytes of b that trailing-space trimming at a line break must keep
	for {
		if p.eof() {
			return "", &Error{Line: line, Msg: fmt.Sprintf("the %c quote is not closed", q)}
		}
		c := p.peek()
		switch {
		case c == q && q == '\'' && p.at(1) == '\'':
			b = append(b, '\'')
			p.pos += 2
			keep = len(b)
		case c == q:
			p.pos++
			return string(b), nil
		case c == '\\' && q == '"':
			if p.at(1) == '\n' { // an escaped line break keeps the spaces before it and adds nothing
				p.pos++
				if err := p.fold(&b, true); err != nil {
					return "", err
				}
				keep = len(b)
				continue
			}
			r, n, err := p.escape()
			if err != nil {
				return "", err
			}
			b = utf8.AppendRune(b, r)
			p.pos += n
			keep = len(b)
		case c == '\n':
			b = b[:max(keep, len(bytes.TrimRight(b, " \t")))]
			if err := p.fold(&b, false); err != nil {
				return "", err
			}
			keep = len(b)
		default:
			b = append(b, c)
			p.pos++
		}
	}
}

// fold consumes a line break inside a quoted scalar with the empty lines and indent after it: one
// break is a space (nothing when escaped), each empty line a line break.
func (p *parser) fold(b *[]byte, escaped bool) error {
	breaks := 0
	for p.peek() == '\n' {
		p.newline()
		if p.marker("---") || p.marker("...") {
			return p.errf("a document marker inside a quoted value: close the quote")
		}
		for p.peek() == ' ' || p.peek() == '\t' {
			p.pos++
		}
		if p.peek() == '\n' {
			breaks++
		}
	}
	switch {
	case breaks > 0:
		*b = append(*b, strings.Repeat("\n", breaks)...)
	case !escaped:
		*b = append(*b, ' ')
	}
	return nil
}

var escapes = map[byte]rune{
	'0': 0, 'a': '\a', 'b': '\b', 't': '\t', '\t': '\t', 'n': '\n', 'v': '\v', 'f': '\f', 'r': '\r',
	'e': 0x1b, ' ': ' ', '"': '"', '/': '/', '\\': '\\', 'N': 0x85, '_': 0xa0, 'L': 0x2028, 'P': 0x2029,
}

// escape reads the escape at pos (a backslash) and returns its rune and length.
func (p *parser) escape() (rune, int, error) {
	c := p.at(1)
	if r, ok := escapes[c]; ok {
		return r, 2, nil
	}
	digits := map[byte]int{'x': 2, 'u': 4, 'U': 8}[c]
	if digits == 0 {
		return 0, 0, p.errf("unknown escape \\%c in a double-quoted value", c)
	}
	if p.pos+2+digits > len(p.src) {
		return 0, 0, p.errf("the escape \\%c needs %d hex digits", c, digits)
	}
	n, err := strconv.ParseUint(string(p.src[p.pos+2:p.pos+2+digits]), 16, 32)
	if err != nil || !utf8.ValidRune(rune(n)) {
		return 0, 0, p.errf("the escape \\%c needs %d hex digits of a valid character", c, digits)
	}
	return rune(n), 2 + digits, nil
}

// blockScalar reads a | or > scalar; parent is the indent its content must be above.
func (p *parser) blockScalar(parent int) (any, error) {
	literal := p.peek() == '|'
	p.pos++
	chomp, explicit := byte(0), 0
	for range 2 {
		switch c := p.peek(); {
		case (c == '-' || c == '+') && chomp == 0:
			chomp = c
			p.pos++
		case c >= '1' && c <= '9' && explicit == 0:
			explicit = int(c - '0')
			p.pos++
		}
	}
	if !p.blank(0) {
		return nil, p.errf("bad block scalar header: use | or > with an optional - or + and an indent digit")
	}
	p.skipInline()
	if !p.lineEnd() {
		return nil, p.errf("unexpected text %q after the block scalar header", p.lineRest())
	}
	ind := -1
	if explicit > 0 {
		ind = max(parent, 0) + explicit
	}
	// Each pass takes the line break before a line, then the line; pos ends at the start of the
	// first line after the scalar, or at the end.
	var lines []string
	lastBreak := false // the last line taken was followed by a line break
	for p.peek() == '\n' {
		p.newline()
		lastBreak = true
		if p.eof() || p.marker("---") || p.marker("...") {
			break
		}
		end := bytes.IndexByte(p.src[p.pos:], '\n')
		if end < 0 {
			end = len(p.src) - p.pos
		}
		text := string(p.src[p.pos : p.pos+end])
		sp := len(text) - len(strings.TrimLeft(text, " "))
		if sp == len(text) && (ind < 0 || sp <= ind) { // an empty line
			lines = append(lines, "")
			p.pos += end
			continue
		}
		if ind < 0 {
			if sp <= parent {
				break
			}
			ind = sp
		}
		if sp < ind {
			break
		}
		lines = append(lines, text[ind:])
		p.pos += end
		lastBreak = false
	}
	last := len(lines) - 1
	for last >= 0 && lines[last] == "" {
		last--
	}
	body, trailing := lines[:last+1], len(lines)-last-1
	var s string
	if literal {
		s = strings.Join(body, "\n")
	} else {
		s = foldLines(body)
	}
	broke := len(body) > 0 && (trailing > 0 || lastBreak) // the last content line had its line break
	switch chomp {
	case '-':
	case '+':
		if broke {
			s += "\n"
		}
		s += strings.Repeat("\n", trailing)
	default:
		if broke {
			s += "\n"
		}
	}
	return s, nil
}

// foldLines joins the lines of a > scalar: a break between two normal lines is a space, empty
// lines are breaks, and breaks around more-indented lines stay.
func foldLines(lines []string) string {
	var b strings.Builder
	prev, empties := 0, 0 // prev: 0 none yet, 1 normal, 2 more indented
	for _, l := range lines {
		if l == "" {
			empties++
			continue
		}
		more := l[0] == ' ' || l[0] == '\t'
		switch {
		case prev == 0:
			b.WriteString(strings.Repeat("\n", empties))
		case prev == 1 && !more:
			if empties == 0 {
				b.WriteByte(' ')
			} else {
				b.WriteString(strings.Repeat("\n", empties))
			}
		default:
			b.WriteString(strings.Repeat("\n", empties+1))
		}
		b.WriteString(l)
		prev, empties = 1, 0
		if more {
			prev = 2
		}
	}
	return b.String()
}

// flowLine reads a flow collection that must end its line.
func (p *parser) flowLine() (any, error) {
	v, err := p.flow()
	if err != nil {
		return nil, err
	}
	p.skipInline()
	if !p.lineEnd() {
		if p.peek() == ':' {
			return nil, p.errf("a [ ] or { } key is not supported")
		}
		return nil, p.errf("unexpected text %q after the value", p.lineRest())
	}
	return v, nil
}

// skipFlow skips spaces, line breaks and comments inside a flow collection.
func (p *parser) skipFlow() error {
	for {
		p.skipInline()
		if p.eof() || p.peek() != '\n' {
			return nil
		}
		p.newline()
		if p.marker("---") || p.marker("...") {
			return p.errf("a document marker inside [ ] or { }: close the bracket")
		}
	}
}

func (p *parser) flow() (any, error) {
	if err := p.enter(); err != nil {
		return nil, err
	}
	defer func() { p.depth-- }()
	open, line := p.peek(), p.line
	p.pos++
	closer := byte(']')
	var s []any
	var m map[string]any
	if open == '[' {
		s = []any{}
	} else {
		closer, m = '}', map[string]any{}
	}
	for {
		if err := p.skipFlow(); err != nil {
			return nil, err
		}
		if p.eof() {
			return nil, &Error{Line: line, Msg: fmt.Sprintf("the %c is not closed", open)}
		}
		if p.peek() == closer {
			p.pos++
			if m != nil {
				return m, nil
			}
			return s, nil
		}
		if m == nil {
			v, quoted, err := p.flowNode()
			if err != nil {
				return nil, err
			}
			if err := p.skipFlow(); err != nil {
				return nil, err
			}
			if p.flowColon(quoted) {
				return nil, p.errf("a key: value pair inside [ ] is not supported: use { } around it")
			}
			s = append(s, v)
		} else {
			if c := p.peek(); c == '[' || c == '{' {
				return nil, p.errf("a [ ] or { } key is not supported")
			}
			kl := p.line
			k, quoted, err := p.flowKey()
			if err != nil {
				return nil, err
			}
			if err := p.skipFlow(); err != nil {
				return nil, err
			}
			var v any
			if p.flowColon(quoted) {
				p.pos++
				if err := p.skipFlow(); err != nil {
					return nil, err
				}
				if c := p.peek(); c != ',' && c != '}' {
					if v, _, err = p.flowNode(); err != nil {
						return nil, err
					}
				}
			}
			if _, dup := m[k]; dup {
				return nil, &Error{Line: kl, Msg: fmt.Sprintf("the key %q is there twice", k)}
			}
			m[k] = v
		}
		if err := p.skipFlow(); err != nil {
			return nil, err
		}
		switch p.peek() {
		case ',':
			p.pos++
		case closer:
		default:
			if p.eof() {
				return nil, &Error{Line: line, Msg: fmt.Sprintf("the %c is not closed", open)}
			}
			return nil, p.errf("expected , or %c, found %q", closer, p.lineRest())
		}
	}
}

// flowColon reports whether a ':' at pos separates a key from its value in flow context.
func (p *parser) flowColon(quoted bool) bool {
	return p.peek() == ':' && (quoted || p.blank(1) || strings.IndexByte(",[]{}", p.at(1)) >= 0)
}

func (p *parser) flowKey() (string, bool, error) {
	if c := p.peek(); c == '\'' || c == '"' {
		s, err := p.quoted()
		return s, true, err
	}
	if err := p.flowStart(); err != nil {
		return "", false, err
	}
	k := p.plainLine(true)
	if k == "" {
		return "", false, p.errf("a key is missing in { }")
	}
	return k, false, nil
}

// flowNode reads one value inside [ ] or { }; quoted says it was a quoted scalar.
func (p *parser) flowNode() (any, bool, error) {
	switch c := p.peek(); c {
	case '[', '{':
		v, err := p.flow()
		return v, false, err
	case '\'', '"':
		s, err := p.quoted()
		return s, true, err
	}
	if err := p.flowStart(); err != nil {
		return nil, false, err
	}
	s := p.plainLine(true)
	if s == "" {
		return nil, false, p.errf("a value is missing in [ ] or { }")
	}
	v, err := p.resolve(s)
	return v, false, err
}

func (p *parser) flowStart() error {
	switch c := p.peek(); {
	case c == '-' && p.blank(1):
		return p.errf("a - item is not allowed inside [ ] or { }")
	case c == '|' || c == '>':
		return p.errf("a block scalar (%c) is not allowed inside [ ] or { }", c)
	case c == ',':
		return p.errf("an empty entry in [ ] or { }")
	case c == '#':
		return p.errf("a value is missing in [ ] or { }")
	}
	return p.checkStart()
}

var (
	intDec   = regexp.MustCompile(`^[-+]?[0-9]+$`)
	intOct   = regexp.MustCompile(`^0o[0-7]+$`)
	intHex   = regexp.MustCompile(`^0x[0-9a-fA-F]+$`)
	floatNum = regexp.MustCompile(`^[-+]?(\.[0-9]+|[0-9]+(\.[0-9]*)?)([eE][-+]?[0-9]+)?$`)
	floatInf = regexp.MustCompile(`^[-+]?\.(inf|Inf|INF)$`)
	floatNaN = regexp.MustCompile(`^\.(nan|NaN|NAN)$`)
)

// resolve maps a plain scalar to its YAML 1.2 core schema value.
func (p *parser) resolve(s string) (any, error) {
	switch s {
	case "", "~", "null", "Null", "NULL":
		return nil, nil
	case "true", "True", "TRUE":
		return true, nil
	case "false", "False", "FALSE":
		return false, nil
	}
	var digits string
	base := 10
	switch {
	case intDec.MatchString(s):
		digits = s
	case intOct.MatchString(s):
		digits, base = s[2:], 8
	case intHex.MatchString(s):
		digits, base = s[2:], 16
	case floatNum.MatchString(s):
		f, err := strconv.ParseFloat(s, 64)
		if err != nil {
			return nil, p.errf("the number %s is out of range: quote it to keep it as text", s)
		}
		return f, nil
	case floatInf.MatchString(s):
		if s[0] == '-' {
			return math.Inf(-1), nil
		}
		return math.Inf(1), nil
	case floatNaN.MatchString(s):
		return math.NaN(), nil
	default:
		return s, nil
	}
	n, err := strconv.ParseInt(digits, base, 64)
	if err != nil {
		return nil, p.errf("the integer %s is out of range: quote it to keep it as text", s)
	}
	return n, nil
}
