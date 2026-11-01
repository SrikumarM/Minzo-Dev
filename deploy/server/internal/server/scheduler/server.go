// SPDX-License-Identifier: Apache-2.0

package scheduler

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"strconv"
	"strings"
	"time"

	"github.com/batikair/pipelines/internal/httptask"
	"github.com/batikair/pipelines/internal/pipeline/expr"
	"github.com/batikair/pipelines/internal/pipeline/plan"
	"github.com/batikair/pipelines/internal/pipeline/schema"
	"github.com/batikair/pipelines/internal/protocol"
	"github.com/batikair/pipelines/internal/server/notify"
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
// A step that waits is looked at again on the tick, which reconciles every running run. A
// ManualApproval@1 or ManualPause@1 step is looked at before the cancel and the deadline, so its
// approval is canceled or expired first (KTD9).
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
	inputsOf := func(ps *plan.Step) map[string]string {
		inputs := make(map[string]string, len(ps.Inputs))
		for k, v := range ps.Inputs {
			inputs[k] = expr.ExpandMacros(v, lookup(vars))
		}
		return inputs
	}
	// stepped records what a look at step ps returned: err fails the step, done succeeds it, and new
	// progress is written. wait reports that the step still runs.
	stepped := func(ps *plan.Step, cur *stepRecord, p servertasks.Progress, done bool, err error) (wait bool, _ error) {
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
			return true, nil // it still waits: nothing to write
		default:
			cur.Progress = p
			if err := st.encode(in); err != nil {
				return true, err
			}
			return true, store.SetJob(ctx, rc.tx, in.RunJob)
		}
		return false, nil
	}
	for {
		n := len(st.Steps)
		var cur *stepRecord // the step that runs
		if n > 0 && st.Steps[n-1].Result == "" {
			cur = &st.Steps[n-1]
		}
		switch {
		case cur != nil && (in.job.Steps[n-1].Task == "ManualApproval" || in.job.Steps[n-1].Task == "ManualPause") &&
			in.job.Steps[n-1].Major == 1:
			ps := in.job.Steps[n-1]
			if rc.canceled() { // whatever the job's condition (R32)
				if err := store.CancelApproval(ctx, rc.tx, cur.ApprovalID); err != nil {
					return err
				}
				cur.Result, cur.FinishedAt, cur.Message = protocol.Canceled, rc.now, "the run was canceled"
				continue
			}
			var inputs map[string]string
			if cur.ApprovalID == 0 {
				if ok, err := varsOf(); !ok || err != nil {
					return err
				}
				inputs = inputsOf(ps)
			}
			p, done, failed, err := rc.manualApproval(ctx, in, cur, n-1, inputs)
			if err != nil {
				return err
			}
			if wait, err := stepped(ps, cur, p, done, failed); wait || err != nil {
				return err
			}
		case in.stop:
			return rc.endServer(ctx, in, &st, cur, protocol.Canceled, "the run was canceled")
		case !rc.now.Before(*in.DeadlineAt):
			msg := "the job did not finish within its timeout"
			return rc.endServer(ctx, in, &st, cur, protocol.Failed, msg,
				protocol.Issue{Type: protocol.IssueError, Code: protocol.IssueTimedOut, Message: msg})
		case cur != nil && in.job.Steps[n-1].Task == "HttpRequest" && in.job.Steps[n-1].Major == 1:
			if ok, err := varsOf(); !ok || err != nil {
				return err
			}
			ps := in.job.Steps[n-1]
			p, done, failed, err := rc.httpRequest(ctx, in, cur, n-1, vars)
			if err != nil {
				return err
			}
			if wait, err := stepped(ps, cur, p, done, failed); wait || err != nil {
				return err
			}
		case cur != nil:
			if ok, err := varsOf(); !ok || err != nil {
				return err
			}
			ps := in.job.Steps[n-1]
			p, done, err := servertasks.Step(ps.Task, ps.Major, inputsOf(ps), cur.Progress, rc.now)
			if wait, err := stepped(ps, cur, p, done, err); wait || err != nil {
				return err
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

// manualApproval looks at the running ManualApproval@1 step index of in, whose expanded inputs are
// given on its first look (R27 to R31, KTD9); a ManualPause@1 step is one with no approvers, so it
// runs the same way. The first look creates the approval, which expires at
// the step's start plus its timeout, capped by the job's deadline; an approvers entry that names no
// user is left out with a warning issue (R28). Later looks succeed once it is approved, fail once
// it is rejected, and once it is due expire it and apply onTimeout. failed fails the step; err is a
// database error.
func (rc *runCtx) manualApproval(ctx context.Context, in *instance, cur *stepRecord, index int,
	inputs map[string]string) (p servertasks.Progress, done bool, failed, err error) {
	p = cur.Progress
	if p.ApprovalID == 0 {
		read := servertasks.NewManualApproval
		if in.job.Steps[index].Task == "ManualPause" {
			read = servertasks.NewManualPause
		}
		m, failed := read(inputs)
		if failed != nil {
			return p, false, failed, nil
		}
		names := m.Approvers
		m.Approvers = []string{}
		for _, name := range names {
			u, err := store.UserByName(ctx, rc.tx, name)
			switch {
			case errors.Is(err, store.ErrNotFound):
				in.Issues = append(in.Issues, protocol.Issue{Type: protocol.IssueWarning,
					Message: fmt.Sprintf("approvers: '%s' names no user, so it is ignored", name)})
			case err != nil:
				return p, false, nil, err
			default:
				m.Approvers = append(m.Approvers, u.Username)
			}
		}
		expires := *in.DeadlineAt
		if t := in.job.Steps[index].TimeoutInMinutes; t > 0 && cur.StartedAt.Add(time.Duration(t)*time.Minute).Before(expires) {
			expires = cur.StartedAt.Add(time.Duration(t) * time.Minute)
		}
		p.ApprovalID, err = store.CreateApproval(ctx, rc.tx, store.NewApproval{RunID: rc.run.ID, StageID: in.StageID,
			Kind: "manual", JobID: in.ID, Step: index, Config: m, ExpiresAt: expires})
		if err == nil {
			notify.Emit(ctx, rc.tx, rc.log, store.EventApprovalWaiting, rc.run.ID, p.ApprovalID, nil)
		}
		return p, false, nil, err
	}
	a, err := store.ApprovalByID(ctx, rc.tx, p.ApprovalID)
	switch {
	case err != nil:
		return p, false, nil, err
	case a.Status == "approved":
		return p, true, nil, nil
	case a.Status == "rejected":
		why, err := rc.rejection(ctx, a.ID)
		return p, false, fmt.Errorf("approval %d was rejected by %s", a.ID, why), err
	case a.Status == "pending" && rc.now.Before(a.ExpiresAt):
		return p, false, nil, nil
	}
	if err := store.ExpireApproval(ctx, rc.tx, a.ID); err != nil {
		return p, false, nil, err
	}
	var m servertasks.ManualApproval
	if err := json.Unmarshal(a.Config, &m); err != nil {
		return p, false, nil, err
	}
	if m.OnTimeout == "resume" {
		return p, true, nil, nil
	}
	return p, false, fmt.Errorf("approval %d expired: nobody responded in time", a.ID), nil
}

// httpRequest looks at the running HttpRequest@1 step index of in, whose variables are vars (R19a,
// R20, R21, KTD10). The request leaves from the leader's worker pool, never from this transaction:
// a look that sends stores Pending, the next Attempt and SentAt, and collects the attempt on rc for
// the pool. A later look folds the attempt's stored result into the step: a pass succeeds it, a
// failure with retries left sends again at NextAt, retryIntervalSeconds (default 10) later, and the
// last failure fails it. An attempt waits at most httpCap and no longer than the job has left
// (R23). A Pending attempt with no result that is not in this term's pool is sent again: at once
// when the full queue dropped it, else min(timeoutSeconds, httpCap) + 30 s after SentAt, so a
// request leaves at least once. failed fails the step; err is a database error.
func (rc *runCtx) httpRequest(ctx context.Context, in *instance, cur *stepRecord, index int,
	vars map[string]string) (p servertasks.Progress, done bool, failed, err error) {
	p = cur.Progress
	ps := in.job.Steps[index]
	inputs := map[string]string{}
	maps.Copy(inputs, ps.Inputs)
	if strings.TrimSpace(inputs["headers"]) == "" {
		inputs["headers"] = httptask.DefaultHeaders
	}
	// shortcut: a secret variable in the inputs fails the step, and the step's statusCode output
	// does not reach later jobs, pass both through the worker when a pipeline needs them (TD-72)
	var secret, secretIn string
	for name, v := range inputs {
		inputs[name] = expr.ExpandMacros(v, func(macro string) (string, bool) {
			x, ok := lookup(vars)(macro)
			if !ok && secret == "" && isSecret(vars, macro) {
				secret, secretIn = macro, name
			}
			return x, ok
		})
	}
	retries, failed := wholeNumber(inputs, "retries", 0)
	interval, failed2 := wholeNumber(inputs, "retryIntervalSeconds", 10)
	timeout, failed3 := wholeNumber(inputs, "timeoutSeconds", 20)
	if failed = cmp.Or(failed, failed2, failed3); failed != nil {
		return p, false, failed, nil
	}
	limit := min(time.Duration(timeout)*time.Second, httpCap)
	key := httpKey{runJob: in.ID, step: index, attempt: p.Attempt}
	again := false // send Attempt again rather than the next one
	if p.Pending {
		r, err := store.ServerResultOf(ctx, rc.tx, in.ID, index, p.Attempt)
		switch {
		case errors.Is(err, store.ErrNotFound):
			switch {
			case rc.inFlight(key):
				return p, false, nil, nil
			case rc.takeDropped(key):
			case rc.now.Before(p.SentAt.Add(limit + 30*time.Second)):
				return p, false, nil, nil
			}
			again = true
		case err != nil:
			return p, false, nil, err
		default:
			cur.Message = r.Message
			switch {
			case r.Passed:
				return p, true, nil, nil
			case p.Attempt > retries:
				return p, false, errors.New(r.Message), nil
			}
			p.Pending, p.NextAt = false, rc.now.Add(time.Duration(interval)*time.Second)
		}
	}
	if !p.Pending && rc.now.Before(p.NextAt) {
		return p, false, nil, nil
	}
	input := httptask.ConnectionInput(inputs)
	conn := inputs[input]
	switch {
	case inputs["url"] != "": // the compiler refuses it; a Plan stored before that rule still has it
		return p, false, errors.New("input 'url' cannot be used in a pool: server job; name a generic connection in 'serviceConnection'"), nil
	case conn == "":
		return p, false, fmt.Errorf("task 'HttpRequest' needs input '%s' in a pool: server job", input), nil
	case rc.run.IsFork():
		return p, false, fmt.Errorf("input '%s': a run from a fork receives no connections, so generic connection '%s' is not used", input, conn), nil
	case secret != "":
		return p, false, fmt.Errorf("input '%s' uses secret variable '%s': a pool: server request takes its credentials only from its generic connection", secretIn, secret), nil
	}
	if !again {
		p.Attempt++
	}
	p.Pending, p.SentAt, p.NextAt = true, rc.now, time.Time{}
	rc.calls = append(rc.calls, httpCall{httpKey: httpKey{runJob: in.ID, step: index, attempt: p.Attempt}, run: rc.run.ID,
		project: rc.run.Project, connection: conn, inputs: inputs,
		timeout: min(limit, in.DeadlineAt.Sub(rc.now))})
	return p, false, nil, nil
}

// isSecret reports whether the variable name of vars, in any letter case, is a secret marker.
func isSecret(vars map[string]string, name string) bool {
	for k, v := range vars {
		if expr.Fold(k) == expr.Fold(name) && strings.Contains(v, "\x00") {
			return true
		}
	}
	return false
}

// wholeNumber is input name of inputs as a whole number, 0 or more, or def when it is empty.
func wholeNumber(inputs map[string]string, name string, def int) (int, error) {
	v := strings.TrimSpace(inputs[name])
	if v == "" {
		return def, nil
	}
	n, err := strconv.Atoi(v)
	if err != nil || n < 0 {
		return 0, fmt.Errorf("input '%s' is '%s': use a whole number, 0 or more", name, v)
	}
	return n, nil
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
