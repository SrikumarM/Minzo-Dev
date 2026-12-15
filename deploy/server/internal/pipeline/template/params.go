// SPDX-License-Identifier: Apache-2.0

package template

import (
	"cmp"
	"sort"
	"strings"

	"minzo.dev/minzo/internal/pipeline/diag"
	"minzo.dev/minzo/internal/pipeline/expr"
	"minzo.dev/minzo/internal/pipeline/ytree"
)

// paramTypes are the parameter types of docs/yaml-reference.md. An absent type is string.
var paramTypes = []string{"string", "number", "boolean", "object", "step", "stepList", "job", "jobList",
	"deployment", "deploymentList", "stage", "stageList", "stringList"}

var declKeys = []string{"name", "displayName", "type", "default", "values"}

// decl is one declared parameter.
type decl struct {
	name, typ string
	display   string // displayName; "" when not declared
	at        diag.Pos
	def       *ytree.Node // nil when the parameter is required
	values    []*ytree.Node
}

// decls reads a file's parameter declarations. root is true for the root pipeline file, the
// only place a stringList parameter is allowed.
func (e *expander) decls(n *ytree.Node, root bool) ([]decl, bool) {
	if n == nil || n.IsNull() {
		return nil, true
	}
	if n.Kind != ytree.List {
		e.l.Errorf(n.Pos, "parameters must be a list of declarations such as '- name: x'")
		return nil, false
	}
	ok := true
	fail := func(p diag.Pos, format string, args ...any) {
		e.l.Errorf(p, format, args...)
		ok = false
	}
	var out []decl
	seen := map[string]bool{}
	for _, item := range n.Items {
		if item.Kind != ytree.Map {
			fail(item.Pos, "a parameter declaration must be a mapping with 'name' and 'type'")
			continue
		}
		d := decl{typ: "string", at: item.Pos}
		for _, p := range item.Pairs {
			switch k := p.Key.Value; k {
			case "name":
				d.name = p.Value.Value
			case "type":
				d.typ = p.Value.Value
				if !contains(paramTypes, d.typ) {
					fail(p.Value.Pos, "unknown parameter type '%s'%s", d.typ, didYouMean(d.typ, paramTypes))
				} else if d.typ == "stringList" && !root {
					fail(p.Value.Pos, "type stringList is allowed only for parameters of the pipeline file, not of a template")
				}
			case "default":
				d.def = p.Value
			case "values":
				if p.Value.Kind != ytree.List {
					fail(p.Value.Pos, "values must be a list")
				}
				d.values = p.Value.Items
			case "displayName":
				d.display = p.Value.Value
			default:
				fail(p.Key.Pos, "unknown key '%s' in a parameter declaration%s", k, didYouMean(k, declKeys))
			}
		}
		if d.name == "" {
			fail(item.Pos, "a parameter declaration needs a name")
			continue
		}
		if seen[expr.Fold(d.name)] {
			fail(item.Pos, "parameter '%s' is declared twice", d.name)
			continue
		}
		seen[expr.Fold(d.name)] = true
		out = append(out, d)
	}
	return out, ok
}

// RootParam is a parameter a file declares, without a value: the root pipeline file's runtime
// parameters, as the queue dialog shows them, and those of a template the root file calls.
type RootParam struct {
	Name, DisplayName, Type string
	Default                 *ytree.Node // nil when the parameter is required
	Values                  []*ytree.Node
}

// RootParams reads the parameter declarations of root, a parsed root pipeline file, and reports
// their problems to l. It binds no values, so a required parameter is no error (KTD12).
func RootParams(root *ytree.Node, l *diag.List) []RootParam {
	ds, _ := (&expander{l: l}).decls(root.Get("parameters"), true)
	return declared(ds)
}

func declared(ds []decl) []RootParam {
	out := make([]RootParam, len(ds))
	for i, d := range ds {
		out[i] = RootParam{Name: d.name, DisplayName: cmp.Or(d.display, d.name), Type: d.typ, Default: d.def, Values: d.values}
	}
	return out
}

