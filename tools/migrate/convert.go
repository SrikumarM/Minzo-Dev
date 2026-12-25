// SPDX-License-Identifier: Apache-2.0

package main

import (
	"bytes"
	"io"
	"maps"
	"regexp"
	"slices"
	"strings"

	"go.yaml.in/yaml/v3"
)

// task is one row of the task map; tasks_gen.go holds them all.
type task struct {
	name, tier string
	hint       string // the replacement of a Dep task, the service a Svc task needs, or what to check after an older task became this one
	renames    []rename
}

// rename is one entry of input-renames.md. Kind "key" renames an input or alias, "value" a value
// of input, and "output" an output variable.
type rename struct{ kind, input, from, to string }

var (
	taskRef = regexp.MustCompile(`^([A-Za-z][\w.-]*)(?:@\d+)?$`)
	vsoRe   = regexp.MustCompile(`(?i)##vso\[`)
	varRe   = regexp.MustCompile(`(?i)\bSystem\.(TeamFoundationCollectionUri|CollectionUri|TeamProjectId|TeamProject)\b`)
	envRe   = regexp.MustCompile(`(?i)(\$env:|\$\{|\$|%)(SYSTEM_TEAMFOUNDATIONCOLLECTIONURI|SYSTEM_COLLECTIONURI|SYSTEM_TEAMPROJECTID|SYSTEM_TEAMPROJECT)\b`)
	vars    = map[string]string{
		"teamfoundationcollectionuri": "ServerUri", "collectionuri": "ServerUri",
		"teamprojectid": "ProjectId", "teamproject": "Project",
	}
	osValue       = regexp.MustCompile(`(?i)'windows_nt'`)
	osDemand      = regexp.MustCompile(`(?i)^(\s*agent\.os\s+-equals\s+)windows_nt(\s*)$`)
	providers     = regexp.MustCompile(`(?i)'(tfsgit|github|githubenterprise|bitbucket)'`)
	trailingBlank = regexp.MustCompile(`(?m)[ \t]+$`)
)

// platformTasks holds the platform task names, which never equal a source name.
var platformTasks = func() map[string]bool {
	names := map[string]bool{}
	for _, t := range tasks {
		names[t.name] = true
	}
	return names
}()

type converter struct {
	changed bool
	outputs map[string]string // lower-case old output variable name to new, for tasks in this file
}

// convert rewrites one source YAML file (every document in it). It returns the platform YAML and
// whether anything was rewritten or reported.
func convert(src []byte) ([]byte, bool, error) {
	if noDocument(src) {
		return src, false, nil // the decoder refuses a file of only comments
	}
	c := &converter{outputs: map[string]string{}}
	dec := yaml.NewDecoder(bytes.NewReader(src))
	var docs []*yaml.Node
	for {
		d := new(yaml.Node)
		err := dec.Decode(d)
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, false, err
		}
		docs = append(docs, d)
	}
	for _, d := range docs {
		c.walk(d, false)
	}
	var outRe *regexp.Regexp
	if len(c.outputs) > 0 {
		// shortcut: an output rename applies to every whole-word use of the old name in the file,
		// not only to references of that step, scope it to the step's name if a user variable ever
		// shares one (TD-214)
		// "_" may come before the name too, for the step-prefixed environment form (STEP_NAME).
		outRe = regexp.MustCompile(`(?i)(^|[^a-z0-9])(` + strings.Join(slices.Sorted(maps.Keys(c.outputs)), "|") + `)\b`)
	}
	for _, d := range docs {
		c.text(d, outRe)
	}
	var b bytes.Buffer
	enc := yaml.NewEncoder(&b)
	enc.SetIndent(2)
	for _, d := range docs {
		if err := enc.Encode(d); err != nil {
			return nil, false, err
		}
	}
	if err := enc.Close(); err != nil {
		return nil, false, err
	}
	return spaceTopLevel(b.Bytes()), c.changed, nil
}

