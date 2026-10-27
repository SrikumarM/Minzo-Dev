// SPDX-License-Identifier: Apache-2.0

package api

import (
	"bytes"
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"testing"

	"github.com/batikair/pipelines/internal/protocol"
	"github.com/batikair/pipelines/internal/server/auth"
	"github.com/batikair/pipelines/internal/server/objects"
	"github.com/batikair/pipelines/internal/server/objects/objectstest"
	"github.com/batikair/pipelines/internal/server/store"
	"github.com/jackc/pgx/v5"
)

const shaA = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"

// artFixture is an agent with dispatches of runs of pipelines in several projects, and a fake store.
type artFixture struct {
	*env
	objs      *objectstest.Fake
	regToken  string
	agents    int
	poolID    int64
	pipelines map[string]store.Pipeline // by project/name
}

func newArtFixture(t *testing.T) *artFixture {
	t.Helper()
	objs := objectstest.New(t)
	e := newEnvWith(t, Options{Objects: objs})
	store.CreatePool(ctx, e.pool, "linux", "", false)
	return &artFixture{env: e, objs: objs, regToken: e.regToken(store.RegToken{Name: "t", AllowedPools: []string{"linux"}}), poolID: e.poolID("linux"), pipelines: map[string]store.Pipeline{}}
}

// pipeline returns pipeline name of project, created once.
func (f *artFixture) pipeline(project, name string) store.Pipeline {
	f.t.Helper()
	if p, ok := f.pipelines[project+"/"+name]; ok {
		return p
	}
	if _, err := store.CreateProject(ctx, f.pool, project); err != nil && !errors.Is(err, store.ErrConflict) {
		f.t.Fatal(err)
	}
	c, err := store.ConnectionByName(ctx, f.pool, project, "repos")
	if errors.Is(err, store.ErrNotFound) {
		c, err = store.CreateConnection(ctx, f.pool, store.Connection{Project: project, Name: "repos", Kind: "github",
			URL: "https://git.example", Auth: []byte("sealed"), TriggerMode: "webhook", PollIntervalSeconds: 60})
	}
	if err != nil {
		f.t.Fatal(err)
	}
	r, err := store.UpsertRepository(ctx, f.pool, c.ID, project+"/"+name)
	if err != nil {
		f.t.Fatal(err)
	}
	p, err := store.CreatePipeline(ctx, f.pool, store.NewPipeline{Project: project, Name: name, RepositoryID: r.ID,
		DefaultBranch: "main", YAMLPath: "pipeline.yml", StatusName: name})
	if err != nil {
		f.t.Fatal(err)
	}
	f.pipelines[project+"/"+name] = p
	return p
}

// run creates a completed run of pl with result; nr sets the other fields.
func (f *artFixture) run(pl store.Pipeline, result string, nr store.NewRun) store.Run {
	f.t.Helper()
	nr.PipelineID, nr.BuildNumber, nr.Name = pl.ID, cmp.Or(nr.BuildNumber, "1"), "run"
	nr.Reason, nr.SourceBranch = cmp.Or(nr.Reason, "Manual"), cmp.Or(nr.SourceBranch, "refs/heads/main")
	var r store.Run
	err := store.InTx(ctx, f.pool, func(tx pgx.Tx) (err error) {
		if _, err = store.LockPipeline(ctx, tx, pl.ID); err != nil {
			return err
		}
		if r, err = store.CreateRun(ctx, tx, nr); err != nil || result == "" {
			return err
		}
		if _, err = tx.Exec(ctx, "UPDATE runs SET status = 'completed', result = $2, finished_at = now() WHERE id = $1", r.ID, result); err != nil {
			return err
		}
		r, err = store.RunByID(ctx, tx, r.ID)
		return err
	})
	if err != nil {
		f.t.Fatal(err)
	}
	return r
}

// job is a running dispatch of a run on an agent of its own, with its job token.
type job struct {
	f      *artFixture
	id     int64
	secret string
	token  string
}

func (f *artFixture) job(run store.Run) job {
	f.t.Helper()
	f.agents++
	agent, secret := f.agent(f.regToken, fmt.Sprint("build-", f.agents), "linux")
	id, err := store.CreateDispatch(ctx, f.pool, store.NewDispatch{PoolID: f.poolID, RunID: &run.ID, Message: map[string]any{"steps": make([]any, 3)}})
	if err != nil {
		f.t.Fatal(err)
	}
	token, h := auth.NewJobToken()
	if _, err := f.pool.Exec(ctx, `UPDATE dispatches SET status = 'running', agent_id = $2, claimed_at = now(), started_at = now(),
		job_token_hash = $3, timeout_at = now() + interval '1 hour' WHERE id = $1`, id, agent, h); err != nil {
		f.t.Fatal(err)
	}
	return job{f: f, id: id, secret: secret, token: token}
}

