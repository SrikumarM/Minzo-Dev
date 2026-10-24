// SPDX-License-Identifier: Apache-2.0

package demoseed

import (
	"crypto/sha1"
	"encoding/hex"
	"errors"
	"fmt"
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
  - stage: Test
    dependsOn: Build
    jobs:
      - job: Unit
        steps:
          - bash: make test
            displayName: Run unit tests
          - bash: make lint
            displayName: Lint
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
  - stage: Deploy_staging
    dependsOn: Build
    jobs:
      - deployment: Web
        environment: staging
        strategy:
          runOnce:
            deploy:
              steps:
                - bash: ./deploy.sh staging
                  displayName: Deploy to staging
  - stage: Deploy_production
    dependsOn: Deploy_staging
    jobs:
      - deployment: Web
        environment: Production
        strategy:
          runOnce:
            deploy:
              steps:
                - bash: ./deploy.sh production
                  displayName: Deploy to production
`

// demoPipeline is a pipeline to register and the runs its history holds, oldest first. A run state
// is ok, fail, cancel, running, approval (waits at Production), approved, rejected or queued.
type demoPipeline struct {
	project, name, folder, conn, repo, yaml string
	runs                                    []string
}

var demoPipelines = []demoPipeline{
	{"Demo-Shop", "web-ci", "apps/web", "shop-github", "demo/shop", "ci", []string{"ok", "ok", "fail", "ok", "ok"}},
	{"Demo-Shop", "web-release", "apps/web", "shop-github", "demo/shop", "deploy", []string{"ok", "ok", "approval"}},
	{"Demo-Shop", "api-ci", "apps/api", "shop-github", "demo/shop", "ci", []string{"ok", "fail", "cancel", "running"}},
	{"Demo-Shop", "api-release", "apps/api", "shop-github", "demo/shop", "deploy", []string{"ok", "approved", "rejected"}},
	{"Demo-Shop", "infra-plan", "infra", "shop-devops", "demo/infra", "ci", []string{"ok", "ok"}},
	{"Demo-Shop", "shop-nightly", "", "shop-github", "demo/shop", "ci", []string{"ok", "ok", "fail"}},
	{"Demo-Platform", "platform-ci", "", "platform-gitlab", "demo/platform", "ci", []string{"ok", "ok", "queued"}},
	{"Demo-Platform", "platform-release", "", "platform-gitlab", "demo/platform", "deploy", []string{"ok", "ok"}},
	{"Demo-Platform", "tools-lint", "tools", "platform-git", "demo/tools", "ci", []string{"ok", "fail"}},
}

var stagesOf = map[string]map[string][]string{
	"ci": {"ok": {"ok", "ok"}, "fail": {"ok", "fail"}, "cancel": {"ok", "cancel"}, "running": {"ok", "run"}},
	"deploy": {"ok": {"ok", "ok", "ok"}, "approved": {"ok", "ok", "ok"}, "approval": {"ok", "ok", "wait"},
		"rejected": {"ok", "ok", "reject"}},
}

var subjects = []string{"Fix the cart total rounding", "Add retry to the payment client", "Bump the base image", "Speed up the search index",
	"Tidy the release notes script", "Cover the coupon edge cases", "Update the shipping rates", "Remove the old feature flag"}

func (s *seeder) pipelines() {
	for _, f := range []struct{ project, path string }{{"Demo-Shop", "archive/2025"}, {"Demo-Platform", "tools/experimental"}} {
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
	run := must(store.CreateRun(s.ctx, s.tx, store.NewRun{PipelineID: pl.ID, BuildNumber: build, Name: build + " " + subject, Reason: "Manual",
		SourceBranch: branch, SourceSHA: sha, Plan: p, PullRequest: pull, RequestedByUserID: by, RequestedFor: user.DisplayName,
		Resources: map[string]any{"self": map[string]any{"repository": pl.RepositoryID, "sha": sha, "ref": branch}}}))
	s.audit("run.queue", "run", itoa(run.ID), map[string]any{"project": pl.Project, "pipeline": pl.Name, "number": run.Number})

	status, result, waiting := "running", "", ""
	var finished *time.Time
	var cancelAt *time.Time
	var canceledBy *int64
	switch state {
	case "queued":
		status, waiting = "queued", "fork"
	case "ok", "approved":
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
}

// stages writes the stage, job instance and dispatch rows of a started run, one stage after the
// other from at, and returns when the last of them ended. A stage state is ok, fail, cancel, run
// (a job running on build-02), wait (for the approval at Production) or reject.
func (s *seeder) stages(run store.Run, p *plan.Plan, project string, states []string, at time.Time, runState string) time.Time {
	names := make([]string, len(p.Stages))
	var jobs []store.NewJob
	rows := func() ([]store.RunStage, []store.RunJob) {
		return must(store.StagesOfRun(s.ctx, s.tx, run.ID)), must(store.JobsOfRun(s.ctx, s.tx, run.ID))
	}
	for i, ps := range p.Stages {
		names[i] = ps.Name
	}
	must0(store.CreateStages(s.ctx, s.tx, run.ID, names))
	stages, _ := rows()
	for i, ps := range p.Stages {
		for _, j := range ps.Jobs {
			nj := store.NewJob{StageID: stages[i].ID, Name: j.Name, Position: 1, Total: 1, Kind: "job"}
			if j.Kind == plan.KindDeployment {
				nj.Kind, nj.Environment = "deployment", j.Environment.Name
			}
			jobs = append(jobs, nj)
		}
	}
	must0(store.CreateJobs(s.ctx, s.tx, run.ID, jobs))
	stages, jobRows := rows()

	cursor := at.Add(3 * time.Second)
	for i, ps := range p.Stages {
		st, job, pj := stages[i], jobRows[i], ps.Jobs[0] // each demo stage has one job
		state := states[i]
		// A decided approval comes before its stage runs.
		gated := i == len(p.Stages)-1 && (runState == "approved" || runState == "rejected")
		asked := cursor
		if gated {
			cursor = cursor.Add(90 * time.Second)
		}
		start, dur := cursor, time.Duration(40+25*i)*time.Second
		end := start.Add(dur)
		st.StartedAt, job.StartedAt = &start, &start
		switch state {
		case "ok", "fail", "cancel":
			result := map[string]string{"ok": protocol.Succeeded, "fail": protocol.Failed, "cancel": protocol.Canceled}[state]
			s.dispatch(run, job, pj, state, result, start, dur)
			st.Status, st.Result, st.FinishedAt = "completed", &result, &end
			job.Status, job.Result, job.FinishedAt = "completed", &result, &end
			if state == "fail" {
				job.Issues = []protocol.Issue{{Type: protocol.IssueError, Message: failureMessage}}
			}
		case "run":
			s.dispatch(run, job, pj, state, "", start, dur)
			far := s.now.Add(30 * 24 * time.Hour)
			st.Status, job.Status, job.DeadlineAt = "running", "running", &far
		case "wait":
			env := s.environmentID(project, ps.Jobs[0].Environment.Name)
			s.approval(run, st, env, "", start)
			st.Status, st.WaitingReason, st.WaitingEnvironmentID, st.StartedAt = "waiting", "approval", &env, nil
			job.StartedAt = nil
		case "reject":
			failed, skipped := protocol.Failed, protocol.Skipped
			st.Status, st.Result, st.FinishedAt = "completed", &failed, &end
			job.Status, job.Result, job.FinishedAt = "completed", &skipped, &end
			job.Issues = []protocol.Issue{{Type: protocol.IssueError, Message: "the approval was rejected"}}
		}
		if gated {
			s.approval(run, st, s.environmentID(project, ps.Jobs[0].Environment.Name), map[string]string{"approved": "approve", "rejected": "reject"}[runState], asked)
		}
		must0(store.SetStage(s.ctx, s.tx, st))
		must0(store.SetJob(s.ctx, s.tx, job))
		cursor = end
	}
	return cursor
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

func stepsOf(pj *plan.Job) []*plan.Step {
	if pj.Deployment != nil {
		return pj.Deployment.Hooks["deploy"].Steps
	}
	return pj.Steps
}

// dispatch writes the dispatch of job with its step records and log lines, through the agent
// calls the store gives an agent: it is claimed and running for them, and ends as outcome says. A
// running outcome leaves the dispatch running on build-02, the busy agent; every other one runs
// and ends on build-01.
func (s *seeder) dispatch(run store.Run, job store.RunJob, pj *plan.Job, outcome, result string, start time.Time, dur time.Duration) {
	agentName := "build-01"
	if outcome == "run" {
		agentName = "build-02"
	}
	agent := s.id("SELECT id FROM agents WHERE name = $1", agentName)
	pool := s.id("SELECT id FROM pools WHERE lower(name) = lower($1)", pj.Pool.Name)
	steps := stepsOf(pj)
	msgSteps := make([]map[string]string, len(steps))
	for i, st := range steps {
		msgSteps[i] = map[string]string{"displayName": st.DisplayName}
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
	key := store.JobKey{Dispatch: id, Agent: agent, TokenHash: tokenHash}

	step := dur / time.Duration(len(steps)+1)
	var recs []protocol.TimelineRecord
	for i, st := range steps {
		a := start.Add(3*time.Second + time.Duration(i)*step)
		b := a.Add(step - time.Second)
		rec := protocol.TimelineRecord{Seq: i + 1, Name: st.DisplayName, Status: protocol.StepCompleted, Result: protocol.Succeeded, StartedAt: &a, FinishedAt: &b}
		lines := []protocol.LogLine{{TS: a, Text: "Starting: " + st.DisplayName}, {TS: a.Add(step / 2), Text: "output of " + st.DisplayName}}
		if last := i == len(steps)-1; last {
			switch outcome {
			case "fail":
				rec.Result = protocol.Failed
				rec.Issues = []protocol.Issue{{Type: protocol.IssueError, Message: failureMessage}}
				lines = append(lines, protocol.LogLine{TS: b, Text: "##[error]" + failureMessage})
			case "cancel":
				rec.Result = protocol.Canceled
				lines = append(lines, protocol.LogLine{TS: b, Text: "##[warning]the run was canceled"})
			case "run":
				rec.Status, rec.Result, rec.FinishedAt = protocol.StepRunning, "", nil
			}
		}
		if rec.Status == protocol.StepCompleted {
			lines = append(lines, protocol.LogLine{TS: b, Text: "Finished: " + st.DisplayName})
		}
		recs = append(recs, rec)
		must0(store.AddLogLines(s.ctx, s.tx, key, i+1, 1, lines))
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
