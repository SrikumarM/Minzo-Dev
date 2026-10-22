// SPDX-License-Identifier: Apache-2.0

package api

import (
	"bytes"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/batikair/pipelines/internal/protocol"
	"github.com/batikair/pipelines/internal/server/auth"
	"github.com/batikair/pipelines/internal/server/secrets"
	"github.com/batikair/pipelines/internal/server/store"
)

// jobFixture is an agent with a dispatch running and started on it, whose job message has three
// steps.
type jobFixture struct {
	*env
	sealer *secrets.Sealer
	secret string // the agent's
	id     int64  // the dispatch
	token  string // its job token
}

func newJobFixture(t *testing.T) *jobFixture {
	t.Helper()
	sealer, err := secrets.New(bytes.Repeat([]byte{9}, 32))
	if err != nil {
		t.Fatal(err)
	}
	e := newEnvWith(t, Options{Sealer: sealer})
	store.CreatePool(ctx, e.pool, "linux", "", false)
	agent, secret := e.agent(e.regToken(store.RegToken{Name: "t", AllowedPools: []string{"linux"}}), "build-01", "linux")
	id, err := store.CreateDispatch(ctx, e.pool, store.NewDispatch{PoolID: e.poolID("linux"), Message: map[string]any{"steps": make([]any, 3)}})
	if err != nil {
		t.Fatal(err)
	}
	token, h := auth.NewJobToken()
	if _, err := e.pool.Exec(ctx, `UPDATE dispatches SET status = 'running', agent_id = $2, claimed_at = now(), started_at = now(),
		job_token_hash = $3, timeout_at = now() + interval '1 hour' WHERE id = $1`, id, agent, h); err != nil {
		t.Fatal(err)
	}
	return &jobFixture{env: e, sealer: sealer, secret: secret, id: id, token: token}
}

// post sends body to route (timeline, logs, variables or complete) of the dispatch with token.
func (f *jobFixture) post(route, token string, body any) resp {
	f.t.Helper()
	r := req{method: "POST", path: fmt.Sprintf("%s/dispatches/%d/%s", agentAPI, f.id, route), bearer: f.secret, body: body}
	if token != "" {
		r.headers = map[string]string{protocol.JobTokenHeader: token}
	}
	return f.do(r)
}

func batch(step, from, n int) protocol.LogBatch {
	b := protocol.LogBatch{StepSeq: step, FromLine: from}
	for i := range n {
		b.Lines = append(b.Lines, protocol.LogLine{TS: time.Now(), Text: fmt.Sprint("line ", from+i)})
	}
	return b
}

// TestLogRoute covers R28 and KTD14: a batch is stored once, and a batch outside the limits is 400.
func TestLogRoute(t *testing.T) {
	f := newJobFixture(t)
	f.post("logs", f.token, batch(1, 1, 3)).want(http.StatusNoContent)
	f.post("logs", f.token, batch(1, 1, 3)).want(http.StatusNoContent)
	if got, _ := store.LogPage(ctx, f.pool, f.id, 0, 0, 10); len(got) != 3 || got[2].Text != "line 3" {
		t.Fatalf("lines %+v", got)
	}
	for name, b := range map[string]protocol.LogBatch{
		"1,001 lines":       batch(1, 4, protocol.MaxBatchLines+1),
		"step 4 of 3":       batch(4, 1, 1),
		"step 0":            batch(0, 1, 1),
		"fromLine 0":        batch(1, 0, 1),
		"past line 1000000": batch(1, protocol.MaxDispatchLines-1, 3),
	} {
		if got := f.post("logs", f.token, b); got.Code != http.StatusBadRequest {
			t.Errorf("%s: %d %s", name, got.Code, got.Body.String())
		}
	}
	f.post("logs", f.token, batch(1, protocol.MaxDispatchLines-1, 2)).want(http.StatusNoContent)
	f.pool.Exec(ctx, "UPDATE dispatches SET log_line_count = $2 WHERE id = $1", f.id, protocol.MaxDispatchLines)
	if got := f.post("logs", f.token, batch(2, 1, 1)); got.Code != http.StatusRequestEntityTooLarge || got.code() != "too_large" {
		t.Fatalf("past the cap: %d %s", got.Code, got.Body.String())
	}
}

