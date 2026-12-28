// SPDX-License-Identifier: Apache-2.0

package runs

import (
	"cmp"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"minzo.dev/minzo/internal/pipeline/diag"
	"minzo.dev/minzo/internal/pipeline/plan"
	"minzo.dev/minzo/internal/server/compiler"
	"minzo.dev/minzo/internal/server/gitprovider"
	"minzo.dev/minzo/internal/server/gitprovider/gittest"
	"minzo.dev/minzo/internal/server/secrets"
	"minzo.dev/minzo/internal/server/store"
	"minzo.dev/minzo/internal/server/store/storetest"
)

var ctx = context.Background()

// fixture is project platform with pool linux and a generic-git connection, repos, to a test git
// host. Run names see the clock at 2026-10-22.
type fixture struct {
	t    *testing.T
	pool *pgxpool.Pool
	host *gittest.Server
	c    *Creator
	conn store.Connection
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	return fixtureOn(t, gittest.New(t, ""))
}

// newReportingFixture is a fixture whose f.conn is a github connection, with a token and
// reportStatus on, so run creation writes outbox rows.
func newReportingFixture(t *testing.T) *fixture {
	t.Helper()
	const token = "t0ken"
	f := fixtureOn(t, gittest.New(t, "Basic "+base64.StdEncoding.EncodeToString([]byte("x-access-token:"+token))))
	f.conn = f.connection(store.Connection{Name: "hub", Kind: gitprovider.GitHub, URL: f.host.URL, ReportStatus: true,
		Auth: gitprovider.SealAuth(f.c.Sealer, gitprovider.Auth{Token: token})})
	return f
}

func fixtureOn(t *testing.T, host *gittest.Server) *fixture {
	t.Helper()
	pool := storetest.New(t)
	sealer, err := secrets.New(make([]byte, 32))
	if err != nil {
		t.Fatal(err)
	}
	comp, err := compiler.New()
	if err != nil {
		t.Fatal(err)
	}
	f := &fixture{t: t, pool: pool, host: host, c: &Creator{DB: pool, Compiler: comp, Sealer: sealer,
		Mirrors: &gitprovider.Mirrors{Dir: t.TempDir(), CAFile: host.CAFile},
		now:     func() time.Time { return time.Date(2026, 10, 22, 8, 30, 0, 0, time.UTC) }}}
	if _, err := store.CreateProject(ctx, pool, "platform"); err != nil {
		t.Fatal(err)
	}
	if _, err := store.CreatePool(ctx, pool, "linux", "", false); err != nil {
		t.Fatal(err)
	}
	f.conn = f.connection(store.Connection{Name: "repos", Kind: gitprovider.GenericGit, URL: host.URL})
	return f
}

// connection creates c in project platform, without auth and in webhook mode unless c says
// otherwise.
func (f *fixture) connection(c store.Connection) store.Connection {
	f.t.Helper()
	c.Project, c.PollIntervalSeconds = "platform", 60
	if c.Auth == nil {
		c.Auth = gitprovider.SealAuth(f.c.Sealer, gitprovider.Auth{})
	}
	c.TriggerMode = cmp.Or(c.TriggerMode, "webhook")
	got, err := store.CreateConnection(ctx, f.pool, c)
	if err != nil {
		f.t.Fatal(err)
	}
	return got
}

// pipeline registers pipeline name on repository path of conn, with pipeline.yml on main.
func (f *fixture) pipeline(conn store.Connection, name, path string) store.Pipeline {
	f.t.Helper()
	r, err := store.UpsertRepository(ctx, f.pool, conn.ID, path)
	if err != nil {
		f.t.Fatal(err)
	}
	p, err := store.CreatePipeline(ctx, f.pool, store.NewPipeline{Project: "platform", Name: name, RepositoryID: r.ID,
		DefaultBranch: "main", YAMLPath: "pipeline.yml", StatusName: name})
	if err != nil {
		f.t.Fatal(err)
	}
	return p
}

