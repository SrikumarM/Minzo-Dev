// SPDX-License-Identifier: Apache-2.0

package api

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"testing"
	"time"

	"minzo.dev/minzo/internal/protocol"
	"minzo.dev/minzo/internal/server/auth"
	"minzo.dev/minzo/internal/server/dispatcher"
	"minzo.dev/minzo/internal/server/store"
)

const agentAPI = protocol.BasePath

// regToken stores a registration token and returns its value.
func (e *env) regToken(rt store.RegToken) string {
	e.t.Helper()
	rt.ExpiresAt = time.Now().Add(time.Hour)
	if rt.AllowedEnvironments == nil {
		rt.AllowedEnvironments = []string{}
	}
	v, h := auth.NewRegToken()
	if _, err := store.CreateRegToken(ctx, e.pool, rt, h); err != nil {
		e.t.Fatal(err)
	}
	return v
}

func (e *env) register(token, name, pool string, envs ...protocol.EnvironmentRequest) resp {
	e.t.Helper()
	return e.do(req{method: "POST", path: agentAPI + "/register", addr: "10.1.2.3", body: protocol.RegisterRequest{
		Token: token, Name: name, Pool: pool, Environments: envs, OS: "Linux", Arch: "X64", Version: "dev",
		Capabilities: map[string]string{"Agent.ComputerName": strings.ToUpper(name)}}})
}

// agent registers name in pool and returns its id and secret.
func (e *env) agent(token, name, pool string) (int64, string) {
	e.t.Helper()
	var out protocol.RegisterResponse
	json.Unmarshal(e.register(token, name, pool).want(http.StatusOK).Body.Bytes(), &out)
	if out.Secret == "" || out.HeartbeatSeconds != 10 || out.PollWaitSeconds != 30 {
		e.t.Fatalf("register response %+v", out)
	}
	return out.AgentID, out.Secret
}

func (e *env) heartbeat(secret string, b protocol.HeartbeatRequest) resp {
	e.t.Helper()
	return e.do(req{method: "POST", path: agentAPI + "/heartbeat", bearer: secret, body: b})
}

func (e *env) poolID(name string) int64 {
	e.t.Helper()
	var id int64
	if err := e.pool.QueryRow(ctx, "SELECT id FROM pools WHERE name = $1", name).Scan(&id); err != nil {
		e.t.Fatal(err)
	}
	return id
}

// TestAgentCredentials covers R9: each API accepts only its own credentials.
func TestAgentCredentials(t *testing.T) {
	e := newEnv(t)
	admin := e.user("admin", global("admin"))
	store.CreatePool(ctx, e.pool, "p", "", false)
	_, secret := e.agent(e.regToken(store.RegToken{Name: "t", AllowedPools: []string{"p"}}), "a", "p")

	idle := protocol.HeartbeatRequest{Status: protocol.StatusIdle}
	for name, r := range map[string]req{
		"none":    {},
		"token":   {bearer: e.token(admin)},
		"cookie":  {cookie: e.session(admin), csrf: true},
		"garbage": {bearer: "mzs_nope"},
	} {
		for _, path := range []string{"/heartbeat", "/jobs/next?wait=1", "/dispatches/1/timeline", "/dispatches/1/logs",
			"/dispatches/1/variables", "/dispatches/1/complete"} {
			r.method, r.path, r.body = "POST", agentAPI+path, idle
			if strings.HasPrefix(path, "/jobs") {
				r.method, r.body = "GET", nil
			}
			if got := e.do(r); got.Code != http.StatusUnauthorized || got.code() != protocol.CodeUnauthorized {
				t.Errorf("%s on %s: %d %s", name, path, got.Code, got.Body.String())
			}
		}
	}
	for _, path := range []string{"/api/me", "/api/projects"} {
		if got := e.do(req{method: "GET", path: path, bearer: secret}); got.Code != http.StatusUnauthorized {
			t.Errorf("agent secret on %s: %d", path, got.Code)
		}
	}
	e.heartbeat(secret, idle).want(http.StatusOK)
}

