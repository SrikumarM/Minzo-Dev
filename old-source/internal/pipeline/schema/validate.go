// SPDX-License-Identifier: Apache-2.0

package schema

import (
	"strings"

	"github.com/batikair/pipelines/internal/pipeline/diag"
	"github.com/batikair/pipelines/internal/pipeline/expr"
	"github.com/batikair/pipelines/internal/pipeline/plan"
	"github.com/batikair/pipelines/internal/pipeline/ytree"
)

// where remembers the positions of a stage's or job's name and dependsOn entries, which the
// Plan does not carry.
type where struct {
	name diag.Pos
	deps []diag.Pos
}

func (b *builder) record(key any, name *ytree.Node, deps *ytree.Node, fallback diag.Pos) {
	w := where{name: fallback}
	if name != nil {
		w.name = name.Pos
	}
	if deps != nil {
		if deps.Kind == ytree.List {
			for _, it := range deps.Items {
				w.deps = append(w.deps, it.Pos)
			}
		} else {
			w.deps = []diag.Pos{deps.Pos}
		}
	}
	if b.at == nil {
		b.at = map[any]where{}
	}
	b.at[key] = w
}

// depPos is the position of dependsOn entry i, or of the name when the entry is implicit.
func (w where) depPos(i int) diag.Pos {
	if i < len(w.deps) {
		return w.deps[i]
	}
	return w.name
}

// validateStages checks names and dependencies across the pipeline, and rewrites every
// dependsOn entry in the case of the name it refers to.
func (b *builder) validateStages(stages []*plan.Stage) {
	names := make([]string, len(stages))
	keys := make([]any, len(stages))
	deps := make([][]string, len(stages))
	for i, st := range stages {
		names[i], keys[i], deps[i] = st.Name, st, st.DependsOn
	}
	b.graph("stage", names, keys, deps)
	for _, st := range stages {
		jn := make([]string, len(st.Jobs))
		jk := make([]any, len(st.Jobs))
		jd := make([][]string, len(st.Jobs))
		for i, j := range st.Jobs {
			jn[i], jk[i], jd[i] = j.Name, j, j.DependsOn
			b.uniqueSteps(j)
		}
		b.graph("job", jn, jk, jd)
	}
}

// graph checks that names are unique and that dependencies exist and have no cycle. Names
// compare case-insensitively; each dependency is rewritten in the case of its target.
func (b *builder) graph(kind string, names []string, keys []any, deps [][]string) {
	index := map[string]int{}
	for i, n := range names {
		if first, dup := index[expr.Fold(n)]; dup {
			b.errorf(b.at[keys[i]].name, "%s '%s' is declared twice; the first is '%s'", kind, n, names[first])
			continue
		}
		index[expr.Fold(n)] = i
	}
	edges := make([][]int, len(names))
	for i, list := range deps {
		for d, target := range list {
			j, ok := index[expr.Fold(target)]
			switch {
			case !ok:
				b.errorf(b.at[keys[i]].depPos(d), "%s '%s' depends on '%s', which does not exist%s", kind, names[i], target, didYouMean(target, names))
			case j == i:
				b.errorf(b.at[keys[i]].depPos(d), "%s '%s' depends on itself", kind, names[i])
			default:
				list[d] = names[j]
				edges[i] = append(edges[i], j)
			}
		}
	}
	// Depth-first search for a cycle; report it once, at the first member in file order.
	state := make([]int, len(names)) // 0 new, 1 on the path, 2 done
	var path []int
	var visit func(i int) []int
	visit = func(i int) []int {
		state[i] = 1
		path = append(path, i)
		for _, j := range edges[i] {
			if state[j] == 1 {
				for k, p := range path {
					if p == j {
						return append(append([]int{}, path[k:]...), j)
					}
				}
			}
			if state[j] == 0 {
				if c := visit(j); c != nil {
					return c
				}
			}
		}
		path = path[:len(path)-1]
		state[i] = 2
		return nil
	}
	for i := range names {
		if state[i] != 0 {
			continue
		}
		if c := visit(i); c != nil {
			parts := make([]string, len(c))
			for k, n := range c {
				parts[k] = names[n]
			}
			b.errorf(b.at[keys[c[0]]].name, "%ss depend on each other in a cycle: %s", kind, strings.Join(parts, " -> "))
			return
		}
	}
}

// uniqueSteps checks that step names are unique in a job, and across all hooks of a deployment
// together (R45), so outputs['name.var'] names one step. The second of two is the error.
func (b *builder) uniqueSteps(j *plan.Job) {
	seen := map[string]bool{}
	check := func(steps []*plan.Step) {
		for _, s := range steps {
			if s.Name == "" {
				continue
			}
			if seen[expr.Fold(s.Name)] {
				b.errorf(b.at[s].name, "%s '%s' has two steps named '%s'", j.Kind, j.Name, s.Name)
			}
			seen[expr.Fold(s.Name)] = true
		}
	}
	check(j.Steps)
	if j.Deployment != nil {
		for _, h := range []string{"preDeploy", "deploy", "routeTraffic", "postRouteTraffic", "onFailure", "onSuccess"} {
			if hook := j.Deployment.Hooks[h]; hook != nil {
				check(hook.Steps)
			}
		}
	}
}