func (c *converter) walk(n *yaml.Node, inSeq bool) {
	switch n.Kind {
	case yaml.DocumentNode, yaml.SequenceNode:
		for _, ch := range n.Content {
			c.walk(ch, n.Kind == yaml.SequenceNode)
		}
	case yaml.MappingNode:
		c.mapping(n, inSeq)
		for i := 1; i < len(n.Content); i += 2 {
			c.walk(n.Content[i], false)
		}
	}
}

func (c *converter) mapping(m *yaml.Node, inSeq bool) {
	for i := 0; i < len(m.Content); i += 2 {
		k, v := m.Content[i], m.Content[i+1]
		switch {
		case strings.Contains(k.Value, "${{"):
			c.condition(m, i, inSeq, k)
		case k.Value == "task" && v.Kind == yaml.ScalarNode:
			c.task(m, v)
		case k.Value == "condition" && v.Kind == yaml.ScalarNode:
			c.condition(m, i, inSeq, v)
		case k.Value == "pool" && v.Kind == yaml.MappingNode:
			c.pool(m, i, inSeq)
		case k.Value == "vmImage": // outside a pool, which pool() has rewritten already
			c.todo(target(m, i, inSeq), "vmImage is not supported (no hosted agents). Where this value reaches a pool, name a self-hosted pool instead.", "")
		case k.Value == "lfs" && has(m, "checkout"):
			c.todo(target(m, i, inSeq), "checkout.lfs is not supported. Run git-lfs from a script step.", "")
		case k.Value == "strategy" && has(v, "canary"):
			j, _ := get(v, "canary")
			c.todo(v.Content[j], "strategy.canary is not supported. Use rolling with a small maxParallel.", "")
		case k.Value == "environment" && v.Kind == yaml.MappingNode:
			if j, rt := get(v, "resourceType"); rt != nil && strings.EqualFold(rt.Value, "Kubernetes") {
				c.todo(v.Content[j], "Kubernetes environment resources are not supported. Use virtualMachine resources, or KubectlRun@1.", "")
			}
		case k.Value == "resources" && v.Kind == yaml.MappingNode:
			c.resources(v)
		}
	}
}

// task renames a task step and its inputs, and reports a task that will not compile.
func (c *converter) task(step, ref *yaml.Node) {
	m := taskRef.FindStringSubmatch(ref.Value)
	if m == nil {
		return // a template expression
	}
	t, ok := tasks[strings.ToLower(m[1])]
	if !ok && platformTasks[m[1]] {
		return // converted already
	}
	if !ok {
		c.todo(step, "task "+ref.Value+" is not in the task map. Replace it with a platform task or a script step.", "")
		return
	}
	name, was := t.name+"@1", ref.Value
	c.set(ref, name)
	if _, in := get(step, "inputs"); in != nil && in.Kind == yaml.MappingNode {
		c.inputs(in, t.renames)
	}
	for _, r := range t.renames {
		if r.kind == "output" {
			c.outputs[strings.ToLower(r.from)] = r.to
		}
	}
	if t.hint != "" && t.tier != "Dep" && t.tier != "Svc" {
		c.todo(step, was+" became "+name+"; check "+t.hint, "")
	}
	switch t.tier {
	case "Cloud":
		c.todo(step, name+" needs a cloud provider adapter (backlog); it will not compile yet.", "")
	case "Svc":
		c.todo(step, name+" needs "+t.hint+", a platform service that does not exist yet; it will not compile yet.", "")
	case "Gated":
		c.todo(step, name+" logged in to another machine and was removed; run the steps in a deployment job on an agent installed on that machine.", "")
	case "Dep":
		if t.hint != "" {
			c.todo(step, name+" is deprecated at the source and not planned; use "+t.hint+" instead.", "")
		} else {
			c.todo(step, name+" is deprecated at the source; not planned.", "")
		}
	}
}

