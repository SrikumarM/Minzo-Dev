// SPDX-License-Identifier: Apache-2.0

// Package compiler turns a pipeline file and its templates into a Plan, in the order
// docs/yaml-reference.md gives: parse, pin repositories, expand templates and ${{ }},
// decode, normalize shorthands, validate, and build the Plan.
package compiler

import (
	"errors"
	"fmt"
	"io/fs"
	"strconv"
	"strings"

	"minzo.dev/minzo/internal/httptask"
	"minzo.dev/minzo/internal/pipeline/diag"
	"minzo.dev/minzo/internal/pipeline/plan"
	"minzo.dev/minzo/internal/pipeline/schema"
	"minzo.dev/minzo/internal/pipeline/template"
	"minzo.dev/minzo/internal/pipeline/ytree"
	"minzo.dev/minzo/internal/server/tasks"
)

// Compiler holds the task catalogue, loaded once.
type Compiler struct {
	tasks *tasks.Catalog
}

// New loads the embedded task catalogue.
func New() (*Compiler, error) {
	cat, err := tasks.Load()
	if err != nil {
		return nil, err
	}
	return &Compiler{tasks: cat}, nil
}

// Tasks returns the task catalogue the compiler resolves steps with, so the scheduler fills a
// job message's task data from the same catalogue (KTD20).
func (c *Compiler) Tasks() *tasks.Catalog { return c.tasks }

// Result of one compile. Plan is nil when there is any error. Triggers hold what parsing
// found even then, so the server can still read a broken pipeline's trigger rules.
type Result struct {
	Plan        *plan.Plan
	Triggers    schema.Triggers
	Diagnostics []diag.Diagnostic
	// Templates are the parameters each template the pipeline file calls declares, by the reference
	// as written. They are there even when the compile failed, such as for a missing parameter.
	Templates map[string][]template.RootParam
}

// Compile compiles the pipeline file ctx names. Every file is read through src: the pipeline's
// own repository at ctx.Commit, and every other repository at the commit r pins it to.
func (c *Compiler) Compile(ctx Context, src ytree.FileSource, r Resolver) Result {
	var l diag.List
	var res Result
	self := ytree.Repo{Alias: "self"}
	data, err := src.ReadFile(self, ctx.Commit, ctx.File)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			l.Errorf(diag.Pos{File: ctx.File, Line: 1, Col: 1}, "pipeline file '%s' not found at commit %s", ctx.File, ctx.Commit)
		} else {
			l.Errorf(diag.Pos{File: ctx.File, Line: 1, Col: 1}, "cannot read pipeline file '%s': %v", ctx.File, err)
		}
		res.Diagnostics = l.Items()
		return res
	}
	budget := &ytree.Budget{}
	root := ytree.Parse(ctx.File, data, budget, &l)
	if root == nil {
		res.Diagnostics = l.Items()
		return res
	}
	res.Triggers = schema.ReadTriggers(root, &l)

	exp := template.Expand(template.Input{
		File:       ctx.File,
		Root:       root,
		Source:     src,
		Repos:      map[string]template.PinnedRepo{"self": {Repo: self, Ref: ctx.Ref, SHA: ctx.Commit}},
		Pin:        r.Pin,
		Variables:  ctx.Variables,
		Parameters: ctx.Parameters,
		Budget:     budget,
	}, &l)
	res.Templates = exp.Calls
	if exp.Tree != nil {
		built := schema.Build(exp.Tree, checker{tasks: c.tasks, r: r}, &l)
		if p := built.Plan; p != nil && !l.HasErrors() {
			if at, ok := nulAt(exp.Tree); ok {
				l.Errorf(at, "this text holds a NUL character, which a pipeline cannot use")
			} else {
				fill(p, ctx, exp)
				res.Plan = p
			}
		}
	}
	res.Diagnostics = withIncludes(l.Items(), exp.IncludedFrom)
	for i := range res.Diagnostics {
		// A message may quote a pipeline's NUL; the stored diagnostics (jsonb) cannot hold one.
		res.Diagnostics[i].Message = strings.ReplaceAll(res.Diagnostics[i].Message, "\x00", `\0`)
	}
	return res
}

