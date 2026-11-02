// SPDX-License-Identifier: Apache-2.0

//go:build integration

package cli

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/batikair/pipelines/internal/agent"
	"github.com/batikair/pipelines/internal/agent/executor"
	"github.com/batikair/pipelines/internal/protocol"
	"github.com/batikair/pipelines/internal/server/auth"
	"github.com/batikair/pipelines/internal/server/gitprovider/gittest"
	"github.com/batikair/pipelines/internal/server/store"
	"github.com/batikair/pipelines/internal/server/store/storetest"
)

// tenThousand prints 10,000 numbered lines; the acceptance test runs it bare and as a step.
const tenThousand = `for i in $(seq 1 10000); do echo "line $i"; done`

// executorPipeline masks a secret it sets and prints 10,000 lines.
const executorPipeline = `pool: linux-docker-builds
steps:
  - bash: |
      echo "##ci[task.setsecret]s3cr3t-value"
      echo "token=s3cr3t-value"
    displayName: Mask a secret
  - bash: '` + tenThousand + `'
    displayName: Ten thousand lines
`

// TestExecutorAcceptance is the M8 roadmap acceptance on Linux (R41, AE1): an in-process agent
// loop, wired as ci-agent run wires it, runs the hello-world pipeline against serve and a git host
// through the server's git proxy. The run succeeds, the timeline lists its four steps between Initialize job and Finalize job and their
// logs read back through the API. A second pipeline masks a secret and prints 10,000 lines, all of
// them stored, in no more than 2 s over the bare script (Success Criteria).
func TestExecutorAcceptance(t *testing.T) {
	if testing.Short() {
		t.Skip("runs real jobs")
	}
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git is not on PATH")
	}
	hello, err := os.ReadFile("../../../examples/hello-world/pipeline.yml")
	if err != nil {
		t.Fatal(err)
	}
	host := gittest.New(t, "")
	dbURL := storetest.Database(t, true)
	db := connect(t, dbURL)
	if _, err := bootstrap(ctx, db, "admin", false); err != nil {
		t.Fatal(err)
	}
	db.Exec(ctx, "UPDATE users SET must_change_password = false")
	admin, _ := store.UserByName(ctx, db, "admin")
	apiToken, hash := auth.NewToken()
	if _, err := store.CreateToken(ctx, db, admin.ID, "e2e", hash, 1); err != nil {
		t.Fatal(err)
	}
	// The job message's git proxy URLs start with CI_PUBLIC_URL, so it must be the listen address.
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := l.Addr().String()
	l.Close()
	// Restored after serve stops, since cleanups run last first.
	t.Cleanup(func() { gitCA, hostClient = "", http.DefaultClient })
	gitCA, hostClient = host.CAFile, host.Client()
	s := startServe(t, map[string]string{"CI_DATABASE_URL": dbURL, "CI_LISTEN": addr, "CI_GIT_CACHE_DIR": t.TempDir(),
		"CI_PUBLIC_URL": "http://" + addr, "CI_MASTER_KEY": masterKey, "CI_S3_BUCKET": "ci-artifacts"})
	e := &gitE2E{t: t, s: s, db: db, host: host, token: apiToken}
	for path, body := range map[string]any{"/api/pools": map[string]string{"name": "linux-docker-builds"},
		"/api/projects": map[string]string{"name": "shop"}} {
		if code := e.call("POST", path, body, nil); code != http.StatusCreated {
			t.Fatalf("POST %s: %d", path, code)
		}
	}
	repo := host.Repo(t, "team/app")
	sha := repo.Commit("main", "init", map[string]string{"pipeline.yml": string(hello), "executor.yml": executorPipeline})
	if code := e.call("POST", "/api/connections", map[string]any{"project": "shop", "name": "app", "kind": "generic-git",
		"url": host.URL}, nil); code != http.StatusCreated {
		t.Fatalf("POST /api/connections: %d", code)
	}
	queue := func(name, yamlPath string) int64 {
		t.Helper()
		var p, r struct{ ID int64 }
		if code := e.call("POST", "/api/projects/shop/pipelines", map[string]any{"name": name, "connection": "app",
			"repo": "team/app", "defaultBranch": "main", "yamlPath": yamlPath}, &p); code != http.StatusCreated {
			t.Fatalf("POST /api/projects/shop/pipelines: %d", code)
		}
		if code := e.call("POST", fmt.Sprintf("/api/projects/shop/pipelines/%d/runs", p.ID), map[string]string{"branch": "main"}, &r); code != http.StatusCreated {
			t.Fatalf("queue %s: %d", name, code)
		}
		return r.ID
	}

	name := startAgent(t, e)
	run := queue("hello", "pipeline.yml")
	d := e.waitSucceeded(run)
	// the four steps of the file, between the agent's Initialize job and Finalize job records (ADR 0026)
	if len(d.Steps) != 6 || d.Steps[0].Kind != protocol.KindInit || d.Steps[5].Kind != protocol.KindFinalize {
		t.Fatalf("hello-world steps %+v, want Initialize job, four steps, Finalize job", d.Steps)
	}
	for _, st := range d.Steps {
		if st.Status != "completed" || st.Result != protocol.Succeeded {
			t.Fatalf("step %+v", st)
		}
	}
	lines := e.logs(d.ID)
	if got := stepText(lines, d.Steps[2].Seq); !strings.Contains(got, "Hello from "+name+" building main @ "+sha) {
		t.Fatalf("step 2 log without its expanded macros:\n%s", got)
	}
	if got := stepText(lines, d.Steps[4].Seq); !strings.Contains(got, "greeting is hello") {
		t.Fatalf("step 4 log:\n%s", got)
	}

	bare := exec.Command("bash", "-c", tenThousand)
	start := time.Now()
	if out, err := bare.Output(); err != nil || strings.Count(string(out), "\n") != 10000 {
		t.Fatalf("bare script: %v", err)
	}
	bareTime := time.Since(start)
	d = e.waitSucceeded(queue("executor", "executor.yml"))
	lines = e.logs(d.ID)
	var masked, counted *protocol.TimelineRecord
	for i, st := range d.Steps {
		switch st.Name {
		case "Mask a secret":
			masked = &d.Steps[i]
		case "Ten thousand lines":
			counted = &d.Steps[i]
		}
	}
	if masked == nil || counted == nil {
		t.Fatalf("steps %+v", d.Steps)
	}
	for _, l := range lines {
		if strings.Contains(l.Text, "s3cr3t") {
			t.Fatalf("stored line %+v shows the secret", l)
		}
	}
	if got := stepText(lines, masked.Seq); !strings.Contains(got, "token=***") {
		t.Fatalf("masked step log:\n%s", got)
	}
	n := 0
	for _, l := range lines {
		if l.StepSeq != counted.Seq || !strings.HasPrefix(l.Text, "line ") {
			continue
		}
		if n++; l.Text != "line "+strconv.Itoa(n) {
			t.Fatalf("line %d of the 10,000 is %+v", n, l)
		}
	}
	stepTime := counted.FinishedAt.Sub(*counted.StartedAt)
	t.Logf("10,000 lines: step %v, bare script %v", stepTime, bareTime)
	if n != 10000 || stepTime > bareTime+2*time.Second {
		t.Fatalf("%d of 10,000 lines stored; the step took %v, the bare script %v", n, stepTime, bareTime)
	}
}

