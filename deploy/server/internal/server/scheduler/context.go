// SPDX-License-Identifier: Apache-2.0

package scheduler

import (
	"fmt"
	"maps"
	"slices"
	"strings"

	"minzo.dev/minzo/internal/pipeline/expr"
	"minzo.dev/minzo/internal/pipeline/plan"
	"minzo.dev/minzo/internal/protocol"
	"minzo.dev/minzo/internal/server/store"
)

// dependency is one direct dependency a condition sees: a stage, or a job with every instance
// rolled up, with its output variables by key (R22).
type dependency struct {
	name    string
	result  string
	outputs map[string]string
}

// stageDependency is a stage that a job's stage depends on, with its jobs (stageDependencies).
type stageDependency struct {
	name string
	jobs []dependency
}

// condition is what one stage or job condition, or a job's $[ ] value, sees (KTD5): its direct
// dependencies in dependsOn order, for a job the jobs of the stages its stage depends on, the
// variables, and whether the run has a cancel request. It answers the status functions.
type condition struct {
	deps      []dependency
	stageDeps []stageDependency // nil for a stage condition
	vars      *expr.Object
	canceled  bool
	counter   expr.CounterProvider // nil: counter() is not available, as in a condition
	redeploy  bool                 // a status function may name a stage or job the rewrite removed (R27)
	built     int                  // text the evaluations so far read, built and returned
}

// stageCondition is what the condition of plan stage ps sees.
func (s *snapshot) stageCondition(ps *plan.Stage) *condition {
	c := &condition{canceled: s.canceled(), vars: s.conditionVars(s.plan.Variables, ps.Variables),
		redeploy: s.run.Reason == "Redeploy"}
	for _, name := range ps.DependsOn {
		c.deps = append(c.deps, dependency{name: name, result: s.stageResult(name), outputs: s.stageOutputs(name)})
	}
	return c
}

// jobCondition is what the condition of plan job pj, in stage row st, sees. Its stageDependencies
// are the stages that st depends on (R4).
func (s *snapshot) jobCondition(st *store.RunStage, pj *plan.Job) *condition {
	ps := s.planStage(st.Name)
	c := &condition{canceled: s.canceled(), vars: s.conditionVars(s.plan.Variables, ps.Variables, pj.Variables),
		stageDeps: []stageDependency{}, redeploy: s.run.Reason == "Redeploy"}
	for _, name := range pj.DependsOn {
		c.deps = append(c.deps, s.jobDependency(st.ID, planJob(ps, name)))
	}
	for _, name := range ps.DependsOn {
		row, dep := s.stageByName(name), stageDependency{name: name}
		if row == nil {
			continue
		}
		for _, j := range s.planStage(name).Jobs {
			dep.jobs = append(dep.jobs, s.jobDependency(row.ID, j))
		}
		c.stageDeps = append(c.stageDeps, dep)
	}
	return c
}

// jobDependency is plan job pj of stage row stage as a dependency.
func (s *snapshot) jobDependency(stage int64, pj *plan.Job) dependency {
	return dependency{name: pj.Name, result: s.jobResult(stage, pj.Name), outputs: s.jobOutputs(stage, pj)}
}

// stageOutputs returns the outputs of the jobs of stage name, each key under its job's name:
// <job>.<key> (KTD5).
func (s *snapshot) stageOutputs(name string) map[string]string {
	out := map[string]string{}
	if row := s.stageByName(name); row != nil {
		for _, j := range s.planStage(name).Jobs {
			for k, v := range s.jobOutputs(row.ID, j) {
				out[j.Name+"."+k] = v
			}
		}
	}
	return out
}

// jobOutputs returns the outputs every dispatch of plan job pj in stage row stage reported, by the
// keys of docs/expressions.md (R22): <step>.<var> for a job, <instance>.<step>.<var> for a matrix
// leg or parallel slot, <job>.<step>.<var> for a deployment without resources, and
// <hook>_<target>.<step>.<var> for a VM or pool target, a pool target named after its agent.
func (s *snapshot) jobOutputs(stage int64, pj *plan.Job) map[string]string {
	out := map[string]string{}
	for _, j := range s.instancesOf(stage, pj.Name) {
		ran := j.ID
		if j.CarriedFromJobID != nil { // a rerun carried it over: its dispatches belong to the row that ran it
			ran = *j.CarriedFromJobID
		}
		for _, d := range s.dispatchesOf(ran) {
			for k, v := range d.Outputs {
				switch {
				case pj.Kind == plan.KindDeployment && d.TargetName != "":
					out[hookOf(pj, k, d.Hook)+"_"+d.TargetName+"."+k] = v
				case pj.Kind == plan.KindDeployment:
					out[pj.Name+"."+k] = v
				case j.Instance != "":
					out[j.Instance+"."+k] = v
				default:
					out[k] = v
				}
			}
		}
	}
	return out
}

