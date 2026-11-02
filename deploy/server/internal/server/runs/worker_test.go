// SPDX-License-Identifier: Apache-2.0

package runs

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/batikair/pipelines/internal/pipeline/diag"
	"github.com/batikair/pipelines/internal/pipeline/plan"
	"github.com/batikair/pipelines/internal/pipeline/schema"
	"github.com/batikair/pipelines/internal/pipeline/ytree"
	"github.com/batikair/pipelines/internal/server/cronrunner"
	"github.com/batikair/pipelines/internal/server/gitprovider"
	"github.com/batikair/pipelines/internal/server/gitprovider/gittest"
	"github.com/batikair/pipelines/internal/server/store"
	"github.com/jackc/pgx/v5"
)

// worker returns a trigger queue worker over f. A failed event waits an hour for its next attempt,
// so a test sees one attempt at a time.
func (f *fixture) worker() *Worker {
	return NewWorker(f.pool, f.c, slog.New(slog.DiscardHandler), Options{Retry: time.Hour})
}

// drain handles queued events until none is due.
func drain(t *testing.T, w *Worker) {
	t.Helper()
	for range 100 {
		worked, err := w.once(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if !worked {
			return
		}
	}
	t.Fatal("the queue did not drain")
}

// pipelineAt registers pipeline name, with its file at file, on repository repo of f's connection.
func (f *fixture) pipelineAt(name, repo, file string) store.Pipeline {
	f.t.Helper()
	r, err := store.UpsertRepository(ctx, f.pool, f.conn.ID, repo)
	if err != nil {
		f.t.Fatal(err)
	}
	p, err := store.CreatePipeline(ctx, f.pool, store.NewPipeline{Project: "platform", Name: name, RepositoryID: r.ID,
		DefaultBranch: "main", YAMLPath: file})
	if err != nil {
		f.t.Fatal(err)
	}
	return p
}

// record records sighting s of repository repo in a transaction of its own.
func (f *fixture) record(repo int64, s gitprovider.Sighting) {
	f.t.Helper()
	if err := store.InTx(ctx, f.pool, func(tx pgx.Tx) error {
		_, err := gitprovider.Record(ctx, tx, repo, s)
		return err
	}); err != nil {
		f.t.Fatal(err)
	}
}

// push records, as a poll would, that branch or tag ref of repository repo holds sha, or that it
// was deleted when sha is "".
func (f *fixture) push(repo int64, ref, sha string) {
	f.t.Helper()
	now, err := store.Now(ctx, f.pool)
	if err != nil {
		f.t.Fatal(err)
	}
	kind := gitprovider.ChangeBranch
	if strings.HasPrefix(ref, "refs/tags/") {
		kind = gitprovider.ChangeTag
	}
	f.record(repo, gitprovider.Sighting{Change: gitprovider.Change{Kind: kind, Ref: ref, After: sha, Deleted: sha == ""}, Since: now})
}

// queue queues e and returns its id.
func (f *fixture) queue(e store.NewEvent) int64 {
	f.t.Helper()
	id, err := store.QueueEvent(ctx, f.pool, e)
	if err != nil {
		f.t.Fatal(err)
	}
	return id
}

// refresh reads the default-branch rules of pipelines through refresh events.
func (f *fixture) refresh(w *Worker, pls ...store.Pipeline) {
	f.t.Helper()
	for _, pl := range pls {
		f.queue(store.NewEvent{Kind: "refresh", RepositoryID: pl.RepositoryID, PipelineID: pl.ID}) // as pipeline registration queues it
	}
	drain(f.t, w)
}

// runsOf returns the runs of pipeline id, oldest first.
func (f *fixture) runsOf(id int64) []store.Run {
	f.t.Helper()
	rows, err := f.pool.Query(ctx, "SELECT id FROM runs WHERE pipeline_id = $1 ORDER BY id", id)
	if err != nil {
		f.t.Fatal(err)
	}
	ids, err := pgx.CollectRows(rows, pgx.RowTo[int64])
	if err != nil {
		f.t.Fatal(err)
	}
	var out []store.Run
	for _, id := range ids {
		r, err := store.RunByID(ctx, f.pool, id)
		if err != nil {
			f.t.Fatal(err)
		}
		out = append(out, r)
	}
	return out
}

// finish completes run id with result and queues its run_finished event in the same transaction,
// as M7 will.
func (f *fixture) finish(id int64, result string) {
	f.t.Helper()
	if err := store.InTx(ctx, f.pool, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, "UPDATE runs SET status = 'completed', result = $2, finished_at = now() WHERE id = $1",
			id, result); err != nil {
			return err
		}
		return Finished(ctx, tx, id)
	}); err != nil {
		f.t.Fatal(err)
	}
}

