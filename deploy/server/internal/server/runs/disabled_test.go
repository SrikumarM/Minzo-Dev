// SPDX-License-Identifier: Apache-2.0

package runs

import (
	"errors"
	"fmt"
	"testing"

	"github.com/batikair/pipelines/internal/pipeline/schema"
	"github.com/batikair/pipelines/internal/server/gitprovider"
	"github.com/batikair/pipelines/internal/server/store"
	"github.com/jackc/pgx/v5"
)

// setEnabled disables or resumes pipeline id directly, as POST .../disable and .../resume do.
func (f *fixture) setEnabled(id int64, enabled bool) {
	f.t.Helper()
	if _, err := f.pool.Exec(ctx, "UPDATE pipelines SET enabled = $2 WHERE id = $1", id, enabled); err != nil {
		f.t.Fatal(err)
	}
}

// TestDisabledIgnoresTriggers: a disabled pipeline starts no run from a push, a pull request, a
// schedule, a repository resource trigger or a pipeline-completion trigger, and every event is
// handled without error (no retry). After resume a new push starts a run; missed ones are not
// replayed.
func TestDisabledIgnoresTriggers(t *testing.T) {
	f := newFixture(t)
	w := f.worker()
	lib := f.host.Repo(t, "team/lib")
	lib.Commit("main", "v1", map[string]string{"a.txt": "1"})
	repo := f.host.Repo(t, "team/app")
	head := repo.Commit("main", "add", map[string]string{
		"pipeline.yml": "resources:\n  repositories:\n    - repository: lib\n      name: team/lib\n      trigger: [main]\n" + minimal,
		"down.yml":     "resources:\n  pipelines:\n    - pipeline: build\n      source: up\n      trigger: true\n" + minimal,
		"up.yml":       minimal})
	app := f.pipelineAt("app", "team/app.git", "pipeline.yml")
	up := f.pipelineAt("up", "team/app.git", "up.yml")
	down := f.pipelineAt("down", "team/app.git", "down.yml")
	f.refresh(w, app, down)
	f.setEnabled(app.ID, false)
	f.setEnabled(down.ID, false)

	// push and pull request on its own repository
	f.push(app.RepositoryID, "refs/heads/main", repo.Commit("main", "next", map[string]string{"x.txt": "1"}))
	f.record(app.RepositoryID, gitprovider.Sighting{Change: gitprovider.Change{Kind: gitprovider.ChangePull,
		Pull: gitprovider.PullRequest{Number: 3, Head: head, Source: "refs/heads/feature", Target: "refs/heads/main"}}})
	drain(t, w)
	// a repository resource trigger
	libRepo, err := store.RepositoryByPath(ctx, f.pool, f.conn.ID, "team/lib")
	if err != nil {
		t.Fatal(err)
	}
	f.push(libRepo.ID, "refs/heads/main", lib.Commit("main", "v2", map[string]string{"a.txt": "2"}))
	// a schedule
	f.fire(app.ID, schema.Schedule{Cron: "0 2 * * *", Always: true}, "02:00")
	drain(t, w)
	// a pipeline-completion trigger: up stays enabled and finishes, down is disabled
	if err := store.InTx(ctx, f.pool, func(tx pgx.Tx) error {
		run, err := store.CreateRun(ctx, tx, store.NewRun{PipelineID: up.ID, Reason: "Manual", SourceBranch: "refs/heads/main",
			SourceSHA: head, Result: "Succeeded"})
		if err != nil {
			return err
		}
		return Finished(ctx, tx, run.ID)
	}); err != nil {
		t.Fatal(err)
	}
	drain(t, w)

	if n := len(f.runsOf(app.ID)) + len(f.runsOf(down.ID)); n != 0 {
		t.Fatalf("disabled pipelines started %d runs: %s / %s", n, summary(f.runsOf(app.ID)), summary(f.runsOf(down.ID)))
	}
	if n := countRows(t, f, "SELECT count(*) FROM trigger_events WHERE processed_at IS NULL OR last_error IS NOT NULL"); n != 0 {
		t.Errorf("%d trigger events unprocessed or failed", n)
	}

	// The store refuses a run of a disabled pipeline whatever starts it.
	err = store.InTx(ctx, f.pool, func(tx pgx.Tx) error {
		_, err := store.CreateRun(ctx, tx, store.NewRun{PipelineID: app.ID, Reason: "Manual", SourceBranch: "refs/heads/main", SourceSHA: head})
		return err
	})
	if !errors.Is(err, store.ErrPipelineDisabled) {
		t.Fatalf("CreateRun on a disabled pipeline: %v", err)
	}

	f.setEnabled(app.ID, true)
	next := repo.Commit("main", "after resume", map[string]string{"y.txt": "1"})
	f.push(app.RepositoryID, "refs/heads/main", next)
	drain(t, w)
	if got := summary(f.runsOf(app.ID)); got != fmt.Sprintf("IndividualCI@refs/heads/main@%.7s queued", next) {
		t.Fatalf("after resume: runs %s, want only the new push", got)
	}
}

func countRows(t *testing.T, f *fixture, sql string, args ...any) int {
	t.Helper()
	var n int
	if err := f.pool.QueryRow(ctx, sql, args...).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}