// hookOf names the hook of deployment pj whose step set output key <step>.<var>. Step names are
// unique across a deployment's hooks (R45); a step the Plan does not know gives the dispatch's
// hook.
func hookOf(pj *plan.Job, key, hook string) string {
	step, _, _ := strings.Cut(key, ".")
	if pj.Deployment == nil {
		return hook
	}
	for name, h := range pj.Deployment.Hooks {
		if slices.ContainsFunc(h.Steps, func(s *plan.Step) bool { return s.Name == step }) {
			return name
		}
	}
	return hook
}

// eval evaluates condition text; true runs the work.
func (c *condition) eval(text string) (bool, error) {
	v, err := c.value(text)
	return expr.Truthy(v), err
}

// value evaluates runtime expression text. Every evaluation of one condition, such as all the $[ ]
// values of one job instance, shares one text budget, and a string result spends it too, so many
// values cannot each build or copy up to the limit.
func (c *condition) value(text string) (expr.Value, error) {
	n, err := expr.Parse(text)
	if err != nil {
		return expr.Value{}, err
	}
	env := &expr.Env{Mode: expr.Runtime, Names: c.names, Status: c, Counter: c.counter, MaxText: max(1, expr.DefaultMaxText-c.built)}
	v, err := expr.Eval(n, env)
	spent := env.Built
	if s, ok := expr.ToString(v); ok && err == nil {
		spent = max(spent, len(s)) // a function's result is in Built; a plain reference builds nothing but is kept
	}
	c.built += spent
	switch {
	case err != nil:
		return expr.Value{}, err
	case c.built > expr.DefaultMaxText:
		return expr.Value{}, fmt.Errorf("the expression results pass the expanded text limit of %d MB", expr.DefaultMaxText>>20)
	}
	return v, nil
}

// conditionError is the issue text of a condition that could not be evaluated.
func conditionError(text string, err error) string {
	return fmt.Sprintf("condition %q cannot be evaluated: %v", text, err)
}

// names gives variables, dependencies.<name>.result and .outputs, and in a job
// stageDependencies.<stage>.<job>.result and .outputs.
func (c *condition) names(name string) (expr.Value, bool) {
	switch expr.Fold(name) {
	case "VARIABLES":
		return expr.ObjectOf(c.vars), c.vars != nil
	case "DEPENDENCIES":
		return dependencies(c.deps), true
	case "STAGEDEPENDENCIES":
		if c.stageDeps == nil {
			return expr.Value{}, false
		}
		o := expr.NewObject()
		for _, sd := range c.stageDeps {
			o.Set(sd.name, dependencies(sd.jobs))
		}
		return expr.ObjectOf(o), true
	}
	return expr.Value{}, false
}

// dependencies is deps as an object: each by name, with its result and outputs.
func dependencies(deps []dependency) expr.Value {
	o := expr.NewObject()
	for _, d := range deps {
		outputs := expr.NewObject()
		for _, k := range slices.Sorted(maps.Keys(d.outputs)) {
			outputs.Set(k, expr.String(d.outputs[k]))
		}
		dep := expr.NewObject()
		dep.Set("result", expr.String(d.result))
		dep.Set("outputs", expr.ObjectOf(outputs))
		o.Set(d.name, expr.ObjectOf(dep))
	}
	return expr.ObjectOf(o)
}

// Status answers the status functions of docs/expressions.md over the direct dependencies, or
// over the named ones, which must be direct dependencies. In a redeploy run a name that is not
// one is a dependency with result ”, so succeeded('Build') of a removed Build is false (R27).
func (c *condition) Status(function string, names []string) (bool, error) {
	deps := c.deps
	if len(names) > 0 {
		deps = nil
		for _, n := range names {
			i := slices.IndexFunc(c.deps, func(d dependency) bool { return expr.Fold(d.name) == expr.Fold(n) })
			switch {
			case i < 0 && c.redeploy:
				deps = append(deps, dependency{name: n})
				continue
			case i < 0:
				return false, fmt.Errorf("'%s' is not a direct dependency", n)
			}
			deps = append(deps, c.deps[i])
		}
	}
	switch function {
	case "always":
		return true, nil
	case "canceled":
		return c.canceled, nil
	case "succeededOrFailed":
		return !c.canceled, nil
	case "failed":
		return slices.ContainsFunc(deps, func(d dependency) bool { return d.result == protocol.Failed }), nil
	}
	// succeeded: a Skipped dependency is not a success.
	return !c.canceled && !slices.ContainsFunc(deps, func(d dependency) bool { return !protocol.Passed(d.result) }), nil
}