// rulesOf returns pipeline id's stored rules, decoded.
func (f *fixture) rulesOf(id int64) (store.Rules, rules) {
	f.t.Helper()
	sr, err := store.RulesOf(ctx, f.pool, id)
	if err != nil {
		f.t.Fatal(err)
	}
	var r rules
	if len(sr.Rules) > 0 {
		if err := json.Unmarshal(sr.Rules, &r); err != nil {
			f.t.Fatal(err)
		}
	}
	return sr, r
}

// summary describes runs as reason@branch@sha (first 7 characters) result, oldest first.
func summary(runs []store.Run) string {
	var out []string
	for _, r := range runs {
		res := "queued"
		if r.Result != nil {
			res = *r.Result
		}
		out = append(out, fmt.Sprintf("%s@%s@%.7s %s", r.Reason, r.SourceBranch, r.SourceSHA, res))
	}
	return strings.Join(out, ", ")
}

// diagnostics decodes a run's diagnostics as file:line:col: message.
func diagnostics(t *testing.T, run store.Run) []string {
	t.Helper()
	var ds []struct {
		File, Message string
		Line, Col     int
	}
	if err := json.Unmarshal(run.Diagnostics, &ds); err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, d := range ds {
		out = append(out, fmt.Sprintf("%s:%d:%d: %s", d.File, d.Line, d.Col, d.Message))
	}
	return out
}

// TestPush covers AE1 and AE8 on the queue side, and R27. A push to main of a pipeline with no
// trigger key starts one IndividualCI run pinned to the pushed commit. A push that makes the file
// invalid YAML starts a finished Failed run that carries the parse diagnostic. A commit without the
// file and a deleted branch start none.
func TestPush(t *testing.T) {
	f := newFixture(t)
	w := f.worker()
	repo := f.host.Repo(t, "team/app")
	pl := f.pipeline(f.conn, "app", "team/app.git")

	good := repo.Commit("main", "add", map[string]string{"pipeline.yml": minimal})
	f.push(pl.RepositoryID, "refs/heads/main", good)
	drain(t, w)
	const broken = "pool: linux\nsteps: [ script\n"
	bad := repo.Commit("main", "break", map[string]string{"pipeline.yml": broken})
	f.push(pl.RepositoryID, "refs/heads/main", bad)
	drain(t, w)
	f.push(pl.RepositoryID, "refs/heads/docs", repo.Commit("docs", "docs only", map[string]string{"README.md": "hi"}))
	f.push(pl.RepositoryID, "refs/heads/main", "")
	drain(t, w)

	got := f.runsOf(pl.ID)
	if s := summary(got); s != fmt.Sprintf("IndividualCI@refs/heads/main@%.7s queued, IndividualCI@refs/heads/main@%.7s Failed", good, bad) {
		t.Fatalf("runs %s", s)
	}
	if self := resourcesOf(t, got[0])["self"]; self.SHA != good || got[0].Plan == nil {
		t.Fatalf("first run pins %+v, plan %s", self, got[0].Plan)
	}
	var l diag.List
	ytree.Parse("pipeline.yml", []byte(broken), &ytree.Budget{}, &l)
	if ds := diagnostics(t, got[1]); len(l.Items()) == 0 || len(ds) == 0 || ds[0] != l.Items()[0].String() {
		t.Fatalf("diagnostics %q, want the parse error %v", ds, l.Items())
	}
}

// TestPullRequest covers R21 and KTD12 for pull requests: with drafts: false a draft starts no
// run, becoming ready starts a PullRequest run of the head with the System.PullRequest variables,
// and turning back into a draft starts none. A pull request onto a branch pr does not include
// starts none either.
func TestPullRequest(t *testing.T) {
	f := newFixture(t)
	w := f.worker()
	repo := f.host.Repo(t, "team/app")
	file := map[string]string{"pipeline.yml": "pr:\n  branches: [main]\n  drafts: false\npool: linux\nsteps:\n" +
		"  - script: echo ${{ variables['System.PullRequest.PullRequestId'] }} ${{ variables['System.PullRequest.SourceBranch'] }}" +
		" ${{ variables['System.PullRequest.TargetBranch'] }} ${{ variables['System.PullRequest.IsFork'] }}\n"}
	repo.Commit("main", "base", file)
	head := repo.Commit("feature", "work", file)
	pl := f.pipeline(f.conn, "app", "team/app.git")
	pull := func(target string, draft bool) {
		f.record(pl.RepositoryID, gitprovider.Sighting{Change: gitprovider.Change{Kind: gitprovider.ChangePull,
			Pull: gitprovider.PullRequest{Number: 7, Head: head, Source: "refs/heads/feature", Target: target, Draft: draft, Fork: true}}})
		drain(t, w)
	}

	pull("refs/heads/main", true)
	if n := len(f.runsOf(pl.ID)); n != 0 {
		t.Fatalf("a draft started %d runs", n)
	}
	pull("refs/heads/main", false)
	pull("refs/heads/main", true)
	pull("refs/heads/release", false)
	got := f.runsOf(pl.ID)
	if s := summary(got); s != fmt.Sprintf("PullRequest@refs/pull/7/head@%.7s queued", head) {
		t.Fatalf("runs %s", s)
	}
	var p plan.Plan
	if err := json.Unmarshal(got[0].Plan, &p); err != nil {
		t.Fatal(err)
	}
	var pr pullRequest
	if err := json.Unmarshal(got[0].PullRequest, &pr); err != nil {
		t.Fatal(err)
	}
	if script := p.Stages[0].Jobs[0].Steps[1].Inputs["script"]; script != "echo 7 refs/heads/feature refs/heads/main True" ||
		pr != (pullRequest{Number: 7, Source: "refs/heads/feature", Target: "refs/heads/main", IsFork: true}) {
		t.Fatalf("script %q, pull request %+v", script, pr)
	}
}

