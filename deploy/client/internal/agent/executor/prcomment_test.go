// SPDX-License-Identifier: Apache-2.0

package executor

import (
	"encoding/base64"
	"encoding/json"
	"io"
	"maps"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/batikair/pipelines/internal/protocol"
)

// t34Call is one request a fake git host saw.
type t34Call struct {
	Method, Path, Query, Auth, Token, Accept, Body string
}

// t34Host is an httptest server that records each request and answers it with answer.
func t34Host(t *testing.T, answer http.HandlerFunc) (*httptest.Server, func() []t34Call) {
	return t34Start(t, answer, (*httptest.Server).Start)
}

// t34TLSHost is t34Host over https, with the git host client trusting it until the test ends.
func t34TLSHost(t *testing.T, answer http.HandlerFunc) (*httptest.Server, func() []t34Call) {
	srv, calls := t34Start(t, answer, (*httptest.Server).StartTLS)
	old := gitHostClient.Transport
	gitHostClient.Transport = srv.Client().Transport
	t.Cleanup(func() { gitHostClient.Transport = old })
	return srv, calls
}

func t34Start(t *testing.T, answer http.HandlerFunc, start func(*httptest.Server)) (*httptest.Server, func() []t34Call) {
	var mu sync.Mutex
	var calls []t34Call
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		mu.Lock()
		calls = append(calls, t34Call{r.Method, r.URL.EscapedPath(), r.URL.RawQuery, r.Header.Get("Authorization"),
			r.Header.Get("Private-Token"), r.Header.Get("Accept"), string(b)})
		mu.Unlock()
		answer(w, r)
	}))
	start(srv)
	t.Cleanup(srv.Close)
	return srv, func() []t34Call {
		mu.Lock()
		defer mu.Unlock()
		return slices.Clone(calls)
	}
}

// t34Message is a job message with git connections of every kind at host and the variables vars.
func t34Message(host string, vars map[string]string, steps ...map[string]any) map[string]any {
	m := fakeMessage(steps...)
	m["connections"] = map[string]protocol.Connection{
		"gh":    {Kind: "github", URL: host, Auth: protocol.ConnectionAuth{Token: "gh-tok"}},
		"gl":    {Kind: "gitlab", URL: host + "/", Auth: protocol.ConnectionAuth{Token: "gl-tok"}},
		"ado":   {Kind: "ms-git-repos", URL: host + "/org", Auth: protocol.ConnectionAuth{Token: "ado-tok"}},
		"plain": {Kind: "generic-git", URL: host + "/plain.git"},
	}
	maps.Copy(m["variables"].(map[string]string), vars)
	return m
}

func t34Run(t *testing.T, host string, vars map[string]string, task string, in map[string]string) *fakeReports {
	t.Helper()
	f := &fakeReports{}
	runJob(t, f, t34Message(host, vars, installStep(task, in)))
	return f
}

