// SPDX-License-Identifier: Apache-2.0

package demoseed

import (
	"crypto/sha1"
	"encoding/hex"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"time"

	"github.com/batikair/pipelines/internal/pipeline/plan"
	"github.com/batikair/pipelines/internal/pipeline/ytree"
	"github.com/batikair/pipelines/internal/protocol"
	"github.com/batikair/pipelines/internal/server/auth"
	"github.com/batikair/pipelines/internal/server/checks"
	"github.com/batikair/pipelines/internal/server/compiler"
	"github.com/batikair/pipelines/internal/server/store"
)

// shortcut: run history is inserted by SQL where a status or time must be set, so it can drift
// from the real run lifecycle when a scheduler table changes, and the e2e harness seeds by its
// own path; the scheduler-pass and list-route tests fail first, merge the two seeders when they
// do (TD-112).
//
// shortcut: the queued demo run is a fork pull request waiting for authorization, because the
// scheduler starts any other queued run on its next tick and the seed must stay as written;
// use a plain queued run once the scheduler can hold one back (TD-125).

// The two demo pipelines. Every run of a demo pipeline compiles one of them with the real
// compiler, so its Plan is a real one.
const ciYAML = `pool: demo-linux
stages:
  - stage: Build
    jobs:
      - job: Compile
        steps:
          - checkout: self
          - bash: make build
            displayName: Compile the application
            env:
              REGISTRY_TOKEN: $(REGISTRY_TOKEN)
  - stage: Test
    dependsOn: Build
    jobs:
      - job: Unit
        steps:
          - bash: make test
            displayName: Run unit tests
      - job: Lint
        steps:
          - bash: make lint
            displayName: Lint
      - job: Integration
        steps:
          - bash: make integration
            displayName: Run integration tests
`

const deployYAML = `pool: demo-linux
stages:
  - stage: Build
    jobs:
      - job: Package
        steps:
          - checkout: self
          - bash: make package
            displayName: Package the release
            env:
              REGISTRY_TOKEN: $(REGISTRY_TOKEN)
          - publish: dist
            artifact: drop
            displayName: Upload Artifact
  - stage: Deploy_staging
    dependsOn: Build
    jobs:
      - deployment: Web
        environment: staging
        strategy:
          runOnce:
            deploy:
              steps:
                - bash: test -n "$(Build.BuildNumber)"
                  displayName: Validate Parameters
                - bash: echo "release $(Build.BuildNumber)"
                  displayName: Compute release label
                - publish: release.txt
                  artifact: plan-staging
                  displayName: Upload Artifact
                - bash: ./deploy.sh staging
                  displayName: Deploy to staging
                  env:
                    DEPLOY_TOKEN: $(DEPLOY_TOKEN)
  - stage: Deploy_production
    dependsOn: Deploy_staging
    jobs:
      - deployment: Web
        environment: Production
        strategy:
          runOnce:
            deploy:
              steps:
                - bash: test -n "$(Build.BuildNumber)"
                  displayName: Validate Parameters
                - bash: echo "release $(Build.BuildNumber)"
                  displayName: Compute release label
                - publish: release.txt
                  artifact: plan-production
                  displayName: Upload Artifact
                - bash: ./deploy.sh production
                  displayName: Deploy to production
                  env:
                    DEPLOY_TOKEN: $(DEPLOY_TOKEN)
`

// demoPipeline is a pipeline to register and the runs its history holds, oldest first. A run state
// is ok, fail, cancel, running, approval (waits at Production), approved, rejected, queued or
// redeploy (of the pipeline's first run: its Build stage is Skipped).
type demoPipeline struct {
	project, name, folder, conn, repo, yaml string
	runs                                    []string
}

var demoPipelines = []demoPipeline{
	{"Demo-Shop", "web-ci", "shop/web", "shop-github", "demo/shop", "ci", []string{"ok", "ok", "fail", "ok", "ok"}},
	{"Demo-Shop", "web-release", "shop/web", "shop-github", "demo/shop", "deploy", []string{"ok", "ok", "redeploy", "approval"}},
	{"Demo-Shop", "api-ci", "shop/api", "shop-github", "demo/shop", "ci", []string{"ok", "fail", "cancel", "running"}},
	{"Demo-Shop", "api-release", "shop/api", "shop-github", "demo/shop", "deploy", []string{"ok", "approved", "rejected"}},
	{"Demo-Shop", "infra-plan", "infra", "shop-devops", "demo/infra", "ci", []string{"ok", "ok"}},
	{"Demo-Shop", "shop-nightly", "", "shop-github", "demo/shop", "ci", []string{"ok", "ok", "fail"}},
	{"Demo-Platform", "platform-ci", "", "platform-gitlab", "demo/platform", "ci", []string{"ok", "ok", "queued"}},
	{"Demo-Platform", "platform-release", "", "platform-gitlab", "demo/platform", "deploy", []string{"ok", "ok"}},
	{"Demo-Platform", "tools-lint", "tools", "platform-git", "demo/tools", "ci", []string{"ok", "fail"}},
}