func TestRegisterErrors(t *testing.T) {
	e := newEnv(t)
	store.CreatePool(ctx, e.pool, "a", "", false)
	store.CreatePool(ctx, e.pool, "b", "", false)
	store.CreateProject(ctx, e.pool, "platform")
	store.CreateProject(ctx, e.pool, "payments")
	platformProd, _ := store.CreateEnvironment(ctx, e.pool, "platform", "production")
	store.CreateEnvironment(ctx, e.pool, "payments", "production")
	tok := e.regToken(store.RegToken{Name: "t", AllowedPools: []string{"a", "b", "gone"},
		AllowedEnvironments: []string{"platform/production", "payments/production"}})
	prod := protocol.EnvironmentRequest{Name: "platform/production", Tags: []string{" web ", "WEB", ""}}
	e.register(tok, "web-01", "a", prod).want(http.StatusOK)
	for _, c := range []struct {
		token, name, pool string
		envs              []protocol.EnvironmentRequest
		status            int
	}{
		{"mz_unknown", "x", "a", nil, http.StatusUnauthorized},
		{"mz_unknown", "x", "a", nil, http.StatusUnauthorized},
		{"mzt_wrong_kind", "x", "a", nil, http.StatusUnauthorized},
		{"mzt_wrong_kind", "x", "a", nil, http.StatusUnauthorized},
		{tok, "x", "elsewhere", nil, http.StatusForbidden},
		{tok, "x", "gone", nil, http.StatusNotFound},
		{tok, "x", "a", []protocol.EnvironmentRequest{{Name: "production"}}, http.StatusBadRequest},
		{tok, "web-01", "b", []protocol.EnvironmentRequest{prod}, http.StatusConflict},
		{tok, "bad/name", "a", nil, http.StatusBadRequest},
		{tok, "x", "a", []protocol.EnvironmentRequest{{Name: "platform/production", Tags: []string{"None"}}}, http.StatusBadRequest},
	} {
		if got := e.register(c.token, c.name, c.pool, c.envs...); got.Code != c.status {
			t.Errorf("%s %s %v: %d %s, want %d", c.name, c.pool, c.envs, got.Code, got.Body.String(), c.status)
		}
	}
	rs, _ := store.ListResources(ctx, e.pool, platformProd.ID, 0, 10)
	if len(rs) != 1 || strings.Join(rs[0].Tags, ",") != "web" {
		t.Fatalf("resources %+v, want one with tags [web]", rs)
	}
}

// TestReregisterAPI covers AE3 through the API.
func TestReregisterAPI(t *testing.T) {
	e := newEnv(t)
	store.CreatePool(ctx, e.pool, "windows-iis-prod", "", false)
	tok := e.regToken(store.RegToken{Name: "fleet", AllowedPools: []string{"windows-iis-prod"}})
	hold := e.regToken(store.RegToken{Name: "hold", AllowedPools: []string{"windows-iis-prod"}, StartDisabled: true})
	id, oldSecret := e.agent(tok, "web-01", "windows-iis-prod")
	again, newSecret := e.agent(hold, "web-01", "windows-iis-prod")
	if again != id {
		t.Fatalf("re-registration gave id %d, want %d", again, id)
	}
	if got := e.heartbeat(oldSecret, protocol.HeartbeatRequest{Status: protocol.StatusIdle}); got.Code != http.StatusUnauthorized || got.code() != protocol.CodeUnauthorized {
		t.Fatalf("old secret: %d %s", got.Code, got.Body.String())
	}
	var hb protocol.HeartbeatResponse
	json.Unmarshal(e.heartbeat(newSecret, protocol.HeartbeatRequest{Status: protocol.StatusIdle}).want(http.StatusOK).Body.Bytes(), &hb)
	if !hb.Drain || hb.Cancel == nil {
		t.Fatalf("heartbeat %+v, want drain (held) and an empty cancel list", hb)
	}
	rows := e.audits("agent.reregister")
	if len(rows) != 1 || rows[0].ActorID != 0 || rows[0].Data["clientAddress"] != "10.1.2.3" || rows[0].Data["registrationTokenName"] != "hold" {
		t.Fatalf("audit %+v", rows)
	}
	if b, _ := json.Marshal(e.audits("")); strings.Contains(string(b), newSecret) || strings.Contains(string(b), hold) {
		t.Fatal("a secret or token value reached the audit log")
	}
	if len(e.audits("agent.register")) != 1 {
		t.Fatal("missing agent.register row")
	}

	// A deleted agent's secret is refused.
	e.pool.Exec(ctx, "DELETE FROM agents WHERE id = $1", id)
	if got := e.heartbeat(newSecret, protocol.HeartbeatRequest{Status: protocol.StatusIdle}); got.Code != http.StatusUnauthorized {
		t.Fatalf("deleted agent: %d", got.Code)
	}
}

