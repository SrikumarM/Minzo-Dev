// SPDX-License-Identifier: Apache-2.0

package scheduler

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"minzo.dev/minzo/internal/pipeline/plan"
	"minzo.dev/minzo/internal/pipeline/schema"
	"minzo.dev/minzo/internal/protocol"
	"minzo.dev/minzo/internal/server/store"
)

// The deployment engine (KTD11, docs/deployment-strategies.md). A deployment without a resource
// type runs one lifecycle dispatch in its pool. A targeted deployment (resourceType virtualMachine or
// pool, ADR 0067) snapshots its targets when it starts and rolls out in batches: batch k exists once
// dispatches with batch_no k exist, and batch k+1 is created when every dispatch of batch k
// succeeded. A failed batch halts the rollout. Once the lifecycle part is final, outcome hooks run as
// dispatches of their own on the agent of each target, and the instance completes when every
// dispatch is final.

// lifecycleHooks are the Plan hooks of a lifecycle dispatch, in order (R12).
var lifecycleHooks = []string{"preDeploy", "deploy", "routeTraffic", "postRouteTraffic"}

// planHooks are the Plan hooks of the outcome hook dispatches.
var planHooks = map[string]string{"on_failure": "onFailure", "on_success": "onSuccess"}

// target is one target of a targeted deployment, as run_jobs.targets stores the snapshot in batch
// order: the resource, the target's name (the agent's, for a pool resource), and the agent and pool
// it had when the instance started.
type target struct {
	Name     string `json:"name"`
	Resource int64  `json:"resourceId"`
	Agent    int64  `json:"agentId"`
	Pool     int64  `json:"poolId"`
}

// startDeployment starts deployment instance in (KTD11). One without a resource type queues its
// lifecycle dispatch in its pool. A targeted deployment snapshots its targets, fails when none is
// left or one is offline (R14, R15) unless offlineTargets is skip, writes a Skipped row for each
// offline target it skips, and queues its first batch. The instance runs until its timeout
// (KTD8), and the step connections are checked first (R28).
func startDeployment(ctx context.Context, rc *runCtx, in *instance) error {
	vars, ok, err := rc.variables(ctx, in, deployVars(in, store.NewDispatch{}))
	if err != nil || !ok {
		return err
	}
	steps := jobSteps(in.job, append(slices.Clone(lifecycleHooks), "onFailure", "onSuccess"))
	if ok, err := rc.checkConnections(ctx, in, steps, vars); err != nil || !ok {
		return err
	}
	minutes := cmp.Or(in.job.TimeoutInMinutes, schema.MaxJobTimeout)
	if in.job.Environment.ResourceType == "" {
		pool, ok, err := rc.pool(ctx, in, vars)
		if err != nil || !ok {
			return err
		}
		if err := rc.markRunning(ctx, in, minutes); err != nil {
			return err
		}
		d := newDispatch(in, "lifecycle", pool, nil)
		d.Demands = in.job.Pool.Demands
		_, err = rc.queue(ctx, in, []store.NewDispatch{d}, lifecycleHooks)
		return err
	}
	ts, offline, ok, err := rc.snapshotTargets(ctx, in)
	if err != nil || !ok {
		return err
	}
	if in.Targets, err = json.Marshal(ts); err != nil {
		return err
	}
	in.BatchSize = batchSize(in.job.Deployment, len(ts))
	if err := rc.markRunning(ctx, in, minutes); err != nil {
		return err
	}
	// Batch 1, so the run page shows them beside the first targets; they are not in ts, so they
	// count in no batch size, and advanceDeployment does not read them as a failed batch.
	for _, t := range offline {
		if _, err := store.InsertFinished(ctx, rc.tx, rc.finishedRow(in, t, 1), protocol.Skipped,
			protocol.Issue{Type: "warning", Message: "target offline: " + t.Name}); err != nil {
			return err
		}
	}
	return rc.createBatch(ctx, in, ts, 1)
}

