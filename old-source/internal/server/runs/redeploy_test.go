// SPDX-License-Identifier: Apache-2.0

package runs

import (
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"sync"
	"testing"

	"github.com/batikair/pipelines/internal/pipeline/plan"
	"github.com/batikair/pipelines/internal/server/gitprovider"
	"github.com/batikair/pipelines/internal/server/gitprovider/gittest"
	"github.com/batikair/pipelines/internal/server/store"
	"github.com/jackc/pgx/v5"
)

func checkout(alias string) *plan.Step { return &plan.Step{Kind: plan.StepCheckout, Repository: alias} }
func task(name string) *plan.Step      { return &plan.Step{Kind: plan.StepTask, Task: name} }

func deployJob(name string, deps ...string) *plan.Job {
	return &plan.Job{Name: name, Kind: plan.KindDeployment, DependsOn: append([]string{}, deps...), Deployment: &plan.Deployment{
		Strategy: "runOnce", Hooks: map[string]*plan.Hook{
			"deploy":    {Steps: []*plan.Step{checkout("self"), checkout("templates"), task("Bash")}, AutoDownload: true},
			"onFailure": {Steps: []*plan.Step{checkout("self"), task("Bash")}},
			"onSuccess": {Steps: []*plan.Step{checkout("self")}},
		}}}
}

// buildAndDeploy is AE8's Plan: Build (a job with checkout self and a publish) and two deploy
// stages that depend on it.
func buildAndDeploy() *plan.Plan {
	return &plan.Plan{PlanVersion: plan.Version, Name: DefaultNameFormat, Stages: []*plan.Stage{
		{Name: "Build", DependsOn: []string{}, Jobs: []*plan.Job{{Name: "Compile", Kind: plan.KindJob, DependsOn: []string{},
			Steps: []*plan.Step{checkout("self"), task("ArtifactPublish")}}}},
		{Name: "Test", DependsOn: []string{"Build"}, Jobs: []*plan.Job{deployJob("DeployTest")}},
		{Name: "Prod", DependsOn: []string{"Build", "Test"}, Jobs: []*plan.Job{deployJob("DeployProd")}},
	}}
}

// TestRewriteForRedeploy covers AE8, AE13 and R22: the guard's unit tests.
func TestRewriteForRedeploy(t *testing.T) {
	src := buildAndDeploy()
	before, _ := json.Marshal(src)
	got, err := RewriteForRedeploy(src)
	if err != nil {
		t.Fatal(err)
	}
	if after, _ := json.Marshal(src); string(after) != string(before) {
		t.Fatal("the rewrite changed the source Plan")
	}
	var names []string
	for _, st := range got.Stages {
		names = append(names, fmt.Sprintf("%s%v", st.Name, st.DependsOn))
	}
	if strings.Join(names, " ") != "Test[] Prod[Test]" {
		t.Fatalf("stages %v", names)
	}
	for _, st := range got.Stages {
		hooks := st.Jobs[0].Deployment.Hooks
		for name, h := range hooks {
			for _, s := range h.Steps {
				if s.Kind == plan.StepCheckout && s.Repository == "self" {
					t.Errorf("%s %s keeps checkout self", st.Name, name)
				}
			}
		}
		if d := hooks["deploy"]; len(d.Steps) != 2 || d.Steps[0].Repository != "templates" || !d.AutoDownload {
			t.Errorf("%s deploy hook %+v", st.Name, d.Steps)
		}
	}

	// AE13: a stage with a job and a deployment that depends on it keeps the deployment, free.
	mixed := &plan.Plan{PlanVersion: plan.Version, Stages: []*plan.Stage{{Name: "Release", DependsOn: []string{}, Jobs: []*plan.Job{
		{Name: "Compile", Kind: plan.KindJob, DependsOn: []string{}}, deployJob("Deploy", "Compile")}}}}
	got, err = RewriteForRedeploy(mixed)
	if err != nil || len(got.Stages) != 1 || len(got.Stages[0].Jobs) != 1 || got.Stages[0].Jobs[0].Name != "Deploy" ||
		!reflect.DeepEqual(got.Stages[0].Jobs[0].DependsOn, []string{}) {
		t.Fatalf("mixed stage: %+v %v", got, err)
	}

	if _, err := RewriteForRedeploy(&plan.Plan{PlanVersion: plan.Version, Stages: []*plan.Stage{{Name: "Build",
		Jobs: []*plan.Job{{Name: "Compile", Kind: plan.KindJob}}}}}); err == nil {
		t.Fatal("a Plan without deployment jobs was rewritten")
	}
}

