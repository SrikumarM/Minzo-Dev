// SPDX-License-Identifier: Apache-2.0

package gitprovider

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"minzo.dev/minzo/internal/server/store"
)

const publicURL = "https://ci.example/"

// statusEnv is a database with one reporting connection of a kind, its repository team/app and
// pipeline app on it.
type statusEnv struct {
	*recordEnv
	pipeline store.Pipeline
}

func newStatusEnv(t *testing.T, kind string) *statusEnv {
	t.Helper()
	e := &statusEnv{recordEnv: newRecordEnv(t, kind, "https://git.example", Auth{Token: testToken})}
	if _, err := e.pool.Exec(e.ctx, "UPDATE connections SET report_status = true"); err != nil {
		t.Fatal(err)
	}
	var err error
	e.pipeline, err = store.CreatePipeline(e.ctx, e.pool, store.NewPipeline{Project: "p", Name: "app", RepositoryID: e.repo,
		DefaultBranch: "main", YAMLPath: "pipeline.yml", StatusName: "app"})
	if err != nil {
		t.Fatal(err)
	}
	return e
}

// tx runs fn in a transaction of its own.
func (e *statusEnv) tx(fn func(tx pgx.Tx) error) {
	e.t.Helper()
	if err := store.InTx(e.ctx, e.pool, fn); err != nil {
		e.t.Fatal(err)
	}
}

// run creates r of the pipeline the way run creation does: pipeline lock, then the run.
func (e *statusEnv) run(r store.NewRun) store.Run {
	e.t.Helper()
	var run store.Run
	e.tx(func(tx pgx.Tx) (err error) {
		if _, err = store.LockPipeline(e.ctx, tx, e.pipeline.ID); err != nil {
			return err
		}
		run, err = store.CreateRun(e.ctx, tx, r)
		return err
	})
	return run
}

// push creates a queued push run of main on sha.
func (e *statusEnv) push(sha string) store.Run {
	return e.run(store.NewRun{PipelineID: e.pipeline.ID, Reason: "IndividualCI", SourceBranch: mainRef, SourceSHA: sha,
		Plan: map[string]any{}})
}

// pullRun creates a queued run of pull request n, from refs/heads/f, on sha.
func (e *statusEnv) pullRun(n int, sha string, fork bool) store.Run {
	return e.run(store.NewRun{PipelineID: e.pipeline.ID, Reason: "PullRequest", SourceBranch: fmt.Sprintf("refs/pull/%d/head", n),
		SourceSHA: sha, Plan: map[string]any{}, PullRequest: map[string]any{"number": n, "source": "refs/heads/f",
			"target": mainRef, "isFork": fork}})
}

// compileFailed creates the failed run of a pipeline that did not compile; pull 0 is a push.
func (e *statusEnv) compileFailed(pull int, sha string, fork bool) store.Run {
	r := store.NewRun{PipelineID: e.pipeline.ID, Result: "Failed", Reason: "IndividualCI", SourceBranch: mainRef, SourceSHA: sha}
	if pull > 0 {
		r.Reason, r.SourceBranch = "PullRequest", fmt.Sprintf("refs/pull/%d/head", pull)
		r.PullRequest = map[string]any{"number": pull, "source": "refs/heads/f", "target": mainRef, "isFork": fork}
	}
	return e.run(r)
}

// stages gives run stages named names, in that order, with results; "" leaves a stage pending.
func (e *statusEnv) stages(run store.Run, names []string, results ...string) []store.RunStage {
	e.t.Helper()
	var out []store.RunStage
	e.tx(func(tx pgx.Tx) (err error) {
		if err = store.CreateStages(e.ctx, tx, run.ID, names); err != nil {
			return err
		}
		if out, err = store.StagesOfRun(e.ctx, tx, run.ID); err != nil {
			return err
		}
		for i, res := range results {
			if res != "" {
				out[i].Status, out[i].Result = "completed", &res
				if err = store.SetStage(e.ctx, tx, out[i]); err != nil {
					return err
				}
			}
		}
		return nil
	})
	return out
}

