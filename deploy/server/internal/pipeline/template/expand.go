// SPDX-License-Identifier: Apache-2.0

// Package template expands a parsed pipeline into one tree: template references, extends,
// typed template parameters and the ${{ }} directives, in the order docs/yaml-reference.md
// gives. Every output node keeps the position of the text it came from; a value an
// expression computed takes the position of the expression.
package template

import (
	"errors"
	"io/fs"
	"slices"
	"strings"

	"minzo.dev/minzo/internal/pipeline/diag"
	"minzo.dev/minzo/internal/pipeline/expr"
	"minzo.dev/minzo/internal/pipeline/ytree"
)

// Limits of one run (docs/yaml-reference.md).
const (
	MaxTemplates = 100      // distinct template files
	MaxDepth     = 100      // levels of template inclusion
	MaxNodes     = 100_000  // nodes in the expanded tree
	MaxText      = 20 << 20 // characters of scalar text in the expanded tree
	// MaxSteps counts each iterations and expression evaluations, so loops whose bodies
	// produce nothing still end.
	MaxSteps = 1_000_000
)

// PinnedRepo is a repository resource, the ref it was asked for, and the commit every read
// from it uses.
type PinnedRepo struct {
	ytree.Repo
	Ref string
	SHA string
}

// Input is what one expansion needs.
type Input struct {
	File   string           // path of the root pipeline file in self
	Root   *ytree.Node      // the parsed root file
	Source ytree.FileSource // reads templates
	// Repos holds the repositories pinned before expansion; it must hold "self".
	Repos map[string]PinnedRepo
	// Pin resolves the evaluated ref of each resources.repositories entry to a commit.
	Pin        func(repo ytree.Repo, ref string) (string, error)
	Variables  map[string]string // predefined variables available at compile time
	Parameters map[string]string // runtime parameter values from the run request
	Budget     *ytree.Budget     // shared with the parse of the root file
}

// Used is one template file the run read, for the Plan's templatesUsed.
type Used struct {
	Alias, Path, SHA string
	Extends          bool
}

// Param is a root runtime parameter with its final value.
type Param struct {
	Name, Type string
	Value      *ytree.Node
}

// Result is the expanded pipeline. Tree is nil when expansion failed.
type Result struct {
	Tree          *ytree.Node
	Parameters    []Param
	Repositories  []PinnedRepo // resources.repositories, in declared order
	TemplatesUsed []Used
	// IncludedFrom maps each template file's label to the call that first included it.
	IncludedFrom map[string]diag.Pos
	// Calls maps each template reference the root file makes, as written there, to the parameters that
	// template declares, also when the call's values are wrong or missing.
	Calls map[string][]RootParam
}

// rawRootKeys are root keys the server reads before it has a trigger context. They are
// copied without expansion; the compiler rejects ${{ }} in them.
var rawRootKeys = []string{"name", "trigger", "pr", "schedules", "resources", "parameters"}

// extendsRootKeys may sit next to extends in the root file.
var extendsRootKeys = []string{"name", "trigger", "pr", "schedules", "resources", "parameters", "appendCommitMessageToRunName", "extends"}

// bodyKeys are the template kinds: the list key a template is called from is the key its
// file holds.
var bodyKeys = []string{"stages", "jobs", "steps", "variables"}

type expander struct {
	in       Input
	l        *diag.List
	used     []Used
	seenFile map[string]bool
	included map[string]diag.Pos
	calls    map[string][]RootParam
	stack    []string // labels of the files being expanded, for cycles and depth
	nodes    int
	text     int
	built    int // text functions read and built, intermediate strings included
	steps    int
	stop     bool // a limit was passed; nothing more is expanded
	values   map[*ytree.Node]expr.Value
	keys     map[*ytree.Node]map[string]int // folded key to 1 + pair index, for large mappings
}

// Expand expands in.Root and reports every problem to l.
func Expand(in Input, l *diag.List) Result {
	e := &expander{in: in, l: l, seenFile: map[string]bool{}, included: map[string]diag.Pos{}, calls: map[string][]RootParam{}, values: map[*ytree.Node]expr.Value{}}
	res := Result{IncludedFrom: e.included, Calls: e.calls}
	root := in.Root
	self := &file{repo: "self", path: in.File, label: in.File}
	if root.Kind != ytree.Map {
		l.Errorf(root.Pos, "a pipeline file must be a mapping of keys such as 'stages' or 'steps'")
		return res
	}
	decls, ok := e.decls(root.Get("parameters"), true)
	params, rootParams, bound := e.bindRoot(decls, in.Parameters, in.File)
	res.Parameters = rootParams
	if !ok || !bound {
		return res
	}
	vars := expr.NewObject()
	for k, v := range in.Variables {
		vars.Set(k, expr.String(v))
	}
	s := &scope{file: self, params: params, vars: vars}
	e.stack = []string{self.label}
	res.Repositories = e.pin(root, s)
	if l.HasErrors() {
		return res
	}

	var tree *ytree.Node
	if ext := root.Get("extends"); ext != nil {
		tree = e.extends(root, ext, s)
	} else {
		tree = e.mapping(root, s, mapRoot)
	}
	res.TemplatesUsed = e.used
	if e.stop || tree == nil || l.HasErrors() {
		return res
	}
	res.Tree = tree
	return res
}

