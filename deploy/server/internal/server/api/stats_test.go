// SPDX-License-Identifier: Apache-2.0

package api

import (
	"math"
	"net/http"
	"strings"
	"testing"
	"time"

	"minzo.dev/minzo/internal/server/store"
)

// statsEnv is a project with two pipelines, neither with a creator, so a run belongs to whoever
// requested it and to nobody else: that is what an Own-scope aggregate is judged on.
type statsEnv struct {
	*env
	app, web store.Pipeline
	today    time.Time // midnight UTC of the day the window ends on
	admin    string    // the session of a global Admin, who sees every run
}

func newStatsEnv(t *testing.T) *statsEnv {
	t.Helper()
	e := newEnv(t)
	store.CreateProject(ctx, e.pool, "platform") // may exist already
	c, err := store.CreateConnection(ctx, e.pool, store.Connection{Project: "platform", Name: "repos",
		Kind: "generic-git", URL: "https://git.example", Auth: []byte("sealed"), TriggerMode: "webhook", PollIntervalSeconds: 60})
	if err != nil {
		t.Fatal(err)
	}
	s := &statsEnv{env: e, today: time.Now().UTC().Truncate(24 * time.Hour)}
	// The production deploys figure counts the deploys to an environment flagged production
	// (migration 0039), so the project needs the rows: one flagged, one not.
	s.environment("platform", "production", true)
	s.environment("platform", "staging", false)
	s.app, s.web = s.pipeline(c.ID, "app"), s.pipeline(c.ID, "web")
	s.admin = e.session(e.user("stats.admin", global("admin")))
	return s
}

func (e *statsEnv) pipeline(conn int64, name string) store.Pipeline {
	e.t.Helper()
	repo, err := store.UpsertRepository(ctx, e.pool, conn, "platform/"+name)
	if err != nil {
		e.t.Fatal(err)
	}
	p, err := store.CreatePipeline(ctx, e.pool, store.NewPipeline{Project: "platform", Name: name, RepositoryID: repo.ID,
		DefaultBranch: "main", YAMLPath: "pipeline.yml", StatusName: name})
	if err != nil {
		e.t.Fatal(err)
	}
	return p
}

// run places one run of pipeline in time: created at created, running secs seconds, ending with
// result ("": still running) on branch main, requested by user (0: nobody). Tests must call it in
// time order, because a run's id rises with its creation and the fix pairing orders on the id.
func (e *statsEnv) run(pipeline int64, user int64, result string, created time.Time, secs int) int64 {
	e.t.Helper()
	r := createRun(e.t, e.pool, pipeline, nil, false)
	status, finished := "running", any(nil)
	if result != "" {
		status, finished = "completed", created.Add(time.Duration(secs)*time.Second)
	}
	if _, err := e.pool.Exec(ctx, `UPDATE runs SET created_at = $2, started_at = $2, finished_at = $3, status = $4,
		result = nullif($5, ''), requested_by_user_id = nullif($6, 0) WHERE id = $1`,
		r.ID, created, finished, status, result, user); err != nil {
		e.t.Fatal(err)
	}
	return r.ID
}

// environment creates environment name in project, production or not, and returns its id.
func (e *statsEnv) environment(project, name string, production bool) int64 {
	e.t.Helper()
	env, err := store.CreateEnvironmentBy(ctx, e.pool, project, name, nil, production)
	if err != nil {
		e.t.Fatal(err)
	}
	return env.ID
}

// deployed gives run one passed deployment job per environment named. Which of them count as
// production deploys is the environments' production flag, never their name.
func (e *statsEnv) deployed(run int64, environments ...string) {
	e.t.Helper()
	if err := store.CreateStages(ctx, e.pool, run, []string{"Deploy"}); err != nil {
		e.t.Fatal(err)
	}
	st, err := store.StagesOfRun(ctx, e.pool, run)
	if err != nil {
		e.t.Fatal(err)
	}
	for i, environment := range environments {
		if _, err := e.pool.Exec(ctx, `INSERT INTO run_jobs (run_id, stage_id, name, position, total, kind, environment,
			status, result) VALUES ($1, $2, $3, $4, 1, 'deployment', $5, 'completed', 'Succeeded')`,
			run, st[0].ID, "Ship"+itoa(int64(i)), i, environment); err != nil {
			e.t.Fatal(err)
		}
	}
}