// create prepares req and stores its run.
func (f *fixture) create(req Request) (store.Run, *Prepared) {
	f.t.Helper()
	p, err := f.c.Prepare(ctx, req)
	if err != nil {
		f.t.Fatal(err)
	}
	var run store.Run
	if err := store.InTx(ctx, f.pool, func(tx pgx.Tx) (err error) { run, err = Create(ctx, tx, p); return err }); err != nil {
		f.t.Fatal(err)
	}
	return run, p
}

// entry is a runs.resources value of either shape.
type entry struct {
	Repository int64  `json:"repository"`
	SHA        string `json:"sha"`
	Ref        string `json:"ref"`
	Pipeline   int64  `json:"pipeline"`
	Run        int64  `json:"run"`
}

func resourcesOf(t *testing.T, run store.Run) map[string]entry {
	t.Helper()
	var res map[string]entry
	if err := json.Unmarshal(run.Resources, &res); err != nil {
		t.Fatal(err)
	}
	return res
}

const minimal = "pool: linux\nsteps:\n  - script: make\n"

// TestCreateAtBranchHead covers AE1 on the store side: a run compiled at a branch head stores that
// commit as its source and as the pinned self.
func TestCreateAtBranchHead(t *testing.T) {
	f := newFixture(t)
	head := f.host.Repo(t, "team/app").Commit("main", "Fix login redirect\n\nDetails.", map[string]string{"pipeline.yml": minimal})
	pl := f.pipeline(f.conn, "app", "team/app.git")
	run, _ := f.create(Request{Pipeline: pl, Reason: "IndividualCI", Branch: "main", SHA: head})
	if run.Status != "queued" || run.Result != nil || run.Reason != "IndividualCI" || run.SourceBranch != "refs/heads/main" ||
		run.SourceSHA != head || run.BuildNumber != "20261022.1" || run.Name != "20261022.1 Fix login redirect" ||
		run.RequestedFor != "Test Author" || run.Plan == nil {
		t.Fatalf("run %+v", run)
	}
	if got := resourcesOf(t, run); len(got) != 1 || got["self"] != (entry{Repository: pl.RepositoryID, SHA: head, Ref: "refs/heads/main"}) {
		t.Fatalf("resources %+v", got)
	}
}

// TestSourceMessage covers plan R66 and AE17: a run stores the commit subject its name carries, and
// none when its pipeline sets appendCommitMessageToRunName: false.
func TestSourceMessage(t *testing.T) {
	f := newFixture(t)
	repo := f.host.Repo(t, "team/app")
	with := repo.Commit("main", "Fix login redirect\n\nDetails.", map[string]string{"pipeline.yml": minimal})
	without := repo.Commit("main", "Fix the build", map[string]string{"pipeline.yml": "appendCommitMessageToRunName: false\n" + minimal})
	pl := f.pipeline(f.conn, "app", "team/app")
	for _, c := range []struct{ sha, name, message string }{
		{with, "20261022.1 Fix login redirect", "Fix login redirect"},
		{without, "20261022.2", ""},
	} {
		run, _ := f.create(Request{Pipeline: pl, Reason: "IndividualCI", Branch: "main", SHA: c.sha})
		var message string
		if err := f.pool.QueryRow(ctx, "SELECT source_message FROM runs WHERE id = $1", run.ID).Scan(&message); err != nil {
			t.Fatal(err)
		}
		if run.Name != c.name || message != c.message {
			t.Errorf("run %q stores source_message %q, want %q and %q", run.Name, message, c.name, c.message)
		}
	}
}

