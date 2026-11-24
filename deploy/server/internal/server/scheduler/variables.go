// SPDX-License-Identifier: Apache-2.0

package scheduler

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"

	"github.com/jackc/pgx/v5"
	"minzo.dev/minzo/internal/pipeline/expr"
	"minzo.dev/minzo/internal/pipeline/plan"
	"minzo.dev/minzo/internal/server/runs"
	"minzo.dev/minzo/internal/server/store"
)

// variables returns the variables of instance in (KTD6, R7, R8, R9): the run's predefined values,
// the instance's own and extra on top (a deployment passes Environment.* and Strategy.Name), over
// the pipeline-settings, queue-time, root, stage, job and leg variables. Its $[ ] values are
// evaluated in declared order with the instance's contexts and counter(). A value that cannot be
// evaluated fails in with an issue; ok is false then.
func (rc *runCtx) variables(ctx context.Context, in *instance, extra map[string]string) (vars map[string]string, ok bool, err error) {
	pre := maps.Clone(rc.vars.pre)
	// shortcut: System.JobAttempt and System.StageAttempt stay "1" after a rerun, set them from the stage row's attempt when a pipeline needs to tell attempts apart (TD-139)
	maps.Copy(pre, map[string]string{"System.JobId": strconv.FormatInt(in.ID, 10), "System.JobAttempt": "1",
		"System.JobName": in.Name, "System.StageName": in.stage.Name, "System.StageAttempt": "1"})
	if in.Instance != "" { // a matrix leg or a parallel slot
		pre["System.JobPositionInPhase"], pre["System.TotalJobsInPhase"] = strconv.Itoa(in.Position), strconv.Itoa(in.Total)
	}
	maps.Copy(pre, extra)

	c := rc.jobCondition(rc.stageByID(in.StageID), in.job)
	n := &counters{ctx: ctx, tx: rc.tx, pipeline: rc.run.PipelineID, run: rc.run.ID}
	c.counter = n
	scopes := [][]plan.Variable{rc.plan.Variables, in.stage.Variables, in.job.Variables, legVariables(in)}
	o, err := mergeVariables(pre, rc.vars.settings, queueTime(rc.run), scopes, rc.vars.groups, c.text)
	switch {
	case n.err != nil:
		return nil, false, n.err
	case err != nil:
		// An expression error may quote a secret marker, whose NUL a stored issue cannot hold.
		return nil, false, rc.fail(ctx, in, strings.ReplaceAll(err.Error(), "\x00", " "))
	}
	vars = make(map[string]string, o.Len())
	for i, k := range o.Keys() {
		vars[k], _ = expr.ToString(o.Values()[i])
		// A secret marker inside a longer value would reach the stored message (KTD6).
		if _, whole := secretRefOf(vars[k]); !whole && strings.Contains(vars[k], "\x00") {
			return nil, false, rc.fail(ctx, in, fmt.Sprintf("variable '%s': map a secret variable as a whole value", k))
		}
	}
	return vars, true, nil
}

// groupMarker and outputMarker stand for a secret value from merge to dispatch (KTD5): a variable
// of a group, and a dependency's secret output. NUL never comes from a pipeline or an agent, and
// the closing NUL makes text added after a marker break it.
func groupMarker(group, name string) string {
	return "\x00secret\x00group\x00" + group + "\x00" + name + "\x00"
}

func outputMarker(r store.SecretRef) string {
	return "\x00secret\x00out\x00" + strconv.FormatInt(r.Dispatch, 10) + "\x00" + r.Step + "\x00" + r.Name + "\x00"
}

// secretRefOf returns the source that v names when v is a whole secret marker.
func secretRefOf(v string) (store.SecretRef, bool) {
	p := strings.Split(v, "\x00")
	switch {
	case len(p) == 6 && p[0] == "" && p[1] == "secret" && p[2] == "group" && p[5] == "":
		return store.SecretRef{Group: p[3], Name: p[4]}, true
	case len(p) == 7 && p[0] == "" && p[1] == "secret" && p[2] == "out" && p[6] == "":
		id, err := strconv.ParseInt(p[3], 10, 64)
		return store.SecretRef{Dispatch: id, Step: p[4], Name: p[5]}, err == nil
	}
	return store.SecretRef{}, false
}

// runVars are the variables every condition and instance of a run starts from: the predefined
// values (predefinedOf), the pipeline-settings variables and the variables of the groups the Plan
// names, by lower-case name. A reconcile reads them once.
type runVars struct {
	pre, settings map[string]string
	groups        map[string]map[string]store.GroupVariable
}

// runVarsOf reads the pipeline and connection rows of run, and the names and plain values of the
// groups p names, never their secrets (KTD4), for its runVars. p is nil for a run without a Plan.
// shortcut: pipeline-settings variables cannot be secret, reuse the variables plus sealed secrets
// split of variable groups and their marker path when pipeline settings need secrets (TD-66).
func runVarsOf(ctx context.Context, tx pgx.Tx, run store.Run, p *plan.Plan, publicURL string) (runVars, error) {
	pl, err := store.PipelineByID(ctx, tx, run.PipelineID)
	if err != nil {
		return runVars{}, err
	}
	conn, err := store.ConnectionByID(ctx, tx, pl.ConnectionID)
	if err != nil {
		return runVars{}, err
	}
	var names []string
	if p != nil {
		names = p.Groups()
	}
	groups, err := store.GroupVariables(ctx, tx, run.Project, names)
	return runVars{pre: predefinedOf(run, pl, conn, publicURL), settings: pl.Variables, groups: groups}, err
}

