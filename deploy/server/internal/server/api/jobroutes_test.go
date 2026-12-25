// SPDX-License-Identifier: Apache-2.0

package api

import (
	"bytes"
	"crypto/ecdh"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"minzo.dev/minzo/internal/protocol"
	"minzo.dev/minzo/internal/server/auth"
	"minzo.dev/minzo/internal/server/gitprovider"
	"minzo.dev/minzo/internal/server/secrets"
	"minzo.dev/minzo/internal/server/store"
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
		"step 5 of 3":       batch(5, 1, 1),
		"step -1":           batch(-1, 1, 1),
		"fromLine 0":        batch(1, 0, 1),
		"past line 1000000": batch(1, protocol.MaxDispatchLines-1, 3),
	} {
		if got := f.post("logs", f.token, b); got.Code != http.StatusBadRequest {
			t.Errorf("%s: %d %s", name, got.Code, got.Body.String())
		}
	}
	f.post("logs", f.token, batch(0, 1, 2)).want(http.StatusNoContent) // init step (ADR 0026)
	f.post("logs", f.token, batch(4, 1, 2)).want(http.StatusNoContent) // finalize step, steps+1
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
	check("wrong token", "mzj_wrong")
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
	if plain, err := f.sealer.Open(secrets.RunVariablePurpose, sealed); err != nil || string(plain) != "s3cr3t" || name != "sessionkey" {
		t.Fatalf("opened %q, %v; name %q", plain, err, name)
	}
}

