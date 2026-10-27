// SPDX-License-Identifier: Apache-2.0

package gitproxy

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/base64"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/batikair/pipelines/internal/server/auth"
	"github.com/batikair/pipelines/internal/server/gitprovider"
	"github.com/batikair/pipelines/internal/server/gitprovider/gittest"
	"github.com/batikair/pipelines/internal/server/secrets"
	"github.com/batikair/pipelines/internal/server/store"
	"github.com/batikair/pipelines/internal/server/store/storetest"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

var ctx = context.Background()

const hostToken = "tok-5d1e93a0"

// fixture is a github-kind host serving team/app, a run that pinned self at a, a running dispatch
// of that run, and the proxy mounted on a test server that records every request body.
type fixture struct {
	db                    *pgxpool.Pool
	repo                  *gittest.Repo
	ms                    *gitprovider.Mirrors
	url                   string
	repoID, pipeline, run int64
	pool                  int64
	id                    int64  // the dispatch
	token                 string // its job token
	a, b, tag             string // a is pinned; b is on another branch; tag is an annotated tag of a

	mu     sync.Mutex
	bodies []string
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	host := gittest.New(t, "Basic "+base64.StdEncoding.EncodeToString([]byte("x-access-token:"+hostToken)))
	f := &fixture{db: storetest.New(t), repo: host.Repo(t, "team/app")}
	f.a = f.repo.Commit("main", "first", map[string]string{"README.md": "pinned\n"})
	f.b = f.repo.Commit("other", "second", map[string]string{"README.md": "other\n"})
	f.tag = f.repo.Tag("v1", f.a)

	sealer, err := secrets.New(bytes.Repeat([]byte{7}, 32))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.CreateProject(ctx, f.db, "platform"); err != nil {
		t.Fatal(err)
	}
	conn, err := store.CreateConnection(ctx, f.db, store.Connection{Project: "platform", Name: "repos", Kind: gitprovider.GitHub,
		URL: host.URL, Auth: gitprovider.SealAuth(sealer, gitprovider.Auth{Token: hostToken}), TriggerMode: "webhook",
		PollIntervalSeconds: 60})
	if err != nil {
		t.Fatal(err)
	}
	repo, err := store.UpsertRepository(ctx, f.db, conn.ID, "team/app")
	if err != nil {
		t.Fatal(err)
	}
	p, err := store.CreatePipeline(ctx, f.db, store.NewPipeline{Project: "platform", Name: "app", RepositoryID: repo.ID,
		DefaultBranch: "main", YAMLPath: "pipeline.yml", StatusName: "app"})
	if err != nil {
		t.Fatal(err)
	}
	pool, err := store.CreatePool(ctx, f.db, "p", "", false)
	if err != nil {
		t.Fatal(err)
	}
	f.repoID, f.pipeline, f.pool = repo.ID, p.ID, pool.ID
	f.run = f.newRun(t, f.a, nil)
	f.id, f.token = f.dispatch(t, &f.run)

	f.ms = &gitprovider.Mirrors{Dir: filepath.Join(t.TempDir(), "git"), CAFile: host.CAFile}
	proxy, err := New(f.db, f.ms, sealer, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	mux.Handle(Pattern, proxy)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		f.mu.Lock()
		f.bodies = append(f.bodies, string(b))
		f.mu.Unlock()
		r.Body = io.NopCloser(bytes.NewReader(b))
		mux.ServeHTTP(w, r)
	}))
	t.Cleanup(srv.Close)
	f.url = srv.URL + "/api/agent/v1/git/"
	return f
}

