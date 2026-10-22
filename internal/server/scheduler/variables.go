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

	"github.com/batikair/pipelines/internal/pipeline/expr"
	"github.com/batikair/pipelines/internal/pipeline/plan"
	"github.com/batikair/pipelines/internal/server/runs"
	"github.com/batikair/pipelines/internal/server/store"
	"github.com/jackc/pgx/v5"
)

// variables returns the variables of instance in (KTD6, R7, R8, R9): the run's predefined values,
// the instance's own and extra on top (a deployment passes Environment.* and Strategy.Name), over
// the pipeline-settings, queue-time, root, stage, job and leg variables. Its $[ ] values are
// evaluated in declared order with the instance's contexts and counter(). A value that cannot be
// evaluated fails in with an issue; ok is false then.
func (rc *runCtx) variables(ctx context.Context, in *instance, extra map[string]string) (vars map[string]string, ok bool, err error) {
	pre := maps.Clone(rc.vars.pre)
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
	o, err := mergeVariables(pre, []map[string]string{rc.vars.settings, queueTime(rc.run)}, scopes, c.text)
	switch {
	case n.err != nil:
		return nil, false, n.err
	case err != nil:
		return nil, false, rc.fail(ctx, in, err.Error())
	}
	vars = make(map[string]string, o.Len())
	for i, k := range o.Keys() {
		vars[k], _ = expr.ToString(o.Values()[i])
	}
	return vars, true, nil
}

// runVars are the variables every condition and instance of a run starts from: the predefined
// values (predefinedOf) and the pipeline-settings variables. A reconcile reads them once.
type runVars struct {
	pre, settings map[string]string
}

// runVarsOf reads the pipeline and connection rows of run for its runVars.
func runVarsOf(ctx context.Context, tx pgx.Tx, run store.Run, publicURL string) (runVars, error) {
	pl, err := store.PipelineByID(ctx, tx, run.PipelineID)
	if err != nil {
		return runVars{}, err
	}
	conn, err := store.ConnectionByID(ctx, tx, pl.ConnectionID)
	if err != nil {
		return runVars{}, err
	}
	return runVars{pre: predefinedOf(run, pl, conn, publicURL), settings: pl.Variables}, nil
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
	o, _ := mergeVariables(s.vars.pre, []map[string]string{s.vars.settings, queueTime(s.run)}, scopes, nil)
	return o
}

// mergeVariables merges user variables over the predefined values pre (KTD6, R8): the plain maps
// first (pipeline settings, then queue-time), then scopes (root, stage, job, leg), each above the
// one before. A user name equal to a predefined one in any letter case is dropped, so a request
// cannot change Build.BuildId. Group entries wait for variable groups (M11). eval evaluates a
// $[ ] value with the variables merged so far; a nil eval leaves such values out.
func mergeVariables(pre map[string]string, plain []map[string]string, scopes [][]plan.Variable,
	eval func(src string, vars *expr.Object) (string, error)) (*expr.Object, error) {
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
	for _, m := range plain {
		for _, k := range slices.Sorted(maps.Keys(m)) {
			set(k, m[k])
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
	v, err := store.Counter(c.ctx, c.tx, c.pipeline, c.run, prefix, int64(seed))
	if err != nil {
		c.err = err
	}
	return float64(v), err
}
