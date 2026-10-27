// SPDX-License-Identifier: Apache-2.0

package store_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/batikair/pipelines/internal/server/store"
	"github.com/batikair/pipelines/internal/server/store/storetest"
	"github.com/jackc/pgx/v5/pgxpool"
)

func statusKey(p store.Pipeline, sha string, pull int) store.StatusKey {
	return store.StatusKey{ConnectionID: p.ConnectionID, RepositoryID: p.RepositoryID, PipelineID: p.ID, SHA: sha,
		StatusName: p.StatusName, PullNumber: pull}
}

func upsertStatus(t *testing.T, db store.DB, k store.StatusKey, v store.StatusValue) bool {
	t.Helper()
	changed, err := store.UpsertStatus(ctx, db, k, v)
	if err != nil {
		t.Fatal(err)
	}
	return changed
}

// statusOf returns the one outbox row run owns.
func statusOf(t *testing.T, db store.DB, run int64) store.StatusRow {
	t.Helper()
	rows, err := store.StatusesOfRun(ctx, db, run)
	if err != nil || len(rows) != 1 {
		t.Fatalf("statuses of run %d: %+v, %v", run, rows, err)
	}
	return rows[0]
}

// outboxRun creates a run of a new pipeline on a github connection.
func outboxRun(t *testing.T, pool *pgxpool.Pool) (store.Pipeline, store.Run) {
	t.Helper()
	p := runPipeline(t, pool)
	run, err := createRun(t, pool, store.NewRun{PipelineID: p.ID, Reason: "Manual", SourceBranch: "refs/heads/main", SourceSHA: "a"})
	if err != nil {
		t.Fatal(err)
	}
	return p, run
}

// TestUpsertStatus covers KTD15: only a new state or description raises the version, makes the row
// due and clears a stop, and a worker's lease stays.
func TestUpsertStatus(t *testing.T) {
	pool := storetest.New(t)
	p, run := outboxRun(t, pool)
	k := statusKey(p, "a", 0)
	v := store.StatusValue{RunID: &run.ID, State: "pending", Description: "Queued", Link: "https://ci.example/runs/1"}
	if !upsertStatus(t, pool, k, v) {
		t.Fatal("first upsert reports no change")
	}
	row := statusOf(t, pool, run.ID)
	if row.StateVersion != 1 || row.DeliveredVersion != 0 || row.State != "pending" || row.Description != "Queued" ||
		row.Link != v.Link || row.PullNumber != 0 || row.SHA != "a" || row.StatusName != "app" || row.ConnectionKind != "github" ||
		row.ConnectionURL != "https://git.example" || row.RepositoryPath != "platform/app" {
		t.Fatalf("inserted %+v", row)
	}
	if upsertStatus(t, pool, k, v) || statusOf(t, pool, run.ID).StateVersion != 1 {
		t.Fatal("an unchanged status raised the version")
	}
	// A new owner with the same state and description takes the row over without a new version.
	rerun, err := createRun(t, pool, store.NewRun{PipelineID: p.ID, Reason: "Manual", SourceBranch: "refs/heads/main", SourceSHA: "a"})
	if err != nil {
		t.Fatal(err)
	}
	owned := v
	owned.RunID, owned.Link, owned.Ref = &rerun.ID, "https://ci.example/runs/2", "main"
	if upsertStatus(t, pool, k, owned) {
		t.Fatal("a new owner alone reports a change")
	}
	if rows, err := store.StatusesOfRun(ctx, pool, run.ID); err != nil || len(rows) != 0 {
		t.Fatalf("the old owner still has %+v, %v", rows, err)
	}
	if row := statusOf(t, pool, rerun.ID); row.StateVersion != 1 || row.Link != owned.Link || row.Ref != "main" {
		t.Fatalf("after a new owner %+v", row)
	}
	if upsertStatus(t, pool, k, v) || statusOf(t, pool, run.ID).StateVersion != 1 {
		t.Fatal("the first owner did not take the row back without a new version")
	}

	pool.Exec(ctx, `UPDATE git_status_outbox SET stopped_at = now(), attempts = 3, first_failed_at = now(),
		claimed_until = now() + interval '1 minute', due_at = now() + interval '1 hour'`)
	held := statusOf(t, pool, run.ID).ClaimedUntil
	v.State, v.Description = "running", "Running"
	if !upsertStatus(t, pool, k, v) {
		t.Fatal("a changed status reports no change")
	}
	now, _ := store.Now(ctx, pool)
	row = statusOf(t, pool, run.ID)
	if row.StateVersion != 2 || row.State != "running" || row.StoppedAt != nil || row.Attempts != 0 || row.FirstFailedAt != nil ||
		row.DueAt.After(now) || row.ClaimedUntil == nil || !row.ClaimedUntil.Equal(*held) {
		t.Fatalf("after a change %+v", row)
	}
	// A new description alone is a change too.
	v.Description = "Waiting for approval: production"
	if !upsertStatus(t, pool, k, v) || statusOf(t, pool, run.ID).StateVersion != 3 {
		t.Fatal("a new description did not raise the version")
	}
}