// failed gives run one stage named stage whose single job failed, recording reason as its error
// issue ("": the job records none).
func (e *statsEnv) failed(run int64, stage, reason string) {
	e.t.Helper()
	if err := store.CreateStages(ctx, e.pool, run, []string{stage}); err != nil {
		e.t.Fatal(err)
	}
	st, err := store.StagesOfRun(ctx, e.pool, run)
	if err != nil {
		e.t.Fatal(err)
	}
	for _, s := range st {
		if s.Name != stage {
			continue
		}
		if _, err := e.pool.Exec(ctx, `INSERT INTO run_jobs (run_id, stage_id, name, position, total, kind, status,
				result, issues)
			VALUES ($1, $2, 'Unit', 0, 1, 'job', 'completed', 'Failed',
				CASE WHEN $3 = '' THEN '[]'::jsonb
					ELSE jsonb_build_array(jsonb_build_object('type', 'error', 'message', $3::text)) END)`,
			run, s.ID, reason); err != nil {
			e.t.Fatal(err)
		}
		return
	}
	e.t.Fatalf("no stage %s on run %d", stage, run)
}

// otherPipeline creates project name with one pipeline called api and returns it, for the aggregates
// that must cover every project the caller sees and no other.
func (e *statsEnv) otherPipeline(name string) store.Pipeline {
	e.t.Helper()
	store.CreateProject(ctx, e.pool, name) // may exist already
	c, err := store.CreateConnection(ctx, e.pool, store.Connection{Project: name, Name: "repos", Kind: "generic-git",
		URL: "https://git.example", Auth: []byte("sealed"), TriggerMode: "webhook", PollIntervalSeconds: 60})
	if err != nil {
		e.t.Fatal(err)
	}
	repo, err := store.UpsertRepository(ctx, e.pool, c.ID, name+"/api")
	if err != nil {
		e.t.Fatal(err)
	}
	p, err := store.CreatePipeline(ctx, e.pool, store.NewPipeline{Project: name, Name: "api", RepositoryID: repo.ID,
		DefaultBranch: "main", YAMLPath: "pipeline.yml", StatusName: "api"})
	if err != nil {
		e.t.Fatal(err)
	}
	return p
}

// stats calls the route as the global admin with query and returns the answer.
func (e *statsEnv) stats(query string) map[string]any {
	e.t.Helper()
	return e.do(req{method: "GET", path: "/api/runs/stats" + query, cookie: e.admin, csrf: true}).
		want(http.StatusOK).json()
}

// day returns the bucket of days labelled date, so a test never depends on where in the series it fell.
func day(t *testing.T, got map[string]any, date string) map[string]any {
	t.Helper()
	for _, b := range got["days"].([]any) {
		m := b.(map[string]any)
		if m["date"] == date {
			return m
		}
	}
	t.Fatalf("no bucket for %s in %v", date, got["days"])
	return nil
}

// about fails unless the JSON number at key is within a thousandth of want.
func about(t *testing.T, m map[string]any, key string, want float64) {
	t.Helper()
	got, ok := m[key].(float64)
	if !ok || math.Abs(got-want) > 0.001 {
		t.Errorf("%s is %v, want %v", key, m[key], want)
	}
}