// TestFailedCompile: a file that does not compile, or whose name does not expand, stores a
// completed Failed run with its diagnostics and the default build number (R28).
func TestFailedCompile(t *testing.T) {
	f := newFixture(t)
	repo := f.host.Repo(t, "team/app")
	pl := f.pipeline(f.conn, "app", "team/app.git")
	for i, tc := range []struct{ file, want string }{
		{"name: custom$(Rev:.r)\npool: linux\nsteps:\n  - task: NoSuch@1\n", "pipeline.yml:4:5: unknown task 'NoSuch@1'"},
		{"name: $(Foo)\n" + minimal, "pipeline.yml:1:1: name: unknown token '$(Foo)'"},
	} {
		head := repo.Commit("main", "change", map[string]string{"pipeline.yml": tc.file})
		run, _ := f.create(Request{Pipeline: pl, Reason: "IndividualCI", SHA: head})
		var ds []struct {
			File, Message string
			Line, Col     int
		}
		if err := json.Unmarshal(run.Diagnostics, &ds); err != nil {
			t.Fatal(err)
		}
		if run.Status != "completed" || run.Result == nil || *run.Result != "Failed" || run.Plan != nil ||
			run.BuildNumber != "20261022."+strconv.Itoa(i+1) || len(ds) != 1 ||
			!strings.HasPrefix(fmt.Sprintf("%s:%d:%d: %s", ds[0].File, ds[0].Line, ds[0].Col, ds[0].Message), tc.want) {
			t.Fatalf("run %+v, diagnostics %+v", run, ds)
		}
	}
}

// TestManualRun: a manual run builds the branch head and is audited. A queue-time variable is
// kept, except one with a predefined name, which does not override the predefined value (R7).
// A missing branch is a diagnostic, and an unreachable host ErrHost (R29).
func TestManualRun(t *testing.T) {
	f := newFixture(t)
	head := f.host.Repo(t, "team/app").Commit("main", "add", map[string]string{
		"pipeline.yml": "pool: linux\nsteps:\n  - script: echo ${{ variables['Build.SourceBranch'] }}\n"})
	pl := f.pipeline(f.conn, "app", "team/app.git")
	u, err := store.CreateUser(ctx, f.pool, "dev.tan", "dev.tan@example.com", "Dev Tan", "hash", false)
	if err != nil {
		t.Fatal(err)
	}
	run, p := f.create(Request{Pipeline: pl, Reason: "Manual", Branch: "main", User: &u,
		Variables: map[string]string{"build.sourceBranch": "refs/heads/evil", "logLevel": "debug"}})
	var vars map[string]string
	if err := json.Unmarshal(run.Variables, &vars); err != nil {
		t.Fatal(err)
	}
	if script := p.Plan.Stages[0].Jobs[0].Steps[1].Inputs["script"]; script != "echo refs/heads/main" {
		t.Fatalf("script %q", script)
	}
	if run.SourceSHA != head || run.SourceBranch != "refs/heads/main" || fmt.Sprint(vars) != "map[logLevel:debug]" ||
		run.RequestedFor != "Dev Tan" || run.RequestedByUserID == nil || *run.RequestedByUserID != u.ID {
		t.Fatalf("run %+v, variables %v", run, vars)
	}
	audit, err := store.ListAudit(ctx, f.pool, store.AuditFilter{Action: "run.queue", Limit: 10})
	if err != nil || len(audit) != 1 || audit[0].ActorID != u.ID || audit[0].TargetID != strconv.FormatInt(run.ID, 10) {
		t.Fatalf("audit %+v, %v", audit, err)
	}

	missing, err := f.c.Prepare(ctx, Request{Pipeline: pl, Reason: "Manual", Branch: "nosuch", User: &u})
	if err != nil || missing.Plan != nil || len(missing.Diagnostics) != 1 || !strings.Contains(missing.Diagnostics[0].Message, "refs/heads/nosuch") {
		t.Fatalf("missing branch: %+v, %v", missing, err)
	}
	down := f.pipeline(f.connection(store.Connection{Name: "down", Kind: gitprovider.GenericGit, URL: "https://127.0.0.1:1"}), "down", "team/app.git")
	if _, err := f.c.Prepare(ctx, Request{Pipeline: down, Reason: "Manual", User: &u}); !errors.Is(err, ErrHost) {
		t.Fatalf("unreachable host: err = %v", err)
	}
}

