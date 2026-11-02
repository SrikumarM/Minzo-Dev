// SPDX-License-Identifier: Apache-2.0

//go:build integration

package cli

import (
	"bufio"
	"bytes"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/batikair/pipelines/internal/server/auth"
	"github.com/batikair/pipelines/internal/server/gitprovider/gittest"
	"github.com/batikair/pipelines/internal/server/store"
	"github.com/batikair/pipelines/internal/server/store/storetest"
	"github.com/jackc/pgx/v5/pgxpool"
)

// TestMain doubles as the post-receive hook of the acceptance test's repositories: git runs this
// test binary with CI_E2E_HOOK set (see installHook).
func TestMain(m *testing.M) {
	if os.Getenv("CI_E2E_HOOK") != "" {
		os.Exit(postReceive())
	}
	os.Exit(m.Run())
}

// postReceive posts one signed generic-git delivery to CI_E2E_HOOK for each "<old> <new> <ref>"
// line git writes to the hook, and appends "<ref> <status>" to CI_E2E_LOG.
func postReceive() int {
	log, err := os.OpenFile(os.Getenv("CI_E2E_LOG"), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	defer log.Close()
	for sc := bufio.NewScanner(os.Stdin); sc.Scan(); {
		f := strings.Fields(sc.Text())
		body, _ := json.Marshal(map[string]string{"repository": os.Getenv("CI_E2E_REPO"), "ref": f[2], "before": f[0], "after": f[1]})
		mac := hmac.New(sha256.New, []byte(os.Getenv("CI_E2E_SECRET")))
		mac.Write(body)
		r, _ := http.NewRequest("POST", os.Getenv("CI_E2E_HOOK"), bytes.NewReader(body))
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("X-Signature-256", "sha256="+hex.EncodeToString(mac.Sum(nil)))
		resp, err := http.DefaultClient.Do(r)
		if err != nil {
			fmt.Fprintln(log, f[2], err)
			return 1
		}
		resp.Body.Close()
		fmt.Fprintln(log, f[2], resp.StatusCode)
	}
	return 0
}

const e2ePipeline = "pool: linux\nsteps:\n  - script: make\n"

// gitE2E is a running serve whose git connections reach a gittest host.
type gitE2E struct {
	t     *testing.T
	s     *server
	db    *pgxpool.Pool
	host  *gittest.Server
	token string // API token of a global admin
}

// call sends a JSON request with the admin's token and decodes the answer into out.
func (e *gitE2E) call(method, path string, body, out any) int {
	e.t.Helper()
	b, _ := json.Marshal(body)
	r, _ := http.NewRequest(method, e.s.base+path, bytes.NewReader(b))
	r.Header.Set("Content-Type", "application/json")
	r.Header.Set("Authorization", "Bearer "+e.token)
	resp, err := http.DefaultClient.Do(r)
	if err != nil {
		e.t.Fatal(err)
	}
	defer resp.Body.Close()
	if out != nil {
		json.NewDecoder(resp.Body).Decode(out)
	}
	return resp.StatusCode
}

// setup creates repository name on the host with the pipeline file on main, and a connection
// with fields and a pipeline on it through the API. It returns the repository, the connection and
// the pipeline ids.
func (e *gitE2E) setup(name string, fields map[string]any) (repo *gittest.Repo, conn, pipeline int64) {
	e.t.Helper()
	repo = e.host.Repo(e.t, "team/"+name)
	repo.Commit("main", "init", map[string]string{"pipeline.yml": e2ePipeline})
	body := map[string]any{"project": "shop", "name": name, "kind": "generic-git", "url": e.host.URL}
	for k, v := range fields {
		body[k] = v
	}
	var c, p struct{ ID int64 }
	if code := e.call("POST", "/api/connections", body, &c); code != http.StatusCreated {
		e.t.Fatalf("POST /api/connections: %d", code)
	}
	if code := e.call("POST", "/api/projects/shop/pipelines", map[string]any{"name": name, "connection": name,
		"repo": "team/" + name, "defaultBranch": "main", "yamlPath": "pipeline.yml"}, &p); code != http.StatusCreated {
		e.t.Fatalf("POST /api/projects/shop/pipelines: %d", code)
	}
	return repo, c.ID, p.ID
}

// installHook makes the repository post a delivery signed with secret to the connection's webhook
// on each push, and returns the file the hook logs each answer to.
func (e *gitE2E) installHook(repo *gittest.Repo, name string, conn int64, secret string) string {
	e.t.Helper()
	bin, err := os.Executable()
	if err != nil {
		e.t.Fatal(err)
	}
	log := filepath.Join(e.t.TempDir(), "hook.log")
	script := fmt.Sprintf("#!/bin/sh\nexec env CI_E2E_HOOK='%s/api/hooks/%d' CI_E2E_SECRET='%s' CI_E2E_REPO='team/%s' CI_E2E_LOG='%s' '%s'\n",
		e.s.base, conn, secret, name, log, bin)
	if err := os.WriteFile(filepath.Join(repo.Path, "hooks", "post-receive"), []byte(script), 0o755); err != nil {
		e.t.Fatal(err)
	}
	return log
}

// runs returns the ids of the runs of pipeline.
func (e *gitE2E) runs(pipeline int64) []int64 {
	e.t.Helper()
	var ids []int64
	rows, err := e.db.Query(ctx, "SELECT id FROM runs WHERE pipeline_id = $1 ORDER BY id", pipeline)
	if err != nil {
		e.t.Fatal(err)
	}
	defer rows.Close()
	for rows.Next() {
		var id int64
		rows.Scan(&id)
		ids = append(ids, id)
	}
	return ids
}

// waitRun waits up to limit for the first run of pipeline and checks through the API that it is a
// queued IndividualCI run of main whose source and pinned self SHA are sha. The scheduler may have
// started it; with no agent it cannot finish.
func (e *gitE2E) waitRun(pipeline int64, limit time.Duration, sha string) {
	e.t.Helper()
	waitFor(e.t, limit, "a run", func() bool { return len(e.runs(pipeline)) > 0 })
	var run struct {
		Status, Reason, SourceBranch, SourceSHA string
		Resources                               map[string]struct{ SHA string }
	}
	if code := e.call("GET", fmt.Sprintf("/api/runs/%d", e.runs(pipeline)[0]), nil, &run); code != http.StatusOK {
		e.t.Fatalf("GET run: %d", code)
	}
	if run.Status != "queued" && run.Status != "running" || run.Reason != "IndividualCI" || run.SourceBranch != "refs/heads/main" || run.SourceSHA != sha ||
		run.Resources["self"].SHA != sha {
		e.t.Fatalf("run %+v, want a queued or running IndividualCI run of main at %s", run, sha)
	}
}

// pollState returns the last poll's result and time of the repository of pipeline.
func (e *gitE2E) pollState(pipeline int64) (result string, at time.Time) {
	e.t.Helper()
	e.db.QueryRow(ctx, `SELECT coalesce(s.last_result, ''), coalesce(s.last_poll_at, 'epoch') FROM repo_poll_state s
		JOIN pipelines p ON p.repository_id = s.repository_id WHERE p.id = $1`, pipeline).Scan(&result, &at)
	return result, at
}

func hookLog(t *testing.T, path string) string {
	t.Helper()
	b, _ := os.ReadFile(path)
	return string(b)
}

// TestGitAcceptance is the M6 roadmap acceptance (AE1-AE3): a push to a bare repository creates a
// run with pinned SHAs by webhook, by poll with no inbound path, and once when both see it. It
// takes about 40 seconds, most of it one 30-second poll interval.
func TestGitAcceptance(t *testing.T) {
	if testing.Short() {
		t.Skip("takes about 40 seconds")
	}
	host := gittest.New(t, "")
	url := storetest.Database(t, true)
	db := connect(t, url)
	if _, err := bootstrap(ctx, db, "admin", false); err != nil {
		t.Fatal(err)
	}
	db.Exec(ctx, "UPDATE users SET must_change_password = false")
	admin, _ := store.UserByName(ctx, db, "admin")
	token, hash := auth.NewToken()
	if _, err := store.CreateToken(ctx, db, admin.ID, "e2e", hash, 1); err != nil {
		t.Fatal(err)
	}
	// Restored after serve stops, since cleanups run last first.
	t.Cleanup(func() { gitCA, hostClient = "", http.DefaultClient })
	gitCA, hostClient = host.CAFile, host.Client()
	s := startServe(t, map[string]string{"CI_DATABASE_URL": url, "CI_LISTEN": "127.0.0.1:0", "CI_GIT_CACHE_DIR": t.TempDir(),
		"CI_PUBLIC_URL": publicURL, "CI_MASTER_KEY": masterKey, "CI_S3_BUCKET": "ci-artifacts"})
	e := &gitE2E{t: t, s: s, db: db, host: host, token: token}
	for path, body := range map[string]any{"/api/pools": map[string]string{"name": "linux"}, "/api/projects": map[string]string{"name": "shop"}} {
		if code := e.call("POST", path, body, nil); code != http.StatusCreated {
			t.Fatalf("POST %s: %d", path, code)
		}
	}
	var pipelines []int64

	// AE1: a webhook connection; the push is posted by the repository's post-receive hook.
	repo, conn, p := e.setup("hooked", map[string]any{"webhookSecret": "hook-secret"})
	pipelines = append(pipelines, p)
	log := e.installHook(repo, "hooked", conn, "hook-secret")
	sha := repo.Commit("main", "change", map[string]string{"app.txt": "1"})
	if got := hookLog(t, log); got != "refs/heads/main 202\n" {
		t.Fatalf("hook log %q", got)
	}
	e.waitRun(p, 30*time.Second, sha)

	// AE2: a poll connection at 30 s with no inbound path. The first poll records the state and
	// starts no run; a push after it starts one within one interval, its jitter and the work.
	repo, _, p = e.setup("polled", map[string]any{"triggerMode": "poll", "pollIntervalSeconds": 30})
	pipelines = append(pipelines, p)
	waitFor(t, 15*time.Second, "the first poll", func() bool { r, _ := e.pollState(p); return r == "baseline" })
	pushed := time.Now()
	sha = repo.Commit("main", "change", map[string]string{"app.txt": "2"})
	e.waitRun(p, 40*time.Second, sha)
	if d := time.Since(pushed); d > 35*time.Second {
		t.Fatalf("the run came %v after the push, want at most 35 s", d)
	}

	// AE3: a both connection. The webhook records the push and a poll after it sees the same
	// commit, which it records as no change.
	repo, conn, p = e.setup("both", map[string]any{"triggerMode": "both", "pollIntervalSeconds": 30, "webhookSecret": "both-secret"})
	pipelines = append(pipelines, p)
	waitFor(t, 15*time.Second, "the first poll", func() bool { r, _ := e.pollState(p); return r == "baseline" })
	log = e.installHook(repo, "both", conn, "both-secret")
	sha = repo.Commit("main", "change", map[string]string{"app.txt": "3"})
	if got := hookLog(t, log); got != "refs/heads/main 202\n" {
		t.Fatalf("hook log %q", got)
	}
	e.waitRun(p, 30*time.Second, sha)
	_, before := e.pollState(p)
	db.Exec(ctx, "UPDATE repo_poll_state SET next_poll_at = now() WHERE repository_id = (SELECT repository_id FROM pipelines WHERE id = $1)", p)
	waitFor(t, 15*time.Second, "the next poll", func() bool { _, at := e.pollState(p); return at.After(before) })
	if r, _ := e.pollState(p); r != "unchanged" {
		t.Fatalf("the poll after the webhook: %q, want unchanged", r)
	}

	// The queue is idle by now: each push made exactly one run, and the first polls made none.
	time.Sleep(2 * time.Second)
	for _, p := range pipelines {
		if ids := e.runs(p); len(ids) != 1 {
			t.Errorf("pipeline %d has runs %v, want one", p, ids)
		}
	}
}