// pin resolves every resources.repositories entry to a commit before any template is read.
// Its ref may use ${{ }} with the root parameters; of the rest of resources only containers is
// expanded (raw).
func (e *expander) pin(root *ytree.Node, s *scope) []PinnedRepo {
	res := root.Get("resources")
	if res == nil || res.Kind != ytree.Map || res.Get("repositories") == nil {
		return nil
	}
	list := res.Get("repositories")
	if list.Kind != ytree.List {
		e.l.Errorf(list.Pos, "resources.repositories must be a list")
		return nil
	}
	repos := map[string]PinnedRepo{}
	for k, v := range e.in.Repos {
		repos[k] = v
	}
	var out []PinnedRepo
	for _, item := range list.Items {
		if item.Kind != ytree.Map {
			e.l.Errorf(item.Pos, "a repository resource must be a mapping with 'repository' and 'name'")
			continue
		}
		text := func(key, def string) string {
			if v := item.Get(key); v != nil && v.Kind == ytree.Scalar {
				return v.Value
			}
			return def
		}
		alias, name := text("repository", ""), text("name", "")
		switch {
		case alias == "":
			e.l.Errorf(item.Pos, "a repository resource needs 'repository', its alias")
			continue
		case name == "":
			e.l.Errorf(item.Pos, "repository '%s' needs 'name', its path on the git host", alias)
			continue
		case alias == "self" || alias == "none":
			e.l.Errorf(item.Get("repository").Pos, "'%s' is reserved for checkout; choose another alias", alias)
			continue
		}
		if _, dup := repos[alias]; dup {
			e.l.Errorf(item.Get("repository").Pos, "repository '%s' is declared twice", alias)
			continue
		}
		ref, at := "refs/heads/main", item.Pos
		if n := item.Get("ref"); n != nil {
			at = n.Pos
			v := e.scalar(n, s)
			if v == nil {
				continue
			}
			if v.Kind != ytree.Scalar {
				e.l.Errorf(n.Pos, "ref must be a branch, tag or commit, not %s", ytree.Describe(v))
				continue
			}
			ref = v.Value
		}
		r := PinnedRepo{Repo: ytree.Repo{Alias: alias, Name: name, Type: text("type", "git"), Endpoint: text("endpoint", "")}, Ref: ref}
		sha, err := e.in.Pin(r.Repo, ref)
		if err != nil {
			e.l.Errorf(at, "cannot pin repository '%s' at '%s': %v", alias, ref, err)
			continue
		}
		r.SHA = sha
		repos[alias] = r
		out = append(out, r)
	}
	e.in.Repos = repos
	return out
}

// mapKind says what a mapping is, which decides how its variables enter the compile-time scope.
type mapKind uint8

const (
	mapPlain  mapKind = iota
	mapRoot           // a file root; raw root keys are copied as written
	mapScoped         // a stage or job: its variables are visible to what follows
	mapVars           // a map-form variables block
)