// advanceDeployment moves running deployment instance in on once every one of its dispatches is
// final: it halts on a failed batch, creates the next batch, or queues the outcome hooks, and
// completes the instance when they are final. Expired outcome hooks end first (R17). When its work
// stops after a cancel (KTD14), its queued dispatches are canceled, its later batches skipped, and
// it completes once its running dispatches end; no outcome hook follows a cancel (R49).
func advanceDeployment(ctx context.Context, rc *runCtx, in *instance) error {
	if n, err := store.ExpireOutcomeHooks(ctx, rc.tx, rc.run.ID); err != nil || n > 0 {
		return err // the next pass reads the expired hooks
	}
	var ts []target
	if in.Targets != nil {
		if err := json.Unmarshal(in.Targets, &ts); err != nil {
			return fmt.Errorf("the targets of job instance %d cannot be read: %w", in.ID, err)
		}
	}
	ds := rc.dispatchesOf(in.ID)
	last, outcome, final := 0, false, true
	var queued []int64
	for _, d := range ds {
		if d.Hook == "lifecycle" {
			last = max(last, d.BatchNo)
		} else {
			outcome = true
		}
		if d.Status == "queued" {
			queued = append(queued, d.ID)
		}
		final = final && d.Status == "finished"
	}
	batches := 0
	if len(ts) > 0 {
		batches = (len(ts) + in.BatchSize - 1) / in.BatchSize
	}
	if in.stop {
		if _, err := store.CancelQueued(ctx, rc.tx, queued, "the run was canceled"); err != nil {
			return err
		}
		if err := rc.skip(ctx, in, ts, last, "the run was canceled"); err != nil {
			return err
		}
		if len(queued) > 0 || last < batches {
			return nil // the next pass reads the rows
		}
	}
	if !final {
		return nil
	}
	var life, failed []store.Dispatch
	leftOut := false // an offline target was skipped (offlineTargets: skip)
	for _, d := range ds {
		if d.Hook == "lifecycle" {
			life = append(life, d)
			// An offline target skipped at the start was never pinned to its agent; it did not fail.
			skipped := d.TargetName != "" && d.PinnedAgentID == nil && resultOf(d) == protocol.Skipped
			leftOut = leftOut || skipped
			if d.BatchNo == last && !protocol.Passed(resultOf(d)) && !skipped {
				failed = append(failed, d)
			}
		}
	}
	switch {
	case in.stop, in.HaltedBatch != 0, outcome:
		// nothing follows: the instance completes
	case len(failed) > 0:
		// The halt rule (section 6): the later targets are skipped, the failed ones get on.failure.
		if len(ts) > 0 {
			in.HaltedBatch = last
			if err := store.SetJob(ctx, rc.tx, in.RunJob); err != nil {
				return err
			}
			if err := rc.skip(ctx, in, ts, last, fmt.Sprintf("batch %d failed", last)); err != nil {
				return err
			}
		}
		if more, err := rc.outcome(ctx, in, "on_failure", failed); err != nil || more {
			return err
		}
	case last < batches:
		return rc.createBatch(ctx, in, ts, last+1)
	default:
		if more, err := rc.outcome(ctx, in, "on_success", life); err != nil || more {
			return err
		}
	}
	var results []string
	if in.stop {
		results = append(results, protocol.Canceled) // a stopped deployment ends Canceled (section 6)
	}
	for _, d := range ds {
		results = append(results, resultOf(d))
	}
	// R19: the worst of every dispatch, outcome hooks included, Skipped rows ignored; R5. A
	// deployment that left offline targets out did not reach every target: never plain Succeeded.
	result := in.soften(worst(results, protocol.Skipped))
	if leftOut && result == protocol.Succeeded {
		result = protocol.SucceededWithIssues
	}
	return rc.complete(ctx, in, result)
}