// bind checks the values a call passes against the declarations and returns the parameters
// object, in declaration order, with defaults for what the call leaves out. A passed value is
// used even when it is empty. what names the callee in messages.
func (e *expander) bind(decls []decl, values *ytree.Node, at diag.Pos, what string) (*ytree.Node, bool) {
	ok := true
	passed := map[string]*ytree.Node{}
	if values != nil && !values.IsNull() {
		if values.Kind != ytree.Map {
			e.l.Errorf(values.Pos, "parameters must be a mapping of names to values")
			return nil, false
		}
		names := make([]string, len(decls))
		for i, d := range decls {
			names[i] = d.name
		}
		for _, p := range values.Pairs {
			if !containsFold(names, p.Key.Value) {
				e.l.Errorf(p.Key.Pos, "unknown parameter '%s' for %s%s", p.Key.Value, what, didYouMean(p.Key.Value, names))
				ok = false
				continue
			}
			passed[expr.Fold(p.Key.Value)] = p.Value
		}
	}
	obj := &ytree.Node{Kind: ytree.Map, Pos: at}
	for _, d := range decls {
		v, set := passed[expr.Fold(d.name)]
		if !set {
			if d.def == nil {
				e.l.Errorf(at, "%s needs parameter '%s'", what, d.name)
				ok = false
				continue
			}
			v = d.def
		}
		v, good := e.check(d, v)
		ok = ok && good
		obj.Pairs = append(obj.Pairs, ytree.Pair{Key: str(d.name, d.at), Value: v})
	}
	return obj, ok
}

// bindRoot binds the root pipeline's parameters from the run request's strings. Errors point
// at the declaration, since the value is not in any file.
func (e *expander) bindRoot(decls []decl, values map[string]string, file string) (*ytree.Node, []Param, bool) {
	ok := true
	names := make([]string, len(decls))
	for i, d := range decls {
		names[i] = d.name
	}
	set := make([]string, 0, len(values))
	for name := range values {
		set = append(set, name)
	}
	sort.Strings(set) // report in a stable order
	for _, name := range set {
		if !containsFold(names, name) {
			e.l.Errorf(diag.Pos{File: file, Line: 1, Col: 1}, "the run sets parameter '%s', which the pipeline does not declare%s", name, didYouMean(name, names))
			ok = false
		}
	}
	obj := &ytree.Node{Kind: ytree.Map, Pos: diag.Pos{File: file, Line: 1, Col: 1}}
	var params []Param
	for _, d := range decls {
		var v *ytree.Node
		if text, set := lookupFold(values, d.name); set {
			v = e.fromRunValue(d, text)
		} else if d.def != nil {
			v = d.def
		} else {
			e.l.Errorf(d.at, "parameter '%s' has no default, and the run does not set it", d.name)
			ok = false
			continue
		}
		if v == nil {
			ok = false
			continue
		}
		v, good := e.check(d, v)
		ok = ok && good
		obj.Pairs = append(obj.Pairs, ytree.Pair{Key: str(d.name, d.at), Value: v})
		params = append(params, Param{Name: d.name, Type: d.typ, Value: v})
	}
	return obj, params, ok
}

// fromRunValue converts a run request's string by the parameter's type: true or false for a
// boolean, decimal for a number, JSON for the object and list types.
func (e *expander) fromRunValue(d decl, text string) *ytree.Node {
	switch d.typ {
	case "string", "number", "boolean":
		tag := ytree.TagStr
		switch {
		case d.typ == "boolean" && (strings.EqualFold(text, "true") || strings.EqualFold(text, "false")):
			tag = ytree.TagBool
		case d.typ == "number":
			if _, ok := expr.ToNumber(expr.String(text)); ok && strings.TrimSpace(text) != "" {
				tag = ytree.TagFloat
			}
		}
		return &ytree.Node{Kind: ytree.Scalar, Pos: d.at, Value: text, Tag: tag}
	}
	var l diag.List
	n := ytree.Parse(d.name, []byte(text), &ytree.Budget{}, &l)
	if n == nil {
		e.l.Errorf(d.at, "the run's value of parameter '%s' is not valid JSON", d.name)
		return nil
	}
	moveTo(n, d.at)
	return n
}