// TestResourceTrigger covers R22 and KTD12: a push to a repository that a repository resource
// triggers on starts one ResourceTrigger run, its own repository at the default-branch head and
// both aliases of the pushed repository at the push. A branch the trigger leaves out starts none.
func TestResourceTrigger(t *testing.T) {
	f := newFixture(t)
	w := f.worker()
	lib := f.host.Repo(t, "team/lib")
	lib.Commit("main", "v1", map[string]string{"a.txt": "1"})
	appHead := f.host.Repo(t, "team/app").Commit("main", "add", map[string]string{"pipeline.yml": `resources:
  repositories:
    - repository: lib
      name: team/lib.git
      trigger:
        branches: [main]
    - repository: lib2
      name: team/lib
      trigger: [main]
` + minimal})
	app := f.pipeline(f.conn, "app", "team/app.git")
	f.refresh(w, app)
	libRepo, err := store.RepositoryByPath(ctx, f.pool, f.conn.ID, "team/lib")
	if err != nil {
		t.Fatal(err)
	}

	next := lib.Commit("main", "v2", map[string]string{"a.txt": "2"})
	f.push(libRepo.ID, "refs/heads/main", next)
	f.push(libRepo.ID, "refs/heads/dev", lib.Commit("dev", "wip", map[string]string{"a.txt": "3"}))
	drain(t, w)
	got := f.runsOf(app.ID)
	if s := summary(got); s != fmt.Sprintf("ResourceTrigger@refs/heads/main@%.7s queued", appHead) {
		t.Fatalf("runs %s", s)
	}
	res := resourcesOf(t, got[0])
	want := entry{Repository: libRepo.ID, SHA: next, Ref: "refs/heads/main"}
	if res["lib"] != want || res["lib2"] != want || res["self"] != (entry{Repository: app.RepositoryID, SHA: appHead, Ref: "refs/heads/main"}) {
		t.Fatalf("resources %+v", res)
	}
}

// TestPathsOnBaseCommit covers R23 for a push whose commit the default branch already holds: the
// first push and a force push of main, and a new tag on main's head, each start a run under a path
// filter, as when there is no merge base (docs/git-hosts.md section 3.4).
func TestPathsOnBaseCommit(t *testing.T) {
	f := newFixture(t)
	w := f.worker()
	repo := f.host.Repo(t, "team/app")
	pl := f.pipeline(f.conn, "app", "team/app.git")
	const file = "trigger:\n  branches:\n    include: [main]\n  tags:\n    include: [v*]\n  paths:\n    include: [src/*]\n" + minimal
	first := repo.Commit("main", "first", map[string]string{"pipeline.yml": file, "src/a.txt": "1"})
	f.push(pl.RepositoryID, "refs/heads/main", first)
	drain(t, w)
	forced := repo.Commit("rewrite", "rewrite", map[string]string{"pipeline.yml": file, "src/a.txt": "2"}) // shares no history
	repo.SetRef("refs/heads/main", forced)
	f.push(pl.RepositoryID, "refs/heads/main", forced)
	drain(t, w)
	f.push(pl.RepositoryID, "refs/tags/v1", repo.Tag("v1", forced))
	drain(t, w)
	want := fmt.Sprintf("IndividualCI@refs/heads/main@%.7s queued, IndividualCI@refs/heads/main@%.7s queued, IndividualCI@refs/tags/v1@%.7s queued",
		first, forced, forced)
	if got := summary(f.runsOf(pl.ID)); got != want {
		t.Fatalf("runs %s, want %s", got, want)
	}
}