// TestJobRoutesToken covers R32: a missing or wrong job token, or a finished dispatch, is 401
// job_token_invalid on every job route.
func TestJobRoutesToken(t *testing.T) {
	f := newJobFixture(t)
	bodies := map[string]any{
		"timeline":  []protocol.TimelineRecord{{Seq: 1, Name: "s", Status: protocol.StepRunning}},
		"logs":      batch(1, 1, 1),
		"variables": []protocol.Variable{{Name: "x", Value: "v", IsSecret: true}},
	}
	check := func(name, token string) {
		t.Helper()
		for route, body := range bodies {
			if got := f.post(route, token, body); got.Code != http.StatusUnauthorized || got.code() != protocol.CodeJobTokenInvalid {
				t.Errorf("%s on %s: %d %s", name, route, got.Code, got.Body.String())
			}
		}
	}
	check("no token", "")
	check("wrong token", "jt_wrong")
	f.post("complete", f.token, protocol.CompleteRequest{Result: protocol.Succeeded}).want(http.StatusNoContent)
	f.pool.Exec(ctx, "UPDATE dispatches SET job_token_hash = $2 WHERE id = $1", f.id, auth.Hash(f.token))
	check("finished", f.token)
}

// TestVariablesRoute covers R30: only secret variables are taken, and they are stored sealed.
func TestVariablesRoute(t *testing.T) {
	f := newJobFixture(t)
	f.post("variables", f.token, []protocol.Variable{{Name: "plain", Value: "v", StepName: "s"}}).want(http.StatusBadRequest)
	f.post("variables", f.token, []protocol.Variable{{Name: "big", Value: strings.Repeat("v", protocol.MaxVariableValue+1), IsSecret: true}}).
		want(http.StatusBadRequest)
	f.post("variables", f.token, []protocol.Variable{{Name: strings.Repeat("n", 257), Value: "v", IsSecret: true}}).want(http.StatusBadRequest)
	f.post("variables", f.token, []protocol.Variable{{Name: "SessionKey", Value: "s3cr3t", IsSecret: true, IsOutput: true, StepName: "login"}}).
		want(http.StatusNoContent)
	var sealed []byte
	var name string
	if err := f.pool.QueryRow(ctx, "SELECT name, sealed FROM run_variables WHERE dispatch_id = $1", f.id).Scan(&name, &sealed); err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(sealed, []byte("s3cr3t")) {
		t.Fatal("variable stored in clear")
	}
	if plain, err := f.sealer.Open(runVariablePurpose, sealed); err != nil || string(plain) != "s3cr3t" || name != "sessionkey" {
		t.Fatalf("opened %q, %v; name %q", plain, err, name)
	}
}

// TestTimelineRoute covers R29: records outside the rules are 400, and the record limits hold.
func TestTimelineRoute(t *testing.T) {
	f := newJobFixture(t)
	for name, recs := range map[string][]protocol.TimelineRecord{
		"seq 0":                  {{Seq: 0, Status: protocol.StepRunning}},
		"seq 4 of 3":             {{Seq: 4, Status: protocol.StepRunning}},
		"bad status":             {{Seq: 1, Status: "done"}},
		"completed, bad result":  {{Seq: 1, Status: protocol.StepCompleted, Result: "Fine"}},
		"completed, no result":   {{Seq: 1, Status: protocol.StepCompleted}},
		"1,001 records":          make([]protocol.TimelineRecord, protocol.MaxRecords+1),
		"running, seq too large": {{Seq: 1 << 40, Status: protocol.StepRunning}},
	} {
		if got := f.post("timeline", f.token, recs); got.Code != http.StatusBadRequest {
			t.Errorf("%s: %d %s", name, got.Code, got.Body.String())
		}
	}
	issues := []protocol.Issue{{Type: "warning", Message: strings.Repeat("m", 10<<10)}}
	for range 149 {
		issues = append(issues, protocol.Issue{Type: "warning", Message: "m"})
	}
	f.post("timeline", f.token, []protocol.TimelineRecord{{Seq: 2, Name: "Build", Status: protocol.StepCompleted,
		Result: protocol.SucceededWithIssues, Issues: issues}}).want(http.StatusNoContent)
	var n, longest int
	if err := f.pool.QueryRow(ctx, `SELECT jsonb_array_length(issues), (SELECT max(length(i ->> 'message')) FROM jsonb_array_elements(issues) i)
		FROM timeline WHERE dispatch_id = $1 AND seq = 2`, f.id).Scan(&n, &longest); err != nil {
		t.Fatal(err)
	}
	if n != protocol.MaxRecordIssues || longest != protocol.MaxIssueMessage {
		t.Fatalf("%d issues, longest message %d", n, longest)
	}
}