// startJob starts run and one job instance of it in stage, with status.
func (e *statusEnv) startJob(run store.Run, stage store.RunStage, status string) {
	e.t.Helper()
	e.tx(func(tx pgx.Tx) error {
		if err := store.StartRun(e.ctx, tx, run.ID); err != nil && !errors.Is(err, store.ErrNotFound) {
			return err
		}
		if err := store.CreateJobs(e.ctx, tx, run.ID, []store.NewJob{{StageID: stage.ID, Name: "j", Position: 1, Total: 1,
			Kind: "job"}}); err != nil {
			return err
		}
		jobs, err := store.JobsOfRun(e.ctx, tx, run.ID)
		if err != nil {
			return err
		}
		jobs[0].Status = status
		if status == "completed" {
			ok := "Succeeded"
			jobs[0].Result = &ok
		}
		return store.SetJob(e.ctx, tx, jobs[0])
	})
}

// fail completes run Failed in its stage Build.
func (e *statusEnv) fail(run store.Run) {
	e.t.Helper()
	e.stages(run, []string{"Build"}, "Failed")
	e.finish(run, "Failed")
}

// finish completes run with result.
func (e *statusEnv) finish(run store.Run, result string) {
	e.t.Helper()
	e.tx(func(tx pgx.Tx) error {
		if err := store.StartRun(e.ctx, tx, run.ID); err != nil && !errors.Is(err, store.ErrNotFound) {
			return err
		}
		return store.FinishRun(e.ctx, tx, run.ID, result)
	})
}

// openPull records pull request n as open with head sha.
func (e *statusEnv) openPull(n int, sha string) {
	e.t.Helper()
	e.tx(func(tx pgx.Tx) error {
		name := fmt.Sprint(n)
		if _, err := store.LockRef(e.ctx, tx, e.repo, "pr", name); err != nil {
			return err
		}
		return store.SetRef(e.ctx, tx, store.Ref{RepositoryID: e.repo, Kind: "pr", Name: name, SHA: sha, Target: mainRef})
	})
}

func (e *statusEnv) neutral(n int, sha string) {
	e.t.Helper()
	if err := store.UpsertNeutralPass(e.ctx, e.pool, e.pipeline.ID, n, sha); err != nil {
		e.t.Fatal(err)
	}
}

func (e *statusEnv) recompute(sha string) {
	e.t.Helper()
	e.tx(func(tx pgx.Tx) error { return Recompute(e.ctx, tx, publicURL, e.pipeline.ID, sha) })
}

// outbox returns the outbox rows of commit sha, by pull request number (0: the commit target).
func (e *statusEnv) outbox(sha string) map[int]store.StatusRow {
	e.t.Helper()
	rows, err := e.pool.Query(e.ctx, `SELECT pull_number, run_id, state, description, link, ref, state_version, due_at,
		updated_at FROM git_status_outbox WHERE sha = $1`, sha)
	if err != nil {
		e.t.Fatal(err)
	}
	defer rows.Close()
	out := map[int]store.StatusRow{}
	for rows.Next() {
		var s store.StatusRow
		if err := rows.Scan(&s.PullNumber, &s.RunID, &s.State, &s.Description, &s.Link, &s.Ref, &s.StateVersion, &s.DueAt,
			&s.UpdatedAt); err != nil {
			e.t.Fatal(err)
		}
		out[s.PullNumber] = s
	}
	if err := rows.Err(); err != nil {
		e.t.Fatal(err)
	}
	return out
}

// want is an expected status: its state, description and owner run (nil: a neutral pass).
type want struct {
	state, desc string
	run         *store.Run
}

// expect fails unless the outbox row of sha for pull request pull (0: the commit) holds w, with
// the owner's link.
func (e *statusEnv) expect(sha string, pull int, w want) {
	e.t.Helper()
	row, ok := e.outbox(sha)[pull]
	if !ok {
		e.t.Errorf("%.7s/%d: no outbox row, want %s %q", sha, pull, w.state, w.desc)
		return
	}
	link, owner := "", "none"
	if w.run != nil {
		link, owner = fmt.Sprintf("https://ci.example/runs/%d", w.run.ID), fmt.Sprint(w.run.ID)
	}
	if got := ownerOf(row); row.State != w.state || row.Description != w.desc || got != owner || row.Link != link {
		e.t.Errorf("%.7s/%d: %s %q from run %s, link %q; want %s %q from run %s", sha, pull, row.State, row.Description, got,
			row.Link, w.state, w.desc, owner)
	}
}

func ownerOf(row store.StatusRow) string {
	if row.RunID == nil {
		return "none"
	}
	return fmt.Sprint(*row.RunID)
}

