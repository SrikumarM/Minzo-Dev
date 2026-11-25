// SPDX-License-Identifier: Apache-2.0

package executor

import (
	"bytes"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"slices"
	"strconv"
	"strings"
	"unicode"
)

// xdtNamespace is the namespace URI existing XDT transform files bind their xdt prefix to.
const xdtNamespace = "http://schemas.microsoft.com/XML-Document-Transform"

// xnode is a node of the small order-preserving DOM ConfigTransform edits (KTD4). Every node
// keeps the bytes it was read from, so what the task does not change is written back as it
// was: comments, processing instructions, white space, attribute quoting and all.
type xnode struct {
	elem   bool
	doc    bool     // the document node, which holds the root element and what surrounds it
	raw    []byte   // the original text; for an element its start tag. nil once changed
	name   xml.Name // an element's name as written: Space holds its prefix
	attrs  []xml.Attr
	kids   []*xnode
	parent *xnode
	end    []byte // an element's original end tag; nil when it was self-closing or is new
}

// parseXML reads data, without a byte order mark, into a DOM.
func parseXML(data []byte) (*xnode, error) {
	d := xml.NewDecoder(bytes.NewReader(data))
	doc := &xnode{elem: true, doc: true}
	cur := doc
	for {
		start := d.InputOffset()
		tok, err := d.RawToken()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, err
		}
		raw := data[start:d.InputOffset()]
		switch t := tok.(type) {
		case xml.StartElement:
			n := &xnode{elem: true, raw: raw, name: t.Name, attrs: t.Attr, parent: cur}
			cur.kids = append(cur.kids, n)
			cur = n
		case xml.EndElement:
			if cur.doc || t.Name != cur.name {
				return nil, fmt.Errorf("the end tag %s does not close an open element", qname(t.Name))
			}
			if len(raw) > 0 { // a self-closing element's end takes no bytes
				cur.end = raw
			}
			cur = cur.parent
		default:
			cur.kids = append(cur.kids, &xnode{raw: raw, parent: cur})
		}
	}
	if cur != doc {
		return nil, fmt.Errorf("the element %s is not closed", qname(cur.name))
	}
	if rootElem(doc) == nil {
		return nil, errors.New("the file has no root element")
	}
	return doc, nil
}

func rootElem(doc *xnode) *xnode {
	for _, k := range doc.kids {
		if k.elem {
			return k
		}
	}
	return nil
}

func qname(n xml.Name) string {
	if n.Space != "" {
		return n.Space + ":" + n.Local
	}
	return n.Local
}

// bytes writes the document back.
func (n *xnode) bytes() []byte {
	var b bytes.Buffer
	n.write(&b)
	return b.Bytes()
}

func (n *xnode) write(b *bytes.Buffer) {
	switch {
	case n.doc:
		for _, k := range n.kids {
			k.write(b)
		}
		return
	case !n.elem:
		b.Write(n.raw)
		return
	case len(n.kids) == 0 && n.end == nil:
		if n.raw != nil {
			b.Write(n.raw)
		} else {
			n.startTag(b, "/>")
		}
		return
	case n.raw != nil && n.end != nil:
		b.Write(n.raw)
	default:
		n.startTag(b, ">")
	}
	for _, k := range n.kids {
		k.write(b)
	}
	if n.end != nil {
		b.Write(n.end)
	} else {
		b.WriteString("</" + qname(n.name) + ">")
	}
}