func (j job) post(route string, body any) resp {
	j.f.t.Helper()
	return j.f.do(req{method: "POST", path: agentAPI + "/artifacts/" + route, bearer: j.secret, body: body,
		headers: map[string]string{protocol.JobTokenHeader: j.token}})
}

// upload presigns, uploads body through the fake's URL and commits it; it returns the commit answer.
func (j job) upload(name string, body []byte) resp {
	j.f.t.Helper()
	got := j.post("presign", protocol.PresignRequest{DispatchID: j.id, Op: protocol.ArtifactPut, Artifact: name, Size: int64(len(body))})
	if got.Code != http.StatusOK {
		return got
	}
	var p protocol.PresignResponse
	decodeBody(j.f.t, got, &p)
	put, _ := http.NewRequest(http.MethodPut, p.URL, bytes.NewReader(body))
	r, err := http.DefaultClient.Do(put)
	if err != nil || r.StatusCode != http.StatusOK {
		j.f.t.Fatalf("PUT: %v %v", r, err)
	}
	r.Body.Close()
	return j.post("commit", protocol.CommitRequest{DispatchID: j.id, Artifact: name, SHA256: shaA, Size: int64(len(body))})
}

func (j job) resolve(r protocol.ResolveRequest) resp {
	j.f.t.Helper()
	r.DispatchID = j.id
	return j.post("resolve", r)
}

func (j job) get(run int64, name string) resp {
	j.f.t.Helper()
	return j.post("presign", protocol.PresignRequest{DispatchID: j.id, Op: protocol.ArtifactGet, Artifact: name, RunID: run})
}

func decodeBody(t *testing.T, r resp, v any) {
	t.Helper()
	if err := json.Unmarshal(r.Body.Bytes(), v); err != nil {
		t.Fatalf("%s: %v", r.Body.String(), err)
	}
}

// published gives run an artifact name through a dispatch of its own.
func (f *artFixture) published(run store.Run, name string) {
	f.t.Helper()
	f.job(run).upload(name, []byte("bytes of "+name)).want(http.StatusCreated)
}

// TestArtifactPublish covers AE1, R4, R8 and R48 on the server.
func TestArtifactPublish(t *testing.T) {
	f := newArtFixture(t)
	pl := f.pipeline("alpha", "app")
	run := f.run(pl, "", store.NewRun{})
	j := f.job(run)
	j.upload("drop", []byte("archive")).want(http.StatusCreated)
	key := objects.Key("alpha", "app", run.ID, "drop", j.id)
	if keys := f.objs.Keys(); len(keys) != 1 || keys[0] != key {
		t.Fatalf("keys %v, want %s", keys, key)
	}
	j.post("commit", protocol.CommitRequest{DispatchID: j.id, Artifact: "drop", SHA256: shaA, Size: 7}).want(http.StatusOK)

	// A second dispatch of the run: the presign answers 409 naming the first one, a commit 409.
	j2 := f.job(run)
	got := j2.post("presign", protocol.PresignRequest{DispatchID: j2.id, Op: protocol.ArtifactPut, Artifact: "DROP", Size: 7}).want(http.StatusConflict)
	var c protocol.PresignConflict
	decodeBody(t, got, &c)
	if c.CommittedBy != j.id || c.Error.Code != "conflict" {
		t.Errorf("conflict body %+v", c)
	}
	f.objs.Put(objects.Key("alpha", "app", run.ID, "drop", j2.id), []byte("archive"))
	j2.post("commit", protocol.CommitRequest{DispatchID: j2.id, Artifact: "drop", SHA256: shaA, Size: 7}).want(http.StatusConflict)

	// One byte short: size_mismatch, nothing stored. Missing object: expired.
	j2.post("presign", protocol.PresignRequest{DispatchID: j2.id, Op: protocol.ArtifactPut, Artifact: "short", Size: 5}).want(http.StatusOK)
	f.objs.Put(objects.Key("alpha", "app", run.ID, "short", j2.id), []byte("1234"))
	if got = j2.post("commit", protocol.CommitRequest{DispatchID: j2.id, Artifact: "short", SHA256: shaA, Size: 5}); got.code() != "size_mismatch" {
		t.Errorf("short object: %d %s", got.Code, got.Body.String())
	}
	if got = j2.post("commit", protocol.CommitRequest{DispatchID: j2.id, Artifact: "never", SHA256: shaA, Size: 5}); got.Code != http.StatusGone ||
		!strings.Contains(got.Body.String(), "expired before commit") {
		t.Errorf("missing object: %d %s", got.Code, got.Body.String())
	}
	if arts, _ := store.RunArtifacts(ctx, f.pool, run.ID); len(arts) != 1 {
		t.Errorf("artifacts %+v", arts)
	}

	// A body runId never moves an upload to another run.
	other := f.run(pl, "Succeeded", store.NewRun{})
	j2.post("presign", protocol.PresignRequest{DispatchID: j2.id, Op: protocol.ArtifactPut, Artifact: "moved", Size: 1, RunID: other.ID}).want(http.StatusOK)
	if p := f.objs.Presigned(); p[len(p)-1] != objects.Key("alpha", "app", run.ID, "moved", j2.id) {
		t.Errorf("presigned %s", p[len(p)-1])
	}

	for _, name := range []string{"..", "a/b", "NUL.txt", strings.Repeat("n", 256), "a\tb"} {
		j.post("presign", protocol.PresignRequest{DispatchID: j.id, Op: protocol.ArtifactPut, Artifact: name, Size: 1}).want(http.StatusBadRequest)
	}
	j.post("presign", protocol.PresignRequest{DispatchID: j.id, Op: protocol.ArtifactPut, Artifact: "huge", Size: protocol.MaxArtifactSize + 1}).want(http.StatusBadRequest)
	big := `{"user-x": "` + strings.Repeat("v", protocol.MaxArtifactProperties) + `"}`
	for _, props := range []string{big, `{"x": 1}`, `[1]`} {
		j.post("commit", protocol.CommitRequest{DispatchID: j.id, Artifact: "p", SHA256: shaA, Size: 1, Properties: []byte(props)}).want(http.StatusBadRequest)
	}
	j.post("commit", protocol.CommitRequest{DispatchID: j.id, Artifact: "p", SHA256: "ABC", Size: 1}).want(http.StatusBadRequest)
}

