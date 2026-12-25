// SPDX-License-Identifier: Apache-2.0

package main

import (
	"fmt"
	"math"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"minzo.dev/plugins/internal/task"
	"minzo.dev/plugins/internal/yamlite"
	"minzo.dev/plugins/windows/internal/check"
)

// attr is one setting from the attributes input: a dotted key and its text, or a list for a collection.
type attr struct {
	Key    string   `json:"key"`
	Value  string   `json:"value"`
	List   []string `json:"list"`
	IsList bool     `json:"isList"`
}

// attrState is how the read script found one attr: its current value, written the way IIS's schema
// names it ("" for a secret), and whether it already equals the input. The script compares, so enum
// numbers, time spans and secrets need no rules here.
type attrState struct {
	Key     string `json:"key"`
	Current string `json:"current"`
	Equal   bool   `json:"equal"`
}

// pool is the application pool as the read script reports it. For a pool that does not exist the
// attrs are checked against the pool defaults, so a bad key fails before anything is created.
type pool struct {
	Exists bool        `json:"exists"`
	State  string      `json:"state"`
	Attrs  []attrState `json:"attrs"`
}

// server is IIS on this machine. Apply runs one op of the apply script.
type server interface {
	Role() error
	Read(name string, attrs []attr) (*pool, error)
	Apply(op string, args map[string]any) error
}

type step struct {
	what, op string
	args     map[string]any
}

type inputs struct {
	name, state string
	attrs       []attr
}

func run(r *task.Run, s server) error {
	in, err := readInputs()
	if err != nil {
		return err
	}
	if err := s.Role(); err != nil {
		return err
	}
	read := in.attrs
	if in.state == "absent" {
		read = nil
	}
	p, err := s.Read(in.name, read)
	if err != nil {
		return err
	}
	if p.Exists {
		task.Log("App pool %s: %s", in.name, p.State)
	} else {
		task.Log("App pool %s: not found", in.name)
	}
	steps, err := plan(in, p)
	if err != nil {
		return err
	}
	for _, st := range steps {
		if err := r.Change(st.what, func() error { return s.Apply(st.op, st.args) }); err != nil {
			return err
		}
	}
	task.SetOutput("state", finalState(in, p))
	return nil
}

// readInputs reads and checks every input, before IIS is read.
func readInputs() (inputs, error) {
	var in inputs
	name, err := task.Required("name")
	if err != nil {
		return in, err
	}
	if err := checkName("name", name); err != nil {
		return in, err
	}
	in.name = name
	if in.state, err = task.Choice("state", "present", "started", "stopped", "restarted", "absent"); err != nil {
		return in, err
	}
	if in.state == "" {
		in.state = "present"
	}
	if in.attrs, err = readAttrs("attributes"); err != nil {
		return in, err
	}
	if in.state == "absent" && len(in.attrs) > 0 {
		return in, fmt.Errorf("the input attributes cannot be given with state absent")
	}
	for _, a := range in.attrs {
		if secret(a.Key) && a.Value != "" {
			fmt.Fprintf(task.Out, "##mz[task.setsecret]%s\n", task.Escape(a.Value))
		}
	}
	return in, nil
}

// plan returns the changes that bring p to the inputs. Every error comes before the first change.
func plan(in inputs, p *pool) ([]step, error) {
	name := in.name
	if in.state == "absent" {
		if !p.Exists {
			return nil, nil
		}
		return []step{{"remove the app pool " + name, "remove", map[string]any{"name": name}}}, nil
	}
	if len(p.Attrs) != len(in.attrs) {
		return nil, fmt.Errorf("the IIS read returned %d attributes for %d keys", len(p.Attrs), len(in.attrs))
	}
	var steps []step
	if !p.Exists {
		what := "create the app pool " + name
		if len(in.attrs) > 0 {
			what += " with " + describe(in.attrs, nil)
		}
		steps = append(steps, step{what, "create", map[string]any{"name": name, "attrs": in.attrs}})
	} else {
		var diff []attr
		var cur []attrState
		for i, a := range in.attrs {
			if p.Attrs[i].Key != a.Key {
				return nil, fmt.Errorf("the IIS read returned the key %s for %s", p.Attrs[i].Key, a.Key)
			}
			if !p.Attrs[i].Equal {
				diff, cur = append(diff, a), append(cur, p.Attrs[i])
			}
		}
		if len(diff) > 0 {
			steps = append(steps, step{"set " + describe(diff, cur) + " on the app pool " + name, "set", map[string]any{"name": name, "attrs": diff}})
		}
	}
	args := map[string]any{"name": name}
	switch in.state {
	case "started":
		if !p.Exists || !strings.HasPrefix(p.State, "Start") {
			steps = append(steps, step{"start the app pool " + name, "start", args})
		}
	case "stopped":
		if !p.Exists || !strings.HasPrefix(p.State, "Stop") {
			steps = append(steps, step{"stop the app pool " + name, "stop", args})
		}
	case "restarted":
		steps = append(steps, step{"recycle the app pool " + name, "recycle", args})
	}
	return steps, nil
}

// finalState is the state output: what the pool is, or will be after the plan, in lower case.
func finalState(in inputs, p *pool) string {
	switch in.state {
	case "absent", "started", "stopped":
		return in.state
	case "restarted":
		return "started"
	}
	if p.Exists {
		return strings.ToLower(p.State)
	}
	// A new pool starts at once unless autoStart is false.
	for _, a := range in.attrs {
		if strings.EqualFold(a.Key, "autoStart") && strings.EqualFold(a.Value, "false") {
			return "stopped"
		}
	}
	return "started"
}