// sql runs a statement that sets up a test.
func (e *statusEnv) sql(stmt string, args ...any) {
	e.t.Helper()
	if _, err := e.pool.Exec(e.ctx, stmt, args...); err != nil {
		e.t.Fatal(err)
	}
}

// TestRecomputeOwnership covers docs/git-hosts.md section 5.3 and KTD15 on a github connection,
// where every result lands on the commit row.
func TestRecomputeOwnership(t *testing.T) {
	cases := []struct {
		name  string
		setup func(e *statusEnv) want
	}{
		{"AE13: a push run fails, then the pull request run passes", func(e *statusEnv) want {
			e.openPull(7, shaA)
			e.fail(e.push(shaA))
			pr := e.pullRun(7, shaA, false)
			e.finish(pr, "Succeeded")
			return want{"succeeded", "Succeeded", &pr}
		}},
		{"a pull request run fails, then a later push run passes", func(e *statusEnv) want {
			e.openPull(7, shaA)
			pr := e.pullRun(7, shaA, false)
			e.fail(pr)
			e.finish(e.push(shaA), "Succeeded")
			return want{"failed", "Failed: Build", &pr}
		}},
		{"a re-run of the failed pull request run passes", func(e *statusEnv) want {
			e.openPull(7, shaA)
			e.fail(e.pullRun(7, shaA, false))
			rerun := e.pullRun(7, shaA, false)
			e.finish(rerun, "Succeeded")
			return want{"succeeded", "Succeeded", &rerun}
		}},
		{"a push run fails, then the pull request gets a neutral pass", func(e *statusEnv) want {
			e.openPull(7, shaA)
			e.fail(e.push(shaA))
			e.neutral(7, shaA)
			return want{"neutral", DescNeutral, nil}
		}},
		{"a pull request run newer than its neutral pass", func(e *statusEnv) want {
			e.openPull(7, shaA)
			e.neutral(7, shaA)
			e.sql("UPDATE pull_neutral_passes SET created_at = created_at - interval '1 hour'")
			pr := e.pullRun(7, shaA, false)
			e.fail(pr)
			return want{"failed", "Failed: Build", &pr}
		}},
		{"two pull requests share the head; one fails, the other passes later", func(e *statusEnv) want {
			e.openPull(7, shaA)
			e.openPull(8, shaA)
			pr := e.pullRun(7, shaA, false)
			e.fail(pr)
			e.finish(e.pullRun(8, shaA, false), "Succeeded")
			return want{"failed", "Failed: Build", &pr}
		}},
		{"a pull request whose head moved on gives no pull request result", func(e *statusEnv) want {
			e.openPull(7, shaB)
			e.fail(e.pullRun(7, shaA, false))
			push := e.push(shaA)
			e.finish(push, "Succeeded")
			return want{"succeeded", "Succeeded", &push}
		}},
		{"a same-repository pull request and a compile-failed fork pull request share a head", func(e *statusEnv) want {
			e.openPull(7, shaA)
			e.openPull(8, shaA)
			pr := e.pullRun(7, shaA, false)
			e.finish(pr, "Succeeded")
			e.compileFailed(8, shaA, true)
			return want{"succeeded", "Succeeded", &pr}
		}},
		{"a waiting fork run alone", func(e *statusEnv) want {
			e.openPull(8, shaA)
			fork := e.pullRun(8, shaA, true)
			if err := store.SetRunWaiting(e.ctx, e.pool, fork.ID, "fork"); err != nil {
				e.t.Fatal(err)
			}
			return want{"pending", "Queued", &fork}
		}},
		{"a fork run canceled before authorization leaves the push run's status", func(e *statusEnv) want {
			e.openPull(8, shaA)
			push := e.push(shaA)
			e.finish(push, "Succeeded")
			e.finish(e.pullRun(8, shaA, true), "Canceled")
			return want{"succeeded", "Succeeded", &push}
		}},
		{"an authorized fork run counts", func(e *statusEnv) want {
			e.openPull(8, shaA)
			e.finish(e.push(shaA), "Succeeded")
			fork := e.pullRun(8, shaA, true)
			e.sql("UPDATE runs SET authorized_at = now() WHERE id = $1", fork.ID)
			e.fail(fork)
			return want{"failed", "Failed: Build", &fork}
		}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			e := newStatusEnv(t, GitHub)
			w := c.setup(e)
			e.recompute(shaA)
			e.expect(shaA, 0, w)
			if rows := e.outbox(shaA); len(rows) != 1 {
				t.Errorf("rows %v; github gets the commit row only", rows)
			}
		})
	}
}