// extends expands a root file that extends a template: the template's body takes the place
// of the root's, next to the root keys the server reads.
func (e *expander) extends(root, ext *ytree.Node, s *scope) *ytree.Node {
	out := &ytree.Node{Kind: ytree.Map, Pos: root.Pos}
	for _, p := range root.Pairs {
		if !slices.Contains(extendsRootKeys, p.Key.Value) {
			e.l.Errorf(p.Key.Pos, "a pipeline that uses extends may hold only %s; move '%s' into the template", strings.Join(extendsRootKeys[:len(extendsRootKeys)-1], ", "), p.Key.Value)
			continue
		}
		switch {
		case slices.Contains(rawRootKeys, p.Key.Value):
			out.Pairs = append(out.Pairs, ytree.Pair{Key: p.Key, Value: e.raw(p.Key.Value, p.Value, s)})
		case p.Key.Value != "extends":
			if v := e.value(p.Value, s, p.Key.Value, false); v != nil {
				out.Pairs = append(out.Pairs, ytree.Pair{Key: p.Key, Value: v})
			}
		}
	}
	if ext.Kind != ytree.Map || ext.Get("template") == nil {
		e.l.Errorf(ext.Pos, "extends needs 'template', and may hold 'parameters'")
		return nil
	}
	for _, p := range ext.Pairs {
		if p.Key.Value != "template" && p.Key.Value != "parameters" {
			e.l.Errorf(p.Key.Pos, "unknown key '%s' in extends%s", p.Key.Value, diag.DidYouMean(p.Key.Value, []string{"template", "parameters"}))
		}
	}
	tpl, s2 := e.include(ext, s, true)
	if tpl == nil {
		return nil
	}
	defer e.pop()
	kinds := 0
	for _, p := range tpl.Pairs {
		switch k := p.Key.Value; {
		case k == "parameters":
		case k == "extends":
			e.l.Errorf(p.Key.Pos, "an extends template cannot extend another template")
		case k == "resources":
			e.l.Errorf(p.Key.Pos, "a template cannot declare resources; declare them in the pipeline file")
		case slices.Contains([]string{"stages", "jobs", "steps"}, k):
			kinds++
			if kinds > 1 {
				e.l.Errorf(p.Key.Pos, "an extends template holds one of stages, jobs or steps, not several")
			}
			fallthrough
		case k == "variables" || k == "pool" || k == "lockBehavior":
			out.Pairs = append(out.Pairs, ytree.Pair{Key: p.Key, Value: e.value(p.Value, s2, k, true)})
		default:
			e.l.Errorf(p.Key.Pos, "an extends template may hold only parameters, variables, pool, lockBehavior and one of stages, jobs or steps, not '%s'", k)
		}
	}
	if kinds == 0 {
		e.l.Errorf(tpl.Pos, "an extends template needs stages, jobs or steps")
	}
	return out
}

// include reads the template a reference names, checks the call's parameters, and returns the
// template's root and the scope its body expands in. The caller must call pop when done.
func (e *expander) include(ref *ytree.Node, s *scope, isExtends bool) (*ytree.Node, *scope) {
	tref := e.scalar(ref.Get("template"), s)
	if tref == nil {
		return nil, nil
	}
	if tref.Kind != ytree.Scalar || tref.Value == "" {
		e.l.Errorf(tref.Pos, "template needs a file path such as 'steps/build.yml' or 'steps/build.yml@templates'")
		return nil, nil
	}
	at := tref.Pos
	f, err := resolve(tref.Value, s.file)
	if err != nil {
		e.l.Errorf(at, "%v", err)
		return nil, nil
	}
	repo, ok := e.in.Repos[f.repo]
	if !ok {
		e.l.Errorf(at, "repository '%s' is not declared in resources.repositories", f.repo)
		return nil, nil
	}
	for i, l := range e.stack {
		if l == f.label {
			e.l.Errorf(at, "template cycle: %s -> %s", strings.Join(e.stack[i:], " -> "), f.label)
			return nil, nil
		}
	}
	if len(e.stack) > MaxDepth {
		e.l.Errorf(at, "templates are nested more than %d levels deep", MaxDepth)
		e.stop = true
		return nil, nil
	}
	if !e.seenFile[f.label] {
		if len(e.used) >= MaxTemplates {
			e.l.Errorf(at, "a run may use at most %d template files", MaxTemplates)
			e.stop = true
			return nil, nil
		}
		e.seenFile[f.label] = true
		e.used = append(e.used, Used{Alias: f.repo, Path: f.path, SHA: repo.SHA, Extends: isExtends})
		e.included[f.label] = at
	}
	data, err := e.in.Source.ReadFile(repo.Repo, repo.SHA, f.path)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			e.l.Errorf(at, "template '%s' not found", f.label)
		} else {
			e.l.Errorf(at, "cannot read template '%s': %v", f.label, err)
		}
		return nil, nil
	}
	tpl := ytree.Parse(f.label, data, e.in.Budget, e.l)
	if tpl == nil {
		return nil, nil
	}
	if tpl.Kind != ytree.Map {
		e.l.Errorf(tpl.Pos, "a template file must be a mapping")
		return nil, nil
	}
	decls, ok := e.decls(tpl.Get("parameters"), false)
	if len(e.stack) == 1 { // called from the root file
		e.calls[tref.Value] = declared(decls)
	}
	values := ref.Get("parameters")
	if values != nil {
		values = e.value(values, s, "", false)
	}
	params, bound := e.bind(decls, values, at, "template '"+f.label+"'")
	if !ok || !bound {
		return nil, nil
	}
	e.stack = append(e.stack, f.label)
	return tpl, &scope{file: f, params: params, vars: s.vars}
}