var stagesOf = map[string]map[string][]string{
	"ci": {"ok": {"ok", "ok"}, "fail": {"ok", "fail"}, "cancel": {"ok", "cancel"}, "running": {"ok", "run"}},
	"deploy": {"ok": {"ok", "ok", "ok"}, "approved": {"ok", "ok", "ok"}, "approval": {"ok", "ok", "wait"},
		"rejected": {"ok", "ok", "reject"}, "redeploy": {"skip", "ok", "ok"}},
}

// reruns are the runs that got a second attempt: the run n of a pipeline, by the rerun of a stage
// in a mode. The Test stage of web-ci run 3 failed in one job and passed in two, so its rerun
// carries those two over; the Build stage of the first web-release run is rerun whole.
var reruns = map[string]struct {
	n           int
	stage, mode string
}{
	"web-ci":      {2, "Test", store.RerunFailedMode},
	"web-release": {0, "Build", store.RerunStageMode},
}

// pins and favourites are the retention leases and stars the seed makes: pipeline, run number or
// "" for a star, and the user.
var pins = []struct {
	pipeline string
	number   int64
	user     string
	note     string
}{
	{"web-ci", 4, "demo.alice", "Release candidate build"},
	{"api-release", 2, "demo.admin", "Last known good deployment"},
}

var favourites = []struct{ pipeline, user string }{
	{"web-ci", "demo.admin"}, {"api-release", "demo.admin"}, {"web-release", "demo.alice"},
}

var subjects = []string{"Fix the cart total rounding", "Add retry to the payment client", "Bump the base image", "Speed up the search index",
	"Tidy the release notes script", "Cover the coupon edge cases", "Update the shipping rates", "Remove the old feature flag"}

func (s *seeder) pipelines() {
	for _, f := range []struct{ project, path string }{{"Demo-Shop", "archive/2025"}, {"Demo-Shop", "shop/api"}, {"Demo-Shop", "shop/web"},
		{"Demo-Platform", "tools/experimental"}} {
		if _, err := store.FolderByPath(s.ctx, s.tx, f.project, f.path); !errors.Is(err, store.ErrNotFound) {
			must0(err)
			continue
		}
		fo := must(store.CreateFolder(s.ctx, s.tx, f.project, f.path, s.admin))
		s.audit("folder.create", "folder", itoa(fo.ID), map[string]any{"project": f.project, "path": f.path})
	}
	for _, d := range demoPipelines {
		if _, err := store.PipelineByName(s.ctx, s.tx, d.project, d.name); !errors.Is(err, store.ErrNotFound) {
			must0(err)
			continue
		}
		conn := must(store.ConnectionByName(s.ctx, s.tx, d.project, d.conn))
		repo := must(store.UpsertRepository(s.ctx, s.tx, conn.ID, d.repo))
		pl := must(store.CreatePipeline(s.ctx, s.tx, store.NewPipeline{Project: d.project, Name: d.name, RepositoryID: repo.ID,
			DefaultBranch: "main", YAMLPath: "pipelines/" + d.name + ".yml", StatusName: d.name, Folder: d.folder, CreatedByUserID: s.admin}))
		s.audit("pipeline.create", "pipeline", itoa(pl.ID), map[string]any{"project": d.project, "name": d.name, "folder": d.folder})
	}
}