func TestArtifactRoutesToken(t *testing.T) {
	f := newArtFixture(t)
	run := f.run(f.pipeline("alpha", "app"), "", store.NewRun{})
	j := f.job(run)
	f.objs.Put(objects.Key("alpha", "app", run.ID, "drop", j.id), []byte("x"))
	before := len(f.objs.Requests())
	for _, token := range []string{"", "jt_wrong"} {
		bad := j
		bad.token = token
		for route, body := range map[string]any{
			"presign": protocol.PresignRequest{DispatchID: j.id, Op: protocol.ArtifactPut, Artifact: "drop", Size: 1},
			"commit":  protocol.CommitRequest{DispatchID: j.id, Artifact: "drop", SHA256: shaA, Size: 1},
			"resolve": protocol.ResolveRequest{DispatchID: j.id},
		} {
			if got := bad.post(route, body); got.Code != http.StatusUnauthorized || got.code() != protocol.CodeJobTokenInvalid {
				t.Errorf("%q on %s: %d %s", token, route, got.Code, got.Body.String())
			}
		}
	}
	if len(f.objs.Requests()) != before || len(f.objs.Presigned()) != 0 {
		t.Error("a refused request reached the store")
	}
	if arts, _ := store.RunArtifacts(ctx, f.pool, run.ID); len(arts) != 0 {
		t.Error("a refused commit stored an artifact")
	}
}