// TestRecomputeRunStates covers docs/git-hosts.md sections 5.1 and 5.2: the state and fixed
// description of each run state, and the link to the run page.
func TestRecomputeRunStates(t *testing.T) {
	e := newStatusEnv(t, GitHub)
	start := func(r store.Run) {
		e.tx(func(tx pgx.Tx) error { return store.StartRun(e.ctx, tx, r.ID) })
	}
	long := strings.Repeat("é", 150)
	for _, env := range []string{"production", "staging"} {
		if _, err := store.CreateEnvironment(e.ctx, e.pool, "p", env); err != nil {
			t.Fatal(err)
		}
	}
	// wait makes stage of r wait for reason on environment env (R37).
	wait := func(r store.Run, stage, reason, env string) {
		e.sql(`UPDATE run_stages SET status = 'waiting', waiting_reason = $3,
			waiting_environment_id = (SELECT id FROM environments WHERE name = $4) WHERE run_id = $1 AND name = $2`, r.ID, stage, reason, env)
	}
	// expired gives r an expired approval of its stage Deploy for production (R38).
	expired := func(r store.Run) {
		e.sql(`INSERT INTO approvals (run_id, stage_id, kind, environment_id, status, config, expires_at)
			SELECT $1, s.id, 'environment', e.id, 'expired', '{}', now() FROM run_stages s, environments e
			WHERE s.run_id = $1 AND s.name = 'Deploy' AND e.name = 'production'`, r.ID)
	}
	cases := []struct {
		name        string
		setup       func(sha string) store.Run
		state, desc string
	}{
		{"queued", func(sha string) store.Run { return e.push(sha) }, "pending", "Queued"},
		{"running before a job starts", func(sha string) store.Run {
			r := e.push(sha)
			e.stages(r, []string{"Build"})
			start(r)
			return r
		}, "pending", "Queued"},
		{"a job running", func(sha string) store.Run {
			r := e.push(sha)
			e.startJob(r, e.stages(r, []string{"Build"})[0], "running")
			return r
		}, "running", "Running"},
		{"a job completed, the next not started", func(sha string) store.Run {
			r := e.push(sha)
			e.startJob(r, e.stages(r, []string{"Build", "Test"})[0], "completed")
			return r
		}, "running", "Running"},
		{"AE17: held by a manual stage", func(sha string) store.Run {
			r := e.push(sha)
			e.startJob(r, e.stages(r, []string{"Build", "Deploy"}, "Succeeded")[0], "completed")
			if err := store.SetRunWaiting(e.ctx, e.pool, r.ID, "manual"); err != nil {
				e.t.Fatal(err)
			}
			return r
		}, "pending", "Running"},
		{"waiting for approval before any job started", func(sha string) store.Run {
			r := e.push(sha)
			e.stages(r, []string{"Deploy"})
			start(r)
			wait(r, "Deploy", "approval", "production")
			return r
		}, "pending", "Waiting for approval: production"},
		{"AE8: waiting for a lock", func(sha string) store.Run {
			r := e.push(sha)
			e.startJob(r, e.stages(r, []string{"Build", "Deploy"}, "Succeeded")[0], "completed")
			wait(r, "Deploy", "lock", "production")
			return r
		}, "pending", "Waiting for lock: production"},
		{"an approval wait is named before an earlier lock wait", func(sha string) store.Run {
			r := e.push(sha)
			e.stages(r, []string{"Stage", "Deploy"})
			start(r)
			wait(r, "Stage", "lock", "staging")
			wait(r, "Deploy", "approval", "production")
			return r
		}, "pending", "Waiting for approval: production"},
		{"a lock wait beside a running job shows the job", func(sha string) store.Run {
			r := e.push(sha)
			e.startJob(r, e.stages(r, []string{"Build", "Deploy"})[0], "running")
			wait(r, "Deploy", "lock", "production")
			return r
		}, "running", "Running"},
		{"AE7: a pull request run whose approval expired", func(sha string) store.Run {
			r := e.pullRun(7, sha, false)
			e.stages(r, []string{"Deploy"}, "Skipped")
			expired(r)
			e.finish(r, "Succeeded")
			return r
		}, "failed", "Approval expired"},
		{"a pull request run whose stage passed when run again after its approval expired", func(sha string) store.Run {
			r := e.pullRun(9, sha, false)
			e.stages(r, []string{"Deploy"}, "Skipped")
			expired(r)
			e.sql("UPDATE run_stages SET superseded_at = now() WHERE run_id = $1", r.ID)
			e.sql(`INSERT INTO run_stages (run_id, name, position, attempt, status, result)
				VALUES ($1, 'Deploy', 0, 2, 'completed', 'Succeeded')`, r.ID)
			e.finish(r, "Succeeded")
			return r
		}, "succeeded", "Succeeded"},
		{"a canceled pull request run whose approval expired", func(sha string) store.Run {
			r := e.pullRun(8, sha, false)
			e.stages(r, []string{"Deploy"}, "Skipped")
			expired(r)
			e.finish(r, "Canceled")
			return r
		}, "canceled", "Canceled"},
		{"a push run whose approval expired reports its result", func(sha string) store.Run {
			r := e.push(sha)
			e.stages(r, []string{"Deploy"}, "Skipped")
			expired(r)
			e.finish(r, "Succeeded")
			return r
		}, "succeeded", "Succeeded"},
		{"Succeeded", func(sha string) store.Run {
			r := e.push(sha)
			e.finish(r, "Succeeded")
			return r
		}, "succeeded", "Succeeded"},
		{"SucceededWithIssues", func(sha string) store.Run {
			r := e.push(sha)
			e.finish(r, "SucceededWithIssues")
			return r
		}, "succeeded", "Succeeded with issues"},
		{"Failed names the first failed stage by position", func(sha string) store.Run {
			r := e.push(sha)
			e.stages(r, []string{"Setup", "Zeta", "Alpha"}, "Succeeded", "Failed", "Failed")
			e.finish(r, "Failed")
			return r
		}, "failed", "Failed: Zeta"},
		{"a long stage name is cut to 140 characters", func(sha string) store.Run {
			r := e.push(sha)
			e.stages(r, []string{long}, "Failed")
			e.finish(r, "Failed")
			return r
		}, "failed", "Failed: " + long[:2*132]},
		{"Failed without a failed stage", func(sha string) store.Run {
			r := e.push(sha)
			e.finish(r, "Failed")
			return r
		}, "failed", "Failed"},
		{"compile failed", func(sha string) store.Run { return e.compileFailed(0, sha, false) }, "failed", "Compile failed"},
		{"Canceled", func(sha string) store.Run {
			r := e.push(sha)
			e.finish(r, "Canceled")
			return r
		}, "canceled", "Canceled"},
	}
	for i, c := range cases {
		t.Run(c.name, func(sub *testing.T) {
			e.t = sub
			defer func() { e.t = t }()
			sha := fmt.Sprintf("%040d", i+1)
			r := c.setup(sha)
			e.recompute(sha)
			e.expect(sha, 0, want{c.state, c.desc, &r})
		})
	}
}