// history writes the runs of every demo pipeline that has none, spread over the last 14 days with
// the unfinished ones in the last hour.
func (s *seeder) history() {
	users := []string{"demo.alice", "demo.bob", "demo.admin"}
	for j, d := range demoPipelines {
		pl := must(store.PipelineByName(s.ctx, s.tx, d.project, d.name))
		if !s.missing("SELECT FROM runs WHERE pipeline_id = $1", pl.ID) {
			continue
		}
		for i, state := range d.runs {
			at := s.now.Add(-14*24*time.Hour + time.Duration(i+1)*13*24*time.Hour/time.Duration(len(d.runs)+1) + time.Duration(j)*37*time.Minute)
			switch state {
			case "running", "approval", "queued":
				at = s.now.Add(-time.Duration(10+5*j) * time.Minute)
			}
			by := s.id("SELECT id FROM users WHERE username = $1", users[(i+j)%len(users)])
			s.run(pl, d, state, i, at, by)
		}
	}
}

type memFS string

func (m memFS) ReadFile(ytree.Repo, string, string) ([]byte, error) { return []byte(m), nil }

// anyResolver knows every pool and environment; the demo pipelines name only demo ones.
type anyResolver struct{}

func (anyResolver) Pin(ytree.Repo, string) (string, error) {
	return "", errors.New("the demo pipelines pin no repository")
}
func (anyResolver) PoolExists(string) bool               { return true }
func (anyResolver) EnvironmentExists(string) bool        { return true }
func (anyResolver) CheckConnection(string, string) error { return nil }

func (s *seeder) compile(yaml, file, sha, ref string) *plan.Plan {
	src := map[string]string{"ci": ciYAML, "deploy": deployYAML}[yaml]
	res := s.compiler.Compile(compiler.Context{File: file, Commit: sha, Ref: ref}, memFS(src), anyResolver{})
	if res.Plan == nil {
		panic(failure{fmt.Errorf("the demo %s pipeline does not compile: %v", yaml, res.Diagnostics)})
	}
	return res.Plan
}

func (s *seeder) run(pl store.Pipeline, d demoPipeline, state string, n int, at time.Time, by int64) {
	sum := sha1.Sum([]byte(fmt.Sprint(pl.ID, n)))
	sha := hex.EncodeToString(sum[:])
	branch := "refs/heads/main"
	if d.yaml == "ci" && n%3 == 1 {
		branch = "refs/heads/feature/cart-totals"
	}
	var pull any
	if state == "queued" {
		branch = "refs/pull/42/head"
		pull = map[string]any{"number": 42, "source": "refs/heads/contrib/typo", "target": "refs/heads/main", "isFork": true}
	}
	build := at.Format("20060102") + "." + strconv.Itoa(n+1)
	subject := subjects[(int(pl.ID)+n)%len(subjects)]
	user := must(store.UserByID(s.ctx, s.tx, by))
	p := s.compile(d.yaml, pl.YAMLPath, sha, branch)
	nr := store.NewRun{PipelineID: pl.ID, BuildNumber: build, Name: build + " " + subject, Reason: "Manual",
		SourceBranch: branch, SourceSHA: sha, Plan: p, PullRequest: pull, RequestedByUserID: by, RequestedFor: user.DisplayName,
		Resources: map[string]any{"self": map[string]any{"repository": pl.RepositoryID, "sha": sha, "ref": branch}}}
	if state == "redeploy" {
		nr.Reason, nr.RedeployOfRunID = "Redeploy", s.runIDs[pl.ID][0]
	}
	run := must(store.CreateRun(s.ctx, s.tx, nr))
	s.runIDs[pl.ID] = append(s.runIDs[pl.ID], run.ID)
	s.audit("run.queue", "run", itoa(run.ID), map[string]any{"project": pl.Project, "pipeline": pl.Name, "number": run.Number})

	status, result, waiting := "running", "", ""
	var finished *time.Time
	var cancelAt *time.Time
	var canceledBy *int64
	switch state {
	case "queued":
		status, waiting = "queued", "fork"
	case "ok", "approved", "redeploy":
		status, result = "completed", protocol.Succeeded
	case "fail", "rejected":
		status, result = "completed", protocol.Failed
	case "cancel":
		status, result = "completed", protocol.Canceled
	case "approval":
		waiting = "approval"
	}
	end := at
	if state != "queued" {
		end = s.stages(run, p, pl.Project, stagesOf[d.yaml][state], at, state)
	}
	if status == "completed" {
		finished = &end
	}
	if state == "cancel" {
		t := end.Add(-20 * time.Second)
		cancelAt, canceledBy = &t, &s.admin
	}
	var started *time.Time
	if state != "queued" {
		t := at.Add(3 * time.Second)
		started = &t
	}
	must(s.tx.Exec(s.ctx, `UPDATE runs SET created_at = $2, started_at = $3, finished_at = $4, status = $5, result = nullif($6, ''),
		waiting_reason = nullif($7, ''), cancel_requested_at = $8, canceled_by_user_id = $9 WHERE id = $1`,
		run.ID, at, started, finished, status, result, waiting, cancelAt, canceledBy))
	if state == "cancel" {
		s.audit("run.cancel", "run", itoa(run.ID), map[string]any{"project": pl.Project, "pipeline": pl.Name, "number": run.Number})
	}
	if state == "redeploy" {
		s.audit("run.redeploy", "run", itoa(run.ID), map[string]any{"project": pl.Project, "pipeline": pl.Name, "number": run.Number,
			"redeployOfRunId": nr.RedeployOfRunID})
	}
	if r, ok := reruns[pl.Name]; ok && r.n == n {
		s.rerun(run, p, r.stage, r.mode, end)
	}
}

