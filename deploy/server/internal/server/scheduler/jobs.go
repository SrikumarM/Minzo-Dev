// SPDX-License-Identifier: Apache-2.0

package scheduler

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"minzo.dev/minzo/internal/pipeline/expr"
	"minzo.dev/minzo/internal/pipeline/plan"
	"minzo.dev/minzo/internal/pipeline/schema"
	"minzo.dev/minzo/internal/server/gitprovider"
	"minzo.dev/minzo/internal/server/store"
	"minzo.dev/minzo/internal/server/tasks"
)

// poolProject fails a job of a project that its pool does not serve (ADR 0075).
const poolProject = "project '%s' may not use pool '%s'. Use another pool, or let an administrator add the project in the settings of the pool"

// plainAgent fails a job whose pool has no agent the claim's plain job rule allows (ADR 0074).
const plainAgent = "pool '%s' has no agent for this job: all its agents belong to an environment that this stage does not deploy to. Use another pool, or let an administrator allow normal jobs in the settings of the pool"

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
	demands := rc.taskDemands(in.job.Pool.Demands, in.job.Steps)
	if in.job.Container != nil {
		// the steps run in the job container, whose image brings their tools: the host needs only docker
		demands = append(slices.Clone(in.job.Pool.Demands), "docker")
	}
	if _, err := rc.dispatch(ctx, in, store.NewDispatch{PoolID: pool, Demands: demands, TimeoutMinutes: minutes,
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
// pool fails in, and so does one that does not serve the run's project (ADR 0075), or with no agent
// that the claim's fork rule (R36) or plain job rule (ADR 0074) allows; ok is false then.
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
	if err != nil {
		return 0, false, err
	}
	if ok, err := rc.serves(ctx, in, id); err != nil || !ok {
		return 0, false, err
	}
	envs, err := rc.stageEnvironments(ctx, in)
	if err != nil {
		return 0, false, err
	}
	allowed, err := store.PoolHasAgentFor(ctx, rc.tx, id, envs, rc.run.IsFork())
	switch {
	case err != nil:
		return 0, false, err
	case !allowed && rc.run.IsFork():
		return 0, false, rc.fail(ctx, in, fmt.Sprintf(forkAgent, name))
	case !allowed:
		return 0, false, rc.fail(ctx, in, fmt.Sprintf(plainAgent, name))
	}
	return id, true, nil
}

// serves reports whether pool id serves the run's project, and fails in when it does not.
func (rc *runCtx) serves(ctx context.Context, in *instance, id int64) (bool, error) {
	name, ok, err := store.PoolServes(ctx, rc.tx, id, rc.run.Project)
	if err != nil || ok {
		return ok, err
	}
	return false, rc.fail(ctx, in, fmt.Sprintf(poolProject, rc.run.Project, name))
}

// stageEnvironments returns the ids of the environments that the deployments of in's stage use,
// never nil, since the claim reads NULL as no rule. It bars a dispatch without a target, and any of
// a fork run, from an agent that is a resource of another environment (KTD10, ADR 0074).
func (rc *runCtx) stageEnvironments(ctx context.Context, in *instance) ([]int64, error) {
	es, err := store.ChecksOf(ctx, rc.tx, rc.run.Project, environmentNames(in.stage))
	ids := []int64{}
	for _, e := range es {
		ids = append(ids, e.ID)
	}
	return ids, err
}

// checkConnections re-checks the connections that the inputs of the enabled task steps of steps
// name, one or a comma-separated list each, $(macros) expanded with vars (R28): a connection that is missing, a git connection that
// now polls or reports status, or one of another kind (connection:git takes any git kind) fails in with the rule text of run
// creation; ok is false then. A Gated task step fails in too while MZ_ALLOW_REMOTE_LOGIN_TASKS is
// off (ADR 0028, Gated). Without a task catalogue there is nothing to check against.
func (rc *runCtx) checkConnections(ctx context.Context, in *instance, steps []*plan.Step, vars map[string]string) (ok bool, err error) {
	if rc.o.Tasks == nil {
		return true, nil
	}
	for _, s := range steps {
		if !s.Enabled || s.Kind != plan.StepTask {
			continue
		}
		t, err := rc.task(s)
		// The setting may have changed since the compile, and a plugin task's bundle must still be there.
		if errors.Is(err, tasks.ErrRemoteLogin) || err != nil && s.TaskID != "" {
			return false, rc.fail(ctx, in, fmt.Sprintf("step '%s': %v", s.DisplayName, err))
		}
		if err != nil {
			continue // the compile resolved it; the agent reports a task it cannot run
		}
		for _, def := range t.Inputs {
			kind, isConn := strings.CutPrefix(def.Type, "connection:")
			if !isConn {
				continue
			}
			for _, name := range tasks.ConnectionNames(expr.ExpandMacros(s.Inputs[def.Name], lookup(vars))) {
				c, err := store.ConnectionByName(ctx, rc.tx, rc.run.Project, name)
				var msg string
				switch {
				case errors.Is(err, store.ErrNotFound):
					msg = fmt.Sprintf("connection '%s' does not exist in project '%s'", name, rc.run.Project)
				case err != nil:
					return false, err
				// The git rule first: such a connection's token must never reach a step, whatever the
				// input asks for.
				case gitprovider.KeptOnServer(c):
					msg = fmt.Sprintf("connection '%s' polls its host or reports status, so a step cannot use it", name)
				case !gitprovider.InputTakes(kind, c.Kind):
					msg = fmt.Sprintf("connection '%s' is %s, not %s", name, gitprovider.AConnection(c.Kind), kind)
				default:
					continue
				}
				return false, rc.fail(ctx, in, fmt.Sprintf("step '%s', input '%s': %s", s.DisplayName, def.Name, msg))
			}
		}
	}
	return true, nil
}

// connectionRefs returns the connections that the connection:<kind> inputs of the enabled task
// steps of steps name, one or a comma-separated list each, $(macros) expanded with vars, as kind by
// name; nil for none (R25, KTD5). checkConnections has judged their kinds, and the claim delivers
// them. A git connection joins them only through an input of type connection:git, and the claim
// delivers it only while it neither polls nor reports status (ADR 0028, T3-4); checkout fetches
// through the proxy. Without a task catalogue there is nothing to read the input types from.
func (rc *runCtx) connectionRefs(steps []*plan.Step, vars map[string]string) map[string]string {
	if rc.o.Tasks == nil {
		return nil
	}
	var refs map[string]string
	look := lookup(vars)
	for _, s := range steps {
		if !s.Enabled || s.Kind != plan.StepTask {
			continue
		}
		t, err := rc.task(s)
		if err != nil {
			continue
		}
		for _, def := range t.Inputs {
			kind, isConn := strings.CutPrefix(def.Type, "connection:")
			if !isConn {
				continue
			}
			for _, name := range tasks.ConnectionNames(expr.ExpandMacros(s.Inputs[def.Name], look)) {
				// shortcut: a name that only a variable set while the job runs completes is never delivered (checkConnections fails the job naming the step's input first), resolve such names at the step when users need them (TD-75)
				if strings.Contains(name, "$(") || strings.Contains(name, "\x00") {
					continue
				}
				if refs == nil {
					refs = map[string]string{}
				}
				refs[name] = kind
			}
		}
	}
	return refs
}

// toolInstalls maps a built-in tool-installer task (lower case) to the demands it satisfies for the
// steps after it in the same job, so a job can install Node before NpmCli on a bare agent.
var toolInstalls = map[string][]string{
	"installnode":    {"node", "node.js", "npm"},
	"installjava":    {"java"},
	"installdocker":  {"docker"},
	"installpython":  {"python", "python3"},
	"installgo":      {"go"},
	"installdotnet":  {"dotnet"},
	"installhelm":    {"helm"},
	"installkubectl": {"kubectl"},
	"installnuget":   {"nuget"},
	"installruby":    {"ruby"},
}

// taskDemands returns demands plus the manifest demands of the enabled task steps of steps, each
// once in any letter case (R29). Only a dispatch that any agent of its pool may claim gets them: a
// dispatch pinned to a target agent keeps the job's own, so a wrong target fails at the step
// instead of waiting. The Plan is not changed. Without a task catalogue there is nothing to add.
func (rc *runCtx) taskDemands(demands []string, steps []*plan.Step) []string {
	if rc.o.Tasks == nil {
		return demands
	}
	// shortcut: a manifest lists fixed demands, so one that depends on an input value or the agent's platform (pwsh against powershell, say) is not added, add per-input demands when a task needs them (TD-74)
	out := slices.Clone(demands)
	var installed []string // tools an earlier tool-installer step of this job puts on the agent
	for _, s := range steps {
		if !s.Enabled || s.Kind != plan.StepTask {
			continue
		}
		if s.TaskID == "" {
			installed = append(installed, toolInstalls[strings.ToLower(s.Task)]...)
		}
		t, err := rc.task(s)
		if err != nil {
			continue // the compile resolved it; the agent reports a task it cannot run
		}
		for _, d := range t.Demands {
			if slices.ContainsFunc(installed, func(i string) bool { return strings.EqualFold(i, d) }) {
				continue
			}
			if !slices.ContainsFunc(out, func(o string) bool { return strings.EqualFold(o, d) }) {
				out = append(out, d)
			}
		}
	}
	return out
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