func (e *expander) pop() { e.stack = e.stack[:len(e.stack)-1] }

// call expands `- template: x` in a list under key (stages, jobs, steps or variables).
func (e *expander) call(item *ytree.Node, s *scope, key string, register bool, out *[]*ytree.Node) {
	for _, p := range item.Pairs {
		if p.Key.Value != "template" && p.Key.Value != "parameters" {
			e.l.Errorf(p.Key.Pos, "a template reference holds only 'template' and 'parameters', not '%s'", p.Key.Value)
		}
	}
	tpl, s2 := e.include(item, s, false)
	if tpl == nil {
		return
	}
	defer e.pop()
	var body *ytree.Node
	for _, p := range tpl.Pairs {
		switch k := p.Key.Value; {
		case k == "parameters":
		case k == key:
			body = p.Value
		case k == "resources":
			e.l.Errorf(p.Key.Pos, "a template cannot declare resources; declare them in the pipeline file")
		case slices.Contains(bodyKeys, k) || k == "extends":
			e.l.Errorf(p.Key.Pos, "this template is called from a '%s' list, so it must hold '%s', not '%s'", key, key, k)
		default:
			e.l.Errorf(p.Key.Pos, "a %s template may hold only parameters and %s, not '%s'", strings.TrimSuffix(key, "s"), key, k)
		}
	}
	if body == nil {
		e.l.Errorf(item.Get("template").Pos, "template '%s' has no '%s'", s2.file.label, key)
		return
	}
	if body.IsNull() {
		return
	}
	if body.Kind != ytree.List {
		e.l.Errorf(body.Pos, "'%s' must be a list", key)
		return
	}
	e.items(body.Items, s2, key, register, out)
}

// value expands any node. key is the mapping key the node is the value of; register says
// whether that mapping is a root, stage or job, whose variables enter the scope.
func (e *expander) value(n *ytree.Node, s *scope, key string, register bool) *ytree.Node {
	if e.stop {
		return nil
	}
	switch n.Kind {
	case ytree.Map:
		kind := mapPlain
		if key == "variables" && register {
			kind = mapVars
		}
		return e.mapping(n, s, kind)
	case ytree.List:
		out := &ytree.Node{Kind: ytree.List, Pos: n.Pos}
		e.items(n.Items, s, key, key == "variables" && register, &out.Items)
		return e.count(out)
	}
	return e.scalar(n, s)
}

// items expands list items into out: directives splice their bodies, template references
// splice the template's items, and each stage or job item gets its own variable scope.
func (e *expander) items(in []*ytree.Node, s *scope, key string, register bool, out *[]*ytree.Node) {
	var c chain
	for _, item := range in {
		if e.stop {
			return
		}
		if item.Kind == ytree.Map && len(item.Pairs) == 1 {
			if d := parseDirective(item.Pairs[0].Key.Value); d.kind != dNone && d.kind != dInsert {
				e.listDirective(d, &c, item.Pairs[0], s, key, register, out)
				continue
			}
		}
		c = chain{}
		if item.Kind == ytree.Map && item.Get("template") != nil && slices.Contains(bodyKeys, key) {
			e.call(item, s, key, register, out)
			continue
		}
		var v *ytree.Node
		if item.Kind == ytree.Map && (key == "stages" || key == "jobs") {
			v = e.mapping(item, s.withVars(), mapScoped)
		} else {
			v = e.value(item, s, "", false)
		}
		if v == nil {
			continue
		}
		*out = append(*out, v)
		if register {
			e.registerItem(v, s)
		}
	}
}

func (e *expander) listDirective(d directive, c *chain, p ytree.Pair, s *scope, key string, register bool, out *[]*ytree.Node) {
	splice := func(s *scope) {
		switch body := p.Value; {
		case body.IsNull():
		case body.Kind == ytree.List:
			e.items(body.Items, s, key, register, out)
		default:
			e.items([]*ytree.Node{body}, s, key, register, out)
		}
	}
	if d.kind == dEach {
		*c = chain{}
		for _, it := range e.collection(d, p.Key, s) {
			if !e.step(p.Key.Pos) {
				return
			}
			splice(s.with(d.name, it))
		}
		return
	}
	if e.branch(d, c, p.Key, s) {
		splice(s)
	}
}