// redeploySource stores a completed run of pl with p as its Plan and resources res, publishing
// artifact names through a dispatch of its own.
func (f *fixture) redeploySource(pl store.Pipeline, nr store.NewRun, p *plan.Plan, artifacts ...string) store.Run {
	f.t.Helper()
	nr.PipelineID, nr.Plan = pl.ID, p
	nr.BuildNumber, nr.Name = "20261020.1", "20261020.1 change"
	nr.Reason, nr.SourceBranch, nr.SourceSHA = cmpOr(nr.Reason, "Manual"), "refs/heads/main", strings.Repeat("a", 40)
	nr.Result = "Succeeded"
	var run store.Run
	if err := store.InTx(ctx, f.pool, func(tx pgx.Tx) (err error) {
		if _, err = store.LockPipeline(ctx, tx, pl.ID); err != nil {
			return err
		}
		run, err = store.CreateRun(ctx, tx, nr)
		return err
	}); err != nil {
		f.t.Fatal(err)
	}
	for i, name := range artifacts {
		d, err := store.CreateDispatch(ctx, f.pool, store.NewDispatch{PoolID: f.poolID(), RunID: &run.ID})
		if err != nil {
			f.t.Fatal(err)
		}
		if _, err := f.pool.Exec(ctx, `INSERT INTO artifacts (run_id, dispatch_id, name, object_key, sha256, size)
			VALUES ($1, $2, $3, $4, $5, 1)`, run.ID, d, name, fmt.Sprintf("k/%d/%d", run.ID, i), strings.Repeat("a", 64)); err != nil {
			f.t.Fatal(err)
		}
	}
	return run
}

func cmpOr(a, b string) string {
	if a != "" {
		return a
	}
	return b
}

func (f *fixture) poolID() int64 {
	f.t.Helper()
	var id int64
	if err := f.pool.QueryRow(ctx, "SELECT id FROM pools WHERE name = 'linux'").Scan(&id); err != nil {
		f.t.Fatal(err)
	}
	return id
}

func (f *fixture) user(name string) *store.User {
	f.t.Helper()
	u, err := store.CreateUser(ctx, f.pool, name, "", "Release "+name, "x", false)
	if err != nil {
		f.t.Fatal(err)
	}
	return &u
}

// redeploy prepares and creates a redeploy of src.
func (f *fixture) redeploy(src store.Run, u *store.User) (store.Run, error) {
	f.t.Helper()
	src, err := store.RunByID(ctx, f.pool, src.ID)
	if err != nil {
		f.t.Fatal(err)
	}
	r, err := f.c.PrepareRedeploy(ctx, src, u)
	if err != nil {
		return store.Run{}, err
	}
	var run store.Run
	err = store.InTx(ctx, f.pool, func(tx pgx.Tx) (err error) { run, err = CreateRedeploy(ctx, tx, r); return err })
	return run, err
}

// templatesRepo is a template repository on the host with one commit, pinned in the returned
// resources as alias templates next to self.
func (f *fixture) templatesRepo() (map[string]any, *gittest.Repo, string) {
	f.t.Helper()
	repo := f.host.Repo(f.t, "team/templates")
	sha := repo.Commit("main", "v1", map[string]string{"deploy.yml": "steps: []\n"})
	r, err := store.UpsertRepository(ctx, f.pool, f.conn.ID, "team/templates.git")
	if err != nil {
		f.t.Fatal(err)
	}
	return map[string]any{"templates": map[string]any{"repository": r.ID, "sha": sha, "ref": "refs/heads/main"}}, repo, sha
}