// TestArtifactResolve covers AE5, AE14, AE19, AE20 and R13, R15, R23, R42.
func TestArtifactResolve(t *testing.T) {
	f := newArtFixture(t)
	app, api, beta := f.pipeline("alpha", "app"), f.pipeline("alpha", "api"), f.pipeline("beta", "lib")

	build := f.run(api, "Succeeded", store.NewRun{BuildNumber: "20261020.1"})
	f.published(build, "drop")
	failed := f.run(api, "Failed", store.NewRun{})
	f.published(failed, "drop")
	fork := f.run(api, "Succeeded", store.NewRun{Reason: "PullRequest", PullRequest: forkPR})
	f.published(fork, "drop")
	redeployOfBuild := f.run(api, "Succeeded", store.NewRun{Reason: "Redeploy", RedeployOfRunID: build.ID})
	betaRun := f.run(beta, "Succeeded", store.NewRun{})
	f.published(betaRun, "lib")

	run := f.run(app, "", store.NewRun{Resources: map[string]any{
		"api": map[string]any{"pipeline": api.ID, "run": build.ID}, "lib": map[string]any{"pipeline": beta.ID, "run": betaRun.ID}}})
	f.published(run, "own")
	j := f.job(run)

	var r protocol.ResolveResponse
	decodeBody(t, j.resolve(protocol.ResolveRequest{BuildType: "current"}).want(http.StatusOK), &r)
	if r.RunID != run.ID || len(r.Artifacts) != 1 || r.Artifacts[0].Name != "own" {
		t.Errorf("current = %+v", r)
	}
	decodeBody(t, j.resolve(protocol.ResolveRequest{BuildType: "api", Artifact: "DROP"}).want(http.StatusOK), &r)
	if r.RunID != build.ID || r.BuildNumber != "20261020.1" {
		t.Errorf("alias = %+v", r)
	}
	j.resolve(protocol.ResolveRequest{BuildType: "api", Artifact: "missing"}).want(http.StatusNotFound)

	// Covers AE5: another project's run, by alias or by presign GET.
	for _, got := range []resp{j.resolve(protocol.ResolveRequest{BuildType: "lib"}), j.get(betaRun.ID, "lib"),
		j.resolve(protocol.ResolveRequest{BuildType: "specific", Project: "beta", Definition: "lib"})} {
		if got.Code != http.StatusForbidden || !strings.Contains(got.Body.String(), "another project") {
			t.Errorf("cross-project: %d %s", got.Code, got.Body.String())
		}
	}

	// Covers AE14: latest skips the fork run, the redeploy run and the failed run, unless failed builds count.
	decodeBody(t, j.resolve(protocol.ResolveRequest{BuildType: "specific", Definition: "api"}).want(http.StatusOK), &r)
	if r.RunID != build.ID {
		t.Errorf("latest = %d, want %d", r.RunID, build.ID)
	}
	decodeBody(t, j.resolve(protocol.ResolveRequest{BuildType: "specific", Definition: "API", AllowFailedBuilds: true}).want(http.StatusOK), &r)
	if r.RunID != failed.ID {
		t.Errorf("latest with failed = %d, want %d", r.RunID, failed.ID)
	}
	decodeBody(t, j.resolve(protocol.ResolveRequest{BuildType: "specific", Definition: fmt.Sprint(api.ID), BuildVersionToDownload: "latestFromBranch",
		BranchName: "main"}).want(http.StatusOK), &r)
	if r.RunID != build.ID {
		t.Errorf("latestFromBranch = %d", r.RunID)
	}
	j.resolve(protocol.ResolveRequest{BuildType: "specific", Definition: "api", BuildVersionToDownload: "latestFromBranch", BranchName: "dev"}).
		want(http.StatusNotFound)
	if got := j.resolve(protocol.ResolveRequest{BuildType: "specific", Definition: "api", Tags: "release"}); !strings.Contains(got.Body.String(), "run tags are not supported") {
		t.Errorf("tags: %d %s", got.Code, got.Body.String())
	}
	decodeBody(t, j.resolve(protocol.ResolveRequest{BuildType: "specific", Definition: "api", SpecificBuildWithTriggering: true,
		AllowFailedBuilds: true}).want(http.StatusOK), &r)
	if r.RunID != build.ID {
		t.Errorf("specificBuildWithTriggering = %d, want the pinned %d", r.RunID, build.ID)
	}
	decodeBody(t, j.resolve(protocol.ResolveRequest{BuildType: "specific", Definition: "api", BuildVersionToDownload: "specific",
		PipelineID: fmt.Sprint(failed.ID)}).want(http.StatusOK), &r)
	if r.RunID != failed.ID {
		t.Errorf("specific = %d", r.RunID)
	}

	// Covers AE19: fork runs are sealed both ways.
	j.resolve(protocol.ResolveRequest{BuildType: "specific", Definition: "api", BuildVersionToDownload: "specific", PipelineID: fmt.Sprint(fork.ID)}).
		want(http.StatusForbidden)
	j.get(fork.ID, "drop").want(http.StatusForbidden)
	forkJob := f.job(fork)
	before := len(f.objs.Presigned())
	forkJob.resolve(protocol.ResolveRequest{BuildType: "specific", Definition: "api", BuildVersionToDownload: "specific", PipelineID: fmt.Sprint(build.ID)}).
		want(http.StatusForbidden)
	forkJob.get(build.ID, "drop").want(http.StatusForbidden)
	if len(f.objs.Presigned()) != before {
		t.Error("a refused fork request got a URL")
	}
	decodeBody(t, forkJob.resolve(protocol.ResolveRequest{}).want(http.StatusOK), &r)
	if r.RunID != fork.ID {
		t.Errorf("fork current = %d", r.RunID)
	}

	// Covers R23 and AE20: a redeploy run's current is its source; rules are refused, ids are not.
	rj := f.job(redeployOfBuild)
	decodeBody(t, rj.resolve(protocol.ResolveRequest{BuildType: "current"}).want(http.StatusOK), &r)
	if r.RunID != build.ID || len(r.Artifacts) != 1 {
		t.Errorf("redeploy current = %+v", r)
	}
	if got := rj.resolve(protocol.ResolveRequest{BuildType: "specific", Definition: "api"}); got.Code != http.StatusForbidden ||
		!strings.Contains(got.Body.String(), "pinned bytes") {
		t.Errorf("redeploy latest: %d %s", got.Code, got.Body.String())
	}
	rj.resolve(protocol.ResolveRequest{BuildType: "specific", Definition: "api", BuildVersionToDownload: "specific", PipelineID: fmt.Sprint(failed.ID)}).
		want(http.StatusOK)
	var p protocol.PresignResponse
	decodeBody(t, rj.get(0, "drop").want(http.StatusOK), &p)
	if p.SHA256 != shaA || !strings.Contains(p.URL, fmt.Sprintf("%%2F%d%%2Fdrop%%2F", build.ID)) {
		t.Errorf("redeploy GET = %+v", p)
	}
	rj.get(failed.ID, "drop").want(http.StatusOK)
	rj.get(fork.ID, "drop").want(http.StatusForbidden)
}