// TestClaimStatus covers KTD16: concurrent claims take a row once, a lease expires, and a rate
// limited connection is skipped.
func TestClaimStatus(t *testing.T) {
	pool := storetest.New(t)
	p, run := outboxRun(t, pool)
	upsertStatus(t, pool, statusKey(p, "a", 0), store.StatusValue{RunID: &run.ID, State: "pending", Description: "Queued"})

	tx, err := pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback(ctx)
	s, err := store.ClaimStatus(ctx, tx, time.Minute)
	if err != nil || s.RunID == nil || *s.RunID != run.ID || s.Attempts != 1 || s.ClaimedUntil == nil {
		t.Fatalf("claimed %+v, %v", s, err)
	}
	wait, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	if _, err := store.ClaimStatus(wait, pool, time.Minute); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("claim while another holds the row: err = %v", err)
	}
	if err := tx.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := store.ClaimStatus(ctx, pool, time.Minute); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("claim during the lease: err = %v", err)
	}
	pool.Exec(ctx, "UPDATE git_status_outbox SET claimed_until = now() - interval '1 second'")
	if s, err := store.ClaimStatus(ctx, pool, time.Minute); err != nil || s.Attempts != 2 {
		t.Fatalf("after the lease: %+v, %v", s, err)
	}

	// A retry waits for its time and keeps the first failure.
	if err := store.RetryStatus(ctx, pool, s.ID, s.StateVersion, time.Hour, "503 Service Unavailable"); err != nil {
		t.Fatal(err)
	}
	if _, err := store.ClaimStatus(ctx, pool, time.Minute); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("claim before the retry time: err = %v", err)
	}
	first := statusOf(t, pool, run.ID).FirstFailedAt
	pool.Exec(ctx, "UPDATE git_status_outbox SET first_failed_at = first_failed_at - interval '1 hour'")
	store.RetryStatus(ctx, pool, s.ID, s.StateVersion, 0, "502 Bad Gateway")
	if row := statusOf(t, pool, run.ID); first == nil || row.ClaimedUntil != nil || row.LastError != "502 Bad Gateway" ||
		!row.FirstFailedAt.Equal(first.Add(-time.Hour)) {
		t.Fatalf("after two retries %+v", row)
	}

	// A rate limited connection is skipped; another connection's row is not.
	if err := store.RateLimitConnection(ctx, pool, p.ConnectionID, time.Hour); err != nil {
		t.Fatal(err)
	}
	if _, err := store.ClaimStatus(ctx, pool, time.Minute); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("claim on a rate limited connection: err = %v", err)
	}
	gl := mustConnection(t, pool, "platform", "gl", "gitlab", "https://gitlab.example", "webhook")
	lib := mustPipeline(t, pool, newPipeline("platform", "lib", mustRepository(t, pool, gl.ID, "platform/lib").ID, "lib"))
	upsertStatus(t, pool, statusKey(lib, "b", 0), store.StatusValue{State: "neutral", Description: "No changed path matched the filters"})
	if s, err := store.ClaimStatus(ctx, pool, time.Minute); err != nil || s.ConnectionID != gl.ID || s.RunID != nil {
		t.Fatalf("claim beside a rate limited connection: %+v, %v", s, err)
	}
}