// TestSchedule covers R26 and KTD15: one firing builds each branch its filter selects, and a retry
// of the event builds nothing again.
func TestSchedule(t *testing.T) {
	f := newFixture(t)
	w := f.worker()
	repo := f.host.Repo(t, "team/app")
	file := map[string]string{"pipeline.yml": minimal}
	main := repo.Commit("main", "m", file)
	rel := repo.Commit("release/a", "r", file)
	repo.Commit("feature/x", "f", file)
	pl := f.pipeline(f.conn, "app", "team/app.git")
	s := schema.Schedule{Cron: "0 2 * * *", Branches: schema.Filter{Include: []string{"main", "release/*"}}, Always: true}
	id := f.fire(pl.ID, s, "02:00")
	drain(t, w)
	if _, err := f.pool.Exec(ctx, "UPDATE trigger_events SET processed_at = NULL WHERE id = $1", id); err != nil {
		t.Fatal(err)
	}
	drain(t, w)
	if got := summary(f.runsOf(pl.ID)); got != fmt.Sprintf("Schedule@refs/heads/main@%.7s queued, Schedule@refs/heads/release/a@%.7s queued", main, rel) {
		t.Fatalf("runs %s", got)
	}
}

// fire queues a firing of schedule s, the first of pipeline id's schedules, at minute (HH:MM) on
// 2026-10-22.
func (f *fixture) fire(id int64, s schema.Schedule, minute string) int64 {
	f.t.Helper()
	m, err := time.Parse(time.RFC3339, "2026-10-22T"+minute+":00Z")
	if err != nil {
		f.t.Fatal(err)
	}
	return f.queue(store.NewEvent{Kind: "schedule", PipelineID: id,
		Payload: cronrunner.Event{Key: cronrunner.Key(s, 0), Minute: m, Schedule: s}})
}

// TestScheduleSkips covers AE7 and R26: always: false skips a firing when the default branch's head
// is the commit of the schedule's last run there, and batch: true skips one while that run is
// unfinished.
func TestScheduleSkips(t *testing.T) {
	for _, tc := range []struct {
		name   string
		s      schema.Schedule
		before func(f *fixture, r *gittest.Repo, last store.Run) // between the second and third firing
		want   int                                               // runs after three firings
	}{
		{"always false", schema.Schedule{Cron: "0 2 * * *"}, func(f *fixture, r *gittest.Repo, _ store.Run) {
			r.Commit("main", "new", map[string]string{"pipeline.yml": minimal})
		}, 2},
		{"batch", schema.Schedule{Cron: "0 2 * * *", Always: true, Batch: true}, func(f *fixture, _ *gittest.Repo, last store.Run) {
			if _, err := f.pool.Exec(ctx, "UPDATE runs SET status = 'completed', result = 'Succeeded' WHERE id = $1", last.ID); err != nil {
				f.t.Fatal(err)
			}
		}, 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newFixture(t)
			w := f.worker()
			repo := f.host.Repo(t, "team/app")
			repo.Commit("main", "m", map[string]string{"pipeline.yml": minimal})
			repo.Commit("other", "o", map[string]string{"pipeline.yml": minimal})
			pl := f.pipeline(f.conn, "app", "team/app.git")
			f.fire(pl.ID, tc.s, "02:00")
			drain(t, w)
			f.fire(pl.ID, tc.s, "02:01")
			drain(t, w)
			got := f.runsOf(pl.ID)
			if len(got) != 1 || got[0].SourceBranch != "refs/heads/main" {
				t.Fatalf("after two firings: %s", summary(got))
			}
			tc.before(f, repo, got[0])
			f.fire(pl.ID, tc.s, "02:02")
			drain(t, w)
			if got := f.runsOf(pl.ID); len(got) != tc.want {
				t.Fatalf("after three firings: %s", summary(got))
			}
		})
	}
}