// TestRevCounters: two runs of one name format get .1 and .2; another name starts at .1 (R30).
func TestRevCounters(t *testing.T) {
	f := newFixture(t)
	repo := f.host.Repo(t, "team/app")
	pl := f.pipeline(f.conn, "app", "team/app.git")
	nightly := repo.Commit("main", "n", map[string]string{"pipeline.yml": "name: nightly$(Rev:.r)\n" + minimal})
	var got []string
	for range 2 {
		run, _ := f.create(Request{Pipeline: pl, Reason: "IndividualCI", SHA: nightly})
		got = append(got, run.BuildNumber)
	}
	weekly := repo.Commit("main", "w", map[string]string{"pipeline.yml": "name: weekly$(Rev:.r)\n" + minimal})
	run, _ := f.create(Request{Pipeline: pl, Reason: "IndividualCI", SHA: weekly})
	if got = append(got, run.BuildNumber); fmt.Sprint(got) != "[nightly.1 nightly.2 weekly.1]" {
		t.Fatalf("build numbers %v", got)
	}
}

// TestPipelineResourcePins: a pipeline resource without version pins the newest Succeeded run of
// its source on the source's default branch; one with tags pins none; a request pins the run it
// names (KTD14, R25).
func TestPipelineResourcePins(t *testing.T) {
	f := newFixture(t)
	up := f.pipeline(f.conn, "orders-api", "team/up.git")
	finished := func(branch, result string) int64 {
		var run store.Run
		err := store.InTx(ctx, f.pool, func(tx pgx.Tx) (err error) {
			run, err = store.CreateRun(ctx, tx, store.NewRun{PipelineID: up.ID, Reason: "Manual", SourceBranch: branch, Result: result})
			return err
		})
		if err != nil {
			t.Fatal(err)
		}
		return run.ID
	}
	old := finished("refs/heads/main", "Succeeded")
	newest := finished("refs/heads/main", "Succeeded")
	finished("refs/heads/main", "Failed")
	finished("refs/heads/dev", "Succeeded")
	head := f.host.Repo(t, "team/app").Commit("main", "add", map[string]string{"pipeline.yml": `resources:
  pipelines:
    - pipeline: api
      source: Orders-API
    - pipeline: tagged
      source: orders-api
      tags: [ prod ]
    - pipeline: given
      source: orders-api
    - pipeline: mixed
      source: orders-api
      project: PLATFORM
` + minimal})
	run, _ := f.create(Request{Pipeline: f.pipeline(f.conn, "app", "team/app.git"), Reason: "IndividualCI", SHA: head,
		Pipelines: map[string]int64{"given": old}})
	res := resourcesOf(t, run)
	if res["api"] != (entry{Pipeline: up.ID, Run: newest}) || res["tagged"] != (entry{Pipeline: up.ID}) || res["given"] != (entry{Pipeline: up.ID, Run: old}) ||
		res["mixed"] != (entry{Pipeline: up.ID, Run: newest}) { // project typed in capitals
		t.Fatalf("resources %+v", res)
	}
}

// TestPullRequestRun: a pull request run builds refs/pull/<n>/head (AS1), sees the
// System.PullRequest variables, and stores its pull request.
func TestPullRequestRun(t *testing.T) {
	f := newFixture(t)
	head := f.host.Repo(t, "team/app").Commit("feature", "change", map[string]string{"pipeline.yml": "pool: linux\nsteps:\n" +
		"  - script: echo ${{ variables['System.PullRequest.IsFork'] }} ${{ variables['Build.SourceBranch'] }}\n"})
	pr := &gitprovider.PullRequest{Number: 7, Head: head, Source: "refs/heads/feature", Target: "refs/heads/main", Fork: true}
	run, p := f.create(Request{Pipeline: f.pipeline(f.conn, "app", "team/app.git"), Reason: "PullRequest", SHA: head, PullRequest: pr})
	var got pullRequest
	if err := json.Unmarshal(run.PullRequest, &got); err != nil {
		t.Fatal(err)
	}
	if script := p.Plan.Stages[0].Jobs[0].Steps[1].Inputs["script"]; run.SourceBranch != "refs/pull/7/head" ||
		got != (pullRequest{Number: 7, Source: "refs/heads/feature", Target: "refs/heads/main", IsFork: true}) || script != "echo True refs/pull/7/head" {
		t.Fatalf("run %+v, pull request %+v, script %q", run, got, script)
	}
}