// startAgent registers an agent in pool linux-docker-builds and runs its loop with the executor
// until the test ends. It returns the agent's name.
func startAgent(t *testing.T, e *gitE2E) string {
	t.Helper()
	return startAgentWith(t, e, nil)
}

// startAgentWith is startAgent whose agent passes each claimed job message through rewrite, when
// not nil, before the executor runs it.
func startAgentWith(t *testing.T, e *gitE2E, rewrite func(json.RawMessage) json.RawMessage) string {
	t.Helper()
	const name = "e2e-linux-01"
	var rt struct{ Token string }
	if code := e.call("POST", "/api/regtokens", map[string]any{"name": "e2e", "allowedPools": []string{"linux-docker-builds"},
		"allowedEnvironments": []string{}, "expiresAt": time.Now().Add(time.Hour), "maxUses": 1}, &rt); code != http.StatusCreated {
		t.Fatalf("POST /api/regtokens: %d", code)
	}
	reg, err := agent.NewClient(e.s.base, "").Register(ctx, protocol.RegisterRequest{Token: rt.Token, Name: name,
		Pool: "linux-docker-builds", OS: agent.OSName(), Arch: agent.Arch(), Capabilities: agent.Capabilities(name, nil)})
	if err != nil {
		t.Fatal(err)
	}
	client := agent.NewClient(e.s.base, reg.Secret)
	cfg := executor.Config{Client: client, Work: t.TempDir(), Secret: reg.Secret, Agent: map[string]string{
		"Agent.Id": strconv.FormatInt(reg.AgentID, 10), "Agent.Name": name, "Agent.OS": agent.OSName(),
		"Agent.OSArchitecture": agent.Arch(), "Agent.Version": "e2e", "Agent.HomeDirectory": t.TempDir()}}
	logs := &lockedWriter{}
	l := &agent.Loop{Client: client, Log: slog.New(slog.NewTextHandler(logs, nil)),
		Caps: agent.Capabilities(name, nil), Heartbeat: time.Duration(reg.HeartbeatSeconds) * time.Second,
		PollWait: time.Duration(reg.PollWaitSeconds) * time.Second,
		Runner: func(ctx context.Context, ctl *executor.Control, raw json.RawMessage) (protocol.CompleteRequest, bool) {
			if rewrite != nil {
				raw = rewrite(raw)
			}
			return executor.Run(ctx, cfg, ctl, raw)
		}}
	actx, cancel := context.WithCancel(ctx)
	done := make(chan error, 1)
	go func() { done <- l.Run(actx) }()
	t.Cleanup(func() {
		cancel()
		<-done
		if t.Failed() {
			t.Logf("agent log:\n%s", logs.String())
		}
	})
	return name
}