// branch decides whether the body of an if, elseif or else runs.
func (e *expander) branch(d directive, c *chain, at *ytree.Node, s *scope) bool {
	switch d.kind {
	case dIf:
		*c = chain{open: true}
		c.taken = e.cond(d.expr, at, s)
		return c.taken
	case dElseif:
		if !c.open {
			e.l.Errorf(at.Pos, "'${{ elseif }}' needs an '${{ if }}' or '${{ elseif }}' just before it")
			return false
		}
		if c.taken {
			return false
		}
		c.taken = e.cond(d.expr, at, s)
		return c.taken
	default: // dElse
		if !c.open {
			e.l.Errorf(at.Pos, "'${{ else }}' needs an '${{ if }}' or '${{ elseif }}' just before it")
			return false
		}
		c.open = false
		return !c.taken
	}
}

func (e *expander) cond(src string, at *ytree.Node, s *scope) bool {
	v, _, ok := e.eval(src, at, s)
	return ok && expr.Truthy(v)
}

// mapping expands a mapping. Directive keys merge their bodies into it; a key that appears
// twice after expansion is an error at the second occurrence.
func (e *expander) mapping(n *ytree.Node, s *scope, kind mapKind) *ytree.Node {
	out := &ytree.Node{Kind: ytree.Map, Pos: n.Pos}
	seen := map[string]bool{}
	add := func(k, v *ytree.Node) {
		if k == nil || v == nil {
			return
		}
		if seen[k.Value] {
			e.l.Errorf(k.Pos, "duplicate key '%s' after template expansion", k.Value)
			return
		}
		seen[k.Value] = true
		out.Pairs = append(out.Pairs, ytree.Pair{Key: k, Value: v})
		if kind == mapVars {
			s.setVar(k.Value, v)
		}
	}
	merge := func(body *ytree.Node, at *ytree.Node) {
		switch {
		case body == nil || body.IsNull():
		case body.Kind != ytree.Map:
			e.l.Errorf(at.Pos, "this directive is in a mapping, so its body must be a mapping, not %s", ytree.Describe(body))
		default:
			for _, p := range body.Pairs {
				if kind == mapRoot && slices.Contains(rawRootKeys, p.Key.Value) {
					e.l.Errorf(p.Key.Pos, "'%s' cannot come from a ${{ }} directive; the server reads it before templates expand", p.Key.Value)
					continue
				}
				add(p.Key, p.Value)
			}
		}
	}
	var c chain
	for _, p := range n.Pairs {
		if e.stop {
			return nil
		}
		d := parseDirective(p.Key.Value)
		switch d.kind {
		case dIf, dElseif, dElse:
			if e.branch(d, &c, p.Key, s) {
				merge(e.body(p, s, kind), p.Key)
			}
			continue
		case dEach:
			for _, it := range e.collection(d, p.Key, s) {
				if !e.step(p.Key.Pos) {
					return nil
				}
				merge(e.body(p, s.with(d.name, it), kind), p.Key)
			}
		case dInsert:
			merge(e.value(p.Value, s, "", false), p.Key)
		default:
			if kind == mapRoot && slices.Contains(rawRootKeys, p.Key.Value) {
				add(p.Key, e.raw(p.Key.Value, p.Value, s))
				break
			}
			k := e.scalar(p.Key, s)
			if k == nil {
				break
			}
			if k.Kind != ytree.Scalar {
				e.l.Errorf(p.Key.Pos, "a key must be text, not %s", ytree.Describe(k))
				break
			}
			add(k, e.value(p.Value, s, k.Value, kind == mapRoot || kind == mapScoped))
		}
		c = chain{}
	}
	return e.count(out)
}

// raw is the value of raw root key k as written, except resources.containers, whose ${{ }}
// expand with the root's parameters and variables (ADR 0030).
func (e *expander) raw(k string, v *ytree.Node, s *scope) *ytree.Node {
	if k != "resources" || v.Kind != ytree.Map || v.Get("containers") == nil {
		return v
	}
	out := &ytree.Node{Kind: ytree.Map, Pos: v.Pos}
	for _, p := range v.Pairs {
		if p.Key.Value == "containers" {
			if p.Value = e.value(p.Value, s, "containers", false); p.Value == nil {
				continue
			}
		}
		out.Pairs = append(out.Pairs, p)
	}
	return out
}

// body expands the body of an if, elseif, else or each in a mapping. An empty body expands to
// nothing; any other body must be a mapping too.
func (e *expander) body(p ytree.Pair, s *scope, kind mapKind) *ytree.Node {
	switch {
	case p.Value.IsNull():
		return nil
	case p.Value.Kind != ytree.Map:
		e.l.Errorf(p.Key.Pos, "this directive is in a mapping, so its body must be a mapping, not %s", ytree.Describe(p.Value))
		return nil
	}
	return e.mapping(p.Value, s, kind)
}