// inputs applies the input, alias and value renames of one task. Input names match without case,
// as at the source.
func (c *converter) inputs(in *yaml.Node, renames []rename) {
	for i := 0; i < len(in.Content); i += 2 {
		k, v := in.Content[i], in.Content[i+1]
		name := k.Value
		for _, r := range renames {
			switch {
			case r.kind == "key" && strings.EqualFold(name, r.from):
				if hasOther(in, i, r.to) { // an alias "merged into" an input the step also sets
					c.todo(k, "input "+name+" also becomes "+r.to+", which this step sets already. Keep one of them.", "")
				} else {
					c.set(k, r.to)
				}
			case r.kind == "value" && strings.EqualFold(name, r.input) && strings.EqualFold(v.Value, r.from):
				c.set(v, r.to)
			}
		}
	}
}

// condition rewrites the Agent.OS and Build.Repository.Provider values compared in n, a
// condition or a template expression at key i of m.
func (c *converter) condition(m *yaml.Node, i int, inSeq bool, n *yaml.Node) {
	s, lower, bitbucket := n.Value, strings.ToLower(n.Value), false
	if strings.Contains(lower, "agent.os") {
		s = osValue.ReplaceAllString(s, "'Windows'")
	}
	if strings.Contains(lower, "build.repository.provider") {
		s = providers.ReplaceAllStringFunc(s, func(p string) string {
			switch strings.ToLower(p) {
			case "'tfsgit'":
				return "'git'"
			case "'github'", "'githubenterprise'":
				return "'github'"
			}
			bitbucket = true
			return p
		})
	}
	c.set(n, s)
	if bitbucket {
		c.todo(target(m, i, inSeq), "Build.Repository.Provider has no Bitbucket value. Compare against the kind of the connection you use.", "")
	}
}

// pool rewrites the Agent.OS demands of the pool at key i of m and replaces vmImage.
func (c *converter) pool(m *yaml.Node, i int, inSeq bool) {
	p := m.Content[i+1]
	if _, d := get(p, "demands"); d != nil {
		for _, n := range append([]*yaml.Node{d}, d.Content...) { // one demand or a list
			if n.Kind == yaml.ScalarNode {
				c.set(n, osDemand.ReplaceAllString(n.Value, "${1}Windows${2}"))
			}
		}
	}
	j, vm := get(p, "vmImage")
	if vm == nil {
		return
	}
	orig := "vmImage: " + vm.Value
	if has(p, "name") {
		p.Content = slices.Delete(p.Content, j, j+2)
	} else {
		c.set(p.Content[j], "name")
		c.set(vm, "TODO-pool")
	}
	c.todo(target(m, i, inSeq), "pool.vmImage is not supported (no hosted agents). Name a self-hosted pool.", orig)
}

func (c *converter) resources(r *yaml.Node) {
	for i := 0; i < len(r.Content); i += 2 {
		k, v := r.Content[i], r.Content[i+1]
		switch k.Value {
		case "builds", "packages", "webhooks":
			c.todo(k, "resources."+k.Value+" is not supported. Use resources.pipelines, or a script.", "")
		case "repositories":
			for _, repo := range v.Content {
				if repo.Kind == yaml.MappingNode {
					c.repository(repo)
				}
			}
		}
	}
}

func (c *converter) repository(r *yaml.Node) {
	i, t := get(r, "type")
	if t == nil {
		return
	}
	switch strings.ToLower(t.Value) {
	case "git":
		if !has(r, "endpoint") {
			k := &yaml.Node{Kind: yaml.ScalarNode, Value: "endpoint"}
			r.Content = append(r.Content, k, &yaml.Node{Kind: yaml.ScalarNode, Value: "TODO-connection"})
			c.todo(k, "set the service connection that hosts this repository.", "")
		}
	case "github":
	case "githubenterprise":
		orig := "type: " + t.Value
		c.set(t, "github")
		c.todo(target(r, i, true), "repository type githubenterprise becomes github. Set endpoint to a github connection for the enterprise server.", orig)
	default:
		c.todo(target(r, i, true), "repository type "+t.Value+" has no connection kind; use generic-git.", "")
	}
}