// TestRunStats covers the dashboard boards' tiles and charts over one project: the window's totals
// against the window before it, one bucket per day with no gap for a day nothing ran, the median
// and 95th percentile of the run times, the production deploys, and the median time a failure took
// to be fixed.
func TestRunStats(t *testing.T) {
	e := newStatsEnv(t)
	d := func(n int, h time.Duration) time.Time { return e.today.AddDate(0, 0, n).Add(h) }
	// In time order, because the fix pairing reads the runs in id order.
	e.run(e.app.ID, 0, "Succeeded", d(-9, time.Hour), 600) // the window before this one
	e.run(e.app.ID, 0, "Succeeded", d(-3, time.Hour), 300)
	e.run(e.web.ID, 0, "Failed", d(-2, time.Hour), 100)     // finishes at -2d 01:01:40
	e.run(e.web.ID, 0, "Succeeded", d(-2, 2*time.Hour), 50) // the fix, 3550 s later
	ship := e.run(e.app.ID, 0, "Succeeded", d(0, time.Hour), 60)
	e.run(e.app.ID, 0, "Succeeded", d(0, time.Hour), 120)
	e.run(e.app.ID, 0, "Failed", d(0, time.Hour), 60)
	e.deployed(ship, "production")

	got := e.stats("?project=platform")
	w := got["window"].(map[string]any)
	if w["days"] != float64(7) || w["timeZone"] != "UTC" ||
		w["to"] != e.today.Format(time.DateOnly) || w["from"] != d(-6, 0).Format(time.DateOnly) {
		t.Fatalf("window %v", w)
	}
	// The figure follows the production flag, so the window names no environment and the route
	// takes no environment parameter.
	if _, ok := w["environment"]; ok {
		t.Errorf("window carries an environment: %v", w)
	}
	cur := got["current"].(map[string]any)
	if cur["runs"] != float64(6) || cur["succeeded"] != float64(4) || cur["failed"] != float64(2) ||
		cur["completed"] != float64(6) || cur["deploys"] != float64(1) {
		t.Errorf("current %v", cur)
	}
	about(t, cur, "successRate", 4.0/6*100)
	about(t, cur, "medianSeconds", 80)      // [50 60 60 100 120 300]
	about(t, cur, "p95Seconds", 255)        // interpolated between 120 and 300
	about(t, cur, "timeToFixSeconds", 3550) // the one failure that was fixed
	prev := got["previous"].(map[string]any)
	if prev["runs"] != float64(1) || prev["succeeded"] != float64(1) {
		t.Errorf("previous %v", prev)
	}
	about(t, prev, "medianSeconds", 600)
	about(t, prev, "successRate", 100)
	if prev["timeToFixSeconds"] != nil {
		t.Errorf("previous timeToFixSeconds %v, want null", prev["timeToFixSeconds"])
	}
	// Two windows of buckets, so a seven-day window still draws the boards' fourteen bars.
	if n := len(got["days"].([]any)); n != 14 {
		t.Fatalf("%d buckets, want 14", n)
	}
	today := day(t, got, e.today.Format(time.DateOnly))
	if today["runs"] != float64(3) || today["failed"] != float64(1) || today["deploys"] != float64(1) {
		t.Errorf("today %v", today)
	}
	about(t, today, "medianSeconds", 60)
	about(t, day(t, got, d(-2, 0).Format(time.DateOnly)), "timeToFixSeconds", 3550)
	// A day nothing ran is a zeroed bucket, not a missing one, and its rate and percentiles are
	// null: nought runs is not a clean day, and no duration is not an instant run.
	quiet := day(t, got, d(-1, 0).Format(time.DateOnly))
	if quiet["runs"] != float64(0) || quiet["successRate"] != nil || quiet["medianSeconds"] != nil ||
		quiet["p95Seconds"] != nil || quiet["timeToFixSeconds"] != nil {
		t.Errorf("a day with no run answers %v", quiet)
	}
	// With a project the answer carries the pipeline health rows and no project rows.
	if len(got["projects"].([]any)) != 0 {
		t.Errorf("projects %v, want none with ?project=", got["projects"])
	}
	rows := got["pipelines"].([]any)
	if len(rows) != 2 {
		t.Fatalf("%d pipeline rows, want 2", len(rows))
	}
	// A health row is the pipeline's newest runs, not the window's, so app's run from nine days
	// ago counts here although no tile covers it.
	app := rows[0].(map[string]any) // ordered by the newest run, so app comes first
	if app["name"] != "app" || app["judged"] != float64(5) || len(app["runs"].([]any)) != 5 {
		t.Errorf("app row %v", app)
	}
	about(t, app, "successRate", 80)
	about(t, app, "medianSeconds", 120) // [60 60 120 300 600]
	last := app["runs"].([]any)[4].(map[string]any)
	if last["status"] != "completed" || last["result"] != "Failed" {
		t.Errorf("newest run of app %v", last)
	}
}