// check converts v to the declared type and checks it against values. Errors point at v.
func (e *expander) check(d decl, v *ytree.Node) (*ytree.Node, bool) {
	bad := func(want string) (*ytree.Node, bool) {
		e.l.Errorf(v.Pos, "parameter '%s' must be %s, not %s", d.name, want, describe(v))
		return v, false
	}
	switch d.typ {
	case "string":
		if v.Kind != ytree.Scalar {
			return bad("a string")
		}
		v = retag(v, ytree.TagStr)
	case "number":
		n, ok := expr.ToNumber(expr.String(v.Value))
		if v.Kind != ytree.Scalar || !ok || v.IsNull() || strings.TrimSpace(v.Value) == "" {
			return bad("a number")
		}
		tag := ytree.TagFloat
		if n == float64(int64(n)) {
			tag = ytree.TagInt
		}
		v = retag(v, tag)
	case "boolean":
		if v.Kind != ytree.Scalar || !strings.EqualFold(v.Value, "true") && !strings.EqualFold(v.Value, "false") {
			return bad("true or false")
		}
		v = retag(v, ytree.TagBool)
	case "step", "job", "deployment", "stage":
		if v.Kind != ytree.Map {
			return bad("one " + d.typ + " (a mapping)")
		}
	case "stepList", "jobList", "deploymentList", "stageList", "stringList":
		if v.IsNull() {
			v = &ytree.Node{Kind: ytree.List, Pos: v.Pos}
		}
		if v.Kind != ytree.List {
			return bad("a list")
		}
		want := ytree.Map
		if d.typ == "stringList" {
			want = ytree.Scalar
		}
		for _, it := range v.Items {
			if it.Kind != want {
				e.l.Errorf(it.Pos, "parameter '%s' must be a list of %ss; this item is %s", d.name, map[ytree.Kind]string{ytree.Map: "mapping", ytree.Scalar: "string"}[want], describe(it))
				return v, false
			}
		}
	}
	if len(d.values) == 0 {
		return v, true
	}
	allowed := make([]string, len(d.values))
	for i, a := range d.values {
		allowed[i] = a.Value
	}
	items := []*ytree.Node{v}
	if d.typ == "stringList" {
		items = v.Items
	}
	for _, it := range items {
		if it.Kind != ytree.Scalar || !containsFold(allowed, it.Value) {
			e.l.Errorf(it.Pos, "parameter '%s' must be one of '%s', not %s", d.name, strings.Join(allowed, "', '"), describe(it))
			return v, false
		}
	}
	return v, true
}

func retag(v *ytree.Node, tag string) *ytree.Node {
	if v.Tag == tag {
		return v
	}
	c := *v
	c.Tag = tag
	if v.IsNull() {
		c.Value = ""
	}
	return &c
}

// moveTo gives every node of a run request's value the declaration's position.
func moveTo(n *ytree.Node, at diag.Pos) {
	n.Pos = at
	for _, p := range n.Pairs {
		moveTo(p.Key, at)
		moveTo(p.Value, at)
	}
	for _, it := range n.Items {
		moveTo(it, at)
	}
}

func describe(n *ytree.Node) string {
	switch {
	case n.Kind == ytree.Map:
		return "a mapping"
	case n.Kind == ytree.List:
		return "a list"
	case n.IsNull():
		return "an empty value"
	}
	return "'" + n.Value + "'"
}

func str(s string, at diag.Pos) *ytree.Node {
	return &ytree.Node{Kind: ytree.Scalar, Pos: at, Value: s, Tag: ytree.TagStr}
}

func contains(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}

func containsFold(list []string, s string) bool {
	_, ok := indexFold(list, s)
	return ok
}

func indexFold(list []string, s string) (int, bool) {
	for i, x := range list {
		if expr.Fold(x) == expr.Fold(s) {
			return i, true
		}
	}
	return 0, false
}

func lookupFold(m map[string]string, key string) (string, bool) {
	for k, v := range m {
		if expr.Fold(k) == expr.Fold(key) {
			return v, true
		}
	}
	return "", false
}

func didYouMean(word string, candidates []string) string {
	if s := diag.Suggest(word, candidates); s != "" {
		return "; did you mean '" + s + "'?"
	}
	return ""
}