// stages writes the stage, job instance and dispatch rows of a started run, one stage after the
// other from at, and returns when the last of them ended. A stage state is ok, fail, cancel, run
// (a job running on build-02), wait (for the approval at Production), reject or skip. In a stage
// that fails, is canceled or runs, the first job has that state and the other jobs passed.
func (s *seeder) stages(run store.Run, p *plan.Plan, project string, states []string, at time.Time, runState string) time.Time {
	names := make([]string, len(p.Stages))
	for i, ps := range p.Stages {
		names[i] = ps.Name
	}
	must0(store.CreateStages(s.ctx, s.tx, run.ID, names))
	stages := must(store.StagesOfRun(s.ctx, s.tx, run.ID))
	ids := map[string]int64{}
	for _, st := range stages {
		ids[st.Name] = st.ID
	}
	must0(store.CreateJobs(s.ctx, s.tx, run.ID, store.PlanJobs(p, ids)))
	jobRows := must(store.JobsOfRun(s.ctx, s.tx, run.ID))

	cursor := at.Add(3 * time.Second)
	for i, ps := range p.Stages {
		st, jobs := stages[i], jobsOf(jobRows, ids[ps.Name])
		state := states[i]
		// A decided approval comes before its stage runs.
		gated := i == len(p.Stages)-1 && (runState == "approved" || runState == "rejected")
		asked := cursor
		if gated {
			cursor = cursor.Add(90 * time.Second)
		}
		start, dur := cursor, stageDuration(ps, i)
		end := start.Add(dur)
		st.StartedAt = &start
		for k := range jobs {
			jobs[k].StartedAt = &start
		}
		switch state {
		case "ok", "fail", "cancel", "run":
			for k := range jobs {
				js := state
				if k > 0 {
					js = "ok"
				}
				s.endJob(run, &jobs[k], ps.Jobs[k], js, start, dur-time.Duration(k)*4*time.Second)
			}
			if state == "run" {
				st.Status = "running"
				break
			}
			result := map[string]string{"ok": protocol.Succeeded, "fail": protocol.Failed, "cancel": protocol.Canceled}[state]
			st.Status, st.Result, st.FinishedAt = "completed", &result, &end
		case "wait":
			env := s.environmentID(project, ps.Jobs[0].Environment.Name)
			s.approval(run, st, env, "", start)
			st.Status, st.WaitingReason, st.WaitingEnvironmentID, st.StartedAt = "waiting", "approval", &env, nil
			jobs[0].StartedAt = nil
		case "reject":
			failed, skipped := protocol.Failed, protocol.Skipped
			st.Status, st.Result, st.FinishedAt = "completed", &failed, &end
			jobs[0].Status, jobs[0].Result, jobs[0].FinishedAt = "completed", &skipped, &end
			jobs[0].Issues = []protocol.Issue{{Type: protocol.IssueError, Message: "the approval was rejected"}}
		case "skip":
			skipped := protocol.Skipped
			st.Status, st.Result, st.StartedAt, st.FinishedAt, end = "completed", &skipped, nil, &start, start
			for k := range jobs {
				jobs[k].Status, jobs[k].Result, jobs[k].StartedAt, jobs[k].FinishedAt = "completed", &skipped, nil, &start
			}
		}
		if gated {
			s.approval(run, st, s.environmentID(project, ps.Jobs[0].Environment.Name), map[string]string{"approved": "approve", "rejected": "reject"}[runState], asked)
		}
		must0(store.SetStage(s.ctx, s.tx, st))
		for _, j := range jobs {
			must0(store.SetJob(s.ctx, s.tx, j))
		}
		cursor = end
	}
	return cursor
}