func TestArtifactPruned(t *testing.T) {
	f := newArtFixture(t)
	pl := f.pipeline("alpha", "app")
	src := f.run(pl, "Succeeded", store.NewRun{})
	f.published(src, "drop")
	if err := store.InTx(ctx, f.pool, func(tx pgx.Tx) error {
		_, err := store.PruneRun(ctx, tx, src.ID)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	j := f.job(f.run(pl, "", store.NewRun{}))
	if got := j.get(src.ID, "drop"); got.Code != http.StatusNotFound || !strings.Contains(got.Body.String(), "pruned") {
		t.Errorf("GET of a pruned artifact: %d %s", got.Code, got.Body.String())
	}
	j.resolve(protocol.ResolveRequest{BuildType: "specific", Definition: "app", BuildVersionToDownload: "specific", PipelineID: fmt.Sprint(src.ID),
		Artifact: "drop"}).want(http.StatusNotFound)
	var r protocol.ResolveResponse
	decodeBody(t, j.resolve(protocol.ResolveRequest{BuildType: "specific", Definition: "app", BuildVersionToDownload: "specific",
		PipelineID: fmt.Sprint(src.ID)}).want(http.StatusOK), &r)
	if len(r.Artifacts) != 0 {
		t.Errorf("pruned artifacts listed: %+v", r.Artifacts)
	}
}

// TestArtifactResolveProjectByID: the project input names a project by name or by id.
func TestArtifactResolveProjectByID(t *testing.T) {
	f := newArtFixture(t)
	app, api := f.pipeline("alpha", "app"), f.pipeline("alpha", "api")
	f.pipeline("beta", "lib")
	build := f.run(api, "Succeeded", store.NewRun{})
	f.published(build, "drop")
	j := f.job(f.run(app, "", store.NewRun{}))
	ps, err := store.ListProjects(ctx, f.pool, []string{"alpha", "beta"}, 0, 2)
	if err != nil || len(ps) != 2 {
		t.Fatalf("projects %v %v", ps, err)
	}
	ids := map[string]string{}
	for _, p := range ps {
		ids[p.Name] = strconv.FormatInt(p.ID, 10)
	}
	var r protocol.ResolveResponse
	decodeBody(t, j.resolve(protocol.ResolveRequest{BuildType: "specific", Project: ids["alpha"], Definition: "api"}).want(http.StatusOK), &r)
	if r.RunID != build.ID {
		t.Errorf("by id = %d, want %d", r.RunID, build.ID)
	}
	decodeBody(t, j.resolve(protocol.ResolveRequest{BuildType: "specific", Project: "ALPHA", Definition: "api"}).want(http.StatusOK), &r)
	if r.RunID != build.ID {
		t.Errorf("project in capitals = %d, want %d", r.RunID, build.ID)
	}
	if got := j.resolve(protocol.ResolveRequest{BuildType: "specific", Project: ids["beta"], Definition: "lib"}); got.Code != http.StatusForbidden {
		t.Errorf("another project by id: %d %s", got.Code, got.Body.String())
	}
}