// waitSucceeded waits for run to complete Succeeded and returns its one dispatch.
func (e *gitE2E) waitSucceeded(run int64) timelineDispatchE2E {
	e.t.Helper()
	var r struct {
		Status string
		Result *string
	}
	waitFor(e.t, 90*time.Second, fmt.Sprintf("run %d to complete", run), func() bool {
		e.call("GET", fmt.Sprintf("/api/runs/%d", run), nil, &r)
		return r.Status == "completed"
	})
	var tl struct {
		Stages []struct {
			Jobs []struct{ Dispatches []timelineDispatchE2E }
		}
	}
	if code := e.call("GET", fmt.Sprintf("/api/runs/%d/timeline", run), nil, &tl); code != http.StatusOK ||
		len(tl.Stages) != 1 || len(tl.Stages[0].Jobs) != 1 || len(tl.Stages[0].Jobs[0].Dispatches) != 1 {
		e.t.Fatalf("timeline of run %d: %d %+v", run, code, tl)
	}
	d := tl.Stages[0].Jobs[0].Dispatches[0]
	if r.Result == nil || *r.Result != protocol.Succeeded {
		e.t.Fatalf("run %d result %v, want Succeeded; steps %+v; log:\n%s", run, r.Result, d.Steps, stepText(e.logs(d.ID), 0))
	}
	return d
}

type timelineDispatchE2E struct {
	ID    int64
	Steps []protocol.TimelineRecord
}

type logLineE2E struct {
	StepSeq, LineNo int
	Text            string
}

// logs reads every stored line of dispatch through GET /api/dispatches/{id}/logs, page by page.
func (e *gitE2E) logs(dispatch int64) []logLineE2E {
	e.t.Helper()
	var all []logLineE2E
	cursor := ""
	for {
		var page struct {
			Items      []logLineE2E
			NextCursor *string
		}
		path := fmt.Sprintf("/api/dispatches/%d/logs?limit=5000", dispatch)
		if cursor != "" {
			path += "&cursor=" + url.QueryEscape(cursor)
		}
		if code := e.call("GET", path, nil, &page); code != http.StatusOK {
			e.t.Fatalf("GET %s: %d", path, code)
		}
		all = append(all, page.Items...)
		if page.NextCursor == nil {
			return all
		}
		cursor = *page.NextCursor
	}
}

// stepText joins the stored lines of step seq, or of every step for 0.
func stepText(lines []logLineE2E, seq int) string {
	var b strings.Builder
	for _, l := range lines {
		if seq == 0 || l.StepSeq == seq {
			b.WriteString(l.Text + "\n")
		}
	}
	return b.String()
}

// lockedWriter lets the agent's goroutines and the test's cleanup share one log buffer.
type lockedWriter struct {
	mu sync.Mutex
	b  strings.Builder
}

func (l *lockedWriter) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.Write(p)
}

func (l *lockedWriter) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.String()
}