// TestPollAndComplete covers AE5, AE6 and AS2 through the API.
func TestPollAndComplete(t *testing.T) {
	hub := dispatcher.NewHub(slog.New(slog.NewTextHandler(io.Discard, nil)))
	stop, stopPolls := context.WithCancel(ctx)
	e := newEnvWith(t, Options{Hub: hub, PollStop: stop})
	store.CreatePool(ctx, e.pool, "linux", "", false)
	pool := e.poolID("linux")
	id, secret := e.agent(e.regToken(store.RegToken{Name: "t", AllowedPools: []string{"linux"}}), "orders-03", "linux")
	e.heartbeat(secret, protocol.HeartbeatRequest{Status: protocol.StatusIdle}).want(http.StatusOK)
	poll := func(wait string) resp {
		return e.do(req{method: "GET", path: agentAPI + "/jobs/next?wait=" + wait, bearer: secret})
	}

	// wait is clamped to at least 1 s.
	start := time.Now()
	poll("0").want(http.StatusNoContent)
	if d := time.Since(start); d < 900*time.Millisecond || d > 3*time.Second {
		t.Fatalf("wait=0 held %v", d)
	}

	// AE5: disabled while held, the poll claims nothing, even work pinned to it.
	done := make(chan resp)
	go func() { done <- poll("2") }()
	time.Sleep(200 * time.Millisecond)
	e.pool.Exec(ctx, "UPDATE agents SET enabled = false WHERE id = $1", id)
	pinned, _ := store.CreateDispatch(ctx, e.pool, store.NewDispatch{PoolID: pool, PinnedAgentID: &id})
	hub.Wake(pool)
	if got := <-done; got.Code != http.StatusNoContent {
		t.Fatalf("disabled agent's poll: %d %s", got.Code, got.Body.String())
	}
	var hb protocol.HeartbeatResponse
	json.Unmarshal(e.heartbeat(secret, protocol.HeartbeatRequest{Status: protocol.StatusIdle}).want(http.StatusOK).Body.Bytes(), &hb)
	if !hb.Drain {
		t.Fatal("disabled agent not told to drain")
	}
	e.pool.Exec(ctx, "UPDATE agents SET enabled = true WHERE id = $1", id)

	var job protocol.JobMessage
	json.Unmarshal(poll("1").want(http.StatusOK).Body.Bytes(), &job)
	if job.DispatchID != pinned || !strings.HasPrefix(job.JobToken, "mzj_") {
		t.Fatalf("job %+v", job)
	}

	// AE6: the claim was lost; 40 s later an idle heartbeat requeues it and the next poll gets it.
	e.pool.Exec(ctx, "UPDATE dispatches SET claimed_at = now() - interval '40 seconds' WHERE id = $1", pinned)
	e.heartbeat(secret, protocol.HeartbeatRequest{Status: protocol.StatusIdle}).want(http.StatusOK)
	if d, _ := store.DispatchByID(ctx, e.pool, pinned); d.Status != "queued" {
		t.Fatalf("lost claim %+v", d)
	}
	json.Unmarshal(poll("1").want(http.StatusOK).Body.Bytes(), &job)

	// A busy heartbeat naming the dispatch starts it.
	e.heartbeat(secret, protocol.HeartbeatRequest{Status: protocol.StatusBusy, DispatchID: &pinned}).want(http.StatusOK)
	if d, _ := store.DispatchByID(ctx, e.pool, pinned); d.StartedAt == nil {
		t.Fatalf("busy heartbeat did not start %+v", d)
	}

	complete := func(token, result string) resp {
		return e.do(req{method: "POST", path: fmt.Sprintf("%s/dispatches/%d/complete", agentAPI, pinned), bearer: secret,
			headers: map[string]string{protocol.JobTokenHeader: token},
			body:    protocol.CompleteRequest{Result: result, Issues: []protocol.Issue{{Type: "error", Message: "cannot run jobs yet"}}}})
	}
	complete(job.JobToken, "Maybe").want(http.StatusBadRequest)
	if got := complete("mzj_stale", protocol.Failed); got.Code != http.StatusUnauthorized || got.code() != protocol.CodeJobTokenInvalid {
		t.Fatalf("stale job token: %d %s", got.Code, got.Body.String())
	}
	complete(job.JobToken, protocol.Failed).want(http.StatusNoContent)
	if got := complete(job.JobToken, protocol.Failed); got.code() != protocol.CodeJobTokenInvalid {
		t.Fatalf("repeated complete: %d %s", got.Code, got.Body.String())
	}
	if d, _ := store.DispatchByID(ctx, e.pool, pinned); d.Status != "finished" || *d.Result != protocol.Failed || d.Issues[0].Message != "cannot run jobs yet" {
		t.Fatalf("completed %+v", d)
	}

	// A stopping server ends a held poll at once.
	go func() { done <- poll("30") }()
	time.Sleep(200 * time.Millisecond)
	start = time.Now()
	stopPolls()
	if got := <-done; got.Code != http.StatusNoContent || time.Since(start) > time.Second {
		t.Fatalf("poll after stop: %d after %v", got.Code, time.Since(start))
	}
}