// TestRefresh covers R8 and KTD11. The first pipeline on a repository without recorded refs reads
// its schedules at the mirror's default-branch head. A default-branch push that changes them
// refreshes them; an invalid cron is reported and kept in place. A file that does not parse keeps
// them and stores why; deleting the file clears them, and that push starts no run. A refresh at an
// older commit that finishes after the refresh at the newer one does not overwrite it.
func TestRefresh(t *testing.T) {
	f := newFixture(t)
	w := f.worker()
	repo := f.host.Repo(t, "team/app")
	one := "schedules:\n  - cron: '0 2 * * *'\n"
	first := repo.Commit("main", "one", map[string]string{"pipeline.yml": one + minimal})
	pl := f.pipeline(f.conn, "app", "team/app.git")
	f.refresh(w, pl)
	check := func(sha string, crons []string, msg string) {
		t.Helper()
		sr, r := f.rulesOf(pl.ID)
		var cr cronrunner.Rules // what the cron runner reads
		if err := json.Unmarshal(sr.Rules, &cr); err != nil {
			t.Fatal(err)
		}
		var got []string
		for _, s := range cr.Schedules {
			got = append(got, s.Cron)
		}
		if sr.SHA != sha || fmt.Sprint(got) != fmt.Sprint(crons) || len(r.Schedules) != len(crons) || !strings.Contains(sr.Error, msg) || msg == "" && sr.Error != "" {
			t.Fatalf("rules at %.7s with %q, error %q; want %.7s with %q, error containing %q", sr.SHA, got, sr.Error, sha, crons, msg)
		}
	}
	check(first, []string{"0 2 * * *"}, "")

	two := repo.Commit("main", "two", map[string]string{"pipeline.yml": one + "  - cron: '61 * * * *'\n" + minimal})
	f.push(pl.RepositoryID, "refs/heads/main", two)
	drain(t, w)
	check(two, []string{"0 2 * * *", "61 * * * *"}, "schedule 2")

	broken := repo.Commit("main", "broken", map[string]string{"pipeline.yml": "schedules: [\n"})
	f.push(pl.RepositoryID, "refs/heads/main", broken)
	drain(t, w)
	check(broken, []string{"0 2 * * *", "61 * * * *"}, "pipeline.yml:")

	empty := repo.Commit("empty", "no file", map[string]string{"README.md": "gone"})
	repo.SetRef("refs/heads/main", empty)
	f.push(pl.RepositoryID, "refs/heads/main", empty)
	drain(t, w)
	check(empty, nil, "")
	for _, r := range f.runsOf(pl.ID) {
		if r.SourceSHA == empty {
			t.Fatalf("a push without the file started %s", summary([]store.Run{r}))
		}
	}

	// An older refresh reads its rules, a newer one completes, then the older one writes.
	older := repo.Commit("main", "older", map[string]string{"pipeline.yml": one + minimal})
	f.push(pl.RepositoryID, "refs/heads/main", older)
	m, err := w.mirror(ctx, pl.RepositoryID)
	if err != nil {
		t.Fatal(err)
	}
	if err := m.Fetch(ctx); err != nil {
		t.Fatal(err)
	}
	r, ids, msg, err := w.readRules(ctx, pl, m, older)
	if err != nil || r == nil {
		t.Fatalf("read at the older commit: %v, %v", r, err)
	}
	newer := repo.Commit("main", "newer", map[string]string{"pipeline.yml": "schedules:\n  - cron: '0 3 * * *'\n" + minimal})
	f.push(pl.RepositoryID, "refs/heads/main", newer)
	drain(t, w)
	if written, err := w.writeRules(ctx, pl, older, r, ids, msg); err != nil || written {
		t.Fatalf("the older refresh wrote its rules: %v, %v", written, err)
	}
	check(newer, []string{"0 3 * * *"}, "")
}