// TestCreateStatus covers U10 Approach 4 and R31: creation recomputes the status of the run's
// commit, so a queued run writes a pending Queued outbox row and a run that did not compile a
// failed Compile failed one. A recompute that fails leaves the run created and marks it stale for
// the scheduler's tick, because reporting never changes a run.
func TestCreateStatus(t *testing.T) {
	f := newReportingFixture(t)
	repo := f.host.Repo(t, "team/app")
	pl := f.pipeline(f.conn, "app", "team/app.git")
	status := func(run store.Run) string {
		t.Helper()
		rows, err := store.StatusesOfRun(ctx, f.pool, run.ID)
		if err != nil {
			t.Fatal(err)
		}
		var out []string
		for _, r := range rows {
			out = append(out, fmt.Sprintf("%s %s %s", r.State, r.Description, r.Link))
		}
		return strings.Join(out, ", ")
	}
	f.c.PublicURL = "https://ci.example/"
	queued, _ := f.create(Request{Pipeline: pl, Reason: "IndividualCI", SHA: repo.Commit("main", "a", map[string]string{"pipeline.yml": minimal})})
	failed, _ := f.create(Request{Pipeline: pl, Reason: "IndividualCI", SHA: repo.Commit("main", "b",
		map[string]string{"pipeline.yml": "pool: linux\nsteps:\n  - task: NoSuch@1\n"})})
	if got := status(queued); got != fmt.Sprintf("pending Queued https://ci.example/runs/%d", queued.ID) {
		t.Fatalf("queued run: %q", got)
	}
	if got := status(failed); got != fmt.Sprintf("failed Compile failed https://ci.example/runs/%d", failed.ID) {
		t.Fatalf("compile-failed run: %q", got)
	}

	// Another transaction holds the commit's status lock, so the recompute times out.
	held := repo.Commit("main", "c", map[string]string{"pipeline.yml": minimal})
	p, err := f.c.Prepare(ctx, Request{Pipeline: pl, Reason: "IndividualCI", SHA: held})
	if err != nil {
		t.Fatal(err)
	}
	lock, err := f.pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer lock.Rollback(ctx)
	if err := store.LockStatus(ctx, lock, pl.ConnectionID, pl.RepositoryID, held, pl.StatusName); err != nil {
		t.Fatal(err)
	}
	var run store.Run
	if err := store.InTx(ctx, f.pool, func(tx pgx.Tx) (err error) {
		if _, err = tx.Exec(ctx, "SET LOCAL lock_timeout = '200ms'"); err != nil {
			return err
		}
		run, err = Create(ctx, tx, p)
		return err
	}); err != nil {
		t.Fatalf("creation failed with its recompute: %v", err)
	}
	if err := lock.Rollback(ctx); err != nil {
		t.Fatal(err)
	}
	if got, err := store.RunByID(ctx, f.pool, run.ID); err != nil || !got.StatusStale || got.Status != "queued" || status(got) != "" {
		t.Fatalf("run %+v, %v; statuses %q", got, err, status(got))
	}
}

