// SPDX-License-Identifier: Apache-2.0

package store_test

import (
	"encoding/json"
	"errors"
	"maps"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"minzo.dev/minzo/internal/protocol"
	"minzo.dev/minzo/internal/server/auth"
	"minzo.dev/minzo/internal/server/store"
	"minzo.dev/minzo/internal/server/store/storetest"
)

func beat(t *testing.T, pool *pgxpool.Pool, secret string, dispatch *int64) store.BeatResult {
	t.Helper()
	var out store.BeatResult
	err := store.InTx(ctx, pool, func(tx pgx.Tx) error {
		var err error
		out, err = store.Heartbeat(ctx, tx, store.Beat{SecretHash: auth.Hash(secret), Status: protocol.StatusIdle,
			DispatchID: dispatch, LostAfter: 30 * time.Second})
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

// TestHeartbeatLostClaims covers AE6 and AS1: an unreported claim goes back to the queue only when
// no work started on it.
func TestHeartbeatLostClaims(t *testing.T) {
	pool := storetest.New(t)
	p := mustPool(t, pool, "p")
	tok := mustRegToken(t, pool, store.RegToken{Name: "t", AllowedPools: []string{"p"}})
	r, secret := mustRegister(t, pool, tok, "orders-03", "p")

	if err := store.InTx(ctx, pool, func(tx pgx.Tx) error {
		_, err := store.Heartbeat(ctx, tx, store.Beat{SecretHash: auth.Hash("mzs_unknown"), Status: protocol.StatusIdle})
		return err
	}); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("unknown secret: err = %v", err)
	}

	// A fresh claim the agent does not report yet is left alone.
	fresh := runningDispatch(t, pool, p.ID, r.AgentID)
	if res := beat(t, pool, secret, nil); res.AgentID != r.AgentID || !res.Enabled {
		t.Fatalf("heartbeat %+v", res)
	}
	if d := mustDispatch(t, pool, fresh); d.Status != "running" {
		t.Fatalf("fresh claim %+v", d)
	}
	if a, _ := store.AgentByID(ctx, pool, r.AgentID); a.State != "busy" {
		t.Fatalf("agent state %q, want busy", a.State)
	}

	// Claimed 40 s ago and never reported: requeued, still pinned.
	pool.Exec(ctx, "UPDATE dispatches SET pinned_agent_id = $2, claimed_at = now() - interval '40 seconds' WHERE id = $1", fresh, r.AgentID)
	beat(t, pool, secret, nil)
	d := mustDispatch(t, pool, fresh)
	if d.Status != "queued" || d.AgentID != nil || d.PinnedAgentID == nil || *d.PinnedAgentID != r.AgentID || d.ClaimedAt != nil {
		t.Fatalf("lost claim %+v", d)
	}

	// Reported once, so started; unreported 40 s later it fails instead.
	started := runningDispatch(t, pool, p.ID, r.AgentID)
	beat(t, pool, secret, &started)
	if d := mustDispatch(t, pool, started); d.StartedAt == nil {
		t.Fatalf("reported dispatch not started: %+v", d)
	}
	pool.Exec(ctx, "UPDATE dispatches SET claimed_at = now() - interval '1 minute', started_at = now() - interval '40 seconds' WHERE id = $1", started)
	beat(t, pool, secret, &started) // still reported: left alone
	if d := mustDispatch(t, pool, started); d.Status != "running" {
		t.Fatalf("reported dispatch %+v", d)
	}
	beat(t, pool, secret, nil)
	if d := mustDispatch(t, pool, started); d.Status != "finished" || d.Issues[0].Code != protocol.IssueAgentLost {
		t.Fatalf("started then unreported %+v", d)
	}
}

func TestHeartbeatCancelList(t *testing.T) {
	pool := storetest.New(t)
	p := mustPool(t, pool, "p")
	tok := mustRegToken(t, pool, store.RegToken{Name: "t", AllowedPools: []string{"p"}})
	r, secret := mustRegister(t, pool, tok, "a", "p")
	d := runningDispatch(t, pool, p.ID, r.AgentID)
	if res := beat(t, pool, secret, &d); len(res.Cancel) != 0 {
		t.Fatalf("cancel %v, want none", res.Cancel)
	}
	pool.Exec(ctx, "UPDATE dispatches SET timeout_at = now() - interval '1 second' WHERE id = $1", d)
	if res := beat(t, pool, secret, &d); !slices.Equal(res.Cancel, []int64{d}) {
		t.Fatalf("cancel %v, want [%d]", res.Cancel, d)
	}
	pool.Exec(ctx, "UPDATE agents SET enabled = false WHERE id = $1", r.AgentID)
	if res := beat(t, pool, secret, &d); res.Enabled {
		t.Fatal("disabled agent's heartbeat reports enabled")
	}
}

// TestHeartbeatCancelsLostDispatch: a dispatch the agent names but no longer holds is listed in
// cancel and not started, so an agent whose start heartbeat was delayed past a requeue or the
// watchdog's AgentLost drops the job instead of running it a second time.
func TestHeartbeatCancelsLostDispatch(t *testing.T) {
	pool := storetest.New(t)
	p := mustPool(t, pool, "p")
	tok := mustRegToken(t, pool, store.RegToken{Name: "t", AllowedPools: []string{"p"}})
	r, secret := mustRegister(t, pool, tok, "a", "p")

	requeued := runningDispatch(t, pool, p.ID, r.AgentID)
	pool.Exec(ctx, `UPDATE dispatches SET status = 'queued', agent_id = NULL, claimed_at = NULL, job_token_hash = NULL,
		timeout_at = NULL WHERE id = $1`, requeued)
	if res := beat(t, pool, secret, &requeued); !slices.Equal(res.Cancel, []int64{requeued}) {
		t.Fatalf("cancel %v, want the requeued dispatch %d", res.Cancel, requeued)
	}
	if d := mustDispatch(t, pool, requeued); d.Status != "queued" || d.StartedAt != nil {
		t.Fatalf("requeued dispatch changed by the heartbeat: %+v", d)
	}

	failed := runningDispatch(t, pool, p.ID, r.AgentID)
	pool.Exec(ctx, "UPDATE agents SET online = false WHERE id = $1", r.AgentID)
	if _, err := store.FailOrphaned(ctx, pool); err != nil {
		t.Fatal(err)
	}
	if res := beat(t, pool, secret, &failed); !slices.Equal(res.Cancel, []int64{failed}) {
		t.Fatalf("cancel %v, want the failed dispatch %d", res.Cancel, failed)
	}
	if d := mustDispatch(t, pool, failed); d.StartedAt != nil {
		t.Fatalf("failed dispatch started by the heartbeat: %+v", d)
	}
}

// TestDispatchKeys covers the unique key of KTD2: one dispatch per instance, hook and target.
func TestDispatchKeys(t *testing.T) {
	pool := storetest.New(t)
	run, job := runWithJob(t, pool, "deployment")
	p := mustPool(t, pool, "p")
	vm := store.NewDispatch{PoolID: p.ID, RunID: &run.ID, JobID: &job.ID, Hook: "lifecycle", BatchNo: 1, TargetName: "web-01"}
	plain := store.NewDispatch{PoolID: p.ID, RunID: &run.ID, JobID: &job.ID}
	for i, c := range []struct {
		d    store.NewDispatch
		want error
	}{
		{vm, nil},
		{vm, store.ErrConflict},
		{store.NewDispatch{PoolID: p.ID, RunID: &run.ID, JobID: &job.ID, Hook: "lifecycle", BatchNo: 1, TargetName: "web-02"}, nil},
		{store.NewDispatch{PoolID: p.ID, RunID: &run.ID, JobID: &job.ID, Hook: "on_failure", TargetName: "web-01"}, nil},
		{plain, nil},
		{plain, store.ErrConflict},
	} {
		if _, err := store.CreateDispatch(ctx, pool, c.d); !errors.Is(err, c.want) {
			t.Errorf("insert %d: err = %v, want %v", i, err, c.want)
		}
	}
	ds, err := store.DispatchesOfRun(ctx, pool, run.ID)
	if err != nil || len(ds) != 4 {
		t.Fatalf("dispatches %+v, %v", ds, err)
	}
	if d := ds[0]; d.Hook != "lifecycle" || d.BatchNo != 1 || d.TargetName != "web-01" || *d.JobID != job.ID ||
		len(d.Outputs) != 0 || d.TimeoutMinutes != 60 || d.CancelTimeoutMinutes != 5 || d.CreatedAt.IsZero() || d.Status != "queued" {
		t.Fatalf("vm dispatch %+v", d)
	}
	if d := ds[3]; d.Hook != "job" || d.TargetName != "" || d.BatchNo != 0 {
		t.Fatalf("plain dispatch %+v", d)
	}
}

// TestDeletedTargetAgent covers KTD11: deleting an agent clears the agent and resource of its
// finished dispatches without tripping the unique key, and a finished row for a target whose agent
// was deleted after the snapshot still inserts, with no agent or resource.
func TestDeletedTargetAgent(t *testing.T) {
	pool := storetest.New(t)
	run, job := runWithJob(t, pool, "deployment")
	p := mustPool(t, pool, "p")
	mustEnvironment(t, pool, "platform", "production")
	tok := mustRegToken(t, pool, store.RegToken{Name: "t", AllowedPools: []string{"p"}, AllowedEnvironments: []string{"platform/production"}})
	agents := map[string]int64{}
	for _, name := range []string{"web-01", "web-02"} {
		r, _ := mustRegister(t, pool, tok, name, "p", env("production", "web"))
		agents[name] = r.AgentID
	}
	var resource int64
	if err := pool.QueryRow(ctx, "SELECT id FROM environment_resources WHERE agent_id = $1", agents["web-01"]).Scan(&resource); err != nil {
		t.Fatal(err)
	}
	for _, hook := range []string{"lifecycle", "on_failure"} {
		id, err := store.CreateDispatch(ctx, pool, store.NewDispatch{PoolID: p.ID, RunID: &run.ID, JobID: &job.ID, Hook: hook,
			BatchNo: 1, PinnedAgentID: ptr(agents["web-01"]), EnvironmentResourceID: &resource, TargetName: "web-01"})
		if err != nil {
			t.Fatal(err)
		}
		pool.Exec(ctx, "UPDATE dispatches SET status = 'finished', result = 'Failed', agent_id = pinned_agent_id WHERE id = $1", id)
	}
	for _, name := range []string{"web-01", "web-02"} {
		if err := store.InTx(ctx, pool, func(tx pgx.Tx) error { return store.DeleteAgent(ctx, tx, agents[name]) }); err != nil {
			t.Fatal(err)
		}
	}
	id, err := store.InsertFinished(ctx, pool, store.NewDispatch{PoolID: p.ID, RunID: &run.ID, JobID: &job.ID, Hook: "lifecycle",
		BatchNo: 2, TargetName: "web-02"}, "Skipped", protocol.Issue{Type: "warning", Message: "batch 1 failed"})
	if err != nil {
		t.Fatal(err)
	}
	ds, _ := store.DispatchesOfRun(ctx, pool, run.ID)
	for _, d := range ds[:2] {
		if d.TargetName != "web-01" || d.PinnedAgentID != nil || d.AgentID != nil || d.EnvironmentResourceID != nil || *d.Result != "Failed" {
			t.Errorf("dispatch of the deleted agent %+v", d)
		}
	}
	if d := ds[2]; d.ID != id || d.Status != "finished" || *d.Result != "Skipped" || d.FinishedAt == nil || d.BatchNo != 2 ||
		d.TargetName != "web-02" || len(d.Issues) != 1 || d.Issues[0].Message != "batch 1 failed" {
		t.Fatalf("finished row %+v", d)
	}
}

// TestCancelQueuedAndFlagRunning covers KTD3 step 4: a cancel finishes only queued dispatches,
// and flags a running one once.
func TestCancelQueuedAndFlagRunning(t *testing.T) {
	pool := storetest.New(t)
	run, _ := runWithJob(t, pool, "job")
	p := mustPool(t, pool, "p")
	tok := mustRegToken(t, pool, store.RegToken{Name: "t", AllowedPools: []string{"p"}})
	r, _ := mustRegister(t, pool, tok, "a", "p")
	queued, _ := store.CreateDispatch(ctx, pool, store.NewDispatch{PoolID: p.ID, RunID: &run.ID})
	other, _ := store.CreateDispatch(ctx, pool, store.NewDispatch{PoolID: p.ID, RunID: &run.ID})
	running := runningDispatch(t, pool, p.ID, r.AgentID)

	if n, err := store.CancelQueued(ctx, pool, []int64{queued, running}, "the run was canceled"); err != nil || n != 1 {
		t.Fatalf("canceled %d, %v; want 1", n, err)
	}
	if d := mustDispatch(t, pool, queued); d.Status != "finished" || *d.Result != protocol.Canceled || d.FinishedAt == nil ||
		d.Issues[0] != (protocol.Issue{Type: "warning", Message: "the run was canceled"}) {
		t.Fatalf("canceled %+v", d)
	}
	if d := mustDispatch(t, pool, running); d.Status != "running" || d.Result != nil {
		t.Fatalf("running dispatch changed by the cancel: %+v", d)
	}
	if d := mustDispatch(t, pool, other); d.Status != "queued" {
		t.Fatalf("dispatch not named: %+v", d)
	}

	if n, err := store.FlagRunning(ctx, pool, []int64{running, other}); err != nil || n != 1 {
		t.Fatalf("flagged %d, %v; want 1", n, err)
	}
	pool.Exec(ctx, "UPDATE dispatches SET cancel_requested_at = now() - interval '1 minute' WHERE id = $1", running)
	before := mustDispatch(t, pool, running).CancelRequestedAt
	if n, err := store.FlagRunning(ctx, pool, []int64{running}); err != nil || n != 0 {
		t.Fatalf("flagged again %d, %v", n, err)
	}
	if d := mustDispatch(t, pool, running); !d.CancelRequestedAt.Equal(*before) {
		t.Fatalf("flag moved from %v to %v", before, d.CancelRequestedAt)
	}
}

// TestExpireOutcomeHooks covers R17: a queued outcome hook past wait_until ends, on_failure as
// Skipped and on_success as Failed with AgentLost.
func TestExpireOutcomeHooks(t *testing.T) {
	pool := storetest.New(t)
	run, job := runWithJob(t, pool, "deployment")
	p := mustPool(t, pool, "p")
	now, _ := store.Now(ctx, pool)
	past, future := now.Add(-time.Minute), now.Add(time.Hour)
	create := func(hook, target string, until time.Time) int64 {
		t.Helper()
		id, err := store.CreateDispatch(ctx, pool, store.NewDispatch{PoolID: p.ID, RunID: &run.ID, JobID: &job.ID, Hook: hook,
			TargetName: target, WaitUntil: &until})
		if err != nil {
			t.Fatal(err)
		}
		return id
	}
	failure, success := create("on_failure", "web-01", past), create("on_success", "web-02", past)
	waiting, lifecycle := create("on_failure", "web-03", future), create("lifecycle", "web-04", past)
	if n, err := store.ExpireOutcomeHooks(ctx, pool, run.ID); err != nil || n != 2 {
		t.Fatalf("expired %d, %v; want 2", n, err)
	}
	if d := mustDispatch(t, pool, failure); d.Status != "finished" || *d.Result != "Skipped" || d.Issues[0].Type != "warning" ||
		d.Issues[0].Code != protocol.IssueAgentLost {
		t.Errorf("on_failure %+v", d)
	}
	if d := mustDispatch(t, pool, success); d.Status != "finished" || *d.Result != protocol.Failed || d.Issues[0].Type != "error" ||
		d.Issues[0].Code != protocol.IssueAgentLost {
		t.Errorf("on_success %+v", d)
	}
	for _, id := range []int64{waiting, lifecycle} {
		if d := mustDispatch(t, pool, id); d.Status != "queued" {
			t.Errorf("dispatch %d expired: %+v", id, d)
		}
	}
}

func TestComplete(t *testing.T) {
	pool := storetest.New(t)
	p := mustPool(t, pool, "p")
	tok := mustRegToken(t, pool, store.RegToken{Name: "t", AllowedPools: []string{"p"}})
	r, _ := mustRegister(t, pool, tok, "a", "p")
	other, _ := mustRegister(t, pool, tok, "b", "p")
	d := runningDispatch(t, pool, p.ID, r.AgentID)
	jt, h := auth.NewJobToken()
	pool.Exec(ctx, "UPDATE dispatches SET job_token_hash = $2 WHERE id = $1", d, h)
	issues := []protocol.Issue{{Type: "error", Message: "boom"}}
	outputs := map[string]string{"meta.version": "1.2"}
	for _, c := range []struct {
		agent int64
		token string
	}{{r.AgentID, "mzj_wrong"}, {other.AgentID, jt}} {
		if err := store.Complete(ctx, pool, d, c.agent, auth.Hash(c.token), protocol.Failed, issues, outputs); !errors.Is(err, store.ErrNotFound) {
			t.Fatalf("agent %d token %q: err = %v", c.agent, c.token, err)
		}
	}
	if err := store.Complete(ctx, pool, d, r.AgentID, h, protocol.Failed, issues, outputs); err != nil {
		t.Fatal(err)
	}
	got := mustDispatch(t, pool, d)
	if got.Status != "finished" || *got.Result != protocol.Failed || got.Issues[0].Message != "boom" || got.StartedAt == nil ||
		len(got.Outputs) != 1 || got.Outputs["meta.version"] != "1.2" {
		t.Fatalf("completed %+v", got)
	}
	if err := store.Complete(ctx, pool, d, r.AgentID, h, protocol.Failed, nil, nil); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("second complete: err = %v", err)
	}
}

// TestCompleteTimedOut covers R50: a Canceled result that only reports the dispatch's own timeout
// is stored as Failed with TimedOut; a run cancel, or a cancel asked before the timeout, keeps it.
func TestCompleteTimedOut(t *testing.T) {
	pool := storetest.New(t)
	p := mustPool(t, pool, "p")
	tok := mustRegToken(t, pool, store.RegToken{Name: "t", AllowedPools: []string{"p"}})
	r, _ := mustRegister(t, pool, tok, "a", "p")
	run, _ := runWithJob(t, pool, "job")
	canceled, err := createRun(t, pool, store.NewRun{PipelineID: run.PipelineID, Reason: "Manual", SourceBranch: "refs/heads/main"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.RequestRunCancel(ctx, pool, canceled.ID, nil); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		name            string
		run             *int64
		timeout, cancel string // timeout_at and cancel_requested_at from now; "": no cancel request
		want            string
	}{
		{"timed out, cancel asked by the watchdog", &run.ID, "-1 minute", "-30 seconds", protocol.Failed},
		{"timed out before the watchdog asked", &run.ID, "-1 minute", "", protocol.Failed},
		{"timed out, no run", nil, "-1 minute", "-30 seconds", protocol.Failed},
		{"timed out, run canceled", &canceled.ID, "-1 minute", "-30 seconds", protocol.Canceled},
		{"cancel asked before the timeout", &run.ID, "-1 minute", "-2 minutes", protocol.Canceled},
		{"not timed out", &run.ID, "1 minute", "", protocol.Canceled},
	} {
		id, err := store.CreateDispatch(ctx, pool, store.NewDispatch{PoolID: p.ID, RunID: c.run})
		if err != nil {
			t.Fatal(err)
		}
		_, h := auth.NewJobToken()
		if _, err := pool.Exec(ctx, `UPDATE dispatches SET status = 'running', agent_id = $2, claimed_at = now(),
			job_token_hash = $3, timeout_at = now() + $4::interval, cancel_requested_at = now() + nullif($5, '')::interval
			WHERE id = $1`, id, r.AgentID, h, c.timeout, c.cancel); err != nil {
			t.Fatal(err)
		}
		if err := store.Complete(ctx, pool, id, r.AgentID, h, protocol.Canceled, nil, nil); err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		d := mustDispatch(t, pool, id)
		timedOut := len(d.Issues) == 1 && d.Issues[0].Type == "error" && d.Issues[0].Code == protocol.IssueTimedOut
		if *d.Result != c.want || timedOut != (c.want == protocol.Failed) || len(d.Outputs) != 0 {
			t.Errorf("%s: %+v", c.name, d)
		}
	}
}

// claim claims, for agent with secret, the oldest dispatch among ids it may run and returns its id,
// or 0 when the claim finds none.
func claim(t *testing.T, pool *pgxpool.Pool, agent int64, secret string, ids ...int64) int64 {
	t.Helper()
	var msg json.RawMessage
	err := store.InTx(ctx, pool, func(tx pgx.Tx) error {
		token, h := auth.NewJobToken()
		c, err := store.Claim(ctx, tx, agent, auth.Hash(secret), ids, h, token)
		msg = c.Message
		return err
	})
	if errors.Is(err, store.ErrNotFound) {
		return 0
	}
	var job protocol.JobMessage
	if err == nil {
		err = json.Unmarshal(msg, &job)
	}
	if err != nil {
		t.Fatal(err)
	}
	return job.DispatchID
}

// candidates returns the ids QueuedCandidates offers agent in pool p.
func candidates(t *testing.T, pool *pgxpool.Pool, p, agent int64) []int64 {
	t.Helper()
	cs, err := store.QueuedCandidates(ctx, pool, p, agent, 100)
	if err != nil {
		t.Fatal(err)
	}
	var ids []int64
	for _, c := range cs {
		ids = append(ids, c.ID)
	}
	return ids
}

// TestClaimTargetMembership covers AE6 and R18: a dispatch with a target is offered and claimed only
// while its agent is still the target's resource, and the watchdog statement then fails it with
// TargetRemoved. A dispatch without a target is offered as before.
func TestClaimTargetMembership(t *testing.T) {
	pool := storetest.New(t)
	p := mustPool(t, pool, "p")
	mustEnvironment(t, pool, "platform", "production")
	tok := mustRegToken(t, pool, store.RegToken{Name: "t", AllowedPools: []string{"p"}, AllowedEnvironments: []string{"platform/production"}})
	agents, secrets, targets := map[string]int64{}, map[string]string{}, map[string]int64{}
	for _, name := range []string{"web-01", "web-02", "web-03"} {
		r, secret := mustRegister(t, pool, tok, name, "p", env("production"))
		beat(t, pool, secret, nil)
		var resource int64
		if err := pool.QueryRow(ctx, "SELECT id FROM environment_resources WHERE agent_id = $1", r.AgentID).Scan(&resource); err != nil {
			t.Fatal(err)
		}
		id, err := store.CreateDispatch(ctx, pool, store.NewDispatch{PoolID: p.ID, PinnedAgentID: &r.AgentID, Hook: "lifecycle",
			EnvironmentResourceID: &resource, TargetName: name})
		if err != nil {
			t.Fatal(err)
		}
		agents[name], secrets[name], targets[name] = r.AgentID, secret, id
	}
	plain, err := store.CreateDispatch(ctx, pool, store.NewDispatch{PoolID: p.ID})
	if err != nil {
		t.Fatal(err)
	}

	// Still the target's resource: offered and claimed.
	if got := candidates(t, pool, p.ID, agents["web-01"]); !slices.Equal(got, []int64{targets["web-01"], plain}) {
		t.Fatalf("web-01 offered %v, want [%d %d]", got, targets["web-01"], plain)
	}
	if got := claim(t, pool, agents["web-02"], secrets["web-02"], targets["web-02"], plain); got != targets["web-02"] {
		t.Fatalf("web-02 claimed %d, want its target %d", got, targets["web-02"])
	}

	// AE6: web-01 registers again without production. Before any watchdog pass, its target is
	// neither offered nor claimed.
	_, secrets["web-01"] = mustRegister(t, pool, tok, "web-01", "p")
	beat(t, pool, secrets["web-01"], nil)
	// web-03's resource row is deleted, which clears the dispatch's resource.
	if _, err := pool.Exec(ctx, "DELETE FROM environment_resources WHERE agent_id = $1", agents["web-03"]); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"web-01", "web-03"} {
		if d := mustDispatch(t, pool, targets[name]); d.EnvironmentResourceID != nil || d.TargetName != name {
			t.Fatalf("%s target %+v, want its resource cleared", name, d)
		}
		if got := candidates(t, pool, p.ID, agents[name]); !slices.Equal(got, []int64{plain}) {
			t.Errorf("%s offered %v, want only %d", name, got, plain)
		}
		if got := claim(t, pool, agents[name], secrets[name], targets[name]); got != 0 {
			t.Errorf("%s claimed its removed target %d", name, got)
		}
	}
	if got := claim(t, pool, agents["web-01"], secrets["web-01"], targets["web-01"], plain); got != plain {
		t.Fatalf("web-01 claimed %d, want the dispatch without a target %d", got, plain)
	}

	if n, err := store.FailTargetRemoved(ctx, pool); err != nil || n != 2 {
		t.Fatalf("failed %d, %v; want 2", n, err)
	}
	for _, name := range []string{"web-01", "web-03"} {
		if d := mustDispatch(t, pool, targets[name]); d.Status != "finished" || *d.Result != protocol.Failed ||
			d.Issues[0].Code != protocol.IssueTargetRemoved {
			t.Errorf("%s target %+v, want failed with TargetRemoved", name, d)
		}
	}
	if d := mustDispatch(t, pool, targets["web-02"]); d.Status != "running" {
		t.Fatalf("claimed target %+v", d)
	}
}

// TestClaimForkRule covers AE14, R35 and KTD10: a fork run's dispatch is offered and claimed only
// by an agent that is a resource of no environment outside its stage's, and the watchdog statement
// fails one pinned to an agent the rule now bars. Other dispatches are claimed as before.
func TestClaimForkRule(t *testing.T) {
	pool := storetest.New(t)
	p := mustPool(t, pool, "p")
	staging := mustEnvironment(t, pool, "platform", "staging")
	mustEnvironment(t, pool, "platform", "production")
	tok := mustRegToken(t, pool, store.RegToken{Name: "t", AllowedPools: []string{"p"},
		AllowedEnvironments: []string{"platform/staging", "platform/production"}})
	agents, secrets := map[string]int64{}, map[string]string{}
	for name, envs := range map[string][]protocol.EnvironmentRequest{"b-01": nil, "web-01": nil,
		"s-01": {env("staging")}, "s-02": {env("staging"), env("production")}} {
		r, secret := mustRegister(t, pool, tok, name, "p", envs...)
		beat(t, pool, secret, nil)
		agents[name], secrets[name] = r.AgentID, secret
	}
	queue := func(d store.NewDispatch) int64 {
		t.Helper()
		d.PoolID = p.ID
		id, err := store.CreateDispatch(ctx, pool, d)
		if err != nil {
			t.Fatal(err)
		}
		return id
	}
	job := queue(store.NewDispatch{ForkEnvironments: []int64{}})

	// AE14: web-01 registers into production while the fork job is queued.
	if got := candidates(t, pool, p.ID, agents["web-01"]); !slices.Equal(got, []int64{job}) {
		t.Fatalf("web-01 before joining production offered %v, want [%d]", got, job)
	}
	_, secrets["web-01"] = mustRegister(t, pool, tok, "web-01", "p", env("production"))
	beat(t, pool, secrets["web-01"], nil)
	if got := candidates(t, pool, p.ID, agents["web-01"]); len(got) != 0 {
		t.Fatalf("web-01 in production offered %v", got)
	}
	if got := claim(t, pool, agents["web-01"], secrets["web-01"], job); got != 0 {
		t.Fatalf("web-01 in production claimed the fork job %d", got)
	}
	if got := candidates(t, pool, p.ID, agents["b-01"]); !slices.Equal(got, []int64{job}) {
		t.Fatalf("b-01 offered %v, want [%d]", got, job)
	}
	if got := claim(t, pool, agents["b-01"], secrets["b-01"], job); got != job {
		t.Fatalf("b-01 claimed %d, want the fork job %d", got, job)
	}

	// A dispatch of any other run is claimed by an environment's agent as before.
	plain := queue(store.NewDispatch{})
	if got := claim(t, pool, agents["web-01"], secrets["web-01"], plain); got != plain {
		t.Fatalf("web-01 claimed %d, want the dispatch of a run not from a fork %d", got, plain)
	}

	// A fork deployment to staging: s-02 is also in production, s-01 is not.
	deploy := queue(store.NewDispatch{ForkEnvironments: []int64{staging.ID}, Hook: "lifecycle"})
	if got := claim(t, pool, agents["s-02"], secrets["s-02"], deploy); got != 0 {
		t.Fatalf("s-02, also in production, claimed the fork deployment %d", got)
	}
	if got := claim(t, pool, agents["s-01"], secrets["s-01"], deploy); got != deploy {
		t.Fatalf("s-01 claimed %d, want the fork deployment %d", got, deploy)
	}

	// The watchdog fails a queued fork dispatch pinned to an agent that joined another environment,
	// and leaves an unpinned one and one pinned to an allowed agent queued.
	pinned := queue(store.NewDispatch{ForkEnvironments: []int64{staging.ID}, Hook: "lifecycle", PinnedAgentID: ptr(agents["s-02"])})
	allowed := queue(store.NewDispatch{ForkEnvironments: []int64{staging.ID}, Hook: "lifecycle", PinnedAgentID: ptr(agents["s-01"])})
	unpinned := queue(store.NewDispatch{ForkEnvironments: []int64{}})
	if n, err := store.FailTargetRemoved(ctx, pool); err != nil || n != 1 {
		t.Fatalf("failed %d, %v; want 1", n, err)
	}
	if d := mustDispatch(t, pool, pinned); d.Status != "finished" || *d.Result != protocol.Failed ||
		d.Issues[0].Code != protocol.IssueTargetRemoved || !strings.Contains(d.Issues[0].Message, "for a run from a fork") {
		t.Fatalf("pinned to a barred agent %+v, want failed with the fork rule named", d)
	}
	for _, id := range []int64{allowed, unpinned} {
		if d := mustDispatch(t, pool, id); d.Status != "queued" {
			t.Fatalf("dispatch %+v, want queued", d)
		}
	}
}

// TestClaimPlainJobRule covers ADR 0074: a dispatch without a target is offered and claimed only by
// an agent that is a resource of no environment outside its stage's, unless its pool allows plain
// jobs, which never lifts the fork rule.
func TestClaimPlainJobRule(t *testing.T) {
	pool := storetest.New(t)
	p := mustPool(t, pool, "p")
	staging := mustEnvironment(t, pool, "platform", "staging")
	mustEnvironment(t, pool, "platform", "production")
	tok := mustRegToken(t, pool, store.RegToken{Name: "t", AllowedPools: []string{"p"},
		AllowedEnvironments: []string{"platform/staging", "platform/production"}})
	agents, secrets := map[string]int64{}, map[string]string{}
	add := func(name string, envs ...protocol.EnvironmentRequest) {
		t.Helper()
		r, secret := mustRegister(t, pool, tok, name, "p", envs...)
		beat(t, pool, secret, nil)
		agents[name], secrets[name] = r.AgentID, secret
	}
	add("s-01", env("staging"))
	add("s-02", env("staging"), env("production"))
	has := func(want bool, envs []int64, fork bool) {
		t.Helper()
		if ok, err := store.PoolHasAgentFor(ctx, pool, p.ID, envs, fork); err != nil || ok != want {
			t.Errorf("PoolHasAgentFor(%v, fork %v) = %v, %v; want %v", envs, fork, ok, err, want)
		}
	}
	// takes queues d and checks who of the agents is offered it and may claim it.
	takes := func(what string, d store.NewDispatch, want ...string) {
		t.Helper()
		d.PoolID = p.ID
		var offered, claimed []string
		for _, name := range slices.Sorted(maps.Keys(agents)) {
			id, err := store.CreateDispatch(ctx, pool, d)
			if err != nil {
				t.Fatal(err)
			}
			if len(candidates(t, pool, p.ID, agents[name])) == 1 {
				offered = append(offered, name)
			}
			if claim(t, pool, agents[name], secrets[name], id) == id {
				claimed = append(claimed, name)
			}
			if _, err := pool.Exec(ctx, "DELETE FROM dispatches WHERE id = $1", id); err != nil {
				t.Fatal(err)
			}
		}
		if !slices.Equal(offered, want) || !slices.Equal(claimed, want) {
			t.Errorf("%s: offered to %v and claimed by %v, want %v", what, offered, claimed, want)
		}
	}
	plain := store.NewDispatch{StageEnvironments: []int64{}}
	fork := store.NewDispatch{StageEnvironments: []int64{}, ForkEnvironments: []int64{}}

	has(false, []int64{}, false)
	has(true, []int64{staging.ID}, false)
	takes("a plain job in a pool of environment agents", plain)
	add("b-01")
	has(true, []int64{}, false)
	takes("a plain job", plain, "b-01")
	takes("a job of a stage that deploys to staging", store.NewDispatch{StageEnvironments: []int64{staging.ID}}, "b-01", "s-01")
	takes("a job queued before migration 0080", store.NewDispatch{}, "b-01", "s-01", "s-02")

	// A target's own agent takes it, whatever other environment it serves.
	var resource int64
	if err := pool.QueryRow(ctx, "SELECT id FROM environment_resources WHERE agent_id = $1 AND environment_id = $2",
		agents["s-02"], staging.ID).Scan(&resource); err != nil {
		t.Fatal(err)
	}
	takes("a staging target on a machine shared with production", store.NewDispatch{StageEnvironments: []int64{staging.ID},
		Hook: "lifecycle", PinnedAgentID: ptr(agents["s-02"]), EnvironmentResourceID: &resource, TargetName: "s-02"}, "s-02")

	if err := store.SetPoolPlainJobs(ctx, pool, p.ID, true); err != nil {
		t.Fatal(err)
	}
	takes("a plain job in a pool that allows them", plain, "b-01", "s-01", "s-02")
	takes("a fork run's job in a pool that allows plain jobs", fork, "b-01")
	if _, err := pool.Exec(ctx, "DELETE FROM agents WHERE id = $1", agents["b-01"]); err != nil {
		t.Fatal(err)
	}
	has(true, []int64{}, false)
	has(false, []int64{}, true)
}

// TestClaimPoolProject covers ADR 0075: a dispatch of a run is offered, and claimed, only while its
// pool serves the run's project, and the watchdog statement fails one whose pool stopped doing so.
func TestClaimPoolProject(t *testing.T) {
	pool := storetest.New(t)
	p := mustPool(t, pool, "p")
	const project = "platform"
	run, err := createRun(t, pool, store.NewRun{PipelineID: runPipeline(t, pool).ID, Reason: "Manual", SourceBranch: "refs/heads/main"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.CreateProject(ctx, pool, "other"); err != nil {
		t.Fatal(err)
	}
	tok := mustRegToken(t, pool, store.RegToken{Name: "t", AllowedPools: []string{"p"}})
	r, secret := mustRegister(t, pool, tok, "a-1", "p")
	beat(t, pool, secret, nil)
	id, err := store.CreateDispatch(ctx, pool, store.NewDispatch{PoolID: p.ID, RunID: &run.ID, StageEnvironments: []int64{}})
	if err != nil {
		t.Fatal(err)
	}
	limit := func(all, serves bool, projects ...string) {
		t.Helper()
		if err := store.SetPoolProjects(ctx, pool, p.ID, all, projects); err != nil {
			t.Fatal(err)
		}
		if name, ok, err := store.PoolServes(ctx, pool, p.ID, project); err != nil || name != "p" || ok != serves {
			t.Fatalf("PoolServes = %q, %v, %v; want p, %v", name, ok, err, serves)
		}
		if got := candidates(t, pool, p.ID, r.AgentID); (len(got) == 1) != serves {
			t.Fatalf("limited to %v: offered %v", projects, got)
		}
	}
	limit(true, true)
	limit(false, true, project, "other")
	if n, err := store.FailPoolNotAllowed(ctx, pool); err != nil || n != 0 {
		t.Fatalf("failed %d, %v; want 0", n, err)
	}
	limit(false, false, "other")
	if got := claim(t, pool, r.AgentID, secret, id); got != 0 {
		t.Fatalf("a-1 claimed %d of a project its pool does not serve", got)
	}
	if n, err := store.FailPoolNotAllowed(ctx, pool); err != nil || n != 1 {
		t.Fatalf("failed %d, %v; want 1", n, err)
	}
	if d := mustDispatch(t, pool, id); d.Status != "finished" || d.Issues[0].Code != protocol.IssuePoolNotAllowed {
		t.Fatalf("dispatch %+v, want failed with PoolNotAllowed", d)
	}

	// A deleted project leaves the pool, which then serves fewer projects, never all of them.
	if _, err := pool.Exec(ctx, "DELETE FROM projects WHERE name = 'other'"); err != nil {
		t.Fatal(err)
	}
	if now, err := store.PoolByID(ctx, pool, p.ID); err != nil || now.AllProjects || len(now.Projects) != 0 {
		t.Fatalf("pool %+v, %v; want one for no project", now, err)
	}
}

// TestRegisterWaitsForClaim covers R35's ordering: a registration that commits while a claim
// holds the agent row waits for it, then fails the claimed work as any re-registration does.
func TestRegisterWaitsForClaim(t *testing.T) {
	pool := storetest.New(t)
	p := mustPool(t, pool, "p")
	mustEnvironment(t, pool, "platform", "production")
	tok := mustRegToken(t, pool, store.RegToken{Name: "t", AllowedPools: []string{"p"}, AllowedEnvironments: []string{"platform/production"}})
	r, secret := mustRegister(t, pool, tok, "web-01", "p")
	beat(t, pool, secret, nil)
	job, err := store.CreateDispatch(ctx, pool, store.NewDispatch{PoolID: p.ID, ForkEnvironments: []int64{}})
	if err != nil {
		t.Fatal(err)
	}

	tx, err := pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback(ctx)
	token, h := auth.NewJobToken()
	if _, err := store.Claim(ctx, tx, r.AgentID, auth.Hash(secret), []int64{job}, h, token); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() {
		_, _, err := register(pool, tok, "web-01", "p", env("production"))
		done <- err
	}()
	select {
	case err := <-done:
		t.Fatalf("the registration committed while the claim held the agent row: %v", err)
	case <-time.After(300 * time.Millisecond):
	}
	if err := tx.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if d := mustDispatch(t, pool, job); d.Status != "finished" || *d.Result != protocol.Failed || d.Issues[0].Code != protocol.IssueAgentLost {
		t.Fatalf("claimed fork job %+v, want failed by the registration", d)
	}
}

// TestHeartbeatCanceledClaim covers AE18 and R51: a lost claim that never started is requeued
// unless it or its run was asked to cancel; then it ends Canceled and no agent can claim it.
func TestHeartbeatCanceledClaim(t *testing.T) {
	pool := storetest.New(t)
	p := mustPool(t, pool, "p")
	tok := mustRegToken(t, pool, store.RegToken{Name: "t", AllowedPools: []string{"p"}})
	a, secret := mustRegister(t, pool, tok, "a", "p")
	b, other := mustRegister(t, pool, tok, "b", "p")
	beat(t, pool, other, nil)
	run, _ := runWithJob(t, pool, "job")
	lost := func(id int64, flagged bool) {
		t.Helper()
		if _, err := pool.Exec(ctx, `UPDATE dispatches SET status = 'running', agent_id = $2, claimed_at = now() - interval '40 seconds',
			timeout_at = now() + interval '1 hour', cancel_requested_at = CASE WHEN $3 THEN now() END
			WHERE id = $1`, id, a.AgentID, flagged); err != nil {
			t.Fatal(err)
		}
		beat(t, pool, secret, nil)
	}
	d, err := store.CreateDispatch(ctx, pool, store.NewDispatch{PoolID: p.ID, RunID: &run.ID})
	if err != nil {
		t.Fatal(err)
	}

	lost(d, false)
	if got := mustDispatch(t, pool, d); got.Status != "queued" || got.AgentID != nil {
		t.Fatalf("lost claim of a run without a cancel request %+v, want requeued", got)
	}

	if _, err := store.RequestRunCancel(ctx, pool, run.ID, nil); err != nil {
		t.Fatal(err)
	}
	lost(d, false)
	got := mustDispatch(t, pool, d)
	if got.Status != "finished" || *got.Result != protocol.Canceled || got.StartedAt != nil || len(got.Issues) != 1 ||
		got.Issues[0].Type != "warning" {
		t.Fatalf("lost claim of a canceled run %+v, want Canceled", got)
	}
	if id := claim(t, pool, b.AgentID, other, d); id != 0 {
		t.Fatalf("agent b claimed the canceled dispatch %d", id)
	}

	// A dispatch asked to cancel without a run is canceled too.
	flagged, err := store.CreateDispatch(ctx, pool, store.NewDispatch{PoolID: p.ID})
	if err != nil {
		t.Fatal(err)
	}
	lost(flagged, true)
	if got := mustDispatch(t, pool, flagged); got.Status != "finished" || *got.Result != protocol.Canceled {
		t.Fatalf("lost claim asked to cancel %+v, want Canceled", got)
	}
}

// TestHeartbeatRequeueCap covers AE11 and R40: a claim requeued 3 times without starting fails
// AgentLost on its fourth loss; a canceled run's claim still ends Canceled; a started lost claim
// keeps its message.
func TestHeartbeatRequeueCap(t *testing.T) {
	pool := storetest.New(t)
	p := mustPool(t, pool, "p")
	tok := mustRegToken(t, pool, store.RegToken{Name: "t", AllowedPools: []string{"p"}})
	a, secret := mustRegister(t, pool, tok, "a", "p")
	lose := func(id int64) store.Dispatch {
		t.Helper()
		if _, err := pool.Exec(ctx, `UPDATE dispatches SET status = 'running', agent_id = $2, claimed_at = now() - interval '40 seconds',
			timeout_at = now() + interval '1 hour' WHERE id = $1`, id, a.AgentID); err != nil {
			t.Fatal(err)
		}
		beat(t, pool, secret, nil)
		return mustDispatch(t, pool, id)
	}
	requeues := func(id int64) (n int) {
		pool.QueryRow(ctx, "SELECT requeues FROM dispatches WHERE id = $1", id).Scan(&n)
		return n
	}
	d, err := store.CreateDispatch(ctx, pool, store.NewDispatch{PoolID: p.ID})
	if err != nil {
		t.Fatal(err)
	}
	for i := 1; i <= 3; i++ {
		if got := lose(d); got.Status != "queued" || requeues(d) != i {
			t.Fatalf("loss %d: %+v, requeues %d", i, got, requeues(d))
		}
	}
	if got := lose(d); got.Status != "finished" || *got.Result != protocol.Failed || len(got.Issues) != 1 ||
		got.Issues[0].Code != protocol.IssueAgentLost || got.Issues[0].Message != "the job was claimed 4 times and never started" {
		t.Fatalf("fourth loss %+v", got)
	}

	run, _ := runWithJob(t, pool, "job")
	canceled, _ := store.CreateDispatch(ctx, pool, store.NewDispatch{PoolID: p.ID, RunID: &run.ID})
	pool.Exec(ctx, "UPDATE dispatches SET requeues = 3 WHERE id = $1", canceled)
	store.RequestRunCancel(ctx, pool, run.ID, nil)
	if got := lose(canceled); *got.Result != protocol.Canceled {
		t.Fatalf("canceled run's claim %+v", got)
	}

	started, _ := store.CreateDispatch(ctx, pool, store.NewDispatch{PoolID: p.ID})
	pool.Exec(ctx, "UPDATE dispatches SET requeues = 3, started_at = now() - interval '40 seconds' WHERE id = $1", started)
	if got := lose(started); got.Issues[0].Message != "the agent stopped reporting the job before it finished" {
		t.Fatalf("started lost claim %+v", got)
	}
}

// TestCompleteNUL covers R46: NUL in complete's issues and outputs is replaced, not refused.
func TestCompleteNUL(t *testing.T) {
	pool := storetest.New(t)
	k := reporting(t, pool, nil, 1)
	if err := store.Complete(ctx, pool, k.Dispatch, k.Agent, k.TokenHash, protocol.Failed,
		[]protocol.Issue{{Type: "error", Message: "a\x00b"}}, map[string]string{"s.v": "c\x00d"}); err != nil {
		t.Fatal(err)
	}
	if d := mustDispatch(t, pool, k.Dispatch); d.Issues[0].Message != "a�b" || d.Outputs["s.v"] != "c�d" {
		t.Fatalf("completed %+v", d)
	}
}

// TestClaimHeader covers ADR 0026 and TD-123: the claim keeps a header of the pool and agent on the
// dispatch, with the image only when the job has a container, and it outlives the agent.
func TestClaimHeader(t *testing.T) {
	pool := storetest.New(t)
	p := mustPool(t, pool, "linux")
	tok := mustRegToken(t, pool, store.RegToken{Name: "t", AllowedPools: []string{"linux"}})
	r, secret := mustRegister(t, pool, tok, "agent-01", "linux")
	beat(t, pool, secret, nil)
	plain, err := store.CreateDispatch(ctx, pool, store.NewDispatch{PoolID: p.ID})
	if err != nil {
		t.Fatal(err)
	}
	boxed, err := store.CreateDispatch(ctx, pool, store.NewDispatch{PoolID: p.ID, Message: map[string]any{"container": map[string]any{"image": "alpine:3"}}})
	if err != nil {
		t.Fatal(err)
	}
	if d, _ := store.DispatchByID(ctx, pool, plain); d.Header != nil {
		t.Fatalf("a queued dispatch has a header: %s", d.Header)
	}
	if claim(t, pool, r.AgentID, secret, plain) != plain || claim(t, pool, r.AgentID, secret, boxed) != 0 {
		t.Fatal("the agent runs one dispatch at a time")
	}
	header := func(id int64) map[string]any {
		t.Helper()
		d, err := store.DispatchByID(ctx, pool, id)
		if err != nil {
			t.Fatal(err)
		}
		var h map[string]any
		if err := json.Unmarshal(d.Header, &h); err != nil {
			t.Fatalf("header %q: %v", d.Header, err)
		}
		return h
	}
	var caps int
	if err := pool.QueryRow(ctx, "SELECT (SELECT count(*) FROM jsonb_object_keys(system_capabilities || user_capabilities)) FROM agents WHERE id = $1",
		r.AgentID).Scan(&caps); err != nil {
		t.Fatal(err)
	}
	h := header(plain)
	if h["pool"] != "linux" || h["agent"] != "agent-01" || h["agentId"] != float64(r.AgentID) || h["os"] != "Linux" || h["arch"] != "X64" ||
		h["agentVersion"] != "dev" || h["capabilities"] != float64(caps) || caps < 1 {
		t.Fatalf("header %v", h)
	}
	if _, ok := h["image"]; ok {
		t.Fatalf("a job without a container has an image: %v", h)
	}
	if _, err := pool.Exec(ctx, "UPDATE dispatches SET status = 'finished', result = 'Succeeded', finished_at = now() WHERE id = $1", plain); err != nil {
		t.Fatal(err)
	}
	if claim(t, pool, r.AgentID, secret, boxed) != boxed {
		t.Fatal("the next dispatch was not claimed")
	}
	if h := header(boxed); h["image"] != "alpine:3" {
		t.Fatalf("header of a container job %v", h)
	}
	if _, err := pool.Exec(ctx, "UPDATE dispatches SET status = 'finished', result = 'Succeeded', finished_at = now() WHERE id = $1", boxed); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, "UPDATE dispatches SET agent_id = NULL WHERE id = $1", plain); err != nil {
		t.Fatal(err)
	}
	if h := header(plain); h["agent"] != "agent-01" {
		t.Fatalf("the header lost its agent: %v", h)
	}
}