// TestDeliveredStatus covers KTD16: a post marks the row delivered only for the version it posted.
func TestDeliveredStatus(t *testing.T) {
	pool := storetest.New(t)
	p, run := outboxRun(t, pool)
	k := statusKey(p, "a", 0)
	upsertStatus(t, pool, k, store.StatusValue{RunID: &run.ID, State: "pending", Description: "Queued"})
	s, err := store.ClaimStatus(ctx, pool, time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	// A newer state arrives while the post is under way.
	upsertStatus(t, pool, k, store.StatusValue{RunID: &run.ID, State: "succeeded", Description: "Succeeded"})
	if err := store.DeliveredStatus(ctx, pool, s.ID, s.StateVersion, "pending", "Queued"); err != nil {
		t.Fatal(err)
	}
	if row := statusOf(t, pool, run.ID); row.DeliveredVersion != 0 || row.ClaimedUntil != nil || row.DeliveredState != "pending" {
		t.Fatalf("after a stale delivery %+v", row)
	}
	s, err = store.ClaimStatus(ctx, pool, time.Minute)
	if err != nil || s.StateVersion != 2 || s.State != "succeeded" {
		t.Fatalf("the newer state is not due: %+v, %v", s, err)
	}
	if err := store.DeliveredStatus(ctx, pool, s.ID, s.StateVersion, "success", "Succeeded"); err != nil {
		t.Fatal(err)
	}
	if row := statusOf(t, pool, run.ID); row.DeliveredVersion != 2 || row.DeliveredState != "success" ||
		row.DeliveredDescription != "Succeeded" {
		t.Fatalf("delivered %+v", row)
	}
	if _, err := store.ClaimStatus(ctx, pool, time.Minute); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("claim of a delivered row: err = %v", err)
	}
	if err := store.DeliveredStatus(ctx, pool, 999, 1, "success", ""); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("missing row: err = %v", err)
	}
}

// TestStatusStopAndConnection covers R34 to R36: a stopped delivery shows on the connection, a
// replaced token makes it due again, and switching reporting off drops undelivered rows.
func TestStatusStopAndConnection(t *testing.T) {
	pool := storetest.New(t)
	p, run := outboxRun(t, pool)
	if st, err := store.ConnectionStatusState(ctx, pool, p.ConnectionID); err != nil || st != (store.StatusState{}) {
		t.Fatalf("no rows: %+v, %v", st, err)
	}
	upsertStatus(t, pool, statusKey(p, "a", 0), store.StatusValue{RunID: &run.ID, State: "failed", Description: "Failed: Build"})
	s, _ := store.ClaimStatus(ctx, pool, time.Minute)
	if err := store.StopStatus(ctx, pool, s.ID, s.StateVersion, "401 Bad credentials"); err != nil {
		t.Fatal(err)
	}
	if _, err := store.ClaimStatus(ctx, pool, time.Minute); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("claim of a stopped row: err = %v", err)
	}
	st, err := store.ConnectionStatusState(ctx, pool, p.ConnectionID)
	if err != nil || st.Stopped != 1 || st.LastError != "401 Bad credentials" || st.LastErrorAt == nil {
		t.Fatalf("status state %+v, %v", st, err)
	}
	if row := statusOf(t, pool, run.ID); row.StoppedAt == nil || row.ClaimedUntil != nil {
		t.Fatalf("stopped %+v", row)
	}

	if n, err := store.RequeueStoppedStatuses(ctx, pool, p.ConnectionID); err != nil || n != 1 {
		t.Fatalf("requeued %d, %v", n, err)
	}
	if s, err := store.ClaimStatus(ctx, pool, time.Minute); err != nil || s.Attempts != 1 || s.StoppedAt != nil {
		t.Fatalf("claim after the token was replaced: %+v, %v", s, err)
	}
	store.DeliveredStatus(ctx, pool, s.ID, s.StateVersion, "failure", "Failed: Build")
	upsertStatus(t, pool, statusKey(p, "b", 0), store.StatusValue{RunID: &run.ID, State: "pending", Description: "Queued"})
	if n, err := store.DeleteUndeliveredStatuses(ctx, pool, p.ConnectionID); err != nil || n != 1 {
		t.Fatalf("deleted %d undelivered rows, %v; want 1", n, err)
	}
	if row := statusOf(t, pool, run.ID); row.SHA != "a" {
		t.Fatalf("left %+v; want the delivered row", row)
	}
}