func TestRedeploy(t *testing.T) {
	f := newFixture(t)
	pl := f.pipeline(f.conn, "app", "team/app.git")
	res, repo, tmpl := f.templatesRepo()
	// Covers AE9: the template branch moves on after the source run pinned v1.
	repo.Commit("main", "v2", map[string]string{"deploy.yml": "steps: [x]\n"})
	src := f.redeploySource(pl, store.NewRun{Resources: res, Parameters: map[string]any{"env": "prod"},
		Variables: map[string]string{"queued": "yes"}}, buildAndDeploy(), "drop")
	u := f.user("rm")

	run, err := f.redeploy(src, u)
	if err != nil {
		t.Fatal(err)
	}
	if run.Reason != "Redeploy" || run.RedeployOfRunID == nil || *run.RedeployOfRunID != src.ID || run.Status != "queued" ||
		run.BuildNumber != "20261022.1" || run.SourceSHA != src.SourceSHA || run.SourceBranch != src.SourceBranch ||
		string(run.Resources) != string(src.Resources) || string(run.Parameters) != string(src.Parameters) ||
		string(run.Variables) != string(src.Variables) || run.RequestedFor != "Release rm" || *run.RequestedByUserID != u.ID {
		t.Fatalf("redeploy run %+v", run)
	}
	var p plan.Plan
	if err := json.Unmarshal(run.Plan, &p); err != nil || len(p.Stages) != 2 || p.Stages[0].Name != "Test" {
		t.Fatalf("plan %+v %v", p.Stages, err)
	}
	var data map[string]any
	if err := f.pool.QueryRow(ctx, "SELECT data FROM audit_log WHERE action = 'run.redeploy' AND target_id = $1 AND actor_user_id = $2",
		fmt.Sprint(run.ID), u.ID).Scan(&data); err != nil || data["redeployOfRunId"] != float64(src.ID) {
		t.Fatalf("audit %v %v", data, err)
	}
	remote, err := gitprovider.RemoteOf(f.c.Sealer, f.conn, "team/templates.git")
	if err != nil {
		t.Fatal(err)
	}
	if ok, err := f.c.Mirrors.Mirror(res["templates"].(map[string]any)["repository"].(int64), remote).HasCommit(ctx, tmpl); err != nil || !ok {
		t.Errorf("pinned template commit not on the mirror: %v %v", ok, err)
	}

	pl2, conn := pl, f.conn
	vars := Predefined(run, pl2, conn, "")
	if vars["Build.IsRedeploy"] != "True" || vars["Build.RedeployOfBuildId"] != fmt.Sprint(src.ID) || vars["Build.Reason"] != "Redeploy" {
		t.Errorf("redeploy variables %v", vars)
	}
	if vars = Predefined(src, pl2, conn, ""); vars["Build.IsRedeploy"] != "False" || vars["Build.RedeployOfBuildId"] != "" {
		t.Errorf("build variables %v", vars)
	}

	// Covers AE7: the redeploy run names its source.
	_, err = f.redeploy(run, u)
	if want := fmt.Sprintf("run %d cannot be redeployed: it is a redeploy of run %d; redeploy run %d", run.ID, src.ID, src.ID); err == nil || err.Error() != want {
		t.Errorf("redeploy of a redeploy: %v", err)
	}
}

// TestRedeployRefused covers AE6 and the other R19 rules.
func TestRedeployRefused(t *testing.T) {
	f := newFixture(t)
	pl := f.pipeline(f.conn, "app", "team/app.git")
	up := f.pipeline(f.conn, "up", "team/up.git")
	failed := f.redeploySource(pl, store.NewRun{}, buildAndDeploy(), "drop")
	f.pool.Exec(ctx, "UPDATE runs SET result = 'Failed' WHERE id = $1", failed.ID)
	pr := f.redeploySource(pl, store.NewRun{Reason: "PullRequest", PullRequest: map[string]any{"number": 3}}, buildAndDeploy(), "drop")
	bare := f.redeploySource(pl, store.NewRun{}, buildAndDeploy())
	pruned := f.redeploySource(pl, store.NewRun{}, buildAndDeploy(), "drop")
	upRun := f.redeploySource(up, store.NewRun{}, buildAndDeploy(), "lib")
	pinsPruned := f.redeploySource(pl, store.NewRun{Resources: map[string]any{"up": map[string]any{"pipeline": up.ID, "run": upRun.ID}}},
		buildAndDeploy(), "drop")
	noDeploy := f.redeploySource(pl, store.NewRun{}, &plan.Plan{PlanVersion: plan.Version, Stages: []*plan.Stage{{Name: "Build",
		Jobs: []*plan.Job{{Name: "Compile", Kind: plan.KindJob}}}}}, "drop")
	for _, id := range []int64{pruned.ID, upRun.ID} {
		if err := store.InTx(ctx, f.pool, func(tx pgx.Tx) error { _, err := store.PruneRun(ctx, tx, id); return err }); err != nil {
			t.Fatal(err)
		}
	}
	for _, tc := range []struct {
		src  store.Run
		want string
	}{
		{failed, fmt.Sprintf("run %d cannot be redeployed: result is Failed (Succeeded required)", failed.ID)},
		{pr, "it is a pull request run"},
		{bare, "it has no artifacts"},
		{pruned, "artifact 'drop' of run"},
		{pinsPruned, fmt.Sprintf("artifact 'lib' of run %d was pruned", upRun.ID)},
		{noDeploy, "it has no deployment job"},
	} {
		_, err := f.redeploy(tc.src, nil)
		var nr *NotRedeployable
		if !errors.As(err, &nr) || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("run %d: %v, want %q", tc.src.ID, err, tc.want)
		}
	}
}