func TestPullRequestComment(t *testing.T) {
	srv, calls := t34Host(t, func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusCreated)
		io.WriteString(w, `{}`)
	})
	pr := map[string]string{"Build.Repository.Name": "acme/app", "System.PullRequest.PullRequestId": "57"}

	// github, in a pull-request run: the run's pull request and repository.
	f := t34Run(t, srv.URL, pr, "PullRequestComment", map[string]string{"gitConnection": "gh", "comment": "Build passed.\nPreview: x"})
	wantResults(t, f, protocol.Succeeded)
	c := calls()
	want := t34Call{"POST", "/api/v3/repos/acme/app/issues/57/comments", "", "Bearer gh-tok", "", "application/vnd.github+json", `{"body":"Build passed.\nPreview: x"}`}
	if len(c) != 1 || c[0] != want {
		t.Fatalf("github calls %+v, want %+v", c, want)
	}

	// gitlab, with an explicit id: a merge request note, the project as one escaped segment.
	f = t34Run(t, srv.URL, pr, "PullRequestComment", map[string]string{"gitConnection": "gl", "repositoryName": "grp/sub/app", "id": "12", "comment": "hi"})
	wantResults(t, f, protocol.Succeeded)
	c = calls()
	want = t34Call{"POST", "/api/v4/projects/grp%2Fsub%2Fapp/merge_requests/12/notes", "", "", "gl-tok", "", `{"body":"hi"}`}
	if len(c) != 2 || c[1] != want {
		t.Fatalf("gitlab calls %+v, want %+v", c, want)
	}

	// ms-git-repos: a thread on the pull request under the organization, basic auth.
	f = t34Run(t, srv.URL, pr, "PullRequestComment", map[string]string{"gitConnection": "ado", "repositoryName": "proj/repo", "id": "7", "comment": "hi"})
	wantResults(t, f, protocol.Succeeded)
	c = calls()
	got := c[len(c)-1]
	if got.Method != "POST" || got.Path != "/org/proj/_apis/git/repositories/repo/pullRequests/7/threads" || got.Query != "api-version=7.1" ||
		got.Auth != "Basic "+base64.StdEncoding.EncodeToString([]byte(":ado-tok")) {
		t.Fatalf("ms-git-repos call %+v", got)
	}
	var thread struct {
		Comments []struct {
			ParentCommentID, CommentType int
			Content                      string
		}
		Status int
	}
	if err := json.Unmarshal([]byte(got.Body), &thread); err != nil || thread.Status != 1 || len(thread.Comments) != 1 ||
		thread.Comments[0].Content != "hi" || thread.Comments[0].CommentType != 1 || thread.Comments[0].ParentCommentID != 0 {
		t.Fatalf("ms-git-repos body %s", got.Body)
	}

	// An empty comment posts nothing and warns.
	n := len(calls())
	f = t34Run(t, srv.URL, pr, "PullRequestComment", map[string]string{"gitConnection": "gh", "comment": " \n"})
	wantResults(t, f, protocol.Succeeded)
	wantIssue(t, f, 1, "comment is empty")
	if len(calls()) != n {
		t.Fatalf("an empty comment was posted: %+v", calls()[n:])
	}

	// Outside a pull-request run an empty id fails; a non-number too; generic-git has no API.
	for _, c := range []struct {
		vars map[string]string
		in   map[string]string
		text string
	}{
		{map[string]string{"Build.Repository.Name": "acme/app"}, map[string]string{"gitConnection": "gh", "comment": "x"}, "not a pull-request run"},
		{pr, map[string]string{"gitConnection": "gh", "id": "12/../../x", "comment": "x"}, "is not a pull request or issue number"},
		{pr, map[string]string{"gitConnection": "plain", "comment": "x"}, "which has no host API"},
		{pr, map[string]string{"gitConnection": "nope", "comment": "x"}, "did not receive git connection 'nope'"},
		{pr, map[string]string{"gitConnection": "ado", "repositoryName": "repo-only", "id": "7", "comment": "x"}, "is not <project>/<repository>"},
	} {
		f = t34Run(t, srv.URL, c.vars, "PullRequestComment", c.in)
		wantResults(t, f, protocol.Failed)
		wantIssue(t, f, 1, c.text)
	}
	if len(calls()) != n {
		t.Fatalf("a refused step called the host: %+v", calls()[n:])
	}
}

func TestPullRequestCommentHostErrors(t *testing.T) {
	code := http.StatusNotFound
	srv, _ := t34Host(t, func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(code)
		io.WriteString(w, `{"message":"Not Found gh-tok"}`)
	})
	pr := map[string]string{"Build.Repository.Name": "acme/app", "System.PullRequest.PullRequestId": "57"}
	f := t34Run(t, srv.URL, pr, "PullRequestComment", map[string]string{"gitConnection": "gh", "comment": "x"})
	wantResults(t, f, protocol.Failed)
	wantIssue(t, f, 1, "the repository acme/app or pull request/issue 57 does not exist, or the connection cannot see it")
	wantIssue(t, f, 1, "404 Not Found")
	for _, is := range f.record(1).Issues {
		if strings.Contains(is.Message, "gh-tok") {
			t.Errorf("the token is in the issue: %s", is.Message)
		}
	}
	for _, code = range []int{http.StatusForbidden, http.StatusUnauthorized} {
		f = t34Run(t, srv.URL, pr, "PullRequestComment", map[string]string{"gitConnection": "gl", "comment": "x"})
		wantResults(t, f, protocol.Failed)
		wantIssue(t, f, 1, "connection 'gl' may not write comments on acme/app")
	}
}