// TestPredefined: Predefined rebuilds, from a pull request run's row, the predefined variables
// its compile saw (KTD6), read here from what the compiled script expanded.
func TestPredefined(t *testing.T) {
	f := newFixture(t)
	f.c.PublicURL = "https://ci.example"
	keys := []string{"Build.DefinitionName", "Build.IsRedeploy", "Build.Reason", "Build.RedeployOfBuildId", "Build.RequestedFor", "Build.Repository.Name",
		"Build.Repository.Provider", "Build.Repository.Uri", "Build.SourceBranch", "Build.SourceBranchName", "Build.SourceVersion",
		"System.DefinitionId", "System.Project", "System.ServerUri", "System.PullRequest.PullRequestId",
		"System.PullRequest.SourceBranch", "System.PullRequest.SourceCommitId", "System.PullRequest.TargetBranch",
		"System.PullRequest.IsFork"}
	var exprs []string
	for _, k := range keys {
		exprs = append(exprs, "${{ variables['"+k+"'] }}")
	}
	head := f.host.Repo(t, "team/app").Commit("feature", "change", map[string]string{
		"pipeline.yml": "pool: linux\nsteps:\n  - script: " + strings.Join(exprs, "|") + "\n"})
	pl := f.pipeline(f.conn, "app", "team/app.git")
	pr := &gitprovider.PullRequest{Number: 7, Head: head, Source: "refs/heads/feature", Target: "refs/heads/main", Fork: true}
	run, p := f.create(Request{Pipeline: pl, Reason: "PullRequest", SHA: head, PullRequest: pr})
	got := Predefined(run, pl, f.conn, f.c.PublicURL)
	var want []string
	for _, k := range keys {
		v, ok := got[k]
		if !ok {
			t.Fatalf("no %s in %v", k, got)
		}
		want = append(want, v)
	}
	if script := p.Plan.Stages[0].Jobs[0].Steps[1].Inputs["script"]; script != strings.Join(want, "|") || len(got) != len(keys) {
		t.Fatalf("compiled %q, rebuilt %v", script, got)
	}
}

// TestPipelineResourceVersion covers AE12, R36, R37 and R47: a version pins the newest selectable
// run with that build number, an unknown one fails the compile, tags pin nothing, and a resource
// on another project warns.
func TestPipelineResourceVersion(t *testing.T) {
	f := newFixture(t)
	up := f.pipeline(f.conn, "orders-api", "team/up.git")
	finished := func(number, reason string, redeployOf int64) int64 {
		var run store.Run
		err := store.InTx(ctx, f.pool, func(tx pgx.Tx) (err error) {
			run, err = store.CreateRun(ctx, tx, store.NewRun{PipelineID: up.ID, BuildNumber: number, Reason: reason,
				SourceBranch: "refs/heads/main", Result: "Succeeded", RedeployOfRunID: redeployOf})
			return err
		})
		if err != nil {
			t.Fatal(err)
		}
		return run.ID
	}
	first := finished("20261020.1", "Manual", 0)
	finished("20261021.1", "Manual", 0)
	finished("20261022.9", "Redeploy", first)
	if _, err := store.CreateProject(ctx, f.pool, "other"); err != nil {
		t.Fatal(err)
	}
	oc, err := store.CreateConnection(ctx, f.pool, store.Connection{Project: "other", Name: "repos", Kind: gitprovider.GenericGit,
		URL: f.host.URL, Auth: gitprovider.SealAuth(f.c.Sealer, gitprovider.Auth{}), TriggerMode: "webhook", PollIntervalSeconds: 60})
	if err != nil {
		t.Fatal(err)
	}
	r, err := store.UpsertRepository(ctx, f.pool, oc.ID, "team/lib.git")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.CreatePipeline(ctx, f.pool, store.NewPipeline{Project: "other", Name: "lib", RepositoryID: r.ID,
		DefaultBranch: "main", YAMLPath: "pipeline.yml", StatusName: "lib"}); err != nil {
		t.Fatal(err)
	}
	app := f.pipeline(f.conn, "app", "team/app.git")
	repo := f.host.Repo(t, "team/app")
	compile := func(resources string, allow func(string) bool) (store.Run, *Prepared) {
		head := repo.Commit("main", "change", map[string]string{"pipeline.yml": "resources:\n  pipelines:\n" + resources + minimal})
		return f.create(Request{Pipeline: app, Reason: "Manual", SHA: head, AllowProject: allow})
	}
	yes := func(string) bool { return true }
	no := func(string) bool { return false }

	run, p := compile("    - pipeline: api\n      source: orders-api\n      version: 20261020.1\n"+
		"    - pipeline: tagged\n      source: orders-api\n      version: 20261021.1\n      tags: [ prod ]\n"+
		"    - pipeline: lib\n      source: lib\n      project: other\n", yes)
	if res := resourcesOf(t, run); p.Plan == nil || res["api"] != (entry{Pipeline: up.ID, Run: first}) || res["tagged"] != (entry{Pipeline: up.ID}) {
		t.Fatalf("resources %+v, diagnostics %v", res, p.Diagnostics)
	}
	if len(p.Diagnostics) != 1 || !strings.Contains(p.Diagnostics[0].Message, "artifacts of project 'other' cannot be downloaded") {
		t.Errorf("diagnostics %v", p.Diagnostics)
	}
	for _, version := range []string{"20261099.9", "20261022.9"} {
		_, p = compile("    - pipeline: api\n      source: orders-api\n      version: "+version+"\n", yes)
		if p.Plan != nil || len(p.Diagnostics) != 1 || !strings.Contains(p.Diagnostics[0].Message, "pipeline resource 'api'") ||
			!strings.Contains(p.Diagnostics[0].Message, version) {
			t.Errorf("version %s: %v", version, p.Diagnostics)
		}
	}

	// F26: a requester who cannot view the target project gets the same build-safe warning and no
	// pin whether the project and pipeline exist ('other/lib') or not ('nowhere/ghost'), so the run
	// reveals nothing about a project they cannot see.
	for _, res := range []string{"    - pipeline: lib\n      source: lib\n      project: other\n",
		"    - pipeline: lib\n      source: ghost\n      project: nowhere\n"} {
		run, p := compile(res, no)
		if p.Plan == nil || len(p.Diagnostics) != 1 || p.Diagnostics[0].Severity != diag.Warning ||
			!strings.Contains(p.Diagnostics[0].Message, "is not available") {
			t.Errorf("unauthorized %q: plan %v, diagnostics %v", res, p.Plan != nil, p.Diagnostics)
		}
		if _, ok := resourcesOf(t, run)["lib"]; ok {
			t.Errorf("unauthorized %q pinned a run", res)
		}
	}
}