// TestRunStatsOwnScope covers plan R18 over an aggregate: a caller holding runs.view at Own scope
// must not be able to read another user's runs out of a count, a percentile or a median. Getting
// this wrong leaks run data without ever naming a run.
func TestRunStatsOwnScope(t *testing.T) {
	e := newStatsEnv(t)
	mine := e.user("own.user", global("own"))
	other := e.user("other.user", global("developer"))
	d := func(n int, h time.Duration) time.Time { return e.today.AddDate(0, 0, n).Add(h) }
	e.run(e.app.ID, mine.ID, "Succeeded", d(-2, time.Hour), 10)
	e.run(e.app.ID, mine.ID, "Succeeded", d(-2, 2*time.Hour), 20)
	e.run(e.app.ID, mine.ID, "Succeeded", d(-1, time.Hour), 30)
	// The other user's runs are long and carry the only failure and fix, so a leak moves every
	// number the Own caller is answered.
	e.run(e.web.ID, other.ID, "Failed", d(-1, 2*time.Hour), 1000)
	e.run(e.web.ID, other.ID, "Succeeded", d(-1, 4*time.Hour), 2000)
	e.run(e.web.ID, other.ID, "Succeeded", d(0, time.Hour), 3000)

	admin := e.stats("?project=platform")["current"].(map[string]any)
	if admin["runs"] != float64(6) || admin["failed"] != float64(1) || admin["timeToFixSeconds"] == nil {
		t.Fatalf("the fixture does not hold both users' runs: %v", admin)
	}
	got := e.do(req{method: "GET", path: "/api/runs/stats?project=platform", cookie: e.session(mine), csrf: true}).
		want(http.StatusOK).json()
	cur := got["current"].(map[string]any)
	if cur["runs"] != float64(3) || cur["succeeded"] != float64(3) || cur["failed"] != float64(0) {
		t.Errorf("an Own caller's totals are %v, want only their three runs", cur)
	}
	about(t, cur, "medianSeconds", 20)
	about(t, cur, "p95Seconds", 29)
	if cur["timeToFixSeconds"] != nil {
		t.Errorf("an Own caller is told another user's time to fix: %v", cur["timeToFixSeconds"])
	}
	if b := day(t, got, e.today.Format(time.DateOnly)); b["runs"] != float64(0) {
		t.Errorf("today's bucket is %v, want no run: the only run today is another user's", b)
	}
	// pipelines.view is Own too, and neither pipeline has a creator, so no health row is theirs.
	if len(got["pipelines"].([]any)) != 0 {
		t.Errorf("pipelines %v, want none: the caller created neither", got["pipelines"])
	}
}