// TestRecomputeKinds: which connections report, the GitLab ref, and the pull request rows of
// ms-git-repos.
func TestRecomputeKinds(t *testing.T) {
	t.Run("an empty commit, reportStatus off and generic-git write no row", func(t *testing.T) {
		e := newStatusEnv(t, GitHub)
		e.recompute("")
		e.sql("UPDATE connections SET report_status = false")
		e.push(shaA)
		e.recompute(shaA)
		g := newStatusEnv(t, GenericGit)
		g.push(shaA)
		g.recompute(shaA)
		for _, env := range []*statusEnv{e, g} {
			var n int
			if err := env.pool.QueryRow(env.ctx, "SELECT count(*) FROM git_status_outbox").Scan(&n); err != nil || n != 0 {
				t.Errorf("%d outbox rows, %v; want none", n, err)
			}
		}
	})
	t.Run("GitLab rows carry the source branch as ref", func(t *testing.T) {
		e := newStatusEnv(t, GitLab)
		push := e.push(shaA)
		e.recompute(shaA)
		e.openPull(7, shaB)
		pr := e.pullRun(7, shaB, false)
		e.recompute(shaB)
		e.expect(shaA, 0, want{"pending", "Queued", &push})
		e.expect(shaB, 0, want{"pending", "Queued", &pr})
		if a, b := e.outbox(shaA)[0].Ref, e.outbox(shaB)[0].Ref; a != "main" || b != "f" {
			t.Errorf("refs %q and %q, want main and f", a, b)
		}
	})
	t.Run("github rows carry no ref", func(t *testing.T) {
		e := newStatusEnv(t, GitHub)
		e.push(shaA)
		e.recompute(shaA)
		if ref := e.outbox(shaA)[0].Ref; ref != "" {
			t.Errorf("ref %q, want none", ref)
		}
	})
	t.Run("ms-git-repos gets a row per open pull request with a result", func(t *testing.T) {
		e := newStatusEnv(t, MSGit)
		for _, n := range []int{7, 8, 9} {
			e.openPull(n, shaA)
		}
		pr7 := e.pullRun(7, shaA, false)
		e.fail(pr7)
		pr8 := e.pullRun(8, shaA, false)
		e.finish(pr8, "Succeeded")
		e.finish(e.push(shaA), "Succeeded")
		e.recompute(shaA)
		e.expect(shaA, 0, want{"failed", "Failed: Build", &pr7})
		e.expect(shaA, 7, want{"failed", "Failed: Build", &pr7})
		e.expect(shaA, 8, want{"succeeded", "Succeeded", &pr8})
		if rows := e.outbox(shaA); len(rows) != 3 {
			t.Errorf("rows %v; want the commit and pull requests 7 and 8", rows)
		}
	})
}

