// SPDX-License-Identifier: Apache-2.0

// Package notify sends the notifications of ADR 0036: it turns run, approval, deployment and agent
// events into messages for email, webhook and chat channels (ADR 0049), queues them in the same transaction as the
// event, and delivers them from the queue with retries.
package notify

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"minzo.dev/minzo/internal/server/store"
)

// EventTest is the kind of the message a test send carries; it is never queued.
const EventTest = "test"

// Event is what a message tells: the facts a worker reads when it sends, not when the event
// happened (a run's result does not change, so the two agree).
type Event struct {
	Kind        string    `json:"event"`
	Time        time.Time `json:"time"`
	Project     string    `json:"project"`
	Pipeline    string    `json:"pipeline,omitempty"`
	RunID       int64     `json:"runId,omitempty"`
	BuildNumber string    `json:"buildNumber,omitempty"`
	RunName     string    `json:"runName,omitempty"` // the run's title, when it is not its build number
	Branch      string    `json:"branch,omitempty"`
	QueuedBy    string    `json:"queuedBy,omitempty"`
	Duration    string    `json:"duration,omitempty"` // from start to finish of a completed run
	Result      string    `json:"result,omitempty"`
	Stage       string    `json:"stage,omitempty"`
	Environment string    `json:"environment,omitempty"`
	SecureFile  string    `json:"secureFile,omitempty"` // the secure file an approval waits for
	Job         string    `json:"job,omitempty"`
	Agent       string    `json:"agent,omitempty"`
	Pool        string    `json:"pool,omitempty"`
	URL         string    `json:"url,omitempty"`
}

// Title is the one line every format starts with.
func (e Event) Title() string {
	run := fmt.Sprintf("%s #%s", e.Pipeline, e.BuildNumber)
	if e.Branch != "" {
		run += " on " + e.Branch
	}
	switch e.Kind {
	case store.EventRunFailed:
		return "Run failed: " + run
	case store.EventRunSucceeded:
		return "Run succeeded: " + run
	case store.EventApprovalWaiting:
		what := "stage " + e.Stage
		if e.Environment != "" {
			what = "environment " + e.Environment
		} else if e.SecureFile != "" {
			what = "secure file " + e.SecureFile
		} else if e.Job != "" {
			what = "job " + e.Job
		}
		return fmt.Sprintf("Approval waiting for %s: %s", what, run)
	case store.EventDeploymentFinished:
		return fmt.Sprintf("Deployment %s to %s finished (%s): %s", e.Job, e.Environment, e.Result, run)
	case store.EventAgentOffline:
		return fmt.Sprintf("Agent %s (pool %s) is offline", e.Agent, e.Pool)
	}
	if e.Project == "" { // a personal channel
		return "Test notification from Minzo Dev"
	}
	return "Test notification from Minzo Dev for project " + e.Project
}

// shortcut: every matching event is one message, with no digest, rate limit or de-duplication key (a matrix
// deployment sends one per instance, a rerun that finishes sends again); group events per channel and add a
// key when a project drowns in them (TD-249)
// Emit queues event for the channels that subscribe to it, inside a savepoint of tx, and never
// fails tx: the notification is a side effect of the run, approval or deployment, which must go on
// when the queue cannot be written. A failure is logged and rolled back to the savepoint. ref is the
// approval or job instance the event is about, 0: none; data is JSON-encoded, nil: none.
func Emit(ctx context.Context, tx pgx.Tx, log *slog.Logger, event string, run, ref int64, data any) {
	var raw []byte
	if data != nil {
		raw, _ = json.Marshal(data)
	}
	sp, err := tx.Begin(ctx)
	if err == nil {
		if err = store.EnqueueRunEvent(ctx, sp, event, run, ref, raw); err != nil {
			err = errors.Join(err, sp.Rollback(ctx))
		} else {
			err = sp.Commit(ctx)
		}
	}
	if err != nil && ctx.Err() == nil {
		log.Error("notification not queued", "event", event, "run", run, "err", err)
	}
}

// ErrGone says what a delivery is about no longer exists.
var ErrGone = errors.New("the run, approval or agent the notification is about was deleted")

// Resolve reads the facts of delivery d. publicURL is MZ_PUBLIC_URL, the base of the links.
func Resolve(ctx context.Context, db store.DB, publicURL string, d store.Delivery) (Event, error) {
	base := strings.TrimSuffix(publicURL, "/")
	e := Event{Kind: d.Event, Time: time.Now().UTC(), Project: d.Channel.Project}
	var data struct{ Job, Environment, Result string }
	_ = json.Unmarshal(d.Data, &data)
	switch d.Event {
	case store.EventAgentOffline:
		a, err := store.AgentByID(ctx, db, d.AgentID)
		if errors.Is(err, store.ErrNotFound) {
			return e, ErrGone
		}
		e.Agent, e.Pool, e.URL = a.Name, a.Pool, base+"/agents"
		return e, err
	case store.EventApprovalWaiting:
		a, err := store.ApprovalByID(ctx, db, d.RefID)
		if errors.Is(err, store.ErrNotFound) {
			return e, ErrGone
		}
		if err != nil {
			return e, err
		}
		e.Stage, e.Environment, e.SecureFile, e.Job = a.Stage, a.Environment, a.SecureFile, a.Job
	}
	r, err := store.RunByID(ctx, db, d.RunID)
	if errors.Is(err, store.ErrNotFound) {
		return e, ErrGone
	}
	if err != nil {
		return e, err
	}
	// A personal channel has no project; the run says which.
	e.Project, e.Pipeline, e.RunID, e.BuildNumber, e.Branch, e.QueuedBy = r.Project, r.Pipeline, r.ID, r.BuildNumber, r.SourceBranch,
		r.RequestedFor
	if r.Name != r.BuildNumber {
		e.RunName = r.Name
	}
	if r.Result != nil && d.Event != store.EventApprovalWaiting {
		e.Result = *r.Result
	}
	if r.StartedAt != nil && r.FinishedAt != nil && d.Event != store.EventApprovalWaiting {
		e.Duration = r.FinishedAt.Sub(*r.StartedAt).Round(time.Second).String()
	}
	if d.Event == store.EventDeploymentFinished {
		e.Job, e.Environment, e.Result = data.Job, data.Environment, data.Result
	}
	e.URL = fmt.Sprintf("%s/runs/%d", base, r.ID)
	return e, nil
}