// TestRunStatsAllProjects covers board 01: without a project the answer sums every project the
// caller sees and carries one row per project instead of the pipeline rows.
func TestRunStatsAllProjects(t *testing.T) {
	e := newStatsEnv(t)
	store.CreateProject(ctx, e.pool, "payments")
	c, err := store.CreateConnection(ctx, e.pool, store.Connection{Project: "payments", Name: "repos",
		Kind: "generic-git", URL: "https://git.example", Auth: []byte("sealed"), TriggerMode: "webhook", PollIntervalSeconds: 60})
	if err != nil {
		t.Fatal(err)
	}
	repo, err := store.UpsertRepository(ctx, e.pool, c.ID, "payments/api")
	if err != nil {
		t.Fatal(err)
	}
	api, err := store.CreatePipeline(ctx, e.pool, store.NewPipeline{Project: "payments", Name: "api", RepositoryID: repo.ID,
		DefaultBranch: "main", YAMLPath: "pipeline.yml", StatusName: "api"})
	if err != nil {
		t.Fatal(err)
	}
	h := e.today.Add(time.Hour)
	e.run(e.app.ID, 0, "Succeeded", h, 10)
	e.run(e.app.ID, 0, "Failed", h, 30)
	e.run(api.ID, 0, "Succeeded", h, 100)

	got := e.stats("")
	if got["current"].(map[string]any)["runs"] != float64(3) {
		t.Errorf("all projects current %v", got["current"])
	}
	if len(got["pipelines"].([]any)) != 0 {
		t.Errorf("pipelines %v, want none without ?project=", got["pipelines"])
	}
	rows := got["projects"].([]any)
	if len(rows) != 2 {
		t.Fatalf("%d project rows, want 2", len(rows))
	}
	first := rows[0].(map[string]any) // busiest first
	if first["project"] != "platform" || first["runs"] != float64(2) || first["succeeded"] != float64(1) {
		t.Errorf("platform row %v", first)
	}
	about(t, first, "successRate", 50)
	about(t, first, "medianSeconds", 20)
	// A caller with no role in payments is answered platform alone, and is not told payments exists.
	only := e.user("one.project", store.Assignment{Role: "developer", Project: "platform"})
	got = e.do(req{method: "GET", path: "/api/runs/stats", cookie: e.session(only), csrf: true}).want(http.StatusOK).json()
	if rows = got["projects"].([]any); len(rows) != 1 || rows[0].(map[string]any)["project"] != "platform" {
		t.Errorf("a caller with one project is answered %v", got["projects"])
	}
	if got["current"].(map[string]any)["runs"] != float64(2) {
		t.Errorf("a caller with one project sums %v", got["current"])
	}
}

// TestRunStatsFailures covers board 02's "Where runs fail" rows on the route: the stages that
// failed most over the window, worst first, each naming its pipeline and carrying the commonest
// reason its failures recorded, or null when none did. The rows are answered with a project and
// without one, and never carry a project the caller cannot read.
func TestRunStatsFailures(t *testing.T) {
	e := newStatsEnv(t)
	h := e.today.Add(time.Hour)
	// payments is a project the one-project caller below holds no role in, and it fails more often
	// than any stage of platform, so a leak would take the top row.
	api := e.otherPipeline("payments")
	for range 4 {
		e.failed(e.run(api.ID, 0, "Failed", h, 10), "Test", "the sandbox timed out")
	}
	// web's Test fails three times, twice for one reason; app's Deploy fails once recording none.
	e.failed(e.run(e.web.ID, 0, "Failed", h, 10), "Test", "the payment step timed out")
	e.failed(e.run(e.web.ID, 0, "Failed", h, 10), "Test", "the payment step timed out")
	e.failed(e.run(e.web.ID, 0, "Failed", h, 10), "Test", "a flake")
	e.failed(e.run(e.app.ID, 0, "Failed", h, 10), "Deploy", "")

	rows := e.stats("")["failures"].([]any) // every project, as the global admin
	if len(rows) != 3 {
		t.Fatalf("%d failure rows, want 3: %v", len(rows), rows)
	}
	first := rows[0].(map[string]any)
	if first["pipeline"] != "api" || first["pipelineId"] != float64(api.ID) || first["stage"] != "Test" ||
		first["failures"] != float64(4) || first["reason"] != "the sandbox timed out" {
		t.Errorf("worst row %v", first)
	}
	second := rows[1].(map[string]any)
	if second["pipeline"] != "web" || second["stage"] != "Test" || second["failures"] != float64(3) ||
		second["reason"] != "the payment step timed out" {
		t.Errorf("second row %v, want web / Test failing three times for the commonest of its reasons", second)
	}
	// A failure that recorded no error is null, not "": no reason recorded is not an empty reason.
	third := rows[2].(map[string]any)
	if third["pipeline"] != "app" || third["stage"] != "Deploy" || third["failures"] != float64(1) ||
		third["reason"] != nil {
		t.Errorf("third row %v, want app / Deploy with a null reason", third)
	}
	// With a project the rows cover that project alone.
	if rows = e.stats("?project=platform")["failures"].([]any); len(rows) != 2 ||
		rows[0].(map[string]any)["pipeline"] != "web" {
		t.Errorf("?project=platform answers %v, want platform's two rows", rows)
	}
	// And a caller with a role only in platform is answered the same, without naming a project
	// they cannot read, whether or not they ask for one.
	only := e.user("one.project.fails", store.Assignment{Role: "developer", Project: "platform"})
	got := e.do(req{method: "GET", path: "/api/runs/stats", cookie: e.session(only), csrf: true}).
		want(http.StatusOK).json()
	if rows = got["failures"].([]any); len(rows) != 2 || rows[0].(map[string]any)["pipeline"] != "web" ||
		rows[1].(map[string]any)["pipeline"] != "app" {
		t.Errorf("a caller with one project is answered %v", rows)
	}
}