// TestRecomputeVersion covers KTD15: a run change that leaves the computed status the same does not
// raise state_version, a new owner takes the row over, and a repeated recompute changes nothing.
func TestRecomputeVersion(t *testing.T) {
	e := newStatusEnv(t, GitHub)
	e.openPull(7, shaA)
	first := e.pullRun(7, shaA, false)
	e.fail(first)
	e.recompute(shaA)
	e.push(shaA)
	e.recompute(shaA)
	e.expect(shaA, 0, want{"failed", "Failed: Build", &first})
	if v := e.outbox(shaA)[0].StateVersion; v != 1 {
		t.Errorf("a queued push run under a pull request result: version %d, want 1", v)
	}

	rerun := e.pullRun(7, shaA, false)
	e.fail(rerun)
	e.recompute(shaA)
	e.expect(shaA, 0, want{"failed", "Failed: Build", &rerun})
	row := e.outbox(shaA)[0]
	if row.StateVersion != 1 {
		t.Errorf("a re-run failing the same way: version %d, want 1", row.StateVersion)
	}
	if rows, err := store.StatusesOfRun(e.ctx, e.pool, rerun.ID); err != nil || len(rows) != 1 {
		t.Errorf("gitStatus of the new owner %v, %v", rows, err)
	}

	e.recompute(shaA)
	again := e.outbox(shaA)[0]
	if ownerOf(again) != ownerOf(row) || again.StateVersion != row.StateVersion || !again.UpdatedAt.Equal(row.UpdatedAt) ||
		!again.DueAt.Equal(row.DueAt) || again.Link != row.Link {
		t.Errorf("a repeated recompute wrote %+v, was %+v", again, row)
	}

	e.finish(e.pullRun(7, shaA, false), "Succeeded")
	e.recompute(shaA)
	if v := e.outbox(shaA)[0].StateVersion; v != 2 {
		t.Errorf("a passing re-run: version %d, want 2", v)
	}
}

// waitForLockWait returns once a session of the test database waits for a lock.
func (e *statusEnv) waitForLockWait() {
	e.t.Helper()
	for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
		var waiting bool
		if err := e.pool.QueryRow(e.ctx, `SELECT EXISTS (SELECT 1 FROM pg_stat_activity
			WHERE datname = current_database() AND wait_event_type = 'Lock')`).Scan(&waiting); err != nil {
			e.t.Fatal(err)
		}
		if waiting {
			return
		}
	}
	e.t.Fatal("no session waits for a lock")
}

// begin starts a transaction the test ends.
func (e *statusEnv) begin() pgx.Tx {
	e.t.Helper()
	tx, err := e.pool.Begin(e.ctx)
	if err != nil {
		e.t.Fatal(err)
	}
	e.t.Cleanup(func() { tx.Rollback(context.Background()) })
	return tx
}

