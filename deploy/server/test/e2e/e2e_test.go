// SPDX-License-Identifier: Apache-2.0

// Package e2e is the end-to-end scenario of docs/roadmap.md (ADR 0023). test/e2e/run.sh starts the
// stack; TestScenario drives it through the API, git pushes, webhooks and the Docker Engine API.
package e2e

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
)

const (
	password = "e2e-password-0123456789" // every user's after the one-time password
	project  = "shop"
	gitHost  = "http://githost/team/" // the driver's pushes; the server mirrors over https
)

// caller is how a request authenticates: an API token, or a session cookie for the routes that
// take only a browser session.
type caller struct{ token, cookie string }

// scenario is what the subtests share, in run order.
type scenario struct {
	base     string
	db       *pgx.Conn
	admin    caller            // the admin's session
	users    map[string]caller // API tokens by user name
	hookKey  string            // the connection's webhook secret
	secret   string            // REGISTRY_TOKEN's value
	connID   int64
	pipeline int64
	app      string           // the app repository's work tree; the driver never writes under /src (KTD5)
	runs     map[string]int64 // run ids by subtest
}

// TestScenario runs the seven steps of the plan's F1 in order, then step 8 (the M14e job log, rerun
// and pin); the first failure ends it.
// test/e2e/run.sh runs it with MZ_E2E=1 inside the e2e network.
func TestScenario(t *testing.T) {
	if os.Getenv("MZ_E2E") != "1" {
		t.Skip("the end-to-end scenario; test/e2e/run.sh runs it with MZ_E2E=1")
	}
	db, err := pgx.Connect(context.Background(), os.Getenv("MZ_E2E_DATABASE_URL"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close(context.Background())
	s := &scenario{base: os.Getenv("MZ_E2E_SERVER"), db: db, users: map[string]caller{},
		hookKey: rand.Text(), secret: "e2e-" + rand.Text(), runs: map[string]int64{}, app: t.TempDir()}
	for _, st := range []struct {
		name string
		fn   func(*testing.T)
	}{{"1-setup", s.setup}, {"2-baseline", s.baseline}, {"3-fail-on-agent-2", s.failOnAgent2}, {"4-agent-lost", s.agentLost},
		{"5-redeploy", s.redeploy}, {"6-branch-control", s.branchControl}, {"7-secret", s.secretCheck},
		{"8-job-log-rerun-pin", s.jobLogRerunPin}} {
		if !t.Run(st.name, st.fn) {
			return
		}
	}
}

func (s *scenario) setup(t *testing.T) {
	if _, err := engine("GET", "/_ping", nil); err != nil {
		t.Fatalf("%v; run.sh mounts /var/run/docker.sock into the driver", err)
	}
	s.admin = s.login(t, "admin", os.Getenv("MZ_E2E_ADMIN_PASSWORD"))
	s.users["admin"] = caller{token: s.token(t, s.admin)}
	admin := s.users["admin"]
	s.post(t, admin, "/api/pools", map[string]string{"name": "linux-docker-builds"}, nil)
	s.post(t, admin, "/api/projects", map[string]string{"name": project}, nil)
	var env struct{ ID int64 }
	s.post(t, admin, "/api/environments", map[string]string{"project": project, "name": "production"}, &env)
	// branch_control first: the gate stops at the first approval (KTD6).
	s.post(t, admin, fmt.Sprintf("/api/environments/%d/checks", env.ID), []map[string]any{
		{"kind": "branch_control", "config": map[string]any{"allowedBranches": []string{"main"}}},
		{"kind": "required_template", "config": map[string]any{"repository": "team/templates",
			"paths": []string{"stages/deploy.yml"}, "refs": []string{"refs/heads/main"}}},
		{"kind": "approval", "config": map[string]any{"approverRoles": []string{"release_manager"}}},
		{"kind": "exclusive_lock", "config": map[string]any{}}}, nil)
	for name, role := range map[string]string{"dev": "developer", "rm1": "release_manager", "rm2": "release_manager"} {
		var u struct{ OneTimePassword string }
		s.post(t, s.admin, "/api/users", map[string]any{"username": name,
			"roles": []map[string]string{{"role": role, "project": project}}}, &u)
		s.users[name] = caller{token: s.token(t, s.login(t, name, u.OneTimePassword))}
	}
	var conn struct{ ID int64 }
	s.post(t, admin, "/api/connections", map[string]any{"project": project, "name": "githost", "kind": "generic-git",
		"url": "https://githost", "webhookSecret": s.hookKey}, &conn)
	s.connID = conn.ID
	s.post(t, admin, "/api/variable-groups", map[string]any{"project": project, "name": "e2e-secrets",
		"variables": map[string]any{"REGISTRY_TOKEN": map[string]any{"value": s.secret, "isSecret": true}}}, nil)

	templates := t.TempDir()
	copyDir(t, "testdata/templates", templates)
	initRepo(t, templates, "templates")
	commit(t, templates, nil, "Deploy template")
	git(t, templates, "push", "-q", "origin", "HEAD:refs/heads/main")
	initRepo(t, s.app, "app")
	s.push(t, map[string]string{"pipeline.yml": fixture(t, "app/pipeline.yml")}, "Add the pipeline", "main", false)
	var p struct{ ID int64 }
	s.post(t, admin, "/api/projects/"+project+"/pipelines", map[string]any{"name": "orders-api", "connection": "githost",
		"repo": "team/app", "defaultBranch": "main", "yamlPath": "pipeline.yml"}, &p)
	s.pipeline = p.ID

	var rt struct{ Token string }
	s.post(t, admin, "/api/regtokens", map[string]any{"name": "e2e", "allowedPools": []string{"linux-docker-builds"},
		"allowedEnvironments": []string{project + "/production"}, "expiresAt": time.Now().Add(24 * time.Hour), "maxUses": 3}, &rt)
	// One at a time, so the resources list in agent order.
	var res struct {
		Items []struct {
			Name, AgentStatus string
			Tags              []string
		}
	}
	for n := 1; n <= 3; n++ {
		startAgent(t, n, rt.Token)
		waitFor(t, 2*time.Minute, fmt.Sprintf("agent %d to register and come online", n), func() bool {
			s.get(t, admin, fmt.Sprintf("/api/environments/%d/resources", env.ID), &res)
			return len(res.Items) == n && res.Items[n-1].AgentStatus != "offline"
		})
	}
	for i, r := range res.Items {
		if want := fmt.Sprintf("e2e-agent-%d", i+1); r.Name != want || strings.Join(r.Tags, ",") != "docker,orders" {
			t.Fatalf("resource %d is %s with tags %v, want %s with docker,orders", i, r.Name, r.Tags, want)
		}
	}
}

func (s *scenario) baseline(t *testing.T) {
	sha := s.push(t, map[string]string{"deploy.env": fixture(t, "app/deploy.env")}, "Baseline", "main", true)
	id := s.runOf(t, sha)
	s.runs["baseline"] = id
	approval := s.pendingApproval(t, id)
	if code, body := s.approve(t, "dev", approval); code != http.StatusForbidden {
		t.Fatalf("dev's approve: %d %s, want 403", code, body)
	}
	s.release(t, "rm1", approval)
	s.waitRun(t, id, "Succeeded")
	tl := s.timeline(t, id)
	for n := 1; n <= 3; n++ {
		if got := tl.deploys()[fmt.Sprintf("lifecycle/e2e-agent-%d", n)]; got != "Succeeded" {
			t.Fatalf("deploy on e2e-agent-%d: %q; timeline %+v", n, got, tl)
		}
	}
	if build := tl.stage("Build"); build == nil || build.Jobs[0].Dispatches[0].Agent == nil {
		t.Fatalf("the build ran on no agent: %+v", tl)
	}
	if s.artifactSHA(t, id) == "" {
		t.Fatal("the baseline run published no image-ref")
	}
}

func (s *scenario) failOnAgent2(t *testing.T) {
	sha := s.push(t, map[string]string{"deploy.env": "FAIL_ON=e2e-agent-2\nHOLD_ON=\n"}, "Break agent 2", "main", true)
	id := s.runOf(t, sha)
	s.runs["fail"] = id
	s.release(t, "rm1", s.pendingApproval(t, id))
	s.waitRun(t, id, "Failed")
	d := s.timeline(t, id).deploys()
	want := map[string]string{"lifecycle/e2e-agent-1": "Succeeded", "lifecycle/e2e-agent-2": "Failed",
		"lifecycle/e2e-agent-3": "Skipped", "on_failure/e2e-agent-2": "Succeeded"}
	if !maps.Equal(d, want) {
		t.Fatalf("deploys %v, want %v", d, want)
	}
}

func (s *scenario) agentLost(t *testing.T) {
	s.push(t, map[string]string{"deploy.env": "FAIL_ON=\nHOLD_ON=e2e-agent-1\n"}, "Fix agent 2, hold agent 1", "main", false)
	var r struct{ ID int64 }
	s.post(t, s.users["rm1"], fmt.Sprintf("/api/projects/%s/pipelines/%d/runs", project, s.pipeline), map[string]string{"branch": "main"}, &r)
	s.runs["lost"] = r.ID
	approval := s.pendingApproval(t, r.ID)
	if code, body := s.approve(t, "rm1", approval); code != http.StatusConflict ||
		!strings.Contains(body, "self-approval is not allowed for this environment") {
		t.Fatalf("rm1's approve of its own run: %d %s, want 409", code, body)
	}
	s.release(t, "rm2", approval)
	var held int64
	waitFor(t, 5*time.Minute, "agent 1 to hold its deploy", func() bool {
		for _, d := range s.timeline(t, r.ID).dispatches() {
			if d.Hook == "lifecycle" && d.Resource == "e2e-agent-1" && strings.Contains(s.logs(t, d.ID), "e2e: holding") {
				held = d.ID
				return true
			}
		}
		return false
	})
	killAgent(t, 1)
	waitFor(t, 60*time.Second, fmt.Sprintf("dispatch %d to fail with AgentLost", held), func() bool {
		var status, issues string
		if err := s.db.QueryRow(context.Background(), "SELECT status, issues::text FROM dispatches WHERE id = $1", held).
			Scan(&status, &issues); err != nil {
			t.Fatal(err)
		}
		return status == "finished" && strings.Contains(issues, `"AgentLost"`)
	})
	restartAgent(t, 1)
	waitFor(t, 2*time.Minute, "agent 1 to come back online", func() bool {
		var page struct {
			Items []struct{ Name, Status string }
		}
		s.get(t, s.users["admin"], "/api/agents", &page)
		return slices.ContainsFunc(page.Items, func(a struct{ Name, Status string }) bool {
			return a.Name == "e2e-agent-1" && a.Status != "offline"
		})
	})
	s.waitRun(t, r.ID, "Failed")
	d := s.timeline(t, r.ID).deploys()
	for _, k := range []string{"lifecycle/e2e-agent-2", "lifecycle/e2e-agent-3"} {
		if d[k] != "Skipped" {
			t.Fatalf("%s: %q, want Skipped; deploys %v", k, d[k], d)
		}
	}
}

func (s *scenario) redeploy(t *testing.T) {
	base := s.runs["baseline"]
	var r struct{ ID int64 }
	s.post(t, s.users["admin"], fmt.Sprintf("/api/runs/%d/redeploy", base), nil, &r)
	s.runs["redeploy"] = r.ID
	s.release(t, "rm1", s.pendingApproval(t, r.ID))
	s.waitRun(t, r.ID, "Succeeded")
	tl := s.timeline(t, r.ID)
	if tl.stage("Build") != nil {
		t.Fatalf("the redeploy ran a Build stage: %+v", tl)
	}
	var logs strings.Builder
	for _, d := range tl.dispatches() {
		for _, st := range d.Steps {
			if st.Name == "Checkout self" {
				t.Fatalf("the redeploy checked out self in dispatch %d", d.ID)
			}
		}
		logs.WriteString(s.logs(t, d.ID))
	}
	want := fmt.Sprintf("of the artifact image-ref of run %d (sha256 %s)", base, s.artifactSHA(t, base))
	if n := strings.Count(logs.String(), want); n != 3 {
		t.Fatalf("%q appears %d times in the redeploy's logs, want 3:\n%s", want, n, logs.String())
	}
}

func (s *scenario) branchControl(t *testing.T) {
	git(t, s.app, "push", "-q", "origin", "HEAD:refs/heads/feature/x")
	var r struct{ ID int64 }
	s.post(t, s.users["admin"], fmt.Sprintf("/api/projects/%s/pipelines/%d/runs", project, s.pipeline), map[string]string{"branch": "feature/x"}, &r)
	s.runs["feature"] = r.ID
	s.waitRun(t, r.ID, "Failed")
	st := s.timeline(t, r.ID).stage("Deploy_production")
	if st == nil || len(st.Jobs) == 0 || !strings.Contains(fmt.Sprint(st.Jobs[0].Issues), "branch_control") {
		t.Fatalf("the deploy stage was not stopped by branch_control: %+v", st)
	}
	var page struct{ Items []json.RawMessage }
	s.get(t, s.users["admin"], fmt.Sprintf("/api/approvals?runId=%d", r.ID), &page)
	if len(page.Items) != 0 {
		t.Fatalf("the feature-branch run has approvals: %s", page.Items)
	}
}

func (s *scenario) secretCheck(t *testing.T) {
	admin := s.users["admin"]
	masked := false
	for name, id := range s.runs {
		for _, path := range []string{fmt.Sprintf("/api/runs/%d", id), fmt.Sprintf("/api/runs/%d/timeline", id)} {
			if body := s.get(t, admin, path, nil); strings.Contains(body, s.secret) {
				t.Errorf("GET %s (run %s) holds the secret", path, name)
			}
		}
		for _, d := range s.timeline(t, id).dispatches() {
			logs := s.logs(t, d.ID)
			if strings.Contains(logs, s.secret) {
				t.Errorf("the log of dispatch %d (run %s) holds the secret", d.ID, name)
			}
			masked = masked || strings.Contains(logs, "registry token: ***")
		}
	}
	if !masked {
		t.Error("no log shows the masked secret, so no step used it")
	}
	var plans, records, lines int
	if err := s.db.QueryRow(context.Background(), `SELECT
		(SELECT count(*) FROM runs WHERE strpos(plan::text, $1) > 0),
		(SELECT count(*) FROM timeline WHERE strpos(name || issues::text, $1) > 0),
		(SELECT count(*) FROM log_lines WHERE strpos(text, $1) > 0)`, s.secret).Scan(&plans, &records, &lines); err != nil {
		t.Fatal(err)
	}
	if plans+records+lines != 0 {
		t.Errorf("the secret is stored in %d plans, %d timeline rows and %d log lines", plans, records, lines)
	}
}

// jobLogRerunPin runs a second pipeline of two stages on one agent (M14e): the job log frame, the
// step inputs, the dispatch header, a rerun of the failed second stage, a pin and the raw log.
func (s *scenario) jobLogRerunPin(t *testing.T) {
	admin := s.users["admin"]
	s.push(t, map[string]string{"ci.yml": fixture(t, "app/ci.yml")}, "Add the two-stage pipeline", "main", false)
	var p struct{ ID int64 }
	s.post(t, admin, "/api/projects/"+project+"/pipelines", map[string]any{"name": "orders-ci", "connection": "githost",
		"repo": "team/app", "defaultBranch": "main", "yamlPath": "ci.yml"}, &p)
	var r struct{ ID int64 }
	s.post(t, admin, fmt.Sprintf("/api/projects/%s/pipelines/%d/runs", project, p.ID), map[string]string{"branch": "main"}, &r)
	s.waitRun(t, r.ID, "Failed")

	tl := s.richTimeline(t, r.ID, "")
	build, test := tl.stage("Build"), tl.stage("Test")
	if build == nil || test == nil || build.Result != "Succeeded" || test.Result != "Failed" || build.Attempt != 1 || test.Attempt != 1 {
		t.Fatalf("stages after the first run: %+v", tl)
	}
	d := build.Jobs[0].Dispatches[0]
	// The dispatch header names the pool and the agent.
	if d.Header["pool"] != "linux-docker-builds" || d.Header["agent"] != "e2e-agent-1" {
		t.Errorf("dispatch header %v, want pool linux-docker-builds and agent e2e-agent-1", d.Header)
	}
	// Initialize job and Finalize job are records with times, completed Succeeded.
	if len(d.Steps) < 3 {
		t.Fatalf("the Build job has %d steps: %+v", len(d.Steps), d.Steps)
	}
	last := len(d.Steps) - 1
	for _, c := range []struct {
		step       richStep
		seq        int
		name, kind string
	}{{d.Steps[0], 0, "Initialize job", "init"}, {d.Steps[last], last, "Finalize job", "finalize"}} {
		if st := c.step; st.Seq != c.seq || st.Name != c.name || st.Kind != c.kind || st.Status != "completed" ||
			st.Result != "Succeeded" || st.StartedAt == nil || st.FinishedAt == nil {
			t.Errorf("%s record is %+v, want seq %d, kind %s, completed Succeeded, with times", c.name, st, c.seq, c.kind)
		}
	}
	// A step's inputs: the script of Show token held the secret as a macro and shows ***.
	var shown bool
	for _, st := range d.Steps {
		if st.Name == "Show token" {
			shown = st.Kind == "task" && strings.Contains(st.Inputs["script"], "token ***")
		}
	}
	if !shown {
		t.Errorf("the Show token step does not show its script input with ***: %+v", d.Steps)
	}
	// The job log has a group, a command and the artifact statistics.
	log := s.logs(t, d.ID)
	for _, want := range []string{"##[group]Job preparation", "##[command]", "Artifact: pack", "Files processed: 1", "SHA-256: "} {
		if !strings.Contains(log, want) {
			t.Errorf("the Build job log lacks %q:\n%s", want, log)
		}
	}
	if strings.Contains(log, s.secret) || strings.Contains(s.get(t, admin, fmt.Sprintf("/api/runs/%d/timeline", r.ID), nil), s.secret) {
		t.Error("the second pipeline's log or timeline holds the secret")
	}

	// Rerun the failed jobs of Test: the run reopens, Test gets attempt 2, Build is untouched.
	var re struct {
		Status  string
		Result  *string
		Attempt int
		Stage   struct {
			Name    string
			Attempt int
		}
	}
	s.post(t, admin, fmt.Sprintf("/api/runs/%d/stages/Test/rerun", r.ID), map[string]string{"mode": "failed"}, &re)
	if re.Status != "running" || re.Result != nil || re.Attempt != 2 || re.Stage.Name != "Test" || re.Stage.Attempt != 2 {
		t.Fatalf("rerun answer %+v, want a running run at attempt 2 with Test at attempt 2", re)
	}
	s.waitRun(t, r.ID, "Succeeded")
	tl = s.richTimeline(t, r.ID, "")
	build, test = tl.stage("Build"), tl.stage("Test")
	if build.Attempt != 1 || build.Result != "Succeeded" || test.Attempt != 2 || test.Result != "Succeeded" || test.Jobs[0].Attempt != 2 {
		t.Fatalf("stages after the rerun: %+v", tl)
	}
	var run struct{ Attempt int }
	s.get(t, admin, fmt.Sprintf("/api/runs/%d", r.ID), &run)
	if run.Attempt != 2 {
		t.Errorf("run attempt %d, want 2", run.Attempt)
	}
	var tests []int
	for _, st := range s.richTimeline(t, r.ID, "?attempts=all").Stages {
		if st.Name == "Test" {
			tests = append(tests, st.Attempt)
		} else if st.SupersededAt != nil {
			t.Errorf("stage %s was superseded by a rerun of Test", st.Name)
		}
	}
	if slices.Sort(tests); !slices.Equal(tests, []int{1, 2}) {
		t.Errorf("attempts=all lists Test attempts %v, want 1 and 2", tests)
	}

	// Pin the finished run: the leases list the pin as retained and releasable.
	s.post(t, admin, fmt.Sprintf("/api/runs/%d/leases", r.ID), map[string]string{"note": "e2e"}, nil)
	var ls struct {
		Retained bool
		Items    []struct {
			Kind       string
			Releasable bool
		}
	}
	s.get(t, admin, fmt.Sprintf("/api/runs/%d/leases", r.ID), &ls)
	pinned := false
	for _, i := range ls.Items {
		pinned = pinned || i.Kind == "pin" && i.Releasable
	}
	if !ls.Retained || !pinned {
		t.Errorf("leases %+v, want retained with a releasable pin", ls)
	}

	// The raw download holds the group line.
	if raw := s.get(t, admin, fmt.Sprintf("/api/dispatches/%d/logs?format=raw", d.ID), nil); !strings.Contains(raw, "##[group]Job preparation") {
		t.Errorf("the raw log lacks the group line:\n%s", raw)
	}
}

// richTimeline reads GET /api/runs/{id}/timeline with query ("" or "?attempts=all").
func (s *scenario) richTimeline(t *testing.T, run int64, query string) richTL {
	t.Helper()
	var tl richTL
	s.get(t, s.users["admin"], fmt.Sprintf("/api/runs/%d/timeline%s", run, query), &tl)
	return tl
}

// richTL is the M14e part of the timeline: attempts, the dispatch header and the step records.
type richTL struct{ Stages []richStage }

type richStage struct {
	Name, Result string
	Attempt      int
	SupersededAt *string
	Jobs         []struct {
		Attempt    int
		Dispatches []struct {
			ID     int64
			Header map[string]any
			Steps  []richStep
		}
	}
}

type richStep struct {
	Seq                   int
	Name, Kind, Status    string
	Result                string
	StartedAt, FinishedAt *string
	Inputs                map[string]string
}

func (tl richTL) stage(name string) *richStage {
	for i := range tl.Stages {
		if tl.Stages[i].Name == name {
			return &tl.Stages[i]
		}
	}
	return nil
}

// do sends a JSON request as c and decodes a 2xx answer into out. It returns the status and body.
func (s *scenario) do(t *testing.T, c caller, method, path string, body, out any) (int, string) {
	t.Helper()
	var in io.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		in = bytes.NewReader(b)
	}
	req, err := http.NewRequest(method, s.base+path, in)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Requested-With", "minzo")
	if c.token != "" {
		req.Header.Set("Authorization", "Bearer "+c.token)
	}
	if c.cookie != "" {
		// The __Host- cookie is Secure, so no cookie jar sends it over http.
		req.Header.Set("Cookie", c.cookie)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	if out != nil && resp.StatusCode/100 == 2 {
		if err := json.Unmarshal(b, out); err != nil {
			t.Fatalf("%s %s: %v in %s", method, path, err, b)
		}
	}
	return resp.StatusCode, string(b)
}

func (s *scenario) post(t *testing.T, c caller, path string, body, out any) {
	t.Helper()
	if code, b := s.do(t, c, "POST", path, body, out); code/100 != 2 {
		t.Fatalf("POST %s: %d %s", path, code, b)
	}
}

func (s *scenario) get(t *testing.T, c caller, path string, out any) string {
	t.Helper()
	code, b := s.do(t, c, "GET", path, nil, out)
	if code != http.StatusOK {
		t.Fatalf("GET %s: %d %s", path, code, b)
	}
	return b
}

// login signs user in, replaces the password with the shared one and returns the session.
func (s *scenario) login(t *testing.T, user, pw string) caller {
	t.Helper()
	b, _ := json.Marshal(map[string]string{"username": user, "password": pw})
	req, _ := http.NewRequest("POST", s.base+"/api/auth/login", bytes.NewReader(b))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Requested-With", "minzo")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	var c caller
	for _, k := range resp.Cookies() {
		if strings.HasPrefix(k.Name, "__Host-") {
			c.cookie = k.Name + "=" + k.Value
		}
	}
	if resp.StatusCode != http.StatusOK || c.cookie == "" {
		t.Fatalf("login %s: %s", user, resp.Status)
	}
	if code, body := s.do(t, c, "POST", "/api/me/password", map[string]string{"currentPassword": pw, "newPassword": password}, nil); code != http.StatusNoContent {
		t.Fatalf("password change of %s: %d %s", user, code, body)
	}
	return c
}

// token creates an API token with session c.
func (s *scenario) token(t *testing.T, c caller) string {
	t.Helper()
	var tk struct{ Token string }
	s.post(t, c, "/api/me/tokens", map[string]any{"name": "e2e", "expiresInDays": 1}, &tk)
	return tk.Token
}

// push commits files to the app repository, pushes the commit to branch and, when hook is set,
// delivers the signed generic-git webhook for it as the git host would. It returns the commit.
func (s *scenario) push(t *testing.T, files map[string]string, msg, branch string, hook bool) string {
	t.Helper()
	before := strings.Repeat("0", 40)
	if out, err := exec.Command("git", "-C", s.app, "rev-parse", "-q", "--verify", "HEAD").Output(); err == nil {
		before = strings.TrimSpace(string(out))
	}
	sha := commit(t, s.app, files, msg)
	git(t, s.app, "push", "-q", "origin", "HEAD:refs/heads/"+branch)
	if !hook {
		return sha
	}
	body, _ := json.Marshal(map[string]string{"repository": "team/app", "ref": "refs/heads/" + branch, "before": before, "after": sha})
	mac := hmac.New(sha256.New, []byte(s.hookKey))
	mac.Write(body)
	req, _ := http.NewRequest("POST", fmt.Sprintf("%s/api/hooks/%d", s.base, s.connID), bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Signature-256", "sha256="+hex.EncodeToString(mac.Sum(nil)))
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusAccepted {
		t.Fatalf("webhook: %s", resp.Status)
	}
	return sha
}

// runOf waits for the run the webhook for commit sha started.
func (s *scenario) runOf(t *testing.T, sha string) int64 {
	t.Helper()
	var id int64
	waitFor(t, 2*time.Minute, "a run of "+sha, func() bool {
		var page struct {
			Items []struct {
				ID        int64  `json:"id"`
				SourceSHA string `json:"sourceSha"`
			}
		}
		s.get(t, s.users["admin"], fmt.Sprintf("/api/runs?project=%s&pipelineId=%d", project, s.pipeline), &page)
		for _, r := range page.Items {
			if r.SourceSHA == sha {
				id = r.ID
				return true
			}
		}
		return false
	})
	return id
}

// pendingApproval waits for run's production approval and returns its id.
func (s *scenario) pendingApproval(t *testing.T, run int64) int64 {
	t.Helper()
	var id int64
	waitFor(t, 5*time.Minute, fmt.Sprintf("run %d to wait for approval", run), func() bool {
		var page struct{ Items []struct{ ID int64 } }
		s.get(t, s.users["admin"], fmt.Sprintf("/api/approvals?status=pending&runId=%d", run), &page)
		if len(page.Items) > 0 {
			id = page.Items[0].ID
		}
		return id != 0
	})
	return id
}

func (s *scenario) approve(t *testing.T, user string, approval int64) (int, string) {
	t.Helper()
	return s.do(t, s.users[user], "POST", fmt.Sprintf("/api/approvals/%d/approve", approval), map[string]string{"comment": "e2e"}, nil)
}

func (s *scenario) release(t *testing.T, user string, approval int64) {
	t.Helper()
	if code, body := s.approve(t, user, approval); code/100 != 2 {
		t.Fatalf("%s's approve: %d %s", user, code, body)
	}
}

// waitRun waits for run to complete with result want.
func (s *scenario) waitRun(t *testing.T, run int64, want string) {
	t.Helper()
	var r struct {
		Status string
		Result *string
	}
	waitFor(t, 6*time.Minute, fmt.Sprintf("run %d to complete", run), func() bool {
		s.get(t, s.users["admin"], fmt.Sprintf("/api/runs/%d", run), &r)
		return r.Status == "completed"
	})
	if *r.Result != want {
		t.Fatalf("run %d completed %s, want %s; timeline %+v", run, *r.Result, want, s.timeline(t, run))
	}
}

// artifactSHA returns the sha256 of run's image-ref artifact, "" when it has none.
func (s *scenario) artifactSHA(t *testing.T, run int64) string {
	t.Helper()
	var r struct {
		Artifacts []struct{ Name, SHA256 string }
	}
	s.get(t, s.users["admin"], fmt.Sprintf("/api/runs/%d", run), &r)
	for _, a := range r.Artifacts {
		if a.Name == "image-ref" {
			return a.SHA256
		}
	}
	return ""
}

// timeline is the part of GET /api/runs/{id}/timeline the scenario reads.
type timeline struct{ Stages []stage }

type stage struct {
	Name string
	Jobs []struct {
		Issues     []struct{ Message string }
		Dispatches []dispatch
	}
}

type dispatch struct {
	ID             int64
	Hook, Resource string
	Agent, Result  *string
	Steps          []struct{ Name, Result string }
}

func (s *scenario) timeline(t *testing.T, run int64) timeline {
	t.Helper()
	var tl timeline
	s.get(t, s.users["admin"], fmt.Sprintf("/api/runs/%d/timeline", run), &tl)
	return tl
}

// stage returns the stage named name, or nil.
func (tl timeline) stage(name string) *stage {
	for i := range tl.Stages {
		if tl.Stages[i].Name == name {
			return &tl.Stages[i]
		}
	}
	return nil
}

func (tl timeline) dispatches() []dispatch {
	var out []dispatch
	for _, st := range tl.Stages {
		for _, j := range st.Jobs {
			out = append(out, j.Dispatches...)
		}
	}
	return out
}

// deploys maps "hook/target" of every finished deployment dispatch to its result.
func (tl timeline) deploys() map[string]string {
	out := map[string]string{}
	for _, d := range tl.dispatches() {
		if d.Resource != "" && d.Result != nil {
			out[d.Hook+"/"+d.Resource] = *d.Result
		}
	}
	return out
}

// logs returns every stored line of dispatch, page by page.
func (s *scenario) logs(t *testing.T, dispatch int64) string {
	t.Helper()
	var b strings.Builder
	for cursor := ""; ; {
		var page struct {
			Items      []struct{ Text string }
			NextCursor *string
		}
		path := fmt.Sprintf("/api/dispatches/%d/logs?limit=5000", dispatch)
		if cursor != "" {
			path += "&cursor=" + url.QueryEscape(cursor)
		}
		s.get(t, s.users["admin"], path, &page)
		for _, l := range page.Items {
			b.WriteString(l.Text + "\n")
		}
		if page.NextCursor == nil {
			return b.String()
		}
		cursor = *page.NextCursor
	}
}

// git runs git in dir and returns its trimmed output.
func git(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "GIT_AUTHOR_NAME=e2e", "GIT_AUTHOR_EMAIL=e2e@githost",
		"GIT_COMMITTER_NAME=e2e", "GIT_COMMITTER_EMAIL=e2e@githost")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %s: %v\n%s", strings.Join(args, " "), err, out)
	}
	return strings.TrimSpace(string(out))
}

// initRepo makes dir a work tree whose origin is the git host's repository team/name.
func initRepo(t *testing.T, dir, name string) {
	t.Helper()
	git(t, dir, "init", "-q", "-b", "main")
	git(t, dir, "remote", "add", "origin", gitHost+name+".git")
}

// commit writes files into dir, commits everything and returns the commit.
func commit(t *testing.T, dir string, files map[string]string, msg string) string {
	t.Helper()
	for name, body := range files {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	git(t, dir, "add", "-A")
	git(t, dir, "commit", "-q", "-m", msg)
	return git(t, dir, "rev-parse", "HEAD")
}

// copyDir copies the files under src into dst.
func copyDir(t *testing.T, src, dst string) {
	t.Helper()
	if err := os.CopyFS(dst, os.DirFS(src)); err != nil {
		t.Fatal(err)
	}
}

func fixture(t *testing.T, name string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("testdata", name))
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func waitFor(t *testing.T, limit time.Duration, what string, cond func() bool) {
	t.Helper()
	for deadline := time.Now().Add(limit); !cond(); time.Sleep(time.Second) {
		if time.Now().After(deadline) {
			t.Fatalf("timed out after %v waiting for %s", limit, what)
		}
	}
}