// stageDuration is how long the jobs of stage i run: a deployment takes minutes.
func stageDuration(ps *plan.Stage, i int) time.Duration {
	if ps.Jobs[0].Kind == plan.KindDeployment {
		return time.Duration(100+21*i) * time.Second
	}
	return time.Duration(40+25*i) * time.Second
}

func jobsOf(rows []store.RunJob, stage int64) []store.RunJob {
	var out []store.RunJob
	for _, j := range rows {
		if j.StageID == stage {
			out = append(out, j)
		}
	}
	return out
}

// endJob runs job on an agent as outcome says (ok, fail, cancel or run) and sets the job's end.
func (s *seeder) endJob(run store.Run, job *store.RunJob, pj *plan.Job, outcome string, start time.Time, dur time.Duration) {
	if outcome == "run" {
		s.dispatch(run, *job, pj, outcome, "", start, dur)
		far := s.now.Add(30 * 24 * time.Hour)
		job.Status, job.DeadlineAt = "running", &far
		return
	}
	result := map[string]string{"ok": protocol.Succeeded, "fail": protocol.Failed, "cancel": protocol.Canceled}[outcome]
	end := start.Add(dur)
	s.dispatch(run, *job, pj, outcome, result, start, dur)
	job.Status, job.Result, job.FinishedAt = "completed", &result, &end
	if outcome == "fail" {
		job.Issues = []protocol.Issue{{Type: protocol.IssueError, Message: failureMessage}}
	}
}

// rerun gives stage of the completed run its second attempt through the store's rerun, as a user
// would 25 minutes after the run ended, and completes that attempt Succeeded: its jobs run again
// except the ones the mode carries over, and the run is completed again with attempt 2.
func (s *seeder) rerun(run store.Run, p *plan.Plan, stage, mode string, ended time.Time) {
	must(store.RerunStage(s.ctx, s.tx, run.ID, stage, mode))
	start := ended.Add(25 * time.Minute)
	must(s.tx.Exec(s.ctx, "UPDATE run_stages SET superseded_at = $2 WHERE run_id = $1 AND superseded_at IS NOT NULL", run.ID, start))
	must(s.tx.Exec(s.ctx, "UPDATE run_jobs SET superseded_at = $2 WHERE run_id = $1 AND superseded_at IS NOT NULL", run.ID, start))
	i := slices.IndexFunc(p.Stages, func(ps *plan.Stage) bool { return ps.Name == stage })
	var st store.RunStage
	for _, r := range must(store.StagesOfRun(s.ctx, s.tx, run.ID)) {
		if r.Name == stage {
			st = r
		}
	}
	dur := stageDuration(p.Stages[i], i)
	end := start.Add(dur)
	for k, job := range jobsOf(must(store.JobsOfRun(s.ctx, s.tx, run.ID)), st.ID) {
		if job.CarriedFromJobID != nil {
			continue
		}
		job.StartedAt = &start
		s.endJob(run, &job, p.Stages[i].Jobs[k], "ok", start, dur)
		must0(store.SetJob(s.ctx, s.tx, job))
	}
	ok := protocol.Succeeded
	st.Status, st.Result, st.StartedAt, st.FinishedAt = "completed", &ok, &start, &end
	must0(store.SetStage(s.ctx, s.tx, st))
	must(s.tx.Exec(s.ctx, `UPDATE runs SET status = 'completed', result = $2, finished_at = $3, status_stale = false WHERE id = $1`,
		run.ID, ok, end))
	s.audit("run.rerun", "run", itoa(run.ID), map[string]any{"project": run.Project, "pipeline": run.Pipeline, "number": run.Number,
		"stage": stage, "mode": mode, "attempt": 2})
}