// TestRecomputeReadsUnderTheLock: a run creation and a run completion on one commit, at once,
// end with the status of both committed states, because each recompute reads after it takes the
// status lock.
func TestRecomputeReadsUnderTheLock(t *testing.T) {
	e := newStatusEnv(t, GitHub)
	e.openPull(7, shaA)
	pr := e.pullRun(7, shaA, false)
	e.startJob(pr, e.stages(pr, []string{"Build"})[0], "running")
	e.recompute(shaA)
	e.expect(shaA, 0, want{"running", "Running", &pr})

	finishing := e.begin()
	if _, err := store.LockRun(e.ctx, finishing, pr.ID); err != nil {
		t.Fatal(err)
	}
	stages, err := store.StagesOfRun(e.ctx, finishing, pr.ID)
	if err != nil {
		t.Fatal(err)
	}
	failed := "Failed"
	stages[0].Status, stages[0].Result = "completed", &failed
	if err := store.SetStage(e.ctx, finishing, stages[0]); err != nil {
		t.Fatal(err)
	}
	if err := store.FinishRun(e.ctx, finishing, pr.ID, "Failed"); err != nil {
		t.Fatal(err)
	}
	if err := Recompute(e.ctx, finishing, publicURL, e.pipeline.ID, shaA); err != nil {
		t.Fatal(err)
	}

	creating := e.begin()
	if _, err := store.LockPipeline(e.ctx, creating, e.pipeline.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := store.CreateRun(e.ctx, creating, store.NewRun{PipelineID: e.pipeline.ID, Reason: "IndividualCI",
		SourceBranch: mainRef, SourceSHA: shaA, Plan: map[string]any{}}); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() {
		if err := Recompute(e.ctx, creating, publicURL, e.pipeline.ID, shaA); err != nil {
			done <- err
			return
		}
		done <- creating.Commit(e.ctx)
	}()
	e.waitForLockWait()
	if err := finishing.Commit(e.ctx); err != nil {
		t.Fatal(err)
	}
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	e.expect(shaA, 0, want{"failed", "Failed: Build", &pr})
}

// TestAutoCancelAndCounterDoNotDeadlock: a run creation that auto-cancels an older run (pipeline
// row, then run rows, then the status lock) and a reconcile of that run that takes a counter and
// writes its status (run row, counter and outbox rows, status lock) run at once and both finish.
func TestAutoCancelAndCounterDoNotDeadlock(t *testing.T) {
	e := newStatusEnv(t, GitHub)
	e.openPull(7, shaA)
	old := e.run(store.NewRun{PipelineID: e.pipeline.ID, Reason: "PullRequest", SourceBranch: "refs/pull/7/head",
		SourceSHA: shaA, Plan: map[string]any{}, AutoCancel: true,
		PullRequest: map[string]any{"number": 7, "source": "refs/heads/f", "target": mainRef}})
	ctx, cancel := context.WithTimeout(e.ctx, 20*time.Second)
	defer cancel()

	creating := e.begin()
	if _, err := store.LockPipeline(ctx, creating, e.pipeline.ID); err != nil {
		t.Fatal(err)
	}
	next, err := store.CreateRun(ctx, creating, store.NewRun{PipelineID: e.pipeline.ID, Reason: "PullRequest",
		SourceBranch: "refs/pull/7/head", SourceSHA: shaB, Plan: map[string]any{}, AutoCancel: true,
		PullRequest: map[string]any{"number": 7, "source": "refs/heads/f", "target": mainRef}})
	if err != nil {
		t.Fatal(err)
	}
	reconciling := e.begin()
	if _, err := store.LockRun(ctx, reconciling, old.ID); err != nil {
		t.Fatal(err)
	}

	done := make(chan error, 1)
	go func() {
		done <- func() error {
			runs, err := store.UnfinishedPullRuns(ctx, creating, e.pipeline.ID, 7, next.ID)
			if err != nil {
				return err
			}
			for _, r := range runs {
				if _, err := store.RequestRunCancel(ctx, creating, r.ID, nil); err != nil {
					return err
				}
			}
			if err := Recompute(ctx, creating, publicURL, e.pipeline.ID, shaB); err != nil {
				return err
			}
			return creating.Commit(ctx)
		}()
	}()
	e.waitForLockWait()
	if _, err := store.Counter(ctx, reconciling, e.pipeline.ID, old.ID, "build", 1); err != nil {
		t.Fatal(err)
	}
	if err := Recompute(ctx, reconciling, publicURL, e.pipeline.ID, shaA); err != nil {
		t.Fatal(err)
	}
	if err := reconciling.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if r, err := store.RunByID(e.ctx, e.pool, old.ID); err != nil || r.CancelRequestedAt == nil {
		t.Errorf("older run %+v, %v; want a cancel request", r, err)
	}
}
