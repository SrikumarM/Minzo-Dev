// SPDX-License-Identifier: Apache-2.0

package scheduler

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/batikair/pipelines/internal/pipeline/expr"
	"github.com/batikair/pipelines/internal/pipeline/schema"
	"github.com/batikair/pipelines/internal/protocol"
	"github.com/batikair/pipelines/internal/server/servertasks"
	"github.com/batikair/pipelines/internal/server/store"
)

// serverState is run_jobs.server_state of a pool: server instance (KTD10), which the timeline
// reads: one record per step reached, in step order, so Steps[i] is step i of the Plan job.
type serverState struct {
	Steps []stepRecord `json:"steps"`
}

// stepRecord is one step of a server job. A record without a result is the step that runs; it
// carries the progress its task stored.
type stepRecord struct {
	Name       string    `json:"name,omitempty"`
	Result     string    `json:"result,omitempty"`
	StartedAt  time.Time `json:"startedAt,omitzero"` // zero: the step never ran
	FinishedAt time.Time `json:"finishedAt,omitzero"`
	Message    string    `json:"message,omitempty"` // why the step failed or ended
	servertasks.Progress
}

// startServer marks a pool: server instance running until its timeout, 0 giving 43200 minutes
// (KTD8, R53), with no step run yet. Its steps run in advanceServer; it never has a dispatch.
// A server job has no queue, so the queue-time limit of TD-48 does not apply to it. A matrix leg or
// parallel slot waits while maxParallel instances of its job run (KTD9).
func startServer(ctx context.Context, rc *runCtx, in *instance) error {
	if rc.throttled(in) {
		return nil
	}
	in.ServerState = json.RawMessage(`{"steps": []}`)
	return rc.markRunning(ctx, in, cmp.Or(in.job.TimeoutInMinutes, schema.MaxServerJobTimeout))
}

// advanceServer runs the steps of a running pool: server instance in order, as far as they go at
// the database time (KTD10). A run cancel ends it Canceled at once unless its condition still holds
// under canceled() (R23, KTD14), its deadline
// fails it TimedOut (KTD8), and it completes with the worst step result once every step is done.
// A step that waits is looked at again on the tick, which reconciles every running run.
func advanceServer(ctx context.Context, rc *runCtx, in *instance) error {
	var st serverState
	if err := json.Unmarshal(in.ServerState, &st); err != nil {
		return fmt.Errorf("the server state of job instance %d cannot be read: %w", in.ID, err)
	}
	// The instance's variables, for step conditions and $(…) in task inputs, read once a step needs
	// them. A $[ ] value that cannot be evaluated fails the instance (ok false).
	var vars map[string]string
	varsOf := func() (bool, error) {
		if vars != nil {
			return true, nil
		}
		v, ok, err := rc.variables(ctx, in, nil)
		vars = v
		return ok, err
	}
	for {
		n := len(st.Steps)
		var cur *stepRecord // the step that runs
		if n > 0 && st.Steps[n-1].Result == "" {
			cur = &st.Steps[n-1]
		}
		switch {
		case in.stop:
			return rc.endServer(ctx, in, &st, cur, protocol.Canceled, "the run was canceled")
		case !rc.now.Before(*in.DeadlineAt):
			msg := "the job did not finish within its timeout"
			return rc.endServer(ctx, in, &st, cur, protocol.Failed, msg,
				protocol.Issue{Type: protocol.IssueError, Code: protocol.IssueTimedOut, Message: msg})
		case cur != nil:
			if ok, err := varsOf(); !ok || err != nil {
				return err
			}
			ps := in.job.Steps[n-1]
			inputs := make(map[string]string, len(ps.Inputs))
			for k, v := range ps.Inputs {
				inputs[k] = expr.ExpandMacros(v, lookup(vars))
			}
			p, done, err := servertasks.Step(ps.Task, ps.Major, inputs, cur.Progress, rc.now)
			switch {
			case err != nil:
				result, kind := protocol.Failed, protocol.IssueError
				if ps.ContinueOnError {
					result, kind = protocol.SucceededWithIssues, protocol.IssueWarning
				}
				cur.Result, cur.FinishedAt, cur.Message = result, rc.now, err.Error()
				in.Issues = append(in.Issues, protocol.Issue{Type: kind, Message: err.Error()})
			case done:
				cur.Result, cur.FinishedAt = protocol.Succeeded, rc.now
			case p == cur.Progress:
				return nil // it still waits: nothing to write
			default:
				cur.Progress = p
				if err := st.encode(in); err != nil {
					return err
				}
				return store.SetJob(ctx, rc.tx, in.RunJob)
			}
		case n == len(in.job.Steps):
			return rc.endServer(ctx, in, &st, nil, st.result(), "")
		default:
			ps := in.job.Steps[n]
			rec := stepRecord{Name: ps.Name, Result: protocol.Skipped}
			if ps.Enabled {
				if ok, err := varsOf(); !ok || err != nil {
					return err
				}
				job := st.result()
				switch ok, err := expr.StepCondition(ps.Condition, job, job == protocol.Failed, rc.canceled(), vars); {
				case err != nil:
					rec.Result, rec.Message = protocol.Failed, conditionError(ps.Condition, err)
					in.Issues = append(in.Issues, protocol.Issue{Type: protocol.IssueError, Message: rec.Message})
				case ok:
					rec.Result, rec.StartedAt = "", rc.now
				}
			}
			st.Steps = append(st.Steps, rec)
		}
	}
}

// endServer ends the step that runs, if any, with result and msg, and completes in with result
// and issues. Failed is SucceededWithIssues for a continueOnError job (R5).
func (rc *runCtx) endServer(ctx context.Context, in *instance, st *serverState, cur *stepRecord, result, msg string,
	issues ...protocol.Issue) error {
	if cur != nil {
		cur.Result, cur.FinishedAt, cur.Message = result, rc.now, msg
	}
	result = in.soften(result)
	if err := st.encode(in); err != nil {
		return err
	}
	return rc.complete(ctx, in, result, issues...)
}

// encode stores st in the row of in.
func (st *serverState) encode(in *instance) error {
	b, err := json.Marshal(st)
	in.ServerState = b
	return err
}

// result is the result of the job so far: the worst of its step results.
func (st *serverState) result() string {
	results := make([]string, len(st.Steps))
	for i, s := range st.Steps {
		results[i] = s.Result
	}
	return worst(results, protocol.Succeeded)
}