// TestRunStatsWindowAndZone covers the window toggle and the day boundary: the days are cut in the
// zone the caller names, not the server's, so "the last 7 days" means the same on both; a window
// or a zone the server does not offer is refused rather than silently changed.
func TestRunStatsWindowAndZone(t *testing.T) {
	e := newStatsEnv(t)
	// 18:00 UTC three days ago is the next day at 02:00 in Kuala Lumpur, so the two zones file the
	// same run under different dates.
	at := e.today.AddDate(0, 0, -3).Add(18 * time.Hour)
	e.run(e.app.ID, 0, "Succeeded", at, 60)
	utc, kl := at.Format(time.DateOnly), at.Add(8*time.Hour).Format(time.DateOnly)

	got := e.stats("?project=platform")
	if day(t, got, utc)["runs"] != float64(1) || day(t, got, kl)["runs"] != float64(0) {
		t.Errorf("in UTC the run is filed under %s, not %s", kl, utc)
	}
	got = e.stats("?project=platform&tz=Asia/Kuala_Lumpur")
	if day(t, got, kl)["runs"] != float64(1) || day(t, got, utc)["runs"] != float64(0) {
		t.Errorf("in Asia/Kuala_Lumpur the run is filed under %s, not %s", utc, kl)
	}
	if got["window"].(map[string]any)["timeZone"] != "Asia/Kuala_Lumpur" {
		t.Errorf("window %v", got["window"])
	}
	if n := len(e.stats("?project=platform&days=30")["days"].([]any)); n != 60 {
		t.Errorf("a 30 day window has %d buckets, want 60", n)
	}
	// The route takes no environment parameter any more: one sent anyway is ignored, not refused,
	// and this value used to be the 400 for an over-long environment name.
	e.stats("?project=platform&environment=" + strings.Repeat("z", 201))
	for _, q := range []string{"?days=5", "?days=x", "?tz=Mars/Olympus", "?tz=" + strings.Repeat("z", 65)} {
		if got := e.do(req{method: "GET", path: "/api/runs/stats" + q, cookie: e.admin, csrf: true}); got.Code != http.StatusBadRequest {
			t.Errorf("%s answers %d, want 400: %s", q, got.Code, got.Body)
		}
	}
}