// TestRedeployPinnedArtifacts: a source that publishes nothing itself redeploys when a pipeline
// resource it pinned holds artifacts.
func TestRedeployPinnedArtifacts(t *testing.T) {
	f := newFixture(t)
	pl := f.pipeline(f.conn, "deploy", "team/deploy.git")
	up := f.pipeline(f.conn, "app", "team/app.git")
	upRun := f.redeploySource(up, store.NewRun{}, buildAndDeploy(), "drop")
	p := buildAndDeploy()
	for _, st := range p.Stages[1:] {
		st.Jobs[0].Deployment.Hooks["deploy"].Steps = []*plan.Step{task("Bash")}
	}
	src := f.redeploySource(pl, store.NewRun{Resources: map[string]any{"app": map[string]any{"pipeline": up.ID, "run": upRun.ID}}}, p)
	run, err := f.redeploy(src, nil)
	if err != nil || string(run.Resources) != string(src.Resources) {
		t.Fatalf("redeploy: %+v %v", run.Resources, err)
	}
}

// TestRedeployMissingTemplateCommit covers R25: a pinned commit the host no longer has refuses the
// redeploy before any run exists.
func TestRedeployMissingTemplateCommit(t *testing.T) {
	f := newFixture(t)
	pl := f.pipeline(f.conn, "app", "team/app.git")
	res, _, _ := f.templatesRepo()
	res["templates"].(map[string]any)["sha"] = strings.Repeat("b", 40)
	src := f.redeploySource(pl, store.NewRun{Resources: res}, buildAndDeploy(), "drop")
	if _, err := f.redeploy(src, nil); err == nil || !strings.Contains(err.Error(), "can no longer be fetched") {
		t.Fatalf("missing commit: %v", err)
	}
	var n int
	f.pool.QueryRow(ctx, "SELECT count(*) FROM runs WHERE reason = 'Redeploy'").Scan(&n)
	if n != 0 {
		t.Fatalf("%d redeploy runs", n)
	}
}

// TestRedeployConcurrentCreate: a redeploy and a normal run of the same pipeline at once both
// succeed; both take the pipeline lock before the name counter.
func TestRedeployConcurrentCreate(t *testing.T) {
	f := newFixture(t)
	pl := f.pipeline(f.conn, "app", "team/app.git")
	res, _, _ := f.templatesRepo()
	src := f.redeploySource(pl, store.NewRun{Resources: res}, buildAndDeploy(), "drop")
	r, err := f.c.PrepareRedeploy(ctx, src, nil)
	if err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	errs := make([]error, 2)
	wg.Go(func() {
		errs[0] = store.InTx(ctx, f.pool, func(tx pgx.Tx) error { _, err := CreateRedeploy(ctx, tx, r); return err })
	})
	wg.Go(func() {
		errs[1] = store.InTx(ctx, f.pool, func(tx pgx.Tx) error {
			if _, err := store.LockPipeline(ctx, tx, pl.ID); err != nil {
				return err
			}
			_, err := store.CreateRun(ctx, tx, store.NewRun{PipelineID: pl.ID, Reason: "Manual", SourceBranch: "refs/heads/main"})
			return err
		})
	})
	wg.Wait()
	if errs[0] != nil || errs[1] != nil {
		t.Fatal(errs)
	}
}

// TestRewriteForRedeployKeepsOrder: a deployment that waited on another one only through a
// removed stage or job still waits on it.
func TestRewriteForRedeployKeepsOrder(t *testing.T) {
	job := func(name string, deps ...string) *plan.Job {
		return &plan.Job{Name: name, Kind: plan.KindJob, DependsOn: append([]string{}, deps...)}
	}
	src := &plan.Plan{PlanVersion: plan.Version, Stages: []*plan.Stage{
		{Name: "Build", DependsOn: []string{}, Jobs: []*plan.Job{job("Compile")}},
		{Name: "Staging", DependsOn: []string{"Build"}, Jobs: []*plan.Job{deployJob("DeployStaging")}},
		{Name: "Smoke", DependsOn: []string{"Staging"}, Jobs: []*plan.Job{job("Check")}},
		{Name: "Prod", DependsOn: []string{"Smoke"}, Jobs: []*plan.Job{
			deployJob("First"), job("Verify", "First"), deployJob("Second", "Verify")}},
	}}
	got, err := RewriteForRedeploy(src)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, st := range got.Stages {
		names = append(names, fmt.Sprintf("%s%v", st.Name, st.DependsOn))
		for _, j := range st.Jobs {
			names = append(names, fmt.Sprintf("%s%v", j.Name, j.DependsOn))
		}
	}
	if got := strings.Join(names, " "); got != "Staging[] DeployStaging[] Prod[Staging] First[] Second[First]" {
		t.Fatalf("rewritten: %s", got)
	}
}