// predefinedOf returns the predefined variables that every instance of run shares: the
// compile-time ones its creation compiled with, rebuilt by runs from pl and conn, and the run's
// Build.BuildId, Build.BuildNumber and System.PlanId (R9).
func predefinedOf(run store.Run, pl store.Pipeline, conn store.Connection, publicURL string) map[string]string {
	v := runs.Predefined(run, pl, conn, publicURL)
	id := strconv.FormatInt(run.ID, 10)
	v["Build.BuildId"], v["Build.BuildNumber"], v["System.PlanId"] = id, run.BuildNumber, id
	return v
}

// conditionVars are the variables a condition sees: the run's base variables and those of scopes,
// without the $[ ] values, which exist once their job starts (R7).
func (s *snapshot) conditionVars(scopes ...[]plan.Variable) *expr.Object {
	o, _ := mergeVariables(s.vars.pre, s.vars.settings, queueTime(s.run), scopes, s.vars.groups, nil)
	return o
}

// mergeVariables merges user variables over the predefined values pre (KTD6, R8): the plain maps
// first (pipeline settings, then queue-time), then scopes (root, stage, job, leg), each above the
// one before. A user name equal to a predefined one in any letter case is dropped, so a request
// cannot change Build.BuildId. A group entry sets the variables of its group in groups at its
// position, each secret as its marker (R10, KTD5); a missing group is an error. eval evaluates a
// $[ ] value with the variables merged so far; a nil eval leaves such values out and skips a
// missing group.
func mergeVariables(pre, settings, queued map[string]string, scopes [][]plan.Variable,
	groups map[string]map[string]store.GroupVariable, eval func(src string, vars *expr.Object) (string, error)) (*expr.Object, error) {
	vars := expr.NewObject()
	for _, k := range slices.Sorted(maps.Keys(pre)) {
		vars.Set(k, expr.String(pre[k]))
	}
	set := func(name, value string) {
		for k := range pre {
			if strings.EqualFold(k, name) {
				return
			}
		}
		vars.Set(name, expr.String(value))
	}
	// A queue-time variable may override a value the pipeline declares, but it may never introduce a
	// new name. Without this, anyone with runs.queue - a Release Manager who holds no pipelines.edit,
	// an Own-scope queuer, a variable-group editor - could add a name the pipeline never declared,
	// such as PIP_INDEX_URL, GOFLAGS or MAVEN_OPTS, which the agent maps onto the step environment
	// and which makes an interpreter or build tool run their code in a job they cannot edit. The
	// declared names are the pipeline's settings, its scope variables, and the members of any group
	// it references; the predefined names are already dropped by set() below.
	declared := map[string]bool{}
	for k := range settings {
		declared[strings.ToLower(k)] = true
	}
	for _, scope := range scopes {
		for _, v := range scope {
			if v.Group != "" {
				for name := range groups[strings.ToLower(v.Group)] {
					declared[strings.ToLower(name)] = true
				}
			} else {
				declared[strings.ToLower(v.Name)] = true
			}
		}
	}
	for _, k := range slices.Sorted(maps.Keys(settings)) {
		set(k, settings[k])
	}
	for _, k := range slices.Sorted(maps.Keys(queued)) {
		if declared[strings.ToLower(k)] {
			set(k, queued[k])
		}
	}
	for _, scope := range scopes {
		for _, v := range scope {
			value := ""
			if v.Value != nil {
				value = *v.Value
			}
			switch {
			case v.Group != "":
				g, ok := groups[strings.ToLower(v.Group)]
				if !ok && eval != nil {
					return nil, fmt.Errorf("variable group '%s' does not exist in the project", v.Group)
				}
				for _, name := range slices.Sorted(maps.Keys(g)) {
					value := groupMarker(v.Group, name)
					if gv := g[name]; !gv.IsSecret {
						value = ""
						if gv.Value != nil {
							value = *gv.Value
						}
					}
					set(name, value)
				}
				continue
			case v.Runtime && eval == nil:
				continue
			case v.Runtime:
				t := strings.TrimSpace(value)
				s, err := eval(t[len("$["):len(t)-len("]")], vars)
				if err != nil {
					return nil, fmt.Errorf("variable '%s' cannot be evaluated: %w", v.Name, err)
				}
				value = s
			}
			set(v.Name, value)
		}
	}
	return vars, nil
}

// text evaluates src, the inside of a $[ ] value, as text, with vars as the variables so far.
func (c *condition) text(src string, vars *expr.Object) (string, error) {
	c.vars = vars
	v, err := c.value(src)
	if err != nil {
		return "", err
	}
	s, ok := expr.ToString(v)
	if !ok {
		return "", errors.New("the value is an array or an object, not text")
	}
	return s, nil
}

// legVariables returns the variables of in's matrix leg, if it is one.
func legVariables(in *instance) []plan.Variable {
	if st := in.job.Strategy; st != nil {
		for _, leg := range st.Matrix {
			if leg.Name == in.Instance {
				return leg.Variables
			}
		}
	}
	return nil
}

// queueTime returns the queue-time variables stored with run.
func queueTime(run store.Run) map[string]string {
	var m map[string]string
	_ = json.Unmarshal(run.Variables, &m) // runs stores a JSON object of strings
	return m
}

// counters answers counter() for one run of one pipeline in the reconcile transaction (R7): every
// instance of the run reads the same value for a prefix.
type counters struct {
	ctx           context.Context
	tx            pgx.Tx
	pipeline, run int64
	err           error // a database error, which fails the reconcile rather than the instance
}

func (c *counters) Counter(prefix string, seed float64) (float64, error) {
	if strings.Contains(prefix, "\x00") { // a secret marker, which fails this job, not the run
		return 0, errors.New("counter: the prefix must not be a secret variable")
	}
	v, err := store.Counter(c.ctx, c.tx, c.pipeline, c.run, prefix, int64(seed))
	if err != nil {
		c.err = err
	}
	return float64(v), err
}
