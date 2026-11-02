// SPDX-License-Identifier: Apache-2.0

//go:build integration

package cli

import (
	"bytes"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/batikair/pipelines/internal/protocol"
	"github.com/batikair/pipelines/internal/server/auth"
	"github.com/batikair/pipelines/internal/server/gitprovider/gittest"
	"github.com/batikair/pipelines/internal/server/store"
	"github.com/batikair/pipelines/internal/server/store/storetest"
)

// statusHost is the git host's API in the scheduler acceptance test (KTD22): it records every
// request of the server's host client and answers it with the scripted status code.
type statusHost struct {
	mu    sync.Mutex
	code  int
	posts []statusPost
}

// statusPost is one request statusHost received, and the code it answered.
type statusPost struct {
	method, url, auth string
	body              map[string]string
	code              int
}

func (h *statusHost) RoundTrip(r *http.Request) (*http.Response, error) {
	var body map[string]string
	if r.Body != nil {
		json.NewDecoder(r.Body).Decode(&body)
		r.Body.Close()
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	h.posts = append(h.posts, statusPost{r.Method, r.URL.String(), r.Header.Get("Authorization"), body, h.code})
	rec := httptest.NewRecorder()
	rec.WriteHeader(h.code)
	if h.code == http.StatusUnauthorized {
		rec.WriteString(`{"message":"Bad credentials"}`)
	}
	return rec.Result(), nil
}

// answer makes the host answer the next requests with code.
func (h *statusHost) answer(code int) {
	h.mu.Lock()
	h.code = code
	h.mu.Unlock()
}

// sent returns the requests received so far for url, or all of them for "".
func (h *statusHost) sent(url string) []statusPost {
	h.mu.Lock()
	defer h.mu.Unlock()
	var out []statusPost
	for _, p := range h.posts {
		if url == "" || p.url == url {
			out = append(out, p)
		}
	}
	return out
}

// gitStatus is one entry of a run's gitStatus in GET /api/runs/{id}.
type gitStatus struct {
	Target, SHA, Name, State, Description, Delivery string
	LastError                                       *string
}

// gitStatus returns the one gitStatus entry of run, or none while the run has none.
func (e *gitE2E) gitStatus(run int64) gitStatus {
	e.t.Helper()
	var r struct{ GitStatus []gitStatus }
	if code := e.call("GET", fmt.Sprintf("/api/runs/%d", run), nil, &r); code != http.StatusOK {
		e.t.Fatalf("GET run %d: %d", run, code)
	}
	switch len(r.GitStatus) {
	case 0:
		return gitStatus{}
	case 1:
		return r.GitStatus[0]
	}
	e.t.Fatalf("run %d has gitStatus %+v, want one entry", run, r.GitStatus)
	return gitStatus{}
}

// pullRequest posts a signed github pull_request delivery with action for pull request 7 of
// team/app, from feature onto main, at head; before is the head a synchronize replaces.
func (e *gitE2E) pullRequest(conn int64, secret, action, before, head string) {
	e.t.Helper()
	repo := map[string]string{"full_name": "team/app"}
	body, _ := json.Marshal(map[string]any{"action": action, "before": before, "repository": repo,
		"pull_request": map[string]any{"number": 7, "state": "open", "draft": false,
			"head": map[string]any{"ref": "feature", "sha": head, "repo": repo},
			"base": map[string]any{"ref": "main", "repo": repo}}})
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write(body)
	r, _ := http.NewRequest("POST", fmt.Sprintf("%s/api/hooks/%d", e.s.base, conn), bytes.NewReader(body))
	r.Header.Set("Content-Type", "application/json")
	r.Header.Set("X-GitHub-Event", "pull_request")
	r.Header.Set("X-GitHub-Delivery", action+"-"+head)
	r.Header.Set("X-Hub-Signature-256", "sha256="+hex.EncodeToString(mac.Sum(nil)))
	resp, err := http.DefaultClient.Do(r)
	if err != nil {
		e.t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusAccepted {
		e.t.Fatalf("pull_request %s delivery: %d", action, resp.StatusCode)
	}
}

// runJob is a fake agent: it registers name in pool linux through the agent API, claims the next
// job and completes it with result.
func (e *gitE2E) runJob(name, result string) {
	e.t.Helper()
	token, hash := auth.NewRegToken()
	if _, err := store.CreateRegToken(ctx, e.db, store.RegToken{Name: name, AllowedPools: []string{"linux"},
		AllowedEnvironments: []string{}, ExpiresAt: time.Now().Add(time.Hour)}, hash); err != nil {
		e.t.Fatal(err)
	}
	api := e.s.base + protocol.BasePath
	var reg protocol.RegisterResponse
	if code := post(e.t, api+"/register", "", protocol.RegisterRequest{Token: token, Name: name, Pool: "linux"}, &reg); code != http.StatusOK {
		e.t.Fatalf("register: %d", code)
	}
	if code := post(e.t, api+"/heartbeat", reg.Secret, protocol.HeartbeatRequest{Status: protocol.StatusIdle}, nil); code != http.StatusOK {
		e.t.Fatalf("heartbeat: %d", code)
	}
	r, _ := http.NewRequest("GET", api+"/jobs/next?wait=10", nil)
	r.Header.Set("Authorization", "Bearer "+reg.Secret)
	resp, err := http.DefaultClient.Do(r)
	if err != nil {
		e.t.Fatal(err)
	}
	var job struct {
		DispatchID int64
		JobToken   string
	}
	json.NewDecoder(resp.Body).Decode(&job)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK || job.JobToken == "" {
		e.t.Fatalf("jobs/next: %d %+v", resp.StatusCode, job)
	}
	b, _ := json.Marshal(protocol.CompleteRequest{Result: result})
	r, _ = http.NewRequest("POST", fmt.Sprintf("%s/dispatches/%d/complete", api, job.DispatchID), bytes.NewReader(b))
	r.Header.Set("Content-Type", "application/json")
	r.Header.Set("Authorization", "Bearer "+reg.Secret)
	r.Header.Set(protocol.JobTokenHeader, job.JobToken)
	if resp, err = http.DefaultClient.Do(r); err != nil {
		e.t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusNoContent {
		e.t.Fatalf("complete: %d", resp.StatusCode)
	}
}

// TestSchedulerAcceptance is the M7 roadmap acceptance against a fake git host, through serve. A
// pull request run on a github connection posts pending and then success on its head under
// agenthall/<statusName>; its first posts get 503 and are retried after the backoff (AE11, AE12). The
// next head's posts get 401: the row stops, and the run's gitStatus and the connection's
// statusState show it (AE12).
func TestSchedulerAcceptance(t *testing.T) {
	const token, secret = "host-token", "hook-secret"
	host := gittest.New(t, "Basic "+base64.StdEncoding.EncodeToString([]byte("x-access-token:"+token)))
	url := storetest.Database(t, true)
	db := connect(t, url)
	if _, err := bootstrap(ctx, db, "admin", false); err != nil {
		t.Fatal(err)
	}
	db.Exec(ctx, "UPDATE users SET must_change_password = false")
	admin, _ := store.UserByName(ctx, db, "admin")
	apiToken, hash := auth.NewToken()
	if _, err := store.CreateToken(ctx, db, admin.ID, "e2e", hash, 1); err != nil {
		t.Fatal(err)
	}
	fake := &statusHost{code: http.StatusServiceUnavailable}
	// Restored after serve stops, since cleanups run last first.
	t.Cleanup(func() { gitCA, hostClient = "", http.DefaultClient })
	gitCA, hostClient = host.CAFile, &http.Client{Transport: fake}
	s := startServe(t, map[string]string{"CI_DATABASE_URL": url, "CI_LISTEN": "127.0.0.1:0", "CI_GIT_CACHE_DIR": t.TempDir(),
		"CI_PUBLIC_URL": publicURL, "CI_MASTER_KEY": masterKey, "CI_S3_BUCKET": "ci-artifacts"})
	e := &gitE2E{t: t, s: s, db: db, host: host, token: apiToken}
	for path, body := range map[string]any{"/api/pools": map[string]string{"name": "linux"}, "/api/projects": map[string]string{"name": "shop"}} {
		if code := e.call("POST", path, body, nil); code != http.StatusCreated {
			t.Fatalf("POST %s: %d", path, code)
		}
	}
	repo := host.Repo(t, "team/app")
	base := repo.Commit("main", "init", map[string]string{"pipeline.yml": "pr: [ main ]\npool: linux\nsteps:\n  - script: make\n"})
	var c, p struct{ ID int64 }
	if code := e.call("POST", "/api/connections", map[string]any{"project": "shop", "name": "hub", "kind": "github", "url": host.URL,
		"auth": map[string]string{"token": token}, "webhookSecret": secret, "reportStatus": true}, &c); code != http.StatusCreated {
		t.Fatalf("POST /api/connections: %d", code)
	}
	if code := e.call("POST", "/api/projects/shop/pipelines", map[string]any{"name": "app", "connection": "hub", "repo": "team/app",
		"defaultBranch": "main", "yamlPath": "pipeline.yml"}, &p); code != http.StatusCreated {
		t.Fatalf("POST /api/projects/shop/pipelines: %d", code)
	}
	repo.SetRef("refs/heads/feature", base)
	head := repo.Commit("feature", "change", map[string]string{"app.txt": "1"})
	e.pullRequest(c.ID, secret, "opened", "", head)
	waitFor(t, 30*time.Second, "the pull request run", func() bool { return len(e.runs(p.ID)) == 1 })
	run := e.runs(p.ID)[0]

	// The host answers 503 until the run is running and that state's post failed; the row is due
	// again after the 10 s backoff, which the test skips by moving due_at (KTD22).
	waitFor(t, 30*time.Second, "a 503 on the running state", func() bool {
		g := e.gitStatus(run)
		return g.State == "running" && g.Delivery == "pending" && g.LastError != nil && strings.Contains(*g.LastError, "503")
	})
	var dueIn float64
	if err := db.QueryRow(ctx, "SELECT extract(epoch FROM due_at - now())::float8 FROM git_status_outbox WHERE sha = $1", head).
		Scan(&dueIn); err != nil || dueIn < 5 || dueIn > 10.5 {
		t.Fatalf("after a 503 the row is due in %.1f s, want the 10 s backoff: %v", dueIn, err)
	}
	fake.answer(http.StatusCreated)
	db.Exec(ctx, "UPDATE git_status_outbox SET due_at = now() WHERE sha = $1", head)
	waitFor(t, 15*time.Second, "the retried post", func() bool {
		g := e.gitStatus(run)
		return g.State == "running" && g.Delivery == "delivered"
	})

	// A fake agent runs the job; the run succeeds and its status follows.
	e.runJob("agent-01", protocol.Succeeded)
	waitFor(t, 15*time.Second, "the success status", func() bool {
		g := e.gitStatus(run)
		return g.State == "succeeded" && g.Delivery == "delivered"
	})
	var done struct {
		Status string
		Result *string
	}
	if e.call("GET", fmt.Sprintf("/api/runs/%d", run), nil, &done); done.Status != "completed" || done.Result == nil ||
		*done.Result != protocol.Succeeded {
		t.Fatalf("run %+v, want completed Succeeded", done)
	}
	if g := e.gitStatus(run); g.Target != "commit" || g.SHA != head || g.Name != "agenthall/app" {
		t.Fatalf("gitStatus %+v", g)
	}

	statusURL := host.URL + "/api/v3/repos/team/app/statuses/" + head
	posts := fake.sent(statusURL)
	var states []string
	retried := false
	for i, post := range posts {
		if post.method != "POST" || post.auth != "Bearer "+token || post.body["context"] != "agenthall/app" ||
			post.body["target_url"] != fmt.Sprintf("%s/runs/%d", publicURL, run) {
			t.Fatalf("post %d: %+v", i, post)
		}
		if len(states) == 0 || states[len(states)-1] != post.body["state"] {
			states = append(states, post.body["state"])
		}
		retried = retried || i > 0 && posts[i-1].code == http.StatusServiceUnavailable && post.code == http.StatusCreated &&
			fmt.Sprint(posts[i-1].body) == fmt.Sprint(post.body)
	}
	last := posts[len(posts)-1]
	if !slices.Equal(states, []string{"pending", "success"}) || posts[0].code != http.StatusServiceUnavailable || !retried ||
		last.body["state"] != "success" || last.code != http.StatusCreated {
		t.Fatalf("posts on the head %+v, want pending (503, then retried) and then success", posts)
	}
	if n := len(fake.sent("")); n != len(posts) {
		t.Fatalf("%d host requests, %d of them status posts on the head", n, len(posts))
	}

	// The host refuses the next head's status with 401: the row stops.
	fake.answer(http.StatusUnauthorized)
	next := repo.Commit("feature", "change", map[string]string{"app.txt": "2"})
	e.pullRequest(c.ID, secret, "synchronize", head, next)
	waitFor(t, 30*time.Second, "the second pull request run", func() bool { return len(e.runs(p.ID)) == 2 })
	second := e.runs(p.ID)[1]
	waitFor(t, 15*time.Second, "the 401 to stop the row", func() bool {
		g := e.gitStatus(second)
		return g.State == "running" && g.Delivery == "failed"
	})
	if g := e.gitStatus(second); g.SHA != next || g.Name != "agenthall/app" || g.LastError == nil || !strings.Contains(*g.LastError, "401") {
		t.Fatalf("gitStatus %+v, want the 401 error", g)
	}
	if posts := fake.sent(host.URL + "/api/v3/repos/team/app/statuses/" + next); len(posts) == 0 ||
		posts[len(posts)-1].code != http.StatusUnauthorized {
		t.Fatalf("posts on the next head %+v", posts)
	}
	var list struct {
		Items []struct {
			ID          int64
			StatusState *struct {
				Stopped   int
				LastError *string
			}
		}
	}
	e.call("GET", "/api/connections", nil, &list)
	found := false
	for _, conn := range list.Items {
		if conn.ID != c.ID {
			continue
		}
		found = true
		if st := conn.StatusState; st == nil || st.Stopped != 1 || st.LastError == nil || !strings.Contains(*st.LastError, "401") {
			t.Fatalf("connection statusState %+v, want one stopped row with the 401", st)
		}
	}
	if !found {
		t.Fatalf("GET /api/connections has no connection %d", c.ID)
	}
}
