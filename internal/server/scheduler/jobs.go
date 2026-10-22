// SPDX-License-Identifier: Apache-2.0

package scheduler

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/batikair/pipelines/internal/pipeline/expr"
	"github.com/batikair/pipelines/internal/pipeline/plan"
	"github.com/batikair/pipelines/internal/pipeline/schema"
	"github.com/batikair/pipelines/internal/server/gitprovider"
	"github.com/batikair/pipelines/internal/server/store"
)

// forkAgent fails a fork run's job whose pool has no agent the claim's fork rule allows (R36).
const forkAgent = "pool '%s' has no agent a run from a fork may use: its jobs run only on an agent that is a resource of no environment other than those its stage deploys to"

// startJob queues one dispatch, with its job message, for a plain job instance and marks it running
// until its timeout (KTD8). A matrix leg or parallel slot waits while maxParallel instances of its
// job run (KTD9). The variables, the pool, the fork rule and the step connections are checked
// first; a failure fails the instance with an issue.
func startJob(ctx context.Context, rc *runCtx, in *instance) error {
	if rc.throttled(in) {
		return nil
	}
	vars, ok, err := rc.variables(ctx, in, nil)
	if err != nil || !ok {
		return err
	}
	pool, ok, err := rc.pool(ctx, in, vars)
	if err != nil || !ok {
		return err
	}
	if ok, err := rc.checkConnections(ctx, in, in.job.Steps, vars); err != nil || !ok {
		return err
	}
	minutes := cmp.Or(in.job.TimeoutInMinutes, schema.MaxJobTimeout)
	if _, err := rc.dispatch(ctx, in, store.NewDispatch{PoolID: pool, Demands: in.job.Pool.Demands, TimeoutMinutes: minutes,
		CancelTimeoutMinutes: cmp.Or(in.job.CancelTimeoutInMinutes, schema.MaxCancelTimeout)}, vars, nil); err != nil {
		return err
	}
	return rc.markRunning(ctx, in, minutes)
}

// advanceJob completes a plain job instance with its dispatch's result once the dispatch is
// finished. A failure of a continueOnError job is SucceededWithIssues (R5).
func advanceJob(ctx context.Context, rc *runCtx, in *instance) error {
	ds := rc.dispatchesOf(in.ID)
	if len(ds) == 0 || ds[0].Status != "finished" {
		return nil
	}
	return rc.complete(ctx, in, in.soften(resultOf(ds[0])))
}

// throttled reports whether instance in must wait for its job's maxParallel (KTD9, R10): ready
// instances start in position order while fewer than maxParallel instances of the job run, 0
// meaning all. Instances before it that are still pending in this pass's snapshot count as
// running, since this pass starts them first.
func (rc *runCtx) throttled(in *instance) bool {
	st := in.job.Strategy
	if st == nil || st.MaxParallel <= 0 {
		return false
	}
	busy := 0
	for _, j := range rc.instancesOf(in.StageID, in.Name) {
		if j.Status == "running" || j.Status == "pending" && j.Position < in.Position {
			busy++
		}
	}
	return busy >= st.MaxParallel
}

// pool returns the pool of plain job instance in, its name expanded with vars (KTD9). An unknown
// pool fails in, and so does a fork run's pool with no agent the fork rule allows (R36); ok is
// false then.
func (rc *runCtx) pool(ctx context.Context, in *instance, vars map[string]string) (id int64, ok bool, err error) {
	p := in.job.Pool
	if p == nil {
		return 0, false, rc.fail(ctx, in, "the job has no pool")
	}
	name := expr.ExpandMacros(p.Name, lookup(vars))
	id, err = store.PoolIDByName(ctx, rc.tx, name)
	if errors.Is(err, store.ErrNotFound) {
		return 0, false, rc.fail(ctx, in, fmt.Sprintf("pool '%s' does not exist", name))
	}
	if err != nil || !rc.run.IsFork() {
		return id, err == nil, err
	}
	envs, err := rc.forkEnvironments(ctx, in)
	if err != nil {
		return 0, false, err
	}
	allowed, err := store.PoolHasForkAgent(ctx, rc.tx, id, envs)
	switch {
	case err != nil:
		return 0, false, err
	case !allowed:
		return 0, false, rc.fail(ctx, in, fmt.Sprintf(forkAgent, name))
	}
	return id, true, nil
}

// forkEnvironments returns, for a fork run, the ids of the environments that the deployments of
// in's stage use, never nil; nil for any other run. The claim bars a fork run's dispatch from an
// agent that is a resource of any other environment (KTD10).
func (rc *runCtx) forkEnvironments(ctx context.Context, in *instance) ([]int64, error) {
	if !rc.run.IsFork() {
		return nil, nil
	}
	es, err := store.ChecksOf(ctx, rc.tx, rc.run.Project, environmentNames(in.stage))
	ids := []int64{}
	for _, e := range es {
		ids = append(ids, e.ID)
	}
	return ids, err
}

// checkConnections re-checks the connections that the inputs of the enabled task steps of steps
// name, $(macros) expanded with vars (R28): a connection that is missing, a git connection that
// now polls or reports status, or one of another kind fails in with the rule text of run
// creation; ok is false then. Without a task catalogue there is nothing to check against.
func (rc *runCtx) checkConnections(ctx context.Context, in *instance, steps []*plan.Step, vars map[string]string) (ok bool, err error) {
	if rc.o.Tasks == nil {
		return true, nil
	}
	for _, s := range steps {
		if !s.Enabled || s.Kind != plan.StepTask {
			continue
		}
		t, err := rc.o.Tasks.Resolve(fmt.Sprintf("%s@%d", s.Task, s.Major))
		if err != nil {
			continue // the compile resolved it; the agent reports a task it cannot run
		}
		for _, def := range t.Inputs {
			kind, isConn := strings.CutPrefix(def.Type, "connection:")
			name := expr.ExpandMacros(s.Inputs[def.Name], lookup(vars))
			if !isConn || name == "" {
				continue
			}
			c, err := store.ConnectionByName(ctx, rc.tx, rc.run.Project, name)
			var msg string
			switch {
			case errors.Is(err, store.ErrNotFound):
				msg = fmt.Sprintf("connection '%s' does not exist in project '%s'", name, rc.run.Project)
			case err != nil:
				return false, err
			// The git rule first: such a connection's token must never reach a step, whatever the
			// input asks for.
			case gitprovider.IsGit(c.Kind) && (c.ReportStatus || c.TriggerMode == "poll" || c.TriggerMode == "both"):
				msg = fmt.Sprintf("connection '%s' polls its host or reports status, so a step cannot use it", name)
			case c.Kind != kind:
				msg = fmt.Sprintf("connection '%s' is a %s connection, not %s", name, c.Kind, kind)
			default:
				continue
			}
			return false, rc.fail(ctx, in, fmt.Sprintf("step '%s', input '%s': %s", s.DisplayName, def.Name, msg))
		}
	}
	return true, nil
}

// lookup finds a variable of vars in any letter case, for $(name) macros. A secret is a marker
// here, which it reports as not found, so a server-side macro leaves it as written (KTD6).
func lookup(vars map[string]string) func(string) (string, bool) {
	return func(name string) (string, bool) {
		v, ok := vars[name]
		for k, x := range vars {
			if ok {
				break
			}
			if expr.Fold(k) == expr.Fold(name) {
				v, ok = x, true
			}
		}
		return v, ok && !strings.Contains(v, "\x00")
	}
}