// TestDropDuePullStatuses covers docs/git-hosts.md section 5.4 rule 4: a newer head drops the
// undelivered pull request rows of older commits and keeps their commit rows.
func TestDropDuePullStatuses(t *testing.T) {
	pool := storetest.New(t)
	p, _ := outboxRun(t, pool)
	v := store.StatusValue{State: "succeeded", Description: "Succeeded"}
	for _, k := range []store.StatusKey{statusKey(p, "old", 7), statusKey(p, "new", 7), statusKey(p, "older", 7),
		statusKey(p, "old", 0), statusKey(p, "old", 8)} {
		upsertStatus(t, pool, k, v)
	}
	pool.Exec(ctx, "UPDATE git_status_outbox SET delivered_version = state_version WHERE sha = 'older'")
	if n, err := store.DropDuePullStatuses(ctx, pool, p.RepositoryID, 7, "new"); err != nil || n != 1 {
		t.Fatalf("dropped %d, %v; want 1", n, err)
	}
	var left []string
	rows, _ := pool.Query(ctx, "SELECT sha || '/' || pull_number FROM git_status_outbox ORDER BY id")
	for rows.Next() {
		var s string
		rows.Scan(&s)
		left = append(left, s)
	}
	if want := []string{"new/7", "older/7", "old/0", "old/8"}; len(left) != len(want) || left[0] != want[0] || left[1] != want[1] ||
		left[2] != want[2] || left[3] != want[3] {
		t.Fatalf("left %v, want %v", left, want)
	}
}

func TestUpsertNeutralPass(t *testing.T) {
	pool := storetest.New(t)
	p, _ := outboxRun(t, pool)
	if err := store.UpsertNeutralPass(ctx, pool, p.ID, 7, "a"); err != nil {
		t.Fatal(err)
	}
	pool.Exec(ctx, "UPDATE pull_neutral_passes SET created_at = now() - interval '1 hour'")
	if err := store.UpsertNeutralPass(ctx, pool, p.ID, 7, "a"); err != nil {
		t.Fatal(err)
	}
	var n int
	var fresh bool
	if err := pool.QueryRow(ctx, "SELECT count(*), bool_and(created_at > now() - interval '1 minute') FROM pull_neutral_passes").
		Scan(&n, &fresh); err != nil || n != 1 || !fresh {
		t.Fatalf("%d neutral passes, fresh %v, %v", n, fresh, err)
	}
}

// TestHousekeepingPrunesOutbox: rows delivered more than 30 days ago go; undelivered rows stay,
// however old.
func TestHousekeepingPrunesOutbox(t *testing.T) {
	pool := storetest.New(t)
	p, _ := outboxRun(t, pool)
	v := store.StatusValue{State: "succeeded", Description: "Succeeded"}
	for _, sha := range []string{"old", "recent", "stuck"} {
		upsertStatus(t, pool, statusKey(p, sha, 0), v)
	}
	pool.Exec(ctx, "UPDATE git_status_outbox SET delivered_version = state_version WHERE sha <> 'stuck'")
	pool.Exec(ctx, "UPDATE git_status_outbox SET updated_at = now() - interval '31 days' WHERE sha <> 'recent'")
	if err := store.DeleteExpired(ctx, pool, time.Hour); err != nil {
		t.Fatal(err)
	}
	var left []string
	rows, _ := pool.Query(ctx, "SELECT sha FROM git_status_outbox ORDER BY id")
	for rows.Next() {
		var s string
		rows.Scan(&s)
		left = append(left, s)
	}
	if len(left) != 2 || left[0] != "recent" || left[1] != "stuck" {
		t.Fatalf("left %v, want [recent stuck]", left)
	}
}

// A post that fails after a newer state was written neither delays nor stops the newer state.
func TestStaleFailureKeepsNewState(t *testing.T) {
	pool := storetest.New(t)
	p, run := outboxRun(t, pool)
	k := statusKey(p, "a", 0)
	upsertStatus(t, pool, k, store.StatusValue{RunID: &run.ID, State: "pending", Description: "Queued"})
	for _, fail := range []func(s store.StatusRow) error{
		func(s store.StatusRow) error {
			return store.RetryStatus(ctx, pool, s.ID, s.StateVersion, time.Hour, "503")
		},
		func(s store.StatusRow) error { return store.StopStatus(ctx, pool, s.ID, s.StateVersion, "401") },
	} {
		s, err := store.ClaimStatus(ctx, pool, time.Minute)
		if err != nil {
			t.Fatal(err)
		}
		upsertStatus(t, pool, k, store.StatusValue{RunID: &run.ID, State: "pending", Description: "Running " + s.Description})
		if err := fail(s); err != nil {
			t.Fatal(err)
		}
		if row, err := store.ClaimStatus(ctx, pool, time.Minute); err != nil || row.StateVersion != s.StateVersion+1 ||
			row.FirstFailedAt != nil {
			t.Fatalf("the newer state after a stale failure: %+v, %v", row, err)
		}
		pool.Exec(ctx, "UPDATE git_status_outbox SET claimed_until = NULL")
	}
}