// retention pins two runs, one for Alice and one for the admin, and stars three pipelines. A pin
// or a star that exists is left alone.
func (s *seeder) retention() {
	for _, pin := range pins {
		var run int64
		if err := s.tx.QueryRow(s.ctx, `SELECT r.id FROM runs r JOIN pipelines p ON p.id = r.pipeline_id
			WHERE p.name = $1 AND r.number = $2 AND r.status = 'completed'`, pin.pipeline, pin.number).Scan(&run); err != nil {
			continue // a database seeded before the pins existed may lack the run
		}
		user := s.id("SELECT id FROM users WHERE username = $1", pin.user)
		if !s.missing("SELECT FROM run_leases WHERE run_id = $1 AND created_by_user_id = $2", run, user) {
			continue
		}
		must(store.LockRun(s.ctx, s.tx, run))
		l, _, err := store.PinRun(s.ctx, s.tx, run, user, pin.note)
		must0(err)
		s.audit("run.retain", "run", itoa(run), map[string]any{"pipeline": pin.pipeline, "number": pin.number, "leaseId": *l.ID, "by": pin.user})
	}
	for _, f := range favourites {
		var pl int64
		if err := s.tx.QueryRow(s.ctx, "SELECT id FROM pipelines WHERE name = $1", f.pipeline).Scan(&pl); err != nil {
			continue
		}
		user := s.id("SELECT id FROM users WHERE username = $1", f.user)
		if s.missing("SELECT FROM pipeline_favourites WHERE user_id = $1 AND pipeline_id = $2", user, pl) {
			must0(store.Favourite(s.ctx, s.tx, user, pl))
			s.created++ // a star has no audit row
		}
	}
}

func (s *seeder) environmentID(project, name string) int64 {
	return s.id(`SELECT e.id FROM environments e JOIN projects p ON p.id = e.project_id WHERE p.name = $1 AND lower(e.name) = lower($2)`, project, name)
}

// approval writes the approval at an environment's check for stage st of run: pending when
// decision is "", else decided by demo.bob a minute later.
func (s *seeder) approval(run store.Run, st store.RunStage, env int64, decision string, at time.Time) {
	cfg := checks.Approval{ApproverRoles: []string{"release_manager"}, ApproverUsers: []string{}, MinApprovals: 1, TimeoutMinutes: 1440,
		Instructions: "Check the change ticket before releasing."}
	id := must(store.CreateApproval(s.ctx, s.tx, store.NewApproval{RunID: run.ID, StageID: st.ID, Kind: "environment", EnvironmentID: env,
		Config: cfg, ExpiresAt: at.Add(24 * time.Hour)}))
	must(s.tx.Exec(s.ctx, "UPDATE approvals SET created_at = $2 WHERE id = $1", id, at))
	if decision == "" {
		return
	}
	bob := s.id("SELECT id FROM users WHERE username = 'demo.bob'")
	comment := map[string]string{"approve": "Release looks good", "reject": "Not before the freeze ends"}[decision]
	must0(store.DecideApproval(s.ctx, s.tx, id, bob, decision, comment, 1))
	must(s.tx.Exec(s.ctx, "UPDATE approval_decisions SET created_at = $2 WHERE approval_id = $1", id, at.Add(time.Minute)))
	s.audit("approval."+decision, "approval", itoa(id), map[string]any{"runId": run.ID, "decision": decision, "comment": comment})
}

const failureMessage = "Unit tests failed: 3 of 120"

// stepsOf are the steps of the job's message: the deploy hook starts with the visible download of
// the run's artifacts (R14).
func stepsOf(pj *plan.Job) []*plan.Step {
	if pj.Deployment == nil {
		return pj.Steps
	}
	hook := pj.Deployment.Hooks["deploy"]
	if !hook.AutoDownload {
		return hook.Steps
	}
	return append([]*plan.Step{{Kind: plan.StepTask, DisplayName: "Download artifacts", Condition: "succeeded()", Task: "ArtifactDownload",
		Version: "1.0.0", Inputs: map[string]string{"buildType": "current"}}}, hook.Steps...)
}