// text rewrites logging commands, escapes, renamed variables and output variables in every scalar.
func (c *converter) text(n *yaml.Node, outRe *regexp.Regexp) {
	if n.Kind == yaml.ScalarNode {
		if n.Style&(yaml.LiteralStyle|yaml.FoldedStyle) != 0 && trailingBlank.MatchString(n.Value) {
			// A block line that ends in blanks makes the encoder fall back to a quoted string, so
			// the blanks go; not counted as a change.
			n.Value = trailingBlank.ReplaceAllString(n.Value, "")
		}
		s := vsoRe.ReplaceAllString(n.Value, "##mz[")
		s = strings.ReplaceAll(s, "%AZP25", "%25")
		s = varRe.ReplaceAllStringFunc(s, func(v string) string {
			return "System." + vars[strings.ToLower(v[len("System."):])]
		})
		s = envRe.ReplaceAllStringFunc(s, func(v string) string {
			m := envRe.FindStringSubmatch(v)
			return m[1] + "SYSTEM_" + strings.ToUpper(vars[strings.ToLower(m[2][len("SYSTEM_"):])])
		})
		if outRe != nil {
			s = outRe.ReplaceAllStringFunc(s, func(v string) string {
				m := outRe.FindStringSubmatch(v)
				to := c.outputs[strings.ToLower(m[2])]
				if m[2] == strings.ToUpper(m[2]) {
					to = strings.ToUpper(to) // the environment-variable form
				}
				return m[1] + to
			})
		}
		c.set(n, s)
	}
	for _, ch := range n.Content {
		c.text(ch, outRe)
	}
}

func (c *converter) set(n *yaml.Node, v string) {
	if n.Value != v {
		n.Value = v
		c.changed = true
	}
}

// todo adds a TODO head comment to n, after any comment already there. A TODO that n carries
// already, from an earlier run, is not added again.
func (c *converter) todo(n *yaml.Node, reason, orig string) {
	s := "# TODO(minzo-migrate): " + reason
	if slices.Contains(strings.Split(n.HeadComment, "\n"), s) {
		return
	}
	if orig != "" {
		s += "\n#   Original: " + orig
	}
	if n.HeadComment != "" {
		s = n.HeadComment + "\n" + s
	}
	n.HeadComment = s
	c.changed = true
}

// target is the node that a TODO about key i of m goes on: the key, or the whole item when the
// key opens a sequence item, so that the comment sits above the "- " line.
func target(m *yaml.Node, i int, inSeq bool) *yaml.Node {
	if i == 0 && inSeq {
		return m
	}
	return m.Content[i]
}

// get returns the index and value of key in mapping m, or -1 and nil.
func get(m *yaml.Node, key string) (int, *yaml.Node) {
	if m.Kind == yaml.MappingNode {
		for i := 0; i < len(m.Content); i += 2 {
			if m.Content[i].Value == key {
				return i, m.Content[i+1]
			}
		}
	}
	return -1, nil
}

func has(m *yaml.Node, key string) bool {
	_, v := get(m, key)
	return v != nil
}

// hasOther reports whether mapping m has a key other than key i that equals name without case.
func hasOther(m *yaml.Node, i int, name string) bool {
	for j := 0; j < len(m.Content); j += 2 {
		if j != i && strings.EqualFold(m.Content[j].Value, name) {
			return true
		}
	}
	return false
}

// noDocument reports whether src holds only blank lines and comments.
func noDocument(src []byte) bool {
	for _, l := range strings.Split(string(src), "\n") {
		if l = strings.TrimSpace(l); l != "" && !strings.HasPrefix(l, "#") {
			return false
		}
	}
	return true
}

// spaceTopLevel puts a blank line before every top-level key after the first, above its
// comments, because the encoder drops the blank lines of the source.
func spaceTopLevel(b []byte) []byte {
	var out []string
	for _, l := range strings.Split(string(b), "\n") {
		if l != "" && !strings.ContainsAny(l[:1], " #-") && l != "..." {
			j := len(out)
			for j > 0 && strings.HasPrefix(out[j-1], "#") {
				j--
			}
			if j > 0 && out[j-1] != "" && out[j-1] != "---" {
				out = slices.Insert(out, j, "")
			}
		}
		out = append(out, l)
	}
	return []byte(strings.Join(out, "\n"))
}