// collection evaluates the collection of an each directive: list items, or key/value pairs.
func (e *expander) collection(d directive, at *ytree.Node, s *scope) []*ytree.Node {
	v, n, ok := e.eval(d.expr, at, s)
	if !ok {
		return nil
	}
	if n == nil {
		n = fromValue(v, at.Pos)
		// A computed collection is a new copy of its tree, so its nodes spend the function budget:
		// an outer loop cannot copy a large value once per iteration for free.
		if e.built += treeSize(n); max(e.text, e.built) > MaxText && !e.stop {
			e.l.Errorf(at.Pos, "the collection of '${{%s}}' passes the expanded text limit", d.expr)
			e.stop = true
		}
		if e.stop {
			return nil
		}
	}
	switch {
	case n.Kind == ytree.List:
		return n.Items
	case n.Kind == ytree.Map:
		pairs := make([]*ytree.Node, len(n.Pairs))
		for i, p := range n.Pairs {
			pairs[i] = &ytree.Node{Kind: ytree.Map, Pos: p.Key.Pos, Pairs: []ytree.Pair{
				{Key: str("key", p.Key.Pos), Value: retag(p.Key, ytree.TagStr)},
				{Key: str("value", p.Key.Pos), Value: p.Value},
			}}
		}
		return pairs
	case n.IsNull():
		return nil
	}
	e.l.Errorf(at.Pos, "each needs a list or a mapping, not %s", ytree.Describe(n))
	return nil
}

// scalar expands the ${{ }} in a scalar. A scalar that is exactly one ${{ }} takes the typed
// value; inside a longer string every result is converted to text.
func (e *expander) scalar(n *ytree.Node, s *scope) *ytree.Node {
	if n.Kind != ytree.Scalar || !strings.Contains(n.Value, "${{") {
		if n.Kind != ytree.Scalar {
			return e.value(n, s, "", false)
		}
		e.text += len(n.Value)
		if e.overText(n.Pos) {
			return nil
		}
		return e.count(n)
	}
	segs, err := segments(n.Value)
	if err != nil {
		e.l.Errorf(n.Pos, "%v", err)
		return nil
	}
	if trimmed, _ := segments(strings.TrimSpace(n.Value)); len(trimmed) == 1 && trimmed[0].isExpr {
		v, src, ok := e.eval(trimmed[0].text, n, s)
		if !ok {
			return nil
		}
		if src != nil {
			return e.countTree(src)
		}
		return e.countTree(fromValue(v, n.Pos))
	}
	var b strings.Builder
	for _, seg := range segs {
		if !seg.isExpr {
			b.WriteString(seg.text)
			continue
		}
		v, _, ok := e.eval(seg.text, n, s)
		if !ok {
			return nil
		}
		t, ok := expr.ToString(v)
		if !ok {
			e.l.Errorf(n.Pos, "'${{%s}}' is %s, which cannot be part of a longer string; use convertToJson", seg.text, kindName(v))
			return nil
		}
		if e.text+b.Len()+len(t) > MaxText { // stop before building past the cap
			e.text += b.Len() + len(t)
			e.overText(n.Pos)
			return nil
		}
		b.WriteString(t)
	}
	e.text += b.Len()
	if e.overText(n.Pos) {
		return nil
	}
	return e.count(&ytree.Node{Kind: ytree.Scalar, Pos: n.Pos, Value: b.String(), Tag: ytree.TagStr})
}

// eval evaluates a compile-time expression. When the expression only names a value, such as
// parameters.env.name, it also returns the node it names, so the value keeps its position.
func (e *expander) eval(src string, at *ytree.Node, s *scope) (expr.Value, *ytree.Node, bool) {
	if !e.step(at.Pos) {
		return expr.Value{}, nil, false
	}
	ast, err := expr.Parse(src)
	spent := false
	if err == nil {
		if n := e.node(s, ast); n != nil {
			return e.toValue(n), n, true
		}
		// Functions share one budget for everything they build in the compile, intermediate
		// strings included, apart from the cap on the text that lands in the tree.
		env := &expr.Env{Mode: expr.CompileTime, Names: func(name string) (expr.Value, bool) { return e.names(s, name) }, MaxText: max(1, MaxText-max(e.text, e.built))}
		var v expr.Value
		v, err = expr.Eval(ast, env)
		e.built += env.Built
		if err == nil {
			return v, nil, true
		}
		spent = env.Built >= env.MaxText
	}
	var xe *expr.Error
	if errors.As(err, &xe) {
		e.l.Errorf(at.Pos, "%s in '${{%s}}'", xe.Msg, src)
	} else {
		e.l.Errorf(at.Pos, "%v", err)
	}
	// A spent budget is a limit: the compile stops there instead of failing every later expression too.
	e.stop = e.stop || spent
	return expr.Value{}, nil, false
}