// describe writes attrs for the log, with their current values when cur is given; secrets show no value.
func describe(attrs []attr, cur []attrState) string {
	var parts []string
	for i, a := range attrs {
		v := a.Value
		if a.IsList {
			v = "[" + strings.Join(a.List, ", ") + "]"
		}
		switch {
		case secret(a.Key):
			parts = append(parts, a.Key+" to a new secret value")
		case cur != nil:
			parts = append(parts, fmt.Sprintf("%s from %q to %q", a.Key, cur[i].Current, v))
		default:
			parts = append(parts, fmt.Sprintf("%s %q", a.Key, v))
		}
	}
	return strings.Join(parts, ", ")
}

// secret reports a key whose value must never be logged: its last part ends with password.
func secret(key string) bool {
	return strings.HasSuffix(strings.ToLower(key), "password")
}

const (
	maxAttrs = 64
	maxDepth = 5
	maxValue = 4096
)

var keyPart = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9]{0,63}$`)

// readAttrs parses the attributes mapping into sorted dotted keys; nested mappings become dotted keys.
func readAttrs(input string) ([]attr, error) {
	v := task.Input(input)
	if v == "" {
		return nil, nil
	}
	doc, err := yamlite.Parse([]byte(v))
	if err != nil {
		// A parse error quotes the text near it, which may be a password: then give the line only.
		if e, ok := err.(*yamlite.Error); ok && strings.Contains(strings.ToLower(v), "password") {
			return nil, fmt.Errorf("the input %s is not a YAML or JSON mapping: line %d cannot be read", input, e.Line)
		}
		return nil, fmt.Errorf("the input %s is not a YAML or JSON mapping: %v", input, err)
	}
	m, ok := doc.(map[string]any)
	if !ok {
		return nil, fmt.Errorf("the input %s must be a mapping of setting names to values, such as processModel.identityType: NetworkService", input)
	}
	var out []attr
	if err := flatten(input, "", m, 0, &out); err != nil {
		return nil, err
	}
	slices.SortFunc(out, func(a, b attr) int { return strings.Compare(strings.ToLower(a.Key), strings.ToLower(b.Key)) })
	for i := 1; i < len(out); i++ {
		if strings.EqualFold(out[i-1].Key, out[i].Key) {
			return nil, fmt.Errorf("the input %s gives %s twice", input, out[i].Key)
		}
	}
	if len(out) > maxAttrs {
		return nil, fmt.Errorf("the input %s holds %d settings; at most %d are taken", input, len(out), maxAttrs)
	}
	return out, nil
}

func flatten(input, prefix string, m map[string]any, depth int, out *[]attr) error {
	for k, v := range m {
		parts := strings.Split(k, ".")
		for _, p := range parts {
			if !keyPart.MatchString(p) {
				return fmt.Errorf("the input %s has the key %q; a key is names of letters and digits joined by dots, such as processModel.identityType", input, prefix+k)
			}
		}
		key := prefix + k
		if d := depth + len(parts); d > maxDepth {
			return fmt.Errorf("the input %s has the key %s, nested deeper than %d levels", input, key, maxDepth)
		}
		if strings.EqualFold(key, "name") {
			return fmt.Errorf("the input %s cannot set name: the input name picks the pool", input)
		}
		switch x := v.(type) {
		case map[string]any:
			if len(x) == 0 {
				return fmt.Errorf("the input %s gives %s an empty mapping", input, key)
			}
			if err := flatten(input, key+".", x, depth+len(parts), out); err != nil {
				return err
			}
		case []any:
			a := attr{Key: key, IsList: true, List: []string{}}
			for _, e := range x {
				s, err := scalar(input, key, e)
				if err != nil {
					return err
				}
				a.List = append(a.List, s)
			}
			*out = append(*out, a)
		default:
			s, err := scalar(input, key, v)
			if err != nil {
				return err
			}
			*out = append(*out, attr{Key: key, Value: s})
		}
	}
	return nil
}

// scalar writes one YAML value as the text the script converts with the attribute's type.
func scalar(input, key string, v any) (string, error) {
	var s string
	switch x := v.(type) {
	case string:
		s = x
	case bool:
		s = strconv.FormatBool(x)
	case int64:
		s = strconv.FormatInt(x, 10)
	case float64:
		if math.IsInf(x, 0) || math.IsNaN(x) {
			return "", fmt.Errorf("the input %s gives %s a value that is not a number", input, key)
		}
		s = strconv.FormatFloat(x, 'f', -1, 64)
	case nil:
		return "", fmt.Errorf("the input %s gives %s no value; quote an empty value as ''", input, key)
	default:
		return "", fmt.Errorf("the input %s gives %s a nested value; give text, a number, true or false", input, key)
	}
	if err := check.Line(input+" "+key, s); err != nil {
		if secret(key) {
			return "", fmt.Errorf("the input %s gives %s a value with a control character", input, key)
		}
		return "", err
	}
	if len(s) > maxValue {
		return "", fmt.Errorf("the input %s gives %s a value longer than %d characters", input, key, maxValue)
	}
	return s, nil
}

// badNameChars are refused in pool names: those IIS refuses, plus quotes and wildcards, so a name is
// never read as anything but itself.
const badNameChars = `\/?;:@&=+$,|"<>*[]'%#`

// checkName fails when v, the value of input, is not a plain IIS name.
func checkName(input, v string) error {
	if err := check.Line(input, v); err != nil {
		return err
	}
	if strings.ContainsAny(v, badNameChars) || strings.HasPrefix(v, "-") || strings.TrimSpace(v) != v || len(v) > 255 {
		return fmt.Errorf(`the input %s is %q; a name has at most 255 characters, does not start with - or a space, and holds none of %s`, input, v, badNameChars)
	}
	return nil
}