// newRun creates a run that pinned self at sha, with pull request pr when not nil, and the
// pipeline resource tools.
func (f *fixture) newRun(t *testing.T, sha string, pr any) int64 {
	t.Helper()
	var run store.Run
	err := store.InTx(ctx, f.db, func(tx pgx.Tx) error {
		var err error
		run, err = store.CreateRun(ctx, tx, store.NewRun{PipelineID: f.pipeline, Reason: "Manual",
			SourceBranch: "refs/heads/main", SourceSHA: sha, PullRequest: pr, Resources: map[string]any{
				"self":  map[string]any{"repository": f.repoID, "sha": sha, "ref": "refs/heads/main"},
				"tools": map[string]any{"pipeline": f.pipeline}}})
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return run.ID
}

// dispatch creates a running dispatch of run (nil: of no run) and returns its id and job token.
func (f *fixture) dispatch(t *testing.T, run *int64) (int64, string) {
	t.Helper()
	id, err := store.CreateDispatch(ctx, f.db, store.NewDispatch{PoolID: f.pool, RunID: run})
	if err != nil {
		t.Fatal(err)
	}
	token, hash := auth.NewJobToken()
	if _, err := f.db.Exec(ctx, `UPDATE dispatches SET status = 'running', claimed_at = now(), job_token_hash = $2,
		timeout_at = now() + interval '1 hour' WHERE id = $1`, id, hash); err != nil {
		t.Fatal(err)
	}
	return id, token
}

// request builds a request for path below the proxy route, with token as a bearer token and the
// protocol v2 header.
func (f *fixture) request(t *testing.T, method, path, token string, body []byte) *http.Request {
	t.Helper()
	r, err := http.NewRequest(method, f.url+path, bytes.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	r.Header.Set("Authorization", "Bearer "+token)
	r.Header.Set("Git-Protocol", "version=2")
	if method == http.MethodPost {
		r.Header.Set("Content-Type", "application/x-git-upload-pack-request")
	}
	return r
}

// send sends r and returns the status and the body.
func send(t *testing.T, r *http.Request) (int, string) {
	t.Helper()
	res, err := http.DefaultClient.Do(r)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	b, err := io.ReadAll(res.Body)
	if err != nil {
		t.Fatal(err)
	}
	return res.StatusCode, string(b)
}

// post sends body to git-upload-pack of alias for dispatch id with token.
func (f *fixture) post(t *testing.T, id int64, token, alias string, body []byte) (int, string) {
	t.Helper()
	return send(t, f.request(t, http.MethodPost, fmt.Sprintf("%d/%s.git/git-upload-pack", id, alias), token, body))
}

// command builds a protocol v2 request of command name with args.
func command(name string, args ...string) []byte {
	ps := []pkt{{data: "command=" + name + "\n"}, {data: "agent=git/2.47.3\n"}, {data: "object-format=sha1\n"},
		{data: delimPkt, special: true}}
	for _, a := range args {
		ps = append(ps, pkt{data: a + "\n"})
	}
	return writePkts(append(ps, pkt{data: flushPkt, special: true}))
}

func fetch(args ...string) []byte { return command("fetch", args...) }

// git runs the git client in dir without the host's configuration and returns its output.
func git(dir string, args ...string) (string, error) {
	cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
	cmd.Env = append(os.Environ(), "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL="+os.DevNull, "GIT_TERMINAL_PROMPT=0")
	out, err := cmd.CombinedOutput()
	return string(out), err
}

func mustGit(t *testing.T, dir string, args ...string) {
	t.Helper()
	if out, err := git(dir, args...); err != nil {
		t.Fatalf("git %s: %v: %s", strings.Join(args, " "), err, out)
	}
}

// Covers AE5.
func TestFetchPinnedCommit(t *testing.T) {
	f := newFixture(t)
	work := t.TempDir()
	mustGit(t, work, "init", "--quiet")
	header := "http.extraHeader=AUTHORIZATION: bearer " + f.token
	url := fmt.Sprintf("%s%d/self.git", f.url, f.id)
	mustGit(t, work, "-c", header, "fetch", "--no-tags", "--depth=1", url, f.a)
	mustGit(t, work, "checkout", "--quiet", "--force", f.a)
	if b, err := os.ReadFile(filepath.Join(work, "README.md")); err != nil || string(b) != "pinned\n" {
		t.Fatalf("README.md = %q, %v; want the pinned tree", b, err)
	}

	// b is in the mirror, but the run did not pin it.
	if ok, err := f.ms.Mirror(f.repoID, gitprovider.Remote{}).HasCommit(ctx, f.b); !ok || err != nil {
		t.Fatalf("mirror has b: %v, %v", ok, err)
	}
	if out, err := git(work, "-c", header, "fetch", "--no-tags", url, f.b); err == nil {
		t.Fatalf("fetching b succeeded: %s", out)
	}
	if code, body := f.post(t, f.id, f.token, "self", fetch("want "+f.b, "done")); code != http.StatusForbidden {
		t.Fatalf("want b: %d %s", code, body)
	}

	_, other := f.dispatch(t, &f.run)
	if code, body := f.post(t, f.id, other, "self", fetch("want "+f.a, "done")); code != http.StatusUnauthorized ||
		!strings.Contains(body, `"job_token_invalid"`) {
		t.Fatalf("token of another dispatch: %d %s", code, body)
	}
	if _, err := f.db.Exec(ctx, `UPDATE dispatches SET status = 'finished', result = 'Succeeded', finished_at = now()
		WHERE id = $1`, f.id); err != nil {
		t.Fatal(err)
	}
	if code, body := f.post(t, f.id, f.token, "self", fetch("want "+f.a, "done")); code != http.StatusUnauthorized {
		t.Fatalf("finished dispatch: %d %s", code, body)
	}
	// A fresh repository, since git does not ask for a commit it already has.
	fresh := t.TempDir()
	mustGit(t, fresh, "init", "--quiet")
	if out, err := git(fresh, "-c", header, "fetch", "--no-tags", url, f.a); err == nil {
		t.Fatalf("git fetch after the dispatch finished succeeded: %s", out)
	}
}

func TestFetchDropsIncludeTag(t *testing.T) {
	f := newFixture(t)
	work := t.TempDir()
	mustGit(t, work, "init", "--quiet")
	// A destination makes git follow tags, so it sends include-tag.
	mustGit(t, work, "-c", "http.extraHeader=Authorization: Bearer "+f.token, "fetch",
		fmt.Sprintf("%s%d/self.git", f.url, f.id), f.a+":refs/heads/pinned")
	f.mu.Lock()
	sent := strings.Join(f.bodies, "")
	f.mu.Unlock()
	if !strings.Contains(sent, "include-tag") {
		t.Fatalf("the client sent no include-tag, so this test proves nothing: %q", sent)
	}
	mustGit(t, work, "cat-file", "-e", f.a+"^{commit}")
	if _, err := git(work, "cat-file", "-e", f.tag); err == nil {
		t.Fatal("the tag object reached the client")
	}
}

func TestFetchArguments(t *testing.T) {
	f := newFixture(t)
	for _, c := range []struct {
		name   string
		body   []byte
		status int
	}{
		{"pinned want", fetch("thin-pack", "ofs-delta", "no-progress", "deepen 1", "want "+f.a, "have "+f.b, "done"), http.StatusOK},
		{"shallow with infinite deepen", fetch("want "+f.a, "shallow "+f.b, "deepen 2147483647", "done"), http.StatusBadRequest},
		{"deepen-relative", fetch("want "+f.a, "deepen 1", "deepen-relative", "done"), http.StatusBadRequest},
		{"hex deepen", fetch("want "+f.a, "deepen 0x7fffffff", "done"), http.StatusBadRequest},
		{"filter", fetch("want "+f.a, "filter blob:none", "done"), http.StatusBadRequest},
		{"want-ref", fetch("want-ref refs/heads/main", "done"), http.StatusBadRequest},
		{"object-info", command("object-info", "size", "oid "+f.a), http.StatusBadRequest},
		{"uppercase want", fetch("want "+strings.ToUpper(f.a), "done"), http.StatusBadRequest},
		{"no want", fetch("done"), http.StatusBadRequest},
		{"unpinned want", fetch("want "+f.a, "want "+f.b, "done"), http.StatusForbidden},
		{"server option", writePkts([]pkt{{data: "command=fetch\n"}, {data: "server-option=x\n"}, {data: delimPkt, special: true},
			{data: "want " + f.a + "\n"}, {data: "done\n"}, {data: flushPkt, special: true}}), http.StatusBadRequest},
		{"trailing request", append(fetch("want "+f.a, "done"), fetch("want "+f.b, "done")...), http.StatusBadRequest},
	} {
		t.Run(c.name, func(t *testing.T) {
			code, body := f.post(t, f.id, f.token, "self", c.body)
			if code != c.status {
				t.Fatalf("status %d, want %d: %s", code, c.status, body)
			}
			if code == http.StatusOK && !strings.Contains(body, "packfile") {
				t.Fatalf("no packfile section: %q", body)
			}
		})
	}
}

func TestBodyEncoding(t *testing.T) {
	f := newFixture(t)
	args := []string{"want " + f.a}
	for i := range 30 {
		args = append(args, fmt.Sprintf("have %040x", i+1))
	}
	plain := fetch(append(args, "done")...)
	if len(plain) <= 1024 {
		t.Fatalf("body is %d bytes, want over 1 KiB", len(plain))
	}
	gz := func(b []byte) []byte {
		var buf bytes.Buffer
		z := gzip.NewWriter(&buf)
		z.Write(b)
		z.Close()
		return buf.Bytes()
	}
	for _, c := range []struct {
		name   string
		body   []byte
		status int
	}{
		{"over 1 KiB", gz(plain), http.StatusOK},
		{"inflates past 10 MiB", gz(make([]byte, 11<<20)), http.StatusRequestEntityTooLarge},
	} {
		t.Run(c.name, func(t *testing.T) {
			r := f.request(t, http.MethodPost, fmt.Sprintf("%d/self.git/git-upload-pack", f.id), f.token, c.body)
			r.Header.Set("Content-Encoding", "gzip")
			if code, body := send(t, r); code != c.status {
				t.Fatalf("status %d, want %d: %.200s", code, c.status, body)
			}
		})
	}
}

func TestRoutes(t *testing.T) {
	f := newFixture(t)
	self := fmt.Sprintf("%d/self.git/", f.id)
	noProtocol := f.request(t, http.MethodGet, self+"info/refs?service=git-upload-pack", f.token, nil)
	noProtocol.Header.Del("Git-Protocol")
	for _, c := range []struct {
		name   string
		r      *http.Request
		status int
		body   string // a substring of the answer
	}{
		{"capabilities", f.request(t, http.MethodGet, self+"info/refs?service=git-upload-pack", f.token, nil), http.StatusOK, "version 2"},
		{"protocol v0", noProtocol, http.StatusBadRequest, "version=2"},
		{"HEAD", f.request(t, http.MethodGet, self+"HEAD", f.token, nil), http.StatusNotFound, "not_found"},
		{"packs", f.request(t, http.MethodGet, self+"objects/info/packs", f.token, nil), http.StatusNotFound, "not_found"},
		{"receive-pack", f.request(t, http.MethodPost, self+"git-receive-pack", f.token, []byte("0000")), http.StatusForbidden, "forbidden"},
		{"receive-pack refs", f.request(t, http.MethodGet, self+"info/refs?service=git-receive-pack", f.token, nil), http.StatusForbidden, "forbidden"},
		{"no .git", f.request(t, http.MethodPost, fmt.Sprintf("%d/self/git-upload-pack", f.id), f.token, fetch("want "+f.a)), http.StatusNotFound, "not_found"},
		{"no token", f.request(t, http.MethodGet, self+"info/refs?service=git-upload-pack", "", nil), http.StatusUnauthorized, "job_token_invalid"},
		{"dispatch id", f.request(t, http.MethodGet, "x/self.git/info/refs?service=git-upload-pack", f.token, nil), http.StatusUnauthorized, "job_token_invalid"},
	} {
		t.Run(c.name, func(t *testing.T) {
			if code, body := send(t, c.r); code != c.status || !strings.Contains(body, c.body) {
				t.Fatalf("status %d, want %d with %q: %.300s", code, c.status, c.body, body)
			}
		})
	}
	t.Run("ls-refs", func(t *testing.T) {
		code, body := f.post(t, f.id, f.token, "self", command("ls-refs", "peel", "symrefs", "ref-prefix refs/heads/"))
		if code != http.StatusOK || body != "0000" {
			t.Fatalf("ls-refs: %d %q; want exactly 0000", code, body)
		}
	})
}

func TestPins(t *testing.T) {
	f := newFixture(t)
	noRun, noRunToken := f.dispatch(t, nil)
	if code, body := f.post(t, noRun, noRunToken, "self", fetch("want "+f.a, "done")); code != http.StatusUnauthorized {
		t.Fatalf("dispatch of no run: %d %s", code, body)
	}
	for _, alias := range []string{"tools", "nope"} {
		if code, body := f.post(t, f.id, f.token, alias, fetch("want "+f.a, "done")); code != http.StatusNotFound {
			t.Fatalf("alias %s: %d %s", alias, code, body)
		}
	}
	gone := "0123456789abcdef0123456789abcdef01234567"
	run := f.newRun(t, gone, nil)
	id, token := f.dispatch(t, &run)
	code, body := f.post(t, id, token, "self", fetch("want "+gone, "done"))
	if code != http.StatusNotFound || !strings.Contains(body, "team/app") || !strings.Contains(body, gone) {
		t.Fatalf("commit the host lacks: %d %s", code, body)
	}
}

// A pull request run's head may be on no branch; the mirror fetches the pull request's ref.
func TestPullRequestHead(t *testing.T) {
	f := newFixture(t)
	head := f.repo.Commit("feature", "change", map[string]string{"README.md": "change\n"})
	f.repo.SetRef("refs/pull/7/head", head)
	f.repo.SetRef("refs/heads/feature", "")
	run := f.newRun(t, head, map[string]any{"number": 7, "source": "refs/heads/feature", "target": "refs/heads/main", "isFork": false})
	id, token := f.dispatch(t, &run)
	if code, body := f.post(t, id, token, "self", fetch("want "+head, "done")); code != http.StatusOK {
		t.Fatalf("fetch: %d %.300s", code, body)
	}
	if got, err := f.ms.Mirror(f.repoID, gitprovider.Remote{}).RevParse(ctx, "refs/ci/pr/7"); err != nil || got != head {
		t.Fatalf("refs/ci/pr/7 = %q, %v; want %s", got, err, head)
	}
}