// dispatch writes the dispatch of job with its step records, job header and log lines, through the
// agent calls the store gives an agent: it is claimed and running for them, and ends as outcome
// says. A running outcome leaves the dispatch running on build-02, the busy agent; every other one
// runs and ends on build-01. A step that publishes an artifact leaves its row.
func (s *seeder) dispatch(run store.Run, job store.RunJob, pj *plan.Job, outcome, result string, start time.Time, dur time.Duration) {
	agentName := "build-01"
	if outcome == "run" {
		agentName = "build-02"
	}
	agent := s.id("SELECT id FROM agents WHERE name = $1", agentName)
	pool := s.id("SELECT id FROM pools WHERE lower(name) = lower($1)", pj.Pool.Name)
	steps := stepsOf(pj)
	msgSteps := make([]map[string]any, len(steps))
	for i, st := range steps {
		kind := protocol.KindTask
		if st.Kind == plan.StepCheckout {
			kind = protocol.KindCheckout
		}
		msgSteps[i] = map[string]any{"seq": i + 1, "kind": kind, "displayName": st.DisplayName}
	}
	hook := "job"
	if pj.Kind == plan.KindDeployment {
		hook = "lifecycle"
	}
	_, tokenHash := auth.NewJobToken()
	timeout := start.Add(60 * time.Minute)
	if outcome == "run" {
		timeout = s.now.Add(30 * 24 * time.Hour)
	}
	var id int64
	must0(s.tx.QueryRow(s.ctx, `INSERT INTO dispatches (pool_id, run_id, job_id, agent_id, status, hook, message, job_token_hash,
			claimed_at, started_at, timeout_at, created_at)
		VALUES ($1, $2, $3, $4, 'running', $5, $6, $7, $8, $8, $9, $8) RETURNING id`,
		pool, run.ID, job.ID, agent, hook, map[string]any{"steps": msgSteps}, tokenHash, start.Add(2*time.Second), timeout).Scan(&id))
	// The snapshot a claim takes (store.Claim), without an image: no v1 job runs in a container.
	must(s.tx.Exec(s.ctx, `UPDATE dispatches SET header = (SELECT jsonb_build_object('pool', p.name, 'agent', a.name, 'agentId', a.id,
			'os', a.os, 'arch', a.arch, 'agentVersion', a.version,
			'capabilities', (SELECT count(*) FROM jsonb_object_keys(a.system_capabilities || a.user_capabilities)))
		FROM agents a JOIN pools p ON p.id = a.pool_id WHERE a.id = $2) WHERE id = $1`, id, agent))
	key := store.JobKey{Dispatch: id, Agent: agent, TokenHash: tokenHash}

	c := &jobCtx{run: run, pj: pj, steps: steps, pool: pj.Pool.Name, outcome: outcome, start: start, dur: dur, attempt: job.Attempt,
		source: run.ID, scroll: run.Pipeline == "web-ci" && run.Number == 5 && pj.Name == "Compile" && job.Attempt == 1}
	if run.RedeployOfRunID != nil {
		c.source = *run.RedeployOfRunID
	}
	c.agent.id = agent
	must0(s.tx.QueryRow(s.ctx, `SELECT name, hostname, os, arch, version,
			array(SELECT k FROM jsonb_object_keys(system_capabilities || user_capabilities) k ORDER BY k)
		FROM agents WHERE id = $1`, agent).Scan(&c.agent.name, &c.agent.hostname, &c.agent.os, &c.agent.arch, &c.agent.ver, &c.agent.caps))
	var recs []protocol.TimelineRecord
	for _, o := range c.build() {
		must0(store.AddLogLines(s.ctx, s.tx, key, o.rec.Seq, 1, o.lines))
		recs = append(recs, o.rec)
		if n := o.rec.Seq; n >= 1 && n <= len(steps) && steps[n-1].Task == "ArtifactPublish" && o.rec.Result == protocol.Succeeded {
			s.artifact(run, id, steps[n-1].Inputs["artifact"], job.Attempt, *o.rec.FinishedAt)
		}
	}
	must0(store.UpsertTimeline(s.ctx, s.tx, key, recs))
	if outcome == "run" {
		return
	}
	end := start.Add(dur)
	var issues []protocol.Issue
	if outcome == "fail" {
		issues = []protocol.Issue{{Type: protocol.IssueError, Message: failureMessage}}
	}
	must(s.tx.Exec(s.ctx, `UPDATE dispatches SET status = 'finished', result = $2, issues = coalesce($4::jsonb, '[]'), finished_at = $3,
		job_token_hash = NULL WHERE id = $1`, id, result, end, issues))
}

// artifact writes the row of artifact name, published by dispatch in the given attempt of its stage.
// shortcut: the archive is not in the bucket, only its row, so a download of a demo artifact fails
// and the object sweep never sees it; upload a placeholder object through the S3 client when a demo
// must download one (TD-137).
func (s *seeder) artifact(run store.Run, dispatch int64, name string, attempt int, at time.Time) {
	f := factsOf(run.ID, name, attempt)
	must(s.tx.Exec(s.ctx, `INSERT INTO artifacts (run_id, dispatch_id, name, object_key, sha256, size, attempt, created_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8)`, run.ID, dispatch, name,
		fmt.Sprintf("%s/%s/%d/%s/%d.tar.gz", run.Project, run.Pipeline, run.ID, name, dispatch), f.sha, f.size, attempt, at))
}