func (e *expander) names(s *scope, name string) (expr.Value, bool) {
	if n, ok := s.locals[expr.Fold(name)]; ok {
		return e.toValue(n), true
	}
	switch expr.Fold(name) {
	case "PARAMETERS":
		return e.toValue(s.params), true
	case "VARIABLES":
		return expr.ObjectOf(s.vars), true
	case "DEPENDENCIES", "STAGEDEPENDENCIES":
		return expr.Undefined(), true // runtime only; '' at compile time
	}
	return expr.Value{}, false
}

// count adds one node to the expanded tree cap.
func (e *expander) count(n *ytree.Node) *ytree.Node {
	if e.stop {
		return nil
	}
	if e.nodes++; e.nodes > MaxNodes {
		e.l.Errorf(n.Pos, "the expanded pipeline has more than %d nodes", MaxNodes)
		e.stop = true
		return nil
	}
	return n
}

// countTree counts a reused or computed subtree against both caps.
func (e *expander) countTree(n *ytree.Node) *ytree.Node {
	var walk func(n *ytree.Node) bool
	walk = func(n *ytree.Node) bool {
		if e.count(n) == nil {
			return false
		}
		e.text += len(n.Value)
		for _, p := range n.Pairs {
			if !walk(p.Key) || !walk(p.Value) {
				return false
			}
		}
		for _, it := range n.Items {
			if !walk(it) {
				return false
			}
		}
		return true
	}
	if !walk(n) || e.overText(n.Pos) {
		return nil
	}
	return n
}

// step counts one each iteration or expression evaluation against MaxSteps.
func (e *expander) step(at diag.Pos) bool {
	if e.stop {
		return false
	}
	if e.steps++; e.steps > MaxSteps {
		e.l.Errorf(at, "the pipeline takes more than %d expansion steps", MaxSteps)
		e.stop = true
		return false
	}
	return true
}

func (e *expander) overText(at diag.Pos) bool {
	if e.text > MaxText && !e.stop {
		e.l.Errorf(at, "the expanded pipeline has more than %d MB of text", MaxText>>20)
		e.stop = true
	}
	return e.stop
}

// registerItem records a list-form variable for the compile-time scope.
func (e *expander) registerItem(v *ytree.Node, s *scope) {
	if v.Kind != ytree.Map {
		return
	}
	if name, value := v.Get("name"), v.Get("value"); name != nil && name.Kind == ytree.Scalar {
		if value == nil {
			value = str("", name.Pos)
		}
		s.setVar(name.Value, value)
	}
}

func kindName(v expr.Value) string {
	if v.Kind() == expr.KindArray {
		return "a list"
	}
	return "a mapping"
}

// fromValue turns a computed value into nodes at the expression's position. An undefined
// value becomes the empty string (docs/expressions.md).
func fromValue(v expr.Value, at diag.Pos) *ytree.Node {
	n := &ytree.Node{Kind: ytree.Scalar, Pos: at}
	switch v.Kind() {
	case expr.KindNull:
		n.Tag = ytree.TagNull
	case expr.KindBool:
		n.Tag = ytree.TagBool
	case expr.KindNumber:
		n.Tag = ytree.TagFloat
		if f := v.NumberValue(); f == float64(int64(f)) {
			n.Tag = ytree.TagInt
		}
	case expr.KindArray:
		n.Kind = ytree.List
		for _, it := range v.Elems() {
			n.Items = append(n.Items, fromValue(it, at))
		}
		return n
	case expr.KindObject:
		n.Kind = ytree.Map
		o := v.Object()
		for i, k := range o.Keys() {
			n.Pairs = append(n.Pairs, ytree.Pair{Key: str(k, at), Value: fromValue(o.Values()[i], at)})
		}
		return n
	default:
		n.Tag = ytree.TagStr
	}
	n.Value, _ = expr.ToString(v)
	return n
}

// treeSize counts the nodes of n.
func treeSize(n *ytree.Node) int {
	size := 1
	for _, p := range n.Pairs {
		size += treeSize(p.Key) + treeSize(p.Value)
	}
	for _, it := range n.Items {
		size += treeSize(it)
	}
	return size
}