// nulAt is the place of the first key or scalar under n that holds a NUL: a YAML "\0" escape.
// The stored plan (jsonb) cannot hold one, and the scheduler uses NUL to mark secrets.
func nulAt(n *ytree.Node) (diag.Pos, bool) {
	if n == nil {
		return diag.Pos{}, false
	}
	if strings.ContainsRune(n.Value, 0) {
		return n.Pos, true
	}
	for _, p := range n.Pairs {
		if at, ok := nulAt(p.Key); ok {
			return at, true
		}
		if at, ok := nulAt(p.Value); ok {
			return at, true
		}
	}
	for _, item := range n.Items {
		if at, ok := nulAt(item); ok {
			return at, true
		}
	}
	return diag.Pos{}, false
}

// fill adds what the compiler, not the schema, knows: parameters, pins and templates used.
func fill(p *plan.Plan, ctx Context, exp template.Result) {
	p.PlanVersion = plan.Version
	p.Parameters = []plan.Parameter{}
	for _, prm := range exp.Parameters {
		p.Parameters = append(p.Parameters, plan.Parameter{Name: prm.Name, Type: prm.Type, Value: Value(prm.Value)})
	}
	p.Resources.Self = plan.Repository{Ref: ctx.Ref, SHA: ctx.Commit}
	for _, r := range exp.Repositories {
		p.Resources.Repositories = append(p.Resources.Repositories, plan.Repository{
			Alias: r.Alias, Name: r.Name, Type: r.Type, Endpoint: r.Endpoint, Ref: r.Ref, SHA: r.SHA})
	}
	p.TemplatesUsed = []plan.TemplateUse{}
	for _, u := range exp.TemplatesUsed {
		p.TemplatesUsed = append(p.TemplatesUsed, plan.TemplateUse{Alias: u.Alias, Path: u.Path, SHA: u.SHA, Extends: u.Extends})
	}
}

// Value converts a parameter value for the Plan: scalars as their text, mappings and lists as
// JSON values.
func Value(n *ytree.Node) any {
	switch n.Kind {
	case ytree.Map:
		m := map[string]any{}
		for _, p := range n.Pairs {
			m[p.Key.Value] = Value(p.Value)
		}
		return m
	case ytree.List:
		l := make([]any, len(n.Items))
		for i, it := range n.Items {
			l[i] = Value(it)
		}
		return l
	}
	return n.Value
}

// withIncludes adds "(included from file:line)" to each diagnostic inside a template, naming
// the call that first included that file.
func withIncludes(ds []diag.Diagnostic, from map[string]diag.Pos) []diag.Diagnostic {
	out := make([]diag.Diagnostic, len(ds))
	for i, d := range ds {
		if at, ok := from[d.File]; ok {
			d.Message += fmt.Sprintf(" (included from %s:%d)", at.File, at.Line)
		}
		out[i] = d
	}
	return out
}

// checker answers the schema's questions with the task catalogue and the resolver.
type checker struct {
	tasks *tasks.Catalog
	r     Resolver
}

func (c checker) PoolExists(name string) bool { return c.r.PoolExists(name) }

func (c checker) EnvironmentExists(name string) bool { return c.r.EnvironmentExists(name) }

// CheckConnection checks a container resource's endpoint like a connection:registry input.
func (c checker) CheckConnection(name, kind string) error { return c.r.CheckConnection(name, kind) }