// TestVariableGroupCheck covers R9 and AE2: a Plan that names a group missing from the pipeline's
// project is refused with a diagnostic naming it, even when another project has that group.
func TestVariableGroupCheck(t *testing.T) {
	f := newFixture(t)
	if _, err := store.CreateProject(ctx, f.pool, "other"); err != nil {
		t.Fatal(err)
	}
	for _, project := range []string{"platform", "other"} {
		if _, err := store.CreateVariableGroup(ctx, f.pool, store.VariableGroup{Project: project, Name: project + "-g",
			Variables: map[string]store.GroupVariable{}}); err != nil {
			t.Fatal(err)
		}
	}
	app := f.pipeline(f.conn, "app", "team/app.git")
	repo := f.host.Repo(t, "team/app")
	for group, ok := range map[string]bool{"Platform-G": true, "other-g": false, "missing": false} {
		head := repo.Commit("main", "change", map[string]string{"pipeline.yml": "variables:\n  - group: " + group + "\n" + minimal})
		_, p := f.create(Request{Pipeline: app, Reason: "Manual", SHA: head})
		if ok != (p.Plan != nil) || !ok && (len(p.Diagnostics) != 1 || !strings.Contains(p.Diagnostics[0].Message,
			"project 'platform' has no variable group '"+group+"'")) {
			t.Errorf("group %s: plan %v, diagnostics %v", group, p.Plan != nil, p.Diagnostics)
		}
	}
}