// TestCompleteOutputs covers R22 and R48: complete stores the outputs, and drops outputs above
// 64 KiB, or that are not an object of strings, with an OutputsDropped warning instead of refusing
// the result.
func TestCompleteOutputs(t *testing.T) {
	e := newEnv(t)
	store.CreatePool(ctx, e.pool, "linux", "", false)
	agent, secret := e.agent(e.regToken(store.RegToken{Name: "t", AllowedPools: []string{"linux"}}), "orders-03", "linux")
	complete := func(outputs any, issues ...protocol.Issue) store.Dispatch {
		t.Helper()
		id, err := store.CreateDispatch(ctx, e.pool, store.NewDispatch{PoolID: e.poolID("linux")})
		if err != nil {
			t.Fatal(err)
		}
		token, h := auth.NewJobToken()
		if _, err := e.pool.Exec(ctx, `UPDATE dispatches SET status = 'running', agent_id = $2, claimed_at = now(),
			job_token_hash = $3, timeout_at = now() + interval '1 hour' WHERE id = $1`, id, agent, h); err != nil {
			t.Fatal(err)
		}
		e.do(req{method: "POST", path: fmt.Sprintf("%s/dispatches/%d/complete", agentAPI, id), bearer: secret,
			headers: map[string]string{protocol.JobTokenHeader: token},
			body:    map[string]any{"result": protocol.Succeeded, "outputs": outputs, "issues": issues}}).want(http.StatusNoContent)
		d, err := store.DispatchByID(ctx, e.pool, id)
		if err != nil {
			t.Fatal(err)
		}
		return d
	}

	if d := complete(map[string]string{"meta.version": "1.2"}); len(d.Outputs) != 1 || d.Outputs["meta.version"] != "1.2" ||
		len(d.Issues) != 0 {
		t.Fatalf("completed %+v", d)
	}
	for name, outputs := range map[string]any{
		"70 KiB":      map[string]string{"meta.big": strings.Repeat("x", 70<<10)},
		"not strings": map[string]any{"meta.version": 1.2},
	} {
		if d := complete(outputs); *d.Result != protocol.Succeeded || len(d.Outputs) != 0 || len(d.Issues) != 1 ||
			d.Issues[0].Type != "warning" || d.Issues[0].Code != protocol.IssueOutputsDropped {
			t.Errorf("%s: %+v", name, d)
		}
	}
	// Only the server sets its issue codes: a job claiming AgentDisabled keeps its message, not the code.
	if d := complete(nil, protocol.Issue{Type: "error", Code: protocol.IssueAgentDisabled, Message: "x"},
		protocol.Issue{Type: "warning", Code: "Custom", Message: "y"},
		protocol.Issue{Type: protocol.IssueWarning, Code: protocol.IssueOutputsDropped, Message: "z"}); len(d.Issues) != 3 || d.Issues[0].Code != "" ||
		d.Issues[0].Message != "x" || d.Issues[1].Code != "Custom" || d.Issues[2].Code != protocol.IssueOutputsDropped {
		t.Fatalf("issues %+v", d.Issues)
	}
}