// snapshotTargets returns the targets of targeted deployment in (R14): those of its environment in
// the run's project whose resource is of its type (an agent resource for virtualMachine, each agent
// of a pool resource for pool, ADR 0067), that match every rule of its tags (plan.ParseTags, ADR
// 0068), narrowed by resourceName (ignoring case) or resourceId of the resource, in byte order of
// name (the agent's, for a pool). Those whose agent is disabled are left out with a warning, and a
// '!tag' no target carries gets one too, since a misspelled one leaves nothing out. With
// offlineTargets skip, the offline enabled ones are returned apart as offline. No target left, an
// offline enabled one otherwise, or a target's pool that does not serve the run's project (ADR 0075)
// fails in before any dispatch (R15); ok is false then.
func (rc *runCtx) snapshotTargets(ctx context.Context, in *instance) (ts, offline []target, ok bool, err error) {
	e := in.job.Environment
	rs, err := store.EnvironmentTargets(ctx, rc.tx, rc.run.Project, e.Name)
	if err != nil {
		return nil, nil, false, err
	}
	kind := map[string]string{"virtualMachine": "agent", "pool": "pool"}[e.ResourceType]
	rules, err := plan.ParseTags(e.Tags)
	if err != nil { // a plan stored before the compiler checked tags
		return nil, nil, false, rc.fail(ctx, in, err.Error())
	}
	for _, rule := range rules {
		carried := func(r store.Target) bool { return r.Kind == kind && !rule.Match(r.Tags) }
		if rule.Not && !rule.NoTags() && !slices.ContainsFunc(rs, carried) {
			in.Issues = append(in.Issues, protocol.Issue{Type: "warning", Message: fmt.Sprintf(
				"tags '!%s' left nothing out: no target of environment '%s' has the tag '%s'", rule.Tag, e.Name, rule.Tag)})
		}
	}
	slices.SortFunc(rs, func(a, b store.Target) int { return strings.Compare(a.Name, b.Name) })
	var disabled, down []string
	for _, r := range rs {
		unmet := func(rule plan.TagRule) bool { return !rule.Match(r.Tags) }
		t := target{Name: r.Name, Resource: r.ResourceID, Agent: r.AgentID, Pool: r.PoolID}
		switch {
		case r.Kind != kind, e.ResourceName != "" && !strings.EqualFold(r.ResourceName, e.ResourceName),
			e.ResourceID != 0 && r.ResourceID != int64(e.ResourceID), slices.ContainsFunc(rules, unmet):
			continue
		case !r.Enabled:
			disabled = append(disabled, r.Name)
			continue
		case !r.Online:
			down = append(down, r.Name)
			if e.OfflineTargets == "skip" {
				offline = append(offline, t)
				continue
			}
		}
		ts = append(ts, t)
	}
	if len(disabled) > 0 {
		in.Issues = append(in.Issues, protocol.Issue{Type: "warning",
			Message: "targets left out because their agent is disabled: " + strings.Join(disabled, ", ")})
	}
	switch {
	// Offline targets are in ts unless skipped, so this also fails a skip deployment left with none.
	case len(down) > 0 && (e.OfflineTargets != "skip" || len(ts) == 0):
		return nil, nil, false, rc.fail(ctx, in, "target offline: "+strings.Join(down, ", "))
	case len(ts) == 0:
		var by []string
		if e.Tags != "" {
			by = append(by, fmt.Sprintf("tags '%s'", e.Tags))
		}
		if e.ResourceName != "" {
			by = append(by, fmt.Sprintf("resource name '%s'", e.ResourceName))
		}
		if e.ResourceID != 0 {
			by = append(by, fmt.Sprintf("resource id %d", e.ResourceID))
		}
		noun := "target"
		if kind == "pool" {
			noun = "pool resource target"
		}
		msg := fmt.Sprintf("environment '%s' has no %s", e.Name, noun)
		if len(by) > 0 {
			msg += " with " + strings.Join(by, " and ")
		}
		return nil, nil, false, rc.fail(ctx, in, msg)
	}
	served := map[int64]bool{}
	for _, t := range ts {
		if served[t.Pool] {
			continue
		}
		if ok, err := rc.serves(ctx, in, t.Pool); err != nil || !ok {
			return nil, nil, false, err
		}
		served[t.Pool] = true
	}
	return ts, offline, true, nil
}

// batchSize is the batch size of deployment d over n targets (docs/deployment-strategies.md
// sections 3 and 4): all of them for runOnce; for rolling, maxParallel targets or that percentage
// of n rounded up, within 1..n.
func batchSize(d *plan.Deployment, n int) int {
	size := n
	if p, ok := strings.CutSuffix(d.MaxParallel, "%"); ok {
		pct, _ := strconv.Atoi(p) // the compiler accepts 1% to 100% only
		size = (n*pct + 99) / 100
	} else if d.Strategy == "rolling" {
		size, _ = strconv.Atoi(d.MaxParallel)
	}
	return max(1, min(size, n))
}

// createBatch queues the lifecycle dispatches of batch k of targets ts (KTD11): each in its agent's
// pool, pinned to that agent, with its resource, so only that agent can claim it. A target whose
// resource is gone or now belongs to another agent gets a Failed TargetRemoved row instead, so the
// halt rule applies.
func (rc *runCtx) createBatch(ctx context.Context, in *instance, ts []target, k int) error {
	rs, err := store.EnvironmentTargets(ctx, rc.tx, rc.run.Project, in.job.Environment.Name)
	if err != nil {
		return err
	}
	var ds []store.NewDispatch
	for _, t := range ts[(k-1)*in.BatchSize : min(k*in.BatchSize, len(ts))] {
		if !slices.ContainsFunc(rs, func(r store.Target) bool { return r.ResourceID == t.Resource && r.AgentID == t.Agent }) {
			if _, err := store.InsertFinished(ctx, rc.tx, rc.finishedRow(in, t, k), protocol.Failed, protocol.Issue{Type: "error",
				Code: protocol.IssueTargetRemoved, Message: "the deployment target is no longer a resource of its environment on its agent"}); err != nil {
				return err
			}
			continue
		}
		d := newDispatch(in, "lifecycle", t.Pool, &t.Agent)
		d.BatchNo, d.EnvironmentResourceID, d.TargetName = k, &t.Resource, t.Name
		ds = append(ds, d)
	}
	_, err = rc.queue(ctx, in, ds, lifecycleHooks)
	return err
}