// TestEventIsolation covers KTD10. Two workers on one event create one run per pipeline. A
// pipeline whose compile cannot pin a resource gets a failed run while the other gets its run. A
// worker killed after one pipeline's run leaves the other to the next worker, with no duplicate.
func TestEventIsolation(t *testing.T) {
	f := newFixture(t)
	w := f.worker()
	repo := f.host.Repo(t, "team/app")
	file := map[string]string{"pipeline.yml": minimal, "pins.yml": `resources:
  repositories:
    - repository: gone
      name: team/missing
` + minimal}
	good := f.pipelineAt("good", "team/app.git", "pipeline.yml")
	pins := f.pipelineAt("pins", "team/app.git", "pins.yml")

	a := repo.Commit("main", "a", file)
	f.push(good.RepositoryID, "refs/heads/main", a)
	e, err := store.ClaimEvent(ctx, f.pool, time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	for range 2 {
		wg.Go(func() {
			if err := w.handle(ctx, e); err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()

	b := repo.Commit("main", "b", file)
	f.push(good.RepositoryID, "refs/heads/main", b)
	killed, kill := context.WithCancel(ctx)
	w.created = func(run store.Run) {
		if run.PipelineID == pins.ID {
			kill()
		}
	}
	e, err = store.ClaimEvent(ctx, f.pool, time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	if err := w.handle(killed, e); !errors.Is(err, context.Canceled) {
		t.Fatalf("killed worker: %v", err)
	}
	w.created = nil
	if err := w.handle(ctx, e); err != nil {
		t.Fatal(err)
	}

	if got := summary(f.runsOf(good.ID)); got != fmt.Sprintf("IndividualCI@refs/heads/main@%.7s queued, IndividualCI@refs/heads/main@%.7s queued", a, b) {
		t.Fatalf("good: %s", got)
	}
	got := f.runsOf(pins.ID)
	if s := summary(got); s != fmt.Sprintf("IndividualCI@refs/heads/main@%.7s Failed, IndividualCI@refs/heads/main@%.7s Failed", a, b) {
		t.Fatalf("pins: %s", s)
	}
	if ds := diagnostics(t, got[0]); len(ds) == 0 || !strings.Contains(strings.Join(ds, "\n"), "team/missing") {
		t.Fatalf("diagnostics %q", ds)
	}
}

// TestUnreachable covers KTD10: an event whose repository cannot be fetched is retried, and after
// the 10th attempt each pipeline it concerns gets a failed run that names the error.
func TestUnreachable(t *testing.T) {
	f := newFixture(t)
	w := f.worker()
	f.conn = f.connection(store.Connection{Name: "down", Kind: gitprovider.GenericGit, URL: "https://127.0.0.1:1"})
	one := f.pipelineAt("one", "team/app.git", "pipeline.yml")
	two := f.pipelineAt("two", "team/app.git", "other.yml")
	sha := strings.Repeat("a", 40)
	f.push(one.RepositoryID, "refs/heads/main", sha)
	drain(t, w)
	var attempts int
	var lastErr *string
	var processed bool
	if err := f.pool.QueryRow(ctx, "SELECT attempts, last_error, processed_at IS NOT NULL FROM trigger_events").Scan(&attempts,
		&lastErr, &processed); err != nil {
		t.Fatal(err)
	}
	if attempts != 1 || processed || lastErr == nil || !strings.Contains(*lastErr, "git host") || len(f.runsOf(one.ID)) != 0 {
		t.Fatalf("after one attempt: attempts %d, processed %v, last error %v", attempts, processed, lastErr)
	}

	if _, err := f.pool.Exec(ctx, "UPDATE trigger_events SET attempts = 9, claimed_until = NULL"); err != nil {
		t.Fatal(err)
	}
	drain(t, w)
	for _, pl := range []store.Pipeline{one, two} {
		got := f.runsOf(pl.ID)
		if s := summary(got); s != "IndividualCI@refs/heads/main@aaaaaaa Failed" {
			t.Fatalf("%s: %s", pl.Name, s)
		}
		if ds := diagnostics(t, got[0]); len(ds) != 1 || !strings.Contains(ds[0], "git host") || !strings.Contains(ds[0], "team/app") {
			t.Fatalf("%s: diagnostics %q", pl.Name, ds)
		}
	}
	if err := f.pool.QueryRow(ctx, "SELECT processed_at IS NOT NULL FROM trigger_events").Scan(&processed); err != nil || !processed {
		t.Fatalf("event processed %v, %v", processed, err)
	}
}

// TestUnreachableResource covers KTD10 for repository triggers: when a resource repository cannot be
// fetched, after the last attempt only a pipeline whose trigger takes the pushed branch gets a
// failed run.
func TestUnreachableResource(t *testing.T) {
	f := newFixture(t)
	w := f.worker()
	down := f.connection(store.Connection{Name: "down", Kind: gitprovider.GenericGit, URL: "https://127.0.0.1:1"})
	lib := func(branch string) string {
		return "resources:\n  repositories:\n    - repository: lib\n      name: team/lib\n      endpoint: down\n      trigger: [" +
			branch + "]\n" + minimal
	}
	f.host.Repo(t, "team/app").Commit("main", "add", map[string]string{"match.yml": lib("main"), "other.yml": lib("release/*")})
	match := f.pipelineAt("match", "team/app.git", "match.yml")
	other := f.pipelineAt("other", "team/app.git", "other.yml")
	f.refresh(w, match, other)
	libRepo, err := store.RepositoryByPath(ctx, f.pool, down.ID, "team/lib")
	if err != nil {
		t.Fatal(err)
	}
	f.push(libRepo.ID, "refs/heads/main", strings.Repeat("a", 40))
	drain(t, w)
	if _, err := f.pool.Exec(ctx, "UPDATE trigger_events SET attempts = 9, claimed_until = NULL WHERE processed_at IS NULL"); err != nil {
		t.Fatal(err)
	}
	drain(t, w)
	if got := summary(f.runsOf(match.ID)); got != "ResourceTrigger@refs/heads/main@ Failed" {
		t.Fatalf("match: %s", got)
	}
	if got := summary(f.runsOf(other.ID)); got != "" {
		t.Fatalf("other: %s", got)
	}
}

// TestCheck covers KTD9 on the worker side: a check event records what the host holds now, and the
// change it records starts its run.
func TestCheck(t *testing.T) {
	f := newFixture(t)
	w := f.worker()
	repo := f.host.Repo(t, "team/app")
	file := map[string]string{"pipeline.yml": minimal}
	a := repo.Commit("main", "a", file)
	b := repo.Commit("main", "b", file)
	pl := f.pipeline(f.conn, "app", "team/app.git")
	f.record(pl.RepositoryID, gitprovider.Sighting{Change: gitprovider.Change{Kind: gitprovider.ChangeBranch, Ref: "refs/heads/main",
		After: a}, Since: time.Now().Add(-time.Hour), Baseline: true})
	// A delivery whose before is not the stored commit is ambiguous: it queues a check.
	f.record(pl.RepositoryID, gitprovider.Sighting{Change: gitprovider.Change{Kind: gitprovider.ChangeBranch, Ref: "refs/heads/main",
		Before: strings.Repeat("c", 40), After: strings.Repeat("d", 40)}})
	drain(t, w)
	ref, err := store.RefByName(ctx, f.pool, pl.RepositoryID, gitprovider.ChangeBranch, "refs/heads/main")
	if err != nil {
		t.Fatal(err)
	}
	if got := summary(f.runsOf(pl.ID)); ref.SHA != b || got != fmt.Sprintf("IndividualCI@refs/heads/main@%.7s queued", b) {
		t.Fatalf("ref at %.7s, runs %s", ref.SHA, got)
	}
}

// TestRunAndWake: an idle Run loop handles an event at once when woken, and returns when its
// context ends.
func TestRunAndWake(t *testing.T) {
	f := newFixture(t)
	f.host.Repo(t, "team/app").Commit("main", "add", map[string]string{"pipeline.yml": minimal})
	pl := f.pipeline(f.conn, "app", "team/app.git")
	w := NewWorker(f.pool, f.c, slog.New(slog.DiscardHandler), Options{Idle: time.Hour})
	runCtx, stop := context.WithCancel(ctx)
	done := make(chan struct{})
	go func() {
		defer close(done)
		w.Run(runCtx)
	}()
	// Both loops find nothing and wait, then an event is queued as pipeline registration queues it.
	time.Sleep(200 * time.Millisecond)
	id := f.queue(store.NewEvent{Kind: "refresh", RepositoryID: pl.RepositoryID, PipelineID: pl.ID})
	w.Wake()
	w.Wake() // never blocks
	for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(20 * time.Millisecond) {
		var processed bool
		if err := f.pool.QueryRow(ctx, "SELECT processed_at IS NOT NULL FROM trigger_events WHERE id = $1", id).Scan(&processed); err != nil {
			t.Fatal(err)
		}
		if processed {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the woken worker did not handle the event")
		}
	}
	stop()
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("Run did not return after its context ended")
	}
}

// TestLeaseRenewal: a worker renews its claim while it works, so the event stays claimed past the
// lease and no other worker takes it.
func TestLeaseRenewal(t *testing.T) {
	f := newFixture(t)
	head := f.host.Repo(t, "team/app").Commit("main", "add", map[string]string{"pipeline.yml": minimal})
	pl := f.pipeline(f.conn, "app", "team/app.git")
	w := NewWorker(f.pool, f.c, slog.New(slog.DiscardHandler), Options{Lease: 300 * time.Millisecond})
	var claimed bool
	var err error
	w.created = func(run store.Run) {
		time.Sleep(time.Second)
		err = f.pool.QueryRow(ctx, "SELECT claimed_until > clock_timestamp() FROM trigger_events WHERE id = $1",
			*run.TriggerEventID).Scan(&claimed)
	}
	f.push(pl.RepositoryID, "refs/heads/main", head)
	drain(t, w)
	if err != nil || !claimed || len(f.runsOf(pl.ID)) != 1 {
		t.Fatalf("claimed after the lease: %v, %v; runs %s", claimed, err, summary(f.runsOf(pl.ID)))
	}
}

// TestPullAutoCancel covers AE10, R29 and KTD17. A new push to a pull request queues a run and
// requests the cancel of its older running run, unless the older run's own file set autoCancel:
// false, whatever the new run's file says. A close requests the cancel of that number's unfinished
// runs whose flag is on, in every pipeline on the repository, and starts nothing; the same number's
// run of a pipeline that only triggers on the repository is another repository's and stays.
func TestPullAutoCancel(t *testing.T) {
	f := newFixture(t)
	w := f.worker()
	repo := f.host.Repo(t, "team/app")
	files := func(one string) map[string]string {
		return map[string]string{"one.yml": "pr:\n  autoCancel: " + one + "\n" + minimal, "two.yml": "pr: [main]\n" + minimal}
	}
	base := repo.Commit("main", "base", files("false"))
	one := f.pipelineAt("one", "team/app.git", "one.yml")
	two := f.pipelineAt("two", "team/app.git", "two.yml")
	f.host.Repo(t, "team/lib").Commit("main", "lib", map[string]string{"pipeline.yml": "resources:\n  repositories:\n" +
		"    - repository: app\n      name: team/app\n      trigger: [main]\n" + minimal})
	lib := f.pipelineAt("lib", "team/lib.git", "pipeline.yml")
	f.refresh(w, lib)
	if err := store.InTx(ctx, f.pool, func(tx pgx.Tx) error {
		_, err := store.CreateRun(ctx, tx, store.NewRun{PipelineID: lib.ID, Reason: "PullRequest", SourceBranch: "refs/pull/7/head",
			Plan: map[string]any{}, PullRequest: map[string]any{"number": 7}, AutoCancel: true})
		return err
	}); err != nil {
		t.Fatal(err)
	}
	var last string // the head before, as a webhook delivery carries it
	pull := func(head string, closed bool) {
		t.Helper()
		f.record(one.RepositoryID, gitprovider.Sighting{Change: gitprovider.Change{Kind: gitprovider.ChangePull, Before: last,
			Closed: closed, Pull: gitprovider.PullRequest{Number: 7, Head: head, Source: "refs/heads/feature", Target: "refs/heads/main"}}})
		drain(t, w)
		last = head
	}
	state := func() string {
		var out []string
		for _, pl := range []store.Pipeline{one, two, lib} {
			for _, r := range f.runsOf(pl.ID) {
				out = append(out, fmt.Sprintf("%s@%.7s %s auto=%v canceled=%v", pl.Name, r.SourceSHA, r.Status, r.AutoCancel,
					r.CancelRequestedAt != nil && r.CanceledByUserID == nil))
			}
		}
		return strings.Join(out, ", ")
	}

	repo.SetRef("refs/heads/feature", base)
	first := repo.Commit("feature", "first", files("false"))
	pull(first, false)
	if err := store.StartRun(ctx, f.pool, f.runsOf(two.ID)[0].ID); err != nil {
		t.Fatal(err)
	}
	second := repo.Commit("feature", "second", files("true"))
	pull(second, false)
	want := fmt.Sprintf("one@%.7[1]s queued auto=false canceled=false, one@%.7[2]s queued auto=true canceled=false, "+
		"two@%.7[1]s running auto=true canceled=true, two@%.7[2]s queued auto=true canceled=false, lib@ queued auto=true canceled=false",
		first, second)
	if got := state(); got != want {
		t.Fatalf("after the second push:\n got %s\nwant %s", got, want)
	}
	pull(second, true)
	want = fmt.Sprintf("one@%.7[1]s queued auto=false canceled=false, one@%.7[2]s queued auto=true canceled=true, "+
		"two@%.7[1]s running auto=true canceled=true, two@%.7[2]s queued auto=true canceled=true, lib@ queued auto=true canceled=false",
		first, second)
	if got := state(); got != want {
		t.Fatalf("after the close:\n got %s\nwant %s", got, want)
	}
}

// TestPullNeutralPass covers R31 and docs/git-hosts.md section 5.2: a pull request whose path
// filters exclude it gets no run, and gets the neutral pass and a neutral status on its head.
func TestPullNeutralPass(t *testing.T) {
	f := newReportingFixture(t)
	w := f.worker()
	repo := f.host.Repo(t, "team/app")
	base := repo.Commit("main", "base", map[string]string{"pipeline.yml": "pr:\n  paths:\n    include: [src/*]\n" + minimal})
	pl := f.pipeline(f.conn, "app", "team/app.git")
	repo.SetRef("refs/heads/feature", base)
	head := repo.Commit("feature", "docs", map[string]string{"README.md": "hi"})
	f.record(pl.RepositoryID, gitprovider.Sighting{Change: gitprovider.Change{Kind: gitprovider.ChangePull,
		Pull: gitprovider.PullRequest{Number: 7, Head: head, Source: "refs/heads/feature", Target: "refs/heads/main"}}})
	drain(t, w)
	var passes int
	if err := f.pool.QueryRow(ctx, "SELECT count(*) FROM pull_neutral_passes WHERE pipeline_id = $1 AND pull_number = 7 AND sha = $2",
		pl.ID, head).Scan(&passes); err != nil {
		t.Fatal(err)
	}
	var state, desc string
	if err := f.pool.QueryRow(ctx, "SELECT state, description FROM git_status_outbox WHERE pipeline_id = $1 AND sha = $2",
		pl.ID, head).Scan(&state, &desc); err != nil {
		t.Fatalf("no status on the head: %v", err)
	}
	if runs := summary(f.runsOf(pl.ID)); runs != "" || passes != 1 || state != "neutral" || desc != "No changed path matched the filters" {
		t.Fatalf("runs %q, neutral passes %d, status %s %q", runs, passes, state, desc)
	}
}

// A fork's path filters come from its own head, so they cannot excuse it from review: a fork whose
// filters exclude its diff gets a run that waits for authorization, not a neutral pass.
func TestForkPullGetsNoNeutralPass(t *testing.T) {
	f := newReportingFixture(t)
	w := f.worker()
	repo := f.host.Repo(t, "team/app")
	base := repo.Commit("main", "base", map[string]string{"pipeline.yml": "pr:\n  paths:\n    include: [src/*]\n" + minimal})
	pl := f.pipeline(f.conn, "app", "team/app.git")
	repo.SetRef("refs/heads/feature", base)
	head := repo.Commit("feature", "docs", map[string]string{"README.md": "hi"})
	f.record(pl.RepositoryID, gitprovider.Sighting{Change: gitprovider.Change{Kind: gitprovider.ChangePull,
		Pull: gitprovider.PullRequest{Number: 7, Head: head, Source: "refs/heads/feature", Target: "refs/heads/main", Fork: true}}})
	drain(t, w)
	var passes int
	if err := f.pool.QueryRow(ctx, "SELECT count(*) FROM pull_neutral_passes WHERE pipeline_id = $1", pl.ID).Scan(&passes); err != nil {
		t.Fatal(err)
	}
	runs := f.runsOf(pl.ID)
	if len(runs) != 1 || passes != 0 || !runs[0].IsFork() || runs[0].Status != "queued" {
		t.Fatalf("runs %q, neutral passes %d", summary(runs), passes)
	}
}