// TestTimelineRoute covers R29: records outside the rules are 400, and the record limits hold.
func TestTimelineRoute(t *testing.T) {
	f := newJobFixture(t)
	for name, recs := range map[string][]protocol.TimelineRecord{
		"seq -1":                 {{Seq: -1, Status: protocol.StepRunning}},
		"seq 5 of 3":             {{Seq: 5, Status: protocol.StepRunning}},
		"unknown kind":           {{Seq: 1, Kind: "deploy", Status: protocol.StepRunning}},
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
	// Seq 0 and steps+1 are the init and finalize records (ADR 0026).
	f.post("timeline", f.token, []protocol.TimelineRecord{{Seq: 0, Name: "Initialize job", Kind: protocol.KindInit, Status: protocol.StepRunning},
		{Seq: 4, Name: "Finalize job", Kind: protocol.KindFinalize, Status: protocol.StepRunning}}).want(http.StatusNoContent)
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

// TestPassTwoMasking covers R19, R20 and AE7: an agent that masks nothing sends a group secret in
// each of its forms, a secret runtime variable and its job token; every text the server stores
// holds *** in their place, and a group edited mid-run is masked from the next request.
func TestPassTwoMasking(t *testing.T) {
	f := newArtFixture(t)
	sealer, _ := secrets.New(bytes.Repeat([]byte{9}, 32))
	other, _ := secrets.New(bytes.Repeat([]byte{8}, 32))
	f.s.opts.Sealer = sealer
	run := f.run(f.pipeline("platform", "app"), "", store.NewRun{})
	j := f.job(run)
	const secret = "hunter two/x"
	seal := func(s *secrets.Sealer, plain string) []byte {
		return s.Seal(secrets.VariableGroupPurpose, []byte(plain))
	}
	g, err := store.CreateVariableGroup(ctx, f.pool, store.VariableGroup{Project: "platform", Name: "g",
		Variables: map[string]store.GroupVariable{"S": {IsSecret: true}}, Secrets: seal(sealer, `{"S": "`+secret+`"}`)})
	if err != nil {
		t.Fatal(err)
	}
	store.CreateVariableGroup(ctx, f.pool, store.VariableGroup{Project: "platform", Name: "bad",
		Variables: map[string]store.GroupVariable{}, Secrets: seal(other, `{"S": "x"}`)})
	f.pool.Exec(ctx, `INSERT INTO run_variables (dispatch_id, step_name, name, run_id, is_output, sealed)
		VALUES ($1, 's', 'v', $2, false, $3)`, j.id, run.ID, sealer.Seal(secrets.RunVariablePurpose, []byte("runtime-secret")))
	post := func(route string, body any) {
		t.Helper()
		f.do(req{method: "POST", path: fmt.Sprintf("%s/dispatches/%d/%s", agentAPI, j.id, route), bearer: j.secret, body: body,
			headers: map[string]string{protocol.JobTokenHeader: j.token}}).want(http.StatusNoContent)
	}
	forms := []string{secret, base64.StdEncoding.EncodeToString([]byte(secret)), url.QueryEscape(secret), url.PathEscape(secret)}
	lines := []protocol.LogLine{{Text: "job token " + j.token}, {Text: "set at runtime: runtime-secret"},
		{Text: strings.Repeat("x", protocol.MaxLineBytes-5) + secret + strings.Repeat("y", 8<<10)}}
	for _, s := range forms {
		lines = append(lines, protocol.LogLine{Text: "form " + s + " end"})
	}
	post("logs", protocol.LogBatch{StepSeq: 1, FromLine: 1, Lines: lines})
	post("timeline", []protocol.TimelineRecord{{Seq: 1, Name: "step " + secret, Status: protocol.StepRunning,
		Issues: []protocol.Issue{{Type: protocol.IssueWarning, Message: "quotes " + secret, SourcePath: secret}}}})

	presign := j.post("presign", protocol.PresignRequest{DispatchID: j.id, Op: protocol.ArtifactPut, Artifact: "drop", Size: 1})
	var p protocol.PresignResponse
	decodeBody(t, presign.want(http.StatusOK), &p)
	put, _ := http.NewRequest(http.MethodPut, p.URL, strings.NewReader("x"))
	if r, err := http.DefaultClient.Do(put); err != nil || r.StatusCode != http.StatusOK {
		t.Fatalf("PUT: %v %v", r, err)
	}
	j.post("commit", protocol.CommitRequest{DispatchID: j.id, Artifact: "drop", SHA256: shaA, Size: 1,
		Properties: json.RawMessage(`{"user-ref": "` + secret + `", "user-n": 1, "user-deep": {"a": ["` + secret + `"], "` + secret + `": 2}}`)}).want(http.StatusCreated)

	g.Secrets = seal(sealer, `{"S": "edited-secret"}`)
	if err := store.UpdateVariableGroup(ctx, f.pool, g); err != nil {
		t.Fatal(err)
	}
	post("logs", protocol.LogBatch{StepSeq: 1, FromLine: len(lines) + 1, Lines: []protocol.LogLine{{Text: "now edited-secret"}}})
	post("complete", protocol.CompleteRequest{Result: protocol.Failed, Outputs: json.RawMessage(`{"s.out": "out edited-secret"}`),
		Issues: []protocol.Issue{{Type: protocol.IssueError, Message: "failed with edited-secret"}}})

	var stored string
	if err := f.pool.QueryRow(ctx, `SELECT concat_ws(' | ', (SELECT string_agg(text, ' | ') FROM log_lines WHERE dispatch_id = $1),
			(SELECT string_agg(name || issues::text, ' | ') FROM timeline WHERE dispatch_id = $1),
			(SELECT issues::text || outputs::text FROM dispatches WHERE id = $1),
			(SELECT string_agg(properties::text, ' | ') FROM artifacts WHERE run_id = $2))`, j.id, run.ID).Scan(&stored); err != nil {
		t.Fatal(err)
	}
	for _, leak := range append(forms, j.token, "runtime-secret", "edited-secret", "hunte") {
		if strings.Contains(stored, leak) {
			t.Errorf("stored text holds %q", leak)
		}
	}
	if n := strings.Count(stored, "***"); n < 12 || !strings.Contains(stored, `"user-n": 1`) {
		t.Fatalf("%d masks in %s", n, stored)
	}
}

// TestPassTwoMaskingConnections covers R26: an agent that masks nothing sends the password of a
// connection its dispatch's refs name and the base64 of username:password, as Basic auth carries
// them; the stored log holds *** in their place, while the username alone stays readable.
func TestPassTwoMaskingConnections(t *testing.T) {
	f := newArtFixture(t)
	sealer, _ := secrets.New(bytes.Repeat([]byte{9}, 32))
	f.s.opts.Sealer = sealer
	run := f.run(f.pipeline("platform", "app"), "", store.NewRun{})
	j := f.job(run)
	if _, err := store.CreateConnection(ctx, f.pool, store.Connection{Project: "platform", Name: "acr", Kind: "registry",
		URL: "https://acr.example", Auth: gitprovider.SealAuth(sealer, gitprovider.Auth{Username: "puller", Password: "registry-pass"}),
		TriggerMode: "webhook", PollIntervalSeconds: 60}); err != nil {
		t.Fatal(err)
	}
	if _, err := f.pool.Exec(ctx, `UPDATE dispatches SET connection_refs = '{"acr": "registry"}' WHERE id = $1`, j.id); err != nil {
		t.Fatal(err)
	}
	basic := base64.StdEncoding.EncodeToString([]byte("puller:registry-pass"))
	f.do(req{method: "POST", path: fmt.Sprintf("%s/dispatches/%d/logs", agentAPI, j.id), bearer: j.secret,
		body:    protocol.LogBatch{StepSeq: 1, FromLine: 1, Lines: []protocol.LogLine{{Text: "login puller registry-pass"}, {Text: "Authorization: Basic " + basic}}},
		headers: map[string]string{protocol.JobTokenHeader: j.token}}).want(http.StatusNoContent)

	var stored string
	if err := f.pool.QueryRow(ctx, "SELECT string_agg(text, ' | ' ORDER BY line_no) FROM log_lines WHERE dispatch_id = $1", j.id).Scan(&stored); err != nil {
		t.Fatal(err)
	}
	if want := "login puller *** | Authorization: Basic ***"; stored != want {
		t.Fatalf("stored %q, want %q", stored, want)
	}
}

// TestSecureFileRoute covers R2, R18, AE6 and F3: a job gets a file one of its SecureFileDownload
// steps names, by name or id; any other file, a deleted one or a fork run's request is the same
// 404; a file sealed under another key is 422; a wrong job token is 401.
func TestSecureFileRoute(t *testing.T) {
	f := newArtFixture(t)
	sealer, _ := secrets.New(bytes.Repeat([]byte{9}, 32))
	other, _ := secrets.New(bytes.Repeat([]byte{8}, 32))
	f.s.opts.Sealer = sealer
	pl := f.pipeline("platform", "app")
	user := f.user("uploader")
	f.pipeline("payments", "app")
	uploadTo := func(project, name string, s *secrets.Sealer) int64 {
		sf, err := store.CreateSecureFile(ctx, f.pool, store.SecureFile{Project: project, Name: name,
			Content: s.Seal(secrets.SecureFilePurpose, []byte("bytes of "+name))}, user.ID)
		if err != nil {
			t.Fatal(err)
		}
		return sf.ID
	}
	upload := func(name string, s *secrets.Sealer) int64 { return uploadTo("platform", name, s) }
	a, byID := upload("a.keystore", sealer), upload("by-id.pem", sealer)
	upload("b.keystore", sealer)
	upload("c.keystore", other)
	elsewhere := uploadTo("payments", "x.pem", sealer)
	deploy := upload("deploy.pfx", sealer)
	step := func(ref string) map[string]any {
		return map[string]any{"task": map[string]string{"name": "SecureFileDownload"}, "inputs": map[string]string{"secureFile": ref}}
	}
	steps := []any{step("A.keystore"), step(itoa(byID)), step("c.keystore"), step("x.pem"), step(itoa(elsewhere)), step(itoa(deploy))}
	newJob := func(fork bool) job {
		j := f.job(f.run(pl, "", store.NewRun{}))
		msg, _ := json.Marshal(map[string]any{"steps": steps})
		f.pool.Exec(ctx, "UPDATE dispatches SET message = $2, fork_environments = CASE WHEN $3 THEN '{}'::bigint[] END WHERE id = $1",
			j.id, msg, fork)
		return j
	}
	get := func(j job, token, ref string) resp {
		return f.do(req{method: "POST", path: fmt.Sprintf("%s/dispatches/%d/secure-file", agentAPI, j.id), bearer: j.secret,
			body: protocol.SecureFileRequest{SecureFile: ref}, headers: map[string]string{protocol.JobTokenHeader: token}})
	}
	j := newJob(false)
	for ref, name := range map[string]string{"a.keystore": "a.keystore", itoa(byID): "by-id.pem"} {
		var got protocol.SecureFileResponse
		decodeBody(t, get(j, j.token, ref).want(http.StatusOK), &got)
		if got.Name != name || string(got.Content) != "bytes of "+name {
			t.Errorf("%s: got %q %q", ref, got.Name, got.Content)
		}
	}
	// An agent with a seal key that asks for it gets the content sealed to that key, for this dispatch
	// and agent; one that does not ask gets the content, as an older agent does.
	sk, _ := ecdh.X25519().GenerateKey(rand.Reader)
	var agentID int64
	f.pool.QueryRow(ctx, "UPDATE agents SET seal_key = $2 WHERE id = (SELECT agent_id FROM dispatches WHERE id = $1) RETURNING id",
		j.id, sk.PublicKey().Bytes()).Scan(&agentID)
	sealed := f.do(req{method: "POST", path: fmt.Sprintf("%s/dispatches/%d/secure-file", agentAPI, j.id), bearer: j.secret,
		body: protocol.SecureFileRequest{SecureFile: "a.keystore", Seal: true}, headers: map[string]string{protocol.JobTokenHeader: j.token}}).want(http.StatusOK)
	var sf protocol.SecureFileResponse
	decodeBody(t, sealed, &sf)
	if plain, err := protocol.OpenSecrets(sk, j.id, agentID, sf.Sealed); err != nil || string(plain) != "bytes of a.keystore" || sf.Content != nil ||
		strings.Contains(sealed.Body.String(), base64.StdEncoding.EncodeToString([]byte("bytes of a.keystore"))) {
		t.Fatalf("sealed: %v %q %s", err, plain, sealed.Body)
	}
	sf = protocol.SecureFileResponse{}
	decodeBody(t, get(j, j.token, "a.keystore").want(http.StatusOK), &sf)
	if string(sf.Content) != "bytes of a.keystore" || sf.Sealed != "" {
		t.Fatalf("unsealed: %+v", sf)
	}
	// With sealed secrets required, an agent that does not ask for the file sealed gets none.
	f.s.opts.RequireSealedSecrets = true
	if r := get(j, j.token, "a.keystore").want(http.StatusForbidden); !strings.Contains(r.Body.String(), "MZ_REQUIRE_SEALED_SECRETS") ||
		strings.Contains(r.Body.String(), base64.StdEncoding.EncodeToString([]byte("bytes of a.keystore"))) {
		t.Fatalf("required: %s", r.Body)
	}
	f.s.opts.RequireSealedSecrets = false
	if r := get(j, j.token, "b.keystore").want(http.StatusNotFound); !strings.Contains(r.Body.String(), "secure file 'b.keystore' is not available to this job") {
		t.Fatalf("b.keystore: %s", r.Body)
	}
	// The gate compares the ref with the step's input: a step names a.keystore, not its id.
	get(j, j.token, itoa(a)).want(http.StatusNotFound)
	// AE4: a ref of digits names deploy.pfx by id until a file takes that number as its name.
	name := func(ref string) string {
		var got protocol.SecureFileResponse
		decodeBody(t, get(j, j.token, ref).want(http.StatusOK), &got)
		return got.Name
	}
	if got := name(itoa(deploy)); got != "deploy.pfx" {
		t.Fatalf("ref %d before a file has that name: got %q", deploy, got)
	}
	upload(itoa(deploy), sealer)
	if got := name(itoa(deploy)); got != itoa(deploy) {
		t.Fatalf("ref %d after a file has that name: got %q, want the file named %[1]d", deploy, got)
	}
	if r := get(j, j.token, "c.keystore").want(http.StatusUnprocessableEntity); !strings.Contains(r.Body.String(), "c.keystore") {
		t.Fatalf("c.keystore: %s", r.Body)
	}
	for _, ref := range []string{"x.pem", itoa(elsewhere)} { // another project's file, though a step names it
		get(j, j.token, ref).want(http.StatusNotFound)
	}
	get(j, "mzj_wrong", "a.keystore").want(http.StatusUnauthorized)
	fork := newJob(true)
	get(fork, fork.token, "a.keystore").want(http.StatusNotFound)
	if err := store.DeleteSecureFile(ctx, f.pool, a); err != nil {
		t.Fatal(err)
	}
	get(j, j.token, "a.keystore").want(http.StatusNotFound)
}

// TestTimelineKindAndInputs covers ADR 0026: a record's kind is stored (none: task), its inputs are
// masked by the server's pass-2 masker, cut to 50 entries of 4 KiB, and kept when a later record of
// the step carries none.
func TestTimelineKindAndInputs(t *testing.T) {
	f := newJobFixture(t)
	in := map[string]string{"auth": "Bearer " + f.token, "a-plain": "ok", "big": strings.Repeat("x", protocol.MaxInputValue+100)}
	for i := range 60 {
		in[fmt.Sprintf("k%02d", i)] = "v"
	}
	f.post("timeline", f.token, []protocol.TimelineRecord{{Seq: 1, Name: "Build", Kind: protocol.KindTask, Status: protocol.StepRunning, Inputs: in},
		{Seq: 2, Name: "old agent", Status: protocol.StepRunning}}).want(http.StatusNoContent)
	f.post("timeline", f.token, []protocol.TimelineRecord{{Seq: 1, Name: "Build", Status: protocol.StepCompleted, Result: protocol.Succeeded}}).want(http.StatusNoContent)
	var kind1, kind2 string
	var got map[string]string
	if err := f.pool.QueryRow(ctx, `SELECT t.kind, t.inputs, (SELECT kind FROM timeline WHERE dispatch_id = $1 AND seq = 2)
		FROM timeline t WHERE t.dispatch_id = $1 AND t.seq = 1`, f.id).Scan(&kind1, &got, &kind2); err != nil {
		t.Fatal(err)
	}
	if kind1 != protocol.KindTask || kind2 != protocol.KindTask {
		t.Fatalf("kinds %q %q", kind1, kind2)
	}
	if len(got) != protocol.MaxRecordInputs || got["a-plain"] != "ok" || strings.Contains(got["auth"], f.token) || got["auth"] != "Bearer ***" ||
		len(got["big"]) != protocol.MaxInputValue {
		t.Fatalf("inputs %d entries, auth %q, big %d bytes", len(got), got["auth"], len(got["big"]))
	}
}

// TestSecureFileFetchRules covers ADR 0076 at the fetch: the agent gets a secure file only for a
// permitted pipeline, on a branch its branch control allows, and after its approval for this stage.
func TestSecureFileFetchRules(t *testing.T) {
	f := newArtFixture(t)
	sealer, _ := secrets.New(bytes.Repeat([]byte{9}, 32))
	f.s.opts.Sealer = sealer
	pl, web := f.pipeline("platform", "app"), f.pipeline("platform", "web")
	sf, err := store.CreateSecureFile(ctx, f.pool, store.SecureFile{Project: "platform", Name: "k.pfx",
		Content: sealer.Seal(secrets.SecureFilePurpose, []byte("k"))}, f.user("uploader").ID)
	if err != nil {
		t.Fatal(err)
	}
	newJob := func(branch string) (job, store.Run, int64) {
		run := f.run(pl, "", store.NewRun{SourceBranch: branch})
		j := f.withJob(run, "Deploy")
		msg, _ := json.Marshal(map[string]any{"steps": []any{map[string]any{"task": map[string]string{"name": "SecureFileDownload"},
			"inputs": map[string]string{"secureFile": "k.pfx"}}}})
		var stage int64
		if err := f.pool.QueryRow(ctx, `UPDATE dispatches d SET message = $2 FROM run_jobs j WHERE d.id = $1 AND j.id = d.job_id
			RETURNING j.stage_id`, j.id, msg).Scan(&stage); err != nil {
			t.Fatal(err)
		}
		return j, run, stage
	}
	get := func(j job) resp {
		return f.do(req{method: "POST", path: fmt.Sprintf("%s/dispatches/%d/secure-file", agentAPI, j.id), bearer: j.secret,
			body: protocol.SecureFileRequest{SecureFile: "k.pfx"}, headers: map[string]string{protocol.JobTokenHeader: j.token}})
	}
	refused := func(j job, want string) {
		t.Helper()
		if r := get(j).want(http.StatusForbidden); !strings.Contains(r.Body.String(), want) {
			t.Errorf("want %q: %s", want, r.Body)
		}
	}
	setChecks := func(kinds, configs []string) {
		if err := store.InTx(ctx, f.pool, func(tx pgx.Tx) error {
			_, _, err := store.ReplaceSecureFileChecks(ctx, tx, sf.ID, kinds, configs)
			return err
		}); err != nil {
			t.Fatal(err)
		}
	}
	j, run, stage := newJob("")
	get(j).want(http.StatusOK) // a new file is open to every pipeline, with no checks

	if err := store.SetSecureFilePipelines(ctx, f.pool, sf.ID, false, []int64{web.ID}); err != nil {
		t.Fatal(err)
	}
	refused(j, "this pipeline may not use it")
	if err := store.SetSecureFilePipelines(ctx, f.pool, sf.ID, false, []int64{web.ID, pl.ID}); err != nil {
		t.Fatal(err)
	}
	get(j).want(http.StatusOK)

	setChecks([]string{"branch_control"}, []string{`{"allowedBranches": ["refs/heads/release/*"]}`})
	refused(j, "branch_control: refs/heads/main matches none of")
	release, _, _ := newJob("refs/heads/release/1")
	get(release).want(http.StatusOK)

	setChecks([]string{"approval"}, []string{`{"approverUsers": ["uploader"]}`})
	refused(j, "it needs an approval that this stage did not get")
	id, err := store.CreateApproval(ctx, f.pool, store.NewApproval{RunID: run.ID, StageID: stage, Kind: "secureFile", SecureFileID: sf.ID,
		FileName: "k.pfx", Config: map[string]any{}, ExpiresAt: time.Now().Add(time.Hour)})
	if err != nil {
		t.Fatal(err)
	}
	refused(j, "it needs an approval") // pending is not approved
	f.pool.Exec(ctx, "UPDATE approvals SET status = 'approved' WHERE id = $1", id)
	get(j).want(http.StatusOK)
	refused(release, "it needs an approval") // another stage's approval does not count
}