// toValue turns nodes into an expression value, by tag. Results are cached; nodes never
// change once built.
func (e *expander) toValue(n *ytree.Node) expr.Value {
	if v, ok := e.values[n]; ok {
		return v
	}
	var v expr.Value
	switch n.Kind {
	case ytree.Map:
		o := expr.NewObject()
		for _, p := range n.Pairs {
			o.Set(p.Key.Value, e.toValue(p.Value))
		}
		v = expr.ObjectOf(o)
	case ytree.List:
		items := make([]expr.Value, len(n.Items))
		for i, it := range n.Items {
			items[i] = e.toValue(it)
		}
		v = expr.Array(items...)
	default:
		switch n.Tag {
		case ytree.TagNull:
			v = expr.Null()
		case ytree.TagBool:
			v = expr.Bool(strings.EqualFold(n.Value, "true"))
		case ytree.TagInt, ytree.TagFloat:
			v = expr.String(n.Value)
			if f, ok := expr.ToNumber(v); ok {
				v = expr.Number(f)
			}
		default:
			v = expr.String(n.Value)
		}
	}
	e.values[n] = v
	return v
}

// scope is what expressions at one place can see.
type scope struct {
	file   *file
	params *ytree.Node
	vars   *expr.Object
	locals map[string]*ytree.Node // each loop variables, by folded name
}

// withVars starts the variable scope of a stage or job: it sees what is in scope so far, and
// what it declares stays inside it.
func (s *scope) withVars() *scope {
	c := *s
	c.vars = expr.NewObject()
	for i, k := range s.vars.Keys() {
		c.vars.Set(k, s.vars.Values()[i])
	}
	return &c
}

// with binds an each loop variable.
func (s *scope) with(name string, n *ytree.Node) *scope {
	c := *s
	c.locals = map[string]*ytree.Node{expr.Fold(name): n}
	for k, v := range s.locals {
		if k != expr.Fold(name) {
			c.locals[k] = v
		}
	}
	return &c
}

// setVar records a variable for later ${{ variables.x }}. A runtime $[ ] value reads as the empty string.
func (s *scope) setVar(name string, v *ytree.Node) {
	if v.Kind != ytree.Scalar {
		return
	}
	text := v.Value
	switch t := strings.TrimSpace(text); {
	case strings.HasPrefix(t, "$$["):
		text = strings.Replace(text, "$$[", "$[", 1)
	case strings.HasPrefix(t, "$["):
		text = ""
	}
	s.vars.Set(name, expr.String(text))
}

// node resolves an expression that only names a value to the node it names: a parameter, a
// loop variable, or a property or index of one.
func (e *expander) node(s *scope, n expr.Node) *ytree.Node {
	switch n := n.(type) {
	case *expr.Name:
		if v, ok := s.locals[expr.Fold(n.Name)]; ok {
			return v
		}
		if expr.Fold(n.Name) == "PARAMETERS" {
			return s.params
		}
	case *expr.Member:
		return e.child(e.node(s, n.Target), expr.String(n.Key))
	case *expr.Index:
		if lit, ok := n.Index.(*expr.Literal); ok {
			return e.child(e.node(s, n.Target), lit.Value)
		}
	}
	return nil
}

// indexedPairs is the size from which a mapping's keys are indexed once, so that a lookup in a
// large mapping does not scan every key each time. Smaller ones, such as the key and value
// mapping each iteration of an each over a mapping makes, are scanned and not kept.
const indexedPairs = 16

func (e *expander) child(t *ytree.Node, key expr.Value) *ytree.Node {
	switch {
	case t == nil:
	case t.Kind == ytree.Map && key.Kind() == expr.KindString:
		k := expr.Fold(key.StringValue())
		if len(t.Pairs) < indexedPairs {
			for _, p := range t.Pairs {
				if len(p.Key.Value) == len(k) && expr.Fold(p.Key.Value) == k {
					return p.Value
				}
			}
			return nil
		}
		idx, ok := e.keys[t]
		if !ok {
			idx = make(map[string]int, len(t.Pairs))
			for i, p := range t.Pairs {
				if f := expr.Fold(p.Key.Value); idx[f] == 0 {
					idx[f] = i + 1 // the first key wins, as the scan does; 0 is none
				}
			}
			if e.keys == nil {
				e.keys = map[*ytree.Node]map[string]int{}
			}
			e.keys[t] = idx
		}
		if i := idx[k]; i > 0 {
			return t.Pairs[i-1].Value
		}
	case t.Kind == ytree.List && key.Kind() == expr.KindNumber:
		if i := int(key.NumberValue()); float64(i) == key.NumberValue() && i >= 0 && i < len(t.Items) {
			return t.Items[i]
		}
	}
	return nil
}