// TestRunStatsProductionDeploys covers what counts as a production deploy: a passed deploy to an
// environment the project flagged production (migration 0039), whatever that environment is
// called, and never one to an environment that is not flagged however production its name reads.
// This is the figure a name match got wrong for every project that calls production something
// else.
func TestRunStatsProductionDeploys(t *testing.T) {
	e := newStatsEnv(t)
	at := e.today.Add(time.Hour)
	// platform flags production (from the fixture) and live. Its regional is not flagged, though
	// another project flags an environment of that name.
	e.environment("platform", "live", true)
	e.environment("platform", "regional", false)
	store.CreateProject(ctx, e.pool, "payments")
	e.environment("payments", "regional", true)

	e.deployed(e.run(e.app.ID, 0, "Succeeded", at, 60), "staging")
	e.deployed(e.run(e.app.ID, 0, "Succeeded", at, 60), "regional")
	e.deployed(e.run(e.app.ID, 0, "Succeeded", at, 60), "live")
	e.deployed(e.run(e.app.ID, 0, "Succeeded", at, 60), "production", "live")

	// Two of the four runs: staging is not flagged; platform's regional is not flagged although
	// payments flags that name, which is what the join inside the run's own project settles; and
	// the run that reached two production environments counts once.
	cur := e.stats("?project=platform")["current"].(map[string]any)
	if cur["runs"] != float64(4) || cur["deploys"] != float64(2) {
		t.Fatalf("current %v", cur)
	}
	// The flag is editable, so the figure follows it: flag staging and the first run joins them.
	var staging int64
	e.pool.QueryRow(ctx, "SELECT id FROM environments WHERE name = 'staging'").Scan(&staging)
	if _, err := e.pool.Exec(ctx, "UPDATE environments SET production = true WHERE id = $1", staging); err != nil {
		t.Fatal(err)
	}
	if cur := e.stats("?project=platform")["current"].(map[string]any); cur["deploys"] != float64(3) {
		t.Fatalf("after flagging staging: %v", cur)
	}
}

// TestRunStatsEmptyWindow covers a project nothing has run in: every bucket is still there, zeroed,
// and every rate and percentile is null, so a sparkline has no gap and no tile reads as perfect.
func TestRunStatsEmptyWindow(t *testing.T) {
	e := newStatsEnv(t)
	got := e.stats("?project=platform")
	days := got["days"].([]any)
	if len(days) != 14 {
		t.Fatalf("%d buckets, want 14", len(days))
	}
	for _, b := range append(days, got["current"], got["previous"]) {
		m := b.(map[string]any)
		if m["runs"] != float64(0) || m["succeeded"] != float64(0) || m["completed"] != float64(0) ||
			m["deploys"] != float64(0) || m["successRate"] != nil || m["medianSeconds"] != nil ||
			m["p95Seconds"] != nil || m["timeToFixSeconds"] != nil {
			t.Fatalf("an empty window answers %v", m)
		}
	}
	if len(got["pipelines"].([]any)) != 0 {
		t.Errorf("pipelines %v, want none: no pipeline has a run", got["pipelines"])
	}
	// An empty list, not null: nothing failed, which a client must be able to iterate.
	if f, ok := got["failures"].([]any); !ok || len(f) != 0 {
		t.Errorf("failures %v, want []", got["failures"])
	}
}

// TestRunStatsFixOrder covers the one way a time to fix could come out negative: a run that passed
// while an older, longer run was still failing was never the fix for it, and a canceled run is
// neither a failure nor a fix.
func TestRunStatsFixOrder(t *testing.T) {
	e := newStatsEnv(t)
	h := e.today.Add(time.Hour)
	// The failure is created first and runs for an hour; the pass is created after it but finishes
	// first, so pairing on the id alone would answer a negative time to fix.
	e.run(e.app.ID, 0, "Failed", h, 3600)
	e.run(e.app.ID, 0, "Succeeded", h.Add(time.Minute), 60)
	if got := e.stats("?project=platform")["current"].(map[string]any); got["timeToFixSeconds"] != nil {
		t.Errorf("timeToFixSeconds is %v, want null: nothing fixed that failure", got["timeToFixSeconds"])
	}
	// A pass that really follows the failure is its fix.
	e.run(e.app.ID, 0, "Succeeded", h.Add(2*time.Hour), 60)
	about(t, e.stats("?project=platform")["current"].(map[string]any), "timeToFixSeconds", 3660)
}