func (c checker) Task(t *schema.TaskStep, l *diag.List) bool {
	task, err := c.resolve(t.Ref)
	if err != nil {
		l.Errorf(t.RefPos, "%v", err)
		return false
	}
	if !task.AllowsPool(t.Server) {
		if t.Server {
			l.Errorf(t.RefPos, "task '%s@%d' cannot run in a pool: server job, which runs only ManualApproval@1, ManualPause@1, Wait@1 and HttpRequest@1", task.Name, task.Major)
		} else {
			l.Errorf(t.RefPos, "task '%s@%d' runs only in a pool: server job", task.Name, task.Major)
		}
		return false
	}
	in := make([]tasks.InputValue, len(t.Inputs))
	for i, v := range t.Inputs {
		in[i] = tasks.InputValue{Name: v.Name, Value: v.Value, KeyPos: v.KeyPos, ValuePos: v.ValuePos}
	}
	var sub diag.List
	out := task.CheckInputs(in, t.At, t.PipelineAliases, &sub)
	for _, d := range sub.Items() {
		l.Add(d)
	}
	ok := !sub.HasErrors()
	if task.Name == "HttpRequest" && !httpBaseURL(task, out, t.Server, l) {
		ok = false
	}
	if name, _, _ := strings.Cut(t.Ref, "@"); !strings.EqualFold(name, task.Name) {
		l.Warnf(t.RefPos, "%s@%d is now %s@%d", name, task.Major, task.Name, task.Major)
	}
	t.Name, t.Major, t.Version = task.Name, task.Major, task.Version
	if task.Plugin != nil {
		t.TaskID = task.Plugin.ID
	}
	t.Inputs = make([]schema.Input, len(out))
	for i, v := range out {
		t.Inputs[i] = schema.Input{Name: v.Name, Value: v.Value, KeyPos: v.KeyPos, ValuePos: v.ValuePos}
		for _, def := range task.Inputs {
			// A $(macro) names its connection at run time; the job placement checks it then.
			if kind, conn := strings.CutPrefix(def.Type, "connection:"); conn && def.Name == v.Name && v.Value != "" && !strings.Contains(v.Value, "$(") {
				if names := tasks.ConnectionNames(v.Value); task.Plugin != nil && len(names) > 1 {
					l.Errorf(v.ValuePos, "input '%s' of a plugin task names one connection, not %d", v.Name, len(names))
					ok = false
					continue
				}
				for _, name := range tasks.ConnectionNames(v.Value) {
					if err := c.r.CheckConnection(name, kind); err != nil {
						l.Errorf(v.ValuePos, "input '%s': %v", v.Name, err)
						ok = false
					}
				}
			}
		}
	}
	return ok
}

// resolve resolves ref against the catalogue, then, when no built-in task has its name, against
// the imported plugin tasks, highest Major.x.y first (ADR 0029).
func (c checker) resolve(ref string) (*tasks.Task, error) {
	task, err := c.tasks.Resolve(ref)
	pr, ok := c.r.(PluginResolver)
	name, ver, _ := strings.Cut(ref, "@")
	major, aerr := strconv.Atoi(ver)
	if err == nil || !ok || aerr != nil || major < 1 || c.tasks.HasName(name) {
		return task, err
	}
	switch p, perr := pr.PluginTask(name, major); {
	case perr != nil:
		return nil, perr
	case p != nil:
		return p, nil
	}
	return nil, err
}

// httpBaseURL checks where an HttpRequest step's base URL comes from (R19): in pool: server only
// from a generic connection, so a pipeline cannot point the server at an address of its choosing,
// and on an agent from a connection or url, never both. An empty value counts as unset.
func httpBaseURL(task *tasks.Task, in []tasks.InputValue, server bool, l *diag.List) bool {
	var url *tasks.InputValue
	vals := map[string]string{}
	for i, v := range in {
		vals[v.Name] = v.Value
		if v.Name == "url" && v.Value != "" {
			url = &in[i]
		}
	}
	conn := httptask.ConnectionInput(vals)
	switch {
	case url != nil && server:
		l.Errorf(url.KeyPos, "input 'url' of task '%s@%d' cannot be used in a pool: server job; name a generic connection in 'serviceConnection'", task.Name, task.Major)
	case url != nil && vals[conn] != "":
		l.Errorf(url.KeyPos, "task '%s@%d' takes 'url' or '%s', not both", task.Name, task.Major, conn)
	default:
		return true
	}
	return false
}