// TestPlanNamesInAnyCase covers AE3 for plans (ADR 0025): a pool and an environment typed in
// another case are stored in the spelling of the object, and a missing environment still fails.
func TestPlanNamesInAnyCase(t *testing.T) {
	f := newFixture(t)
	if _, err := store.CreateEnvironment(ctx, f.pool, "platform", "staging"); err != nil {
		t.Fatal(err)
	}
	app := f.pipeline(f.conn, "app", "team/app.git")
	repo := f.host.Repo(t, "team/app")
	deploy := func(env string) string {
		return "pool: LINUX\nstages:\n  - stage: Deploy\n    jobs:\n      - deployment: Web\n        environment: " + env +
			"\n        strategy:\n          runOnce:\n            deploy:\n              steps:\n                - bash: echo hi\n"
	}
	head := repo.Commit("main", "deploy", map[string]string{"pipeline.yml": deploy("Staging")})
	_, p := f.create(Request{Pipeline: app, Reason: "Manual", SHA: head})
	if p.Plan == nil {
		t.Fatalf("diagnostics %v", p.Diagnostics)
	}
	job := p.Plan.Stages[0].Jobs[0]
	if job.Pool.Name != "linux" || job.Environment.Name != "staging" {
		t.Errorf("pool %q, environment %q; want the stored linux and staging", job.Pool.Name, job.Environment.Name)
	}
	head = repo.Commit("main", "missing", map[string]string{"pipeline.yml": deploy("Missing")})
	_, p = f.create(Request{Pipeline: app, Reason: "Manual", SHA: head})
	if p.Plan != nil || len(p.Diagnostics) != 1 || !strings.Contains(p.Diagnostics[0].Message, "environment 'Missing' does not exist") {
		t.Errorf("plan %v, diagnostics %v", p.Plan != nil, p.Diagnostics)
	}
}

// TestCreateDeletedPluginTask: a plugin task version deleted between the compile and the insert
// fails the creation, and no run is stored.
func TestCreateDeletedPluginTask(t *testing.T) {
	f := newFixture(t)
	head := f.host.Repo(t, "team/app").Commit("main", "add", map[string]string{"pipeline.yml": minimal})
	pl := f.pipeline(f.conn, "app", "team/app.git")
	p, err := f.c.Prepare(ctx, Request{Pipeline: pl, Reason: "Manual", SHA: head})
	if err != nil || p.Plan == nil {
		t.Fatalf("prepare: %v, %v", p, err)
	}
	s := p.Plan.Stages[0].Jobs[0].Steps[0]
	s.Task, s.Version, s.TaskID = "WebhookNotify", "1.2.0", "7f3c2a64-8c0e-4b8a-9d38-5b8f0d1c2e11"
	err = store.InTx(ctx, f.pool, func(tx pgx.Tx) error { _, err := Create(ctx, tx, p); return err })
	if !errors.Is(err, store.ErrPluginTaskGone) || !strings.Contains(err.Error(), "version 1.2.0 of task WebhookNotify") || len(f.runsOf(pl.ID)) != 0 {
		t.Fatalf("create: %v; runs %s", err, summary(f.runsOf(pl.ID)))
	}
}

// TestPluginPins reads each plugin task version a plan pins once, from job steps and deployment
// hooks, skips built-in task steps, and with only reads those stages alone.
func TestPluginPins(t *testing.T) {
	a := &plan.Step{Task: "WebhookNotify", Version: "1.2.0", TaskID: "7f3c2a64-8c0e-4b8a-9d38-5b8f0d1c2e11"}
	b := &plan.Step{Task: "Other", Version: "2.0.0", TaskID: "11111111-8c0e-4b8a-9d38-5b8f0d1c2e11"}
	p := &plan.Plan{Stages: []*plan.Stage{{Name: "Build", Jobs: []*plan.Job{
		{Steps: []*plan.Step{a, {Task: "Bash", Major: 3}, a}},
		{Deployment: &plan.Deployment{Hooks: map[string]*plan.Hook{"deploy": {Steps: []*plan.Step{b, a}}}}},
	}}, {Name: "Deploy", Jobs: []*plan.Job{{Steps: []*plan.Step{b}}}}}}
	got := store.PluginPins(p, nil)
	want := []store.PluginTaskPin{{ID: a.TaskID, Name: "WebhookNotify", Version: "1.2.0"}, {ID: b.TaskID, Name: "Other", Version: "2.0.0"}}
	if !slices.Equal(got, want) || store.PluginPins(nil, nil) != nil {
		t.Errorf("pins %v, want %v", got, want)
	}
	if got := store.PluginPins(p, map[string]bool{"Deploy": true}); !slices.Equal(got, want[1:]) {
		t.Errorf("Deploy pins %v, want %v", got, want[1:])
	}
}