var attrEscaper = strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;", `"`, "&quot;", "\n", "&#xA;", "\r", "&#xD;", "\t", "&#x9;")

func (n *xnode) startTag(b *bytes.Buffer, close string) {
	b.WriteString("<" + qname(n.name))
	for _, a := range n.attrs {
		b.WriteString(" " + qname(a.Name) + `="` + attrEscaper.Replace(a.Value) + `"`)
	}
	b.WriteString(close)
}

// attr is the value of the unprefixed attribute name.
func (n *xnode) attr(name string) (string, bool) {
	for _, a := range n.attrs {
		if a.Name.Space == "" && a.Name.Local == name {
			return a.Value, true
		}
	}
	return "", false
}

// setAttr sets the unprefixed attribute name, adding it when add is set.
func (n *xnode) setAttr(name, value string, add bool) {
	for i, a := range n.attrs {
		if a.Name.Space == "" && a.Name.Local == name {
			if a.Value != value {
				n.attrs[i].Value, n.raw = value, nil
			}
			return
		}
	}
	if add {
		n.attrs, n.raw = append(n.attrs, xml.Attr{Name: xml.Name{Local: name}, Value: value}), nil
	}
}

// isSpace reports whether n is white space text.
func (n *xnode) isSpace() bool {
	return n != nil && !n.elem && len(n.raw) > 0 && len(bytes.TrimSpace(n.raw)) == 0
}

func (n *xnode) index() int { return slices.Index(n.parent.kids, n) }

// spaceBefore is a copy of the white space just before n, or nil.
func (n *xnode) spaceBefore() *xnode {
	if i := n.index(); i > 0 && n.parent.kids[i-1].isSpace() {
		return &xnode{raw: slices.Clone(n.parent.kids[i-1].raw), parent: n.parent}
	}
	return nil
}

// insertAt puts the nodes ns, skipping nil, into p's children at i.
func insertAt(p *xnode, i int, ns ...*xnode) {
	ns = slices.DeleteFunc(ns, func(n *xnode) bool { return n == nil })
	for _, n := range ns {
		n.parent = p
	}
	p.kids = slices.Insert(p.kids, i, ns...)
}

// appendChild adds n as p's last element, indented like p's last element when p has one.
func appendChild(p, n *xnode) {
	k := len(p.kids)
	if k == 0 || !p.kids[k-1].isSpace() {
		insertAt(p, k, n)
		return
	}
	var indent *xnode
	for i := k - 1; i >= 0; i-- {
		if p.kids[i].elem {
			indent = p.kids[i].spaceBefore()
			break
		}
	}
	if indent == nil {
		indent = &xnode{raw: append(slices.Clone(p.kids[k-1].raw), "  "...)}
	}
	insertAt(p, k-1, indent, n)
}

// remove takes n, and the white space before it, out of its parent.
func (n *xnode) remove() {
	i := n.index()
	from := i
	if i > 0 && n.parent.kids[i-1].isSpace() {
		from--
	}
	n.parent.kids = slices.Delete(n.parent.kids, from, i+1)
}

// xstep is one child step of the XPath subset: a name, *, . or .., with predicates.
type xstep struct {
	name  string
	preds []xpred
}

// xpred tests a candidate node at its 1-based position among the step's candidates.
type xpred func(n *xnode, pos int) bool

// shortcut: XPath is limited to child steps (name, *, ., ..) with predicates [@a='v'], [@a] and
// [n] joined by and or or, and anything else fails naming it; grow the subset when a real
// transform file needs another axis or function (TD-71).
const xpathSubset = "child steps (name, *, ., ..) with predicates [@a='v'], [@a] and [n] joined by and or or"

type xparser struct {
	s string
	i int
}

// parseXPath reads an absolute path of the XPath subset (KTD4).
func parseXPath(expr string) ([]xstep, error) {
	p := &xparser{s: strings.TrimSpace(expr)}
	var steps []xstep
	for p.i < len(p.s) || len(steps) == 0 {
		start := p.i
		if !p.eat("/") {
			return nil, outsideSubset(expr, p.stepText(start))
		}
		if strings.HasPrefix(p.s[p.i:], "/") {
			return nil, outsideSubset(expr, "//")
		}
		st, ok := p.step()
		if !ok || p.i < len(p.s) && p.s[p.i] != '/' {
			return nil, outsideSubset(expr, p.stepText(start+1))
		}
		steps = append(steps, st)
	}
	return steps, nil
}

// parsePred reads a predicate of the subset, as Condition() takes it.
func parsePred(text string) (xpred, error) {
	p := &xparser{s: text}
	pr, ok := p.or()
	p.space()
	if !ok || p.i < len(p.s) {
		return nil, outsideSubset("["+text+"]", text)
	}
	return pr, nil
}

func outsideSubset(expr, construct string) error {
	return fmt.Errorf("the XPath '%s' uses '%s', which is outside the supported subset: %s", expr, construct, xpathSubset)
}

// stepText is the step that starts at i: the text up to the next / outside [].
func (p *xparser) stepText(i int) string {
	depth := 0
	for j := i; j < len(p.s); j++ {
		switch p.s[j] {
		case '[':
			depth++
		case ']':
			depth--
		case '/':
			if depth == 0 && j > i {
				return p.s[i:j]
			}
		}
	}
	return p.s[min(i, len(p.s)):]
}

func (p *xparser) space() {
	for p.i < len(p.s) && p.s[p.i] == ' ' {
		p.i++
	}
}

func (p *xparser) eat(tok string) bool {
	p.space()
	if strings.HasPrefix(p.s[p.i:], tok) {
		p.i += len(tok)
		return true
	}
	return false
}

func (p *xparser) name() string {
	start := p.i
	for p.i < len(p.s) {
		r := rune(p.s[p.i])
		if !(unicode.IsLetter(r) || unicode.IsDigit(r) || r == '_' || r == '-' || r == '.' || r >= 0x80) {
			break
		}
		p.i++
	}
	return p.s[start:p.i]
}

func (p *xparser) step() (xstep, bool) {
	var st xstep
	if st.name = p.name(); st.name == "" && p.eat("*") {
		st.name = "*"
	}
	if st.name == "" || strings.Trim(st.name, ".") == "" && len(st.name) > 2 {
		return st, false
	}
	for p.eat("[") {
		pr, ok := p.or()
		if !ok || !p.eat("]") {
			return st, false
		}
		st.preds = append(st.preds, pr)
	}
	return st, true
}

func (p *xparser) or() (xpred, bool) {
	l, ok := p.and()
	for ok && p.word("or") {
		var r xpred
		if r, ok = p.and(); ok {
			a, b := l, r
			l = func(n *xnode, pos int) bool { return a(n, pos) || b(n, pos) }
		}
	}
	return l, ok
}

func (p *xparser) and() (xpred, bool) {
	l, ok := p.atom()
	for ok && p.word("and") {
		var r xpred
		if r, ok = p.atom(); ok {
			a, b := l, r
			l = func(n *xnode, pos int) bool { return a(n, pos) && b(n, pos) }
		}
	}
	return l, ok
}

// word eats the keyword w when white space or a quote follows it.
func (p *xparser) word(w string) bool {
	save := p.i
	if p.eat(w) && p.i < len(p.s) && (p.s[p.i] == ' ' || p.s[p.i] == '@') {
		return true
	}
	p.i = save
	return false
}

func (p *xparser) atom() (xpred, bool) {
	p.space()
	if p.eat("@") {
		name := p.name()
		if name == "" {
			return nil, false
		}
		if !p.eat("=") {
			return func(n *xnode, _ int) bool { _, ok := n.attr(name); return ok }, true
		}
		p.space()
		if p.i >= len(p.s) || p.s[p.i] != '\'' && p.s[p.i] != '"' {
			return nil, false
		}
		q := p.s[p.i]
		end := strings.IndexByte(p.s[p.i+1:], q)
		if end < 0 {
			return nil, false
		}
		want := p.s[p.i+1 : p.i+1+end]
		p.i += end + 2
		return func(n *xnode, _ int) bool { v, ok := n.attr(name); return ok && v == want }, true
	}
	start := p.i
	for p.i < len(p.s) && '0' <= p.s[p.i] && p.s[p.i] <= '9' {
		p.i++
	}
	if p.i == start {
		return nil, false
	}
	at, err := strconv.Atoi(p.s[start:p.i])
	if err != nil {
		return nil, false
	}
	return func(_ *xnode, pos int) bool { return pos == at }, true
}

// selectPath returns the elements the steps select from the document, in the order found.
func selectPath(doc *xnode, steps []xstep) []*xnode {
	set := []*xnode{doc}
	for _, st := range steps {
		var next []*xnode
		seen := map[*xnode]bool{}
		for _, n := range set {
			var cands []*xnode
			switch st.name {
			case ".":
				cands = []*xnode{n}
			case "..":
				if n.parent != nil {
					cands = []*xnode{n.parent}
				}
			default:
				for _, k := range n.kids {
					if k.elem && (st.name == "*" || k.name.Local == st.name) {
						cands = append(cands, k)
					}
				}
			}
			for _, pr := range st.preds {
				var kept []*xnode
				for i, c := range cands {
					if pr(c, i+1) {
						kept = append(kept, c)
					}
				}
				cands = kept
			}
			for _, c := range cands {
				if !seen[c] {
					seen[c] = true
					next = append(next, c)
				}
			}
		}
		set = next
	}
	return set
}

// xdt applies one transform document to a target document.
type xdt struct {
	doc      *xnode
	prefixes map[string]bool // prefixes bound to xdtNamespace in the transform
	warnings []string
}

// applyXDT applies the transform document xf to doc (R10, KTD4) and returns the warnings for
// operations that found nothing. xdt:Import, an unknown xdt: attribute or element, and XPath
// outside the subset fail, naming the construct.
func applyXDT(doc, xf *xnode) ([]string, error) {
	x := &xdt{doc: doc, prefixes: map[string]bool{}}
	var bind func(n *xnode)
	bind = func(n *xnode) {
		for _, a := range n.attrs {
			if a.Name.Space == "xmlns" && a.Value == xdtNamespace {
				x.prefixes[a.Name.Local] = true
			}
		}
		for _, k := range n.kids {
			bind(k)
		}
	}
	bind(xf)
	troot, root := rootElem(xf), rootElem(doc)
	if troot.name.Local != root.name.Local {
		return nil, fmt.Errorf("the transform's root element %s does not match the file's %s", qname(troot.name), qname(root.name))
	}
	err := x.walk(troot, nil)
	return x.warnings, err
}

func (x *xdt) walk(t *xnode, parent []xstep) error {
	if x.prefixes[t.name.Space] {
		return fmt.Errorf("the transform uses '%s', which is refused: the XDT engine loads no external code and supports only xdt:Transform and xdt:Locator", qname(t.name))
	}
	var transform, locator string
	for _, a := range t.attrs {
		if !x.prefixes[a.Name.Space] {
			continue
		}
		switch a.Name.Local {
		case "Transform":
			transform = a.Value
		case "Locator":
			locator = a.Value
		default:
			return fmt.Errorf("the transform uses '%s', which the XDT engine does not support", qname(a.Name))
		}
	}
	path := append(slices.Clip(parent), xstep{name: t.name.Local})
	if locator != "" {
		var err error
		if path, err = x.locate(t, path, locator); err != nil {
			return err
		}
	}
	if transform != "" {
		whole, err := x.apply(t, path, parent, transform)
		if err != nil || whole {
			return err
		}
	}
	for _, k := range t.kids {
		if k.elem {
			if err := x.walk(k, path); err != nil {
				return err
			}
		}
	}
	return nil
}

// call splits "Name(args)" into its name and arguments.
func call(v string) (string, string) {
	v = strings.TrimSpace(v)
	if i := strings.IndexByte(v, '('); i >= 0 && strings.HasSuffix(v, ")") {
		return strings.TrimSpace(v[:i]), strings.TrimSpace(v[i+1 : len(v)-1])
	}
	return v, ""
}

func names(args string) []string {
	var out []string
	for _, n := range strings.Split(args, ",") {
		if n = strings.TrimSpace(n); n != "" {
			out = append(out, n)
		}
	}
	return out
}

// locate narrows the last step of path, or replaces path, by the xdt:Locator of t.
func (x *xdt) locate(t *xnode, path []xstep, locator string) ([]xstep, error) {
	fn, args := call(locator)
	last := &path[len(path)-1]
	switch fn {
	case "Match":
		for _, a := range names(args) {
			want, ok := t.attr(a)
			if !ok {
				return nil, fmt.Errorf("the locator Match(%s) of %s names the attribute '%s', which the transform element lacks", args, qname(t.name), a)
			}
			last.preds = append(last.preds, func(n *xnode, _ int) bool { v, ok := n.attr(a); return ok && v == want })
		}
	case "Condition":
		pr, err := parsePred(args)
		if err != nil {
			return nil, err
		}
		last.preds = append(last.preds, pr)
	case "XPath":
		return parseXPath(args)
	default:
		return nil, fmt.Errorf("the transform uses the locator '%s', which the XDT engine does not support", fn)
	}
	return path, nil
}

// apply runs the xdt:Transform of t on what path selects; parent selects t's parent. It reports
// whether the operation took t's whole subtree, so its children are not walked.
func (x *xdt) apply(t *xnode, path, parent []xstep, transform string) (bool, error) {
	fn, args := call(transform)
	var targets []*xnode
	switch fn {
	case "Insert":
		targets = selectPath(x.doc, parent)
	case "InsertBefore", "InsertAfter":
		steps, err := parseXPath(args)
		if err != nil {
			return true, err
		}
		targets = selectPath(x.doc, steps)
	case "Replace", "Remove", "RemoveAll", "SetAttributes", "RemoveAttributes":
		targets = selectPath(x.doc, path)
	default:
		return true, fmt.Errorf("the transform uses '%s', which the XDT engine does not support", fn)
	}
	if len(targets) == 0 || len(parent) == 0 && fn == "Insert" {
		if fn != "RemoveAll" {
			x.warnings = append(x.warnings, fmt.Sprintf("the transform %s of %s found no element to act on", fn, x.where(t)))
		}
		return true, nil
	}
	// These operations move a node within its parent; the document root has none, so acting on it
	// would nil-dereference n.parent and panic the agent (F5). Refuse it with a task error instead.
	switch fn {
	case "Replace", "Remove", "RemoveAll", "InsertBefore", "InsertAfter":
		for _, n := range targets {
			if n.parent == nil {
				return true, fmt.Errorf("the transform %s of %s targets the document root, which has no parent", fn, x.where(t))
			}
		}
	}
	switch fn {
	case "Replace":
		n := x.clone(t)
		i := targets[0].index()
		n.parent, targets[0].parent.kids[i] = targets[0].parent, n
	case "Insert":
		for _, p := range targets {
			appendChild(p, x.clone(t))
		}
	case "InsertBefore":
		for _, n := range targets {
			insertAt(n.parent, n.index(), x.clone(t), n.spaceBefore())
		}
	case "InsertAfter":
		for _, n := range targets {
			insertAt(n.parent, n.index()+1, n.spaceBefore(), x.clone(t))
		}
	case "Remove":
		targets[0].remove()
	case "RemoveAll":
		for _, n := range targets {
			n.remove()
		}
	case "SetAttributes":
		list := names(args)
		if len(list) == 0 {
			for _, a := range t.attrs {
				if a.Name.Space == "" {
					list = append(list, a.Name.Local)
				}
			}
		}
		for _, n := range targets {
			for _, a := range list {
				if v, ok := t.attr(a); ok {
					n.setAttr(a, v, true)
				}
			}
		}
		return false, nil
	case "RemoveAttributes":
		list := names(args)
		if len(list) == 0 {
			return true, fmt.Errorf("the transform RemoveAttributes of %s names no attribute", x.where(t))
		}
		for _, n := range targets {
			before := len(n.attrs)
			n.attrs = slices.DeleteFunc(n.attrs, func(a xml.Attr) bool { return a.Name.Space == "" && slices.Contains(list, a.Name.Local) })
			if len(n.attrs) != before {
				n.raw = nil
			}
		}
		return false, nil
	}
	return true, nil
}

// where is the path of the transform element t, for messages.
func (x *xdt) where(t *xnode) string {
	var parts []string
	for n := t; n != nil && !n.doc; n = n.parent {
		parts = append([]string{qname(n.name)}, parts...)
	}
	return "/" + strings.Join(parts, "/")
}

// clone copies the transform element t for the target, without its xdt attributes and xdt
// namespace declarations.
func (x *xdt) clone(t *xnode) *xnode {
	c := &xnode{elem: t.elem, raw: t.raw, name: t.name, end: t.end}
	if !t.elem {
		return c
	}
	for _, a := range t.attrs {
		if x.prefixes[a.Name.Space] || a.Name.Space == "xmlns" && x.prefixes[a.Name.Local] {
			c.raw = nil
			continue
		}
		c.attrs = append(c.attrs, a)
	}
	for _, k := range t.kids {
		kc := x.clone(k)
		kc.parent = c
		c.kids = append(c.kids, kc)
	}
	return c
}

var textEscaper = strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;")

// substituteXML writes variables into the keys of a config file (R7): the value of an
// appSettings add by its key, the connectionString of a connectionStrings add by its name, the
// value of an applicationSettings setting by its name, and, in parameters.xml, the
// defaultValue of a parameter by its name. vars are by lower-cased name. Keys are never added.
// It returns the names it substituted.
func substituteXML(doc *xnode, vars map[string]string, parameters bool) []string {
	var done []string
	var walk func(n *xnode)
	walk = func(n *xnode) {
		for _, k := range n.kids {
			if k.elem {
				walk(k)
			}
		}
		if !n.elem || n.doc || n.parent.doc {
			return
		}
		parent := n.parent.name.Local
		key, attr := "", ""
		switch {
		case n.name.Local == "add" && parent == "appSettings":
			key, attr = "key", "value"
		case n.name.Local == "add" && parent == "connectionStrings":
			key, attr = "name", "connectionString"
		case parameters && n.name.Local == "parameter" && parent == "parameters":
			key, attr = "name", "defaultValue"
		case n.name.Local == "setting" && n.parent.parent != nil && n.parent.parent.name.Local == "applicationSettings":
			key = "name"
		default:
			return
		}
		name, _ := n.attr(key)
		v, ok := vars[strings.ToLower(name)]
		if name == "" || !ok {
			return
		}
		if attr != "" {
			if _, has := n.attr(attr); has {
				n.setAttr(attr, v, false)
				done = append(done, name)
			}
			return
		}
		for _, c := range n.kids {
			if c.elem && c.name.Local == "value" {
				text := []byte(textEscaper.Replace(v))
				var old []byte
				for _, t := range c.kids {
					old = append(old, t.raw...)
				}
				if !bytes.Equal(old, text) {
					c.kids = []*xnode{{raw: text, parent: c}}
					if c.end == nil {
						c.raw = nil
					}
				}
				done = append(done, name)
			}
		}
	}
	walk(doc)
	return done
}