// skip inserts a Skipped row for every target of ts after batch last, with why as a warning.
func (rc *runCtx) skip(ctx context.Context, in *instance, ts []target, last int, why string) error {
	for i := last * in.BatchSize; i < len(ts); i++ {
		if _, err := store.InsertFinished(ctx, rc.tx, rc.finishedRow(in, ts[i], i/in.BatchSize+1), protocol.Skipped,
			protocol.Issue{Type: "warning", Message: why}); err != nil {
			return err
		}
	}
	return nil
}

// finishedRow is the row of target t in batch k inserted already finished: its name, batch and
// snapshot pool only, so an agent or resource deleted since the snapshot cannot fail the insert.
func (rc *runCtx) finishedRow(in *instance, t target, k int) store.NewDispatch {
	run := rc.run.ID
	return store.NewDispatch{PoolID: t.Pool, RunID: &run, JobID: &in.ID, Hook: "lifecycle", BatchNo: k, TargetName: t.Name}
}

// outcome queues hook (on_failure or on_success) for each of the lifecycle dispatches ds of in: on
// the agent that claimed it, else the one it was pinned to, in its pool, for its target, waiting
// one job timeout from now for that agent (KTD8, R13, R17). It queues none after a cancel (R49) or
// when the job has no such hook, and none for a dispatch without an agent, whose target resource
// is gone, or that failed because its agent is disabled, since no agent could claim it. more
// reports that the caller must not complete the instance now: a hook was queued, or a $[ ] value
// already failed the instance.
func (rc *runCtx) outcome(ctx context.Context, in *instance, hook string, ds []store.Dispatch) (more bool, err error) {
	if rc.canceled() || in.job.Deployment.Hooks[planHooks[hook]] == nil {
		return false, nil
	}
	wait := rc.now.Add(time.Duration(cmp.Or(in.job.TimeoutInMinutes, schema.MaxJobTimeout)) * time.Minute)
	var hooks []store.NewDispatch
	for _, d := range ds {
		agent := cmp.Or(d.AgentID, d.PinnedAgentID)
		disabled := slices.ContainsFunc(d.Issues, func(i protocol.Issue) bool { return i.Code == protocol.IssueAgentDisabled })
		if agent == nil || d.TargetName != "" && d.EnvironmentResourceID == nil || disabled {
			continue
		}
		h := newDispatch(in, hook, d.PoolID, agent)
		h.BatchNo, h.EnvironmentResourceID, h.TargetName, h.WaitUntil = d.BatchNo, d.EnvironmentResourceID, d.TargetName, &wait
		hooks = append(hooks, h)
	}
	ok, err := rc.queue(ctx, in, hooks, []string{planHooks[hook]})
	return !ok || len(hooks) > 0, err
}

// newDispatch is a hook dispatch of in in pool, pinned to agent pin (nil: any agent of the pool),
// with the job's timeouts (KTD8).
func newDispatch(in *instance, hook string, pool int64, pin *int64) store.NewDispatch {
	return store.NewDispatch{PoolID: pool, PinnedAgentID: pin, Hook: hook, TimeoutMinutes: cmp.Or(in.job.TimeoutInMinutes, schema.MaxJobTimeout),
		CancelTimeoutMinutes: cmp.Or(in.job.CancelTimeoutInMinutes, schema.MaxCancelTimeout)}
}

// queue inserts ds for in, each with its job message running the Plan hooks hooks (R21), and
// each not pinned to an agent with the demands of those hooks' tasks (R29). The variables of every
// dispatch are evaluated first, so a $[ ] value that fails the instance leaves none of them
// queued; ok is false then.
func (rc *runCtx) queue(ctx context.Context, in *instance, ds []store.NewDispatch, hooks []string) (ok bool, err error) {
	vars := make([]map[string]string, len(ds))
	for i, d := range ds {
		if vars[i], ok, err = rc.variables(ctx, in, deployVars(in, d)); err != nil || !ok {
			return false, err
		}
	}
	steps := jobSteps(in.job, hooks)
	for i, d := range ds {
		if d.PinnedAgentID == nil {
			d.Demands = rc.taskDemands(d.Demands, steps)
		}
		if _, err := rc.dispatch(ctx, in, d, vars[i], hooks); err != nil {
			return false, err
		}
	}
	return true, nil
}

// deployVars are the deployment variables of dispatch d of in (docs/variables.md): its
// environment and strategy, and the target of a targeted deployment's dispatch: its name (the
// agent's, for a pool resource) and its resource's id.
func deployVars(in *instance, d store.NewDispatch) map[string]string {
	v := map[string]string{"Environment.Name": in.job.Environment.Name, "Strategy.Name": in.job.Deployment.Strategy}
	if d.EnvironmentResourceID != nil {
		v["Environment.ResourceName"], v["Environment.ResourceId"] = d.TargetName, strconv.FormatInt(*d.EnvironmentResourceID, 10)
	}
	return v
}
