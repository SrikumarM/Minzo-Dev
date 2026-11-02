// SPDX-License-Identifier: Apache-2.0

package executor

import (
	"encoding/base64"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/batikair/pipelines/internal/protocol"
)

// extCall is one request the fake external CI server saw.
type extCall struct {
	Method, Path, Query, Auth, Crumb, Cookie, Type, Body string
}

// extServer is a fake external CI server that records each request and answers it with answer.
// It shortens the polling of the external job tasks until the test ends.
func extServer(t *testing.T, answer http.HandlerFunc) (*httptest.Server, func() []extCall) {
	t.Helper()
	poll, wait := extJobPoll, extJobDownstreamWait
	extJobPoll, extJobDownstreamWait = time.Millisecond, 100*time.Millisecond
	t.Cleanup(func() { extJobPoll, extJobDownstreamWait = poll, wait })
	var mu sync.Mutex
	var calls []extCall
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		cookie := ""
		if c, err := r.Cookie("SESSION"); err == nil {
			cookie = c.Value
		}
		mu.Lock()
		calls = append(calls, extCall{r.Method, r.URL.EscapedPath(), r.URL.RawQuery, r.Header.Get("Authorization"),
			r.Header.Get("Crumb-Field"), cookie, r.Header.Get("Content-Type"), string(b)})
		mu.Unlock()
		answer(w, r)
	}))
	t.Cleanup(srv.Close)
	return srv, func() []extCall {
		mu.Lock()
		defer mu.Unlock()
		return slices.Clone(calls)
	}
}

// extMessage is a job message with generic connections to host: ci with a user name and API
// token under /ci, and tok with a token alone.
func extMessage(host string, steps ...map[string]any) map[string]any {
	m := fakeMessage(steps...)
	m["connections"] = map[string]protocol.Connection{
		"ci":  {Kind: "generic", URL: host + "/ci/", Auth: protocol.ConnectionAuth{Username: "bot", Password: "api-tok-123"}},
		"tok": {Kind: "generic", URL: host + "/ci", Auth: protocol.ConnectionAuth{Token: "bearer-tok-9"}},
	}
	return m
}

func extRun(t *testing.T, host, task string, in map[string]string) (*fakeReports, protocol.CompleteRequest) {
	t.Helper()
	f := &fakeReports{}
	req := runJob(t, f, extMessage(host, installStep(task, in, "name", "legacy")))
	return f, req
}

var extBasic = "Basic " + base64.StdEncoding.EncodeToString([]byte("bot:api-tok-123"))

// extBuildAnswer answers the console and result of build at path: the console in one piece, then
// result.
func extBuildAnswer(w http.ResponseWriter, r *http.Request, path, console, result string) bool {
	switch r.URL.EscapedPath() {
	case path + "/logText/progressiveText":
		w.Header().Set("X-Text-Size", "99")
		io.WriteString(w, console)
	case path + "/api/json":
		t34JSON(w, map[string]any{"building": false, "result": result})
	default:
		return false
	}
	return true
}

func TestExternalJobQueueConsole(t *testing.T) {
	var queued, built atomic.Int32
	job := "/ci/job/team/job/orders%20it"
	srv, calls := extServer(t, func(w http.ResponseWriter, r *http.Request) {
		switch p := r.URL.EscapedPath(); {
		case p == "/ci/crumbIssuer/api/json":
			http.SetCookie(w, &http.Cookie{Name: "SESSION", Value: "s1", Path: "/"})
			t34JSON(w, map[string]string{"crumb": "c-123", "crumbRequestField": "Crumb-Field"})
		case p == job+"/buildWithParameters" && r.Method == http.MethodPost:
			if c, err := r.Cookie("SESSION"); err != nil || c.Value != "s1" || r.Header.Get("Crumb-Field") != "c-123" {
				w.WriteHeader(http.StatusForbidden)
				return
			}
			// The server reports another host for itself; the task stays on the connection's.
			w.Header().Set("Location", "http://wrong-host:8080/ci/queue/item/5/")
			w.WriteHeader(http.StatusCreated)
		case p == "/ci/queue/item/5/api/json":
			if queued.Add(1) == 1 {
				t34JSON(w, map[string]any{"why": "Waiting for next available executor"})
				return
			}
			t34JSON(w, map[string]any{"executable": map[string]any{"number": 7, "url": "http://wrong-host:8080/x/"}})
		case p == job+"/7/logText/progressiveText":
			switch r.URL.Query().Get("start") {
			case "0":
				w.Header().Set("X-Text-Size", "16")
				w.Header().Set("X-More-Data", "true")
				io.WriteString(w, "line one\nline tw")
			case "16":
				w.Header().Set("X-Text-Size", "45")
				// The server's hidden console notes are dropped.
				io.WriteString(w, "o\nsecret api-tok-123 here\nStarted by user \x1b[8mha:////4Cc/W6+AU=\x1b[0mci\nlast")
			default:
				w.WriteHeader(http.StatusBadRequest)
			}
		case p == job+"/7/api/json":
			if built.Add(1) == 1 {
				t34JSON(w, map[string]any{"building": true, "result": nil})
				return
			}
			t34JSON(w, map[string]any{"building": false, "result": "SUCCESS"})
		case p == job+"/api/json":
			t34JSON(w, map[string]any{"fullName": "team/orders it", "downstreamProjects": []any{}})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	})
	f, req := extRun(t, srv.URL, "ExternalJobQueue", map[string]string{"serverEndpoint": "ci", "jobName": "/team/orders it",
		"isParameterizedJob": "true", "jobParameters": "environment=staging\r\n\ncommitId = abc=def\nempty=\n"})
	wantResults(t, f, protocol.Succeeded)
	if string(req.Outputs) != `{"legacy.EXTERNAL_JOB_ID":"7"}` {
		t.Errorf("outputs %s", req.Outputs)
	}
	for _, want := range []string{"Waiting in the queue: Waiting for next available executor", "line one", "line two",
		"secret *** here", "Started by user ci", "last", "Result of team/orders it #7: SUCCESS", "External job: team/orders it #7 at " + srv.URL + job + "/7/"} {
		if !hasLine(t, f, 1, want) {
			t.Errorf("no line %q in %q", want, f.stepOutput(t, 1))
		}
	}
	if hasLine(t, f, 1, "api-tok-123") || hasLine(t, f, 1, "wrong-host") {
		t.Errorf("log %q", f.stepOutput(t, 1))
	}
	c := calls()
	for _, x := range c {
		if x.Auth != extBasic {
			t.Errorf("call %+v without the connection's Basic auth", x)
		}
	}
	post := c[1]
	if post.Method != "POST" || post.Path != job+"/buildWithParameters" || post.Type != "application/x-www-form-urlencoded" ||
		post.Body != "commitId=+abc%3Ddef&empty=&environment=staging" || post.Crumb != "c-123" || post.Cookie != "s1" {
		t.Errorf("queue call %+v", post)
	}
}

func TestExternalJobQueueResults(t *testing.T) {
	result := "SUCCESS"
	srv, calls := extServer(t, func(w http.ResponseWriter, r *http.Request) {
		switch p := r.URL.EscapedPath(); {
		case p == "/ci/job/nightly/build" && r.Method == http.MethodPost:
			w.Header().Set("Location", "/ci/queue/item/9/")
			w.WriteHeader(http.StatusCreated)
		case p == "/ci/queue/item/9/api/json":
			t34JSON(w, map[string]any{"executable": map[string]any{"number": 31}})
		case extBuildAnswer(w, r, "/ci/job/nightly/31", "done\n", result):
		case p == "/ci/job/nightly/api/json":
			t34JSON(w, map[string]any{"fullName": "nightly"})
		default: // no crumbIssuer: CSRF protection is off
			w.WriteHeader(http.StatusNotFound)
		}
	})
	for _, c := range []struct {
		result, failOn, want, issue string
	}{
		{"UNSTABLE", "false", protocol.SucceededWithIssues, "nightly #31 ended UNSTABLE"},
		{"UNSTABLE", "true", protocol.Failed, "nightly #31 ended UNSTABLE, and failOnUnstableResult is true"},
		{"FAILURE", "false", protocol.Failed, "nightly #31 ended with FAILURE"},
		{"ABORTED", "false", protocol.Failed, "nightly #31 ended with ABORTED"},
	} {
		result = c.result
		f, _ := extRun(t, srv.URL, "ExternalJobQueue", map[string]string{"serverEndpoint": "tok", "jobName": "nightly",
			"failOnUnstableResult": c.failOn})
		wantResults(t, f, c.want)
		if !issueWith(f, 1, c.issue) {
			t.Errorf("%s: issues %+v", c.result, f.record(1).Issues)
		}
	}
	for _, x := range calls() {
		if x.Auth != "Bearer bearer-tok-9" || x.Crumb != "" {
			t.Fatalf("call %+v", x)
		}
		if x.Method == "POST" && x.Body != "" {
			t.Fatalf("a job without parameters was queued with %q", x.Body)
		}
	}

	// captureConsole: false ends once the job has a build number.
	n := len(calls())
	f, req := extRun(t, srv.URL, "ExternalJobQueue", map[string]string{"serverEndpoint": "tok", "jobName": "nightly", "captureConsole": "false"})
	wantResults(t, f, protocol.Succeeded)
	if string(req.Outputs) != `{"legacy.EXTERNAL_JOB_ID":"31"}` {
		t.Errorf("outputs %s", req.Outputs)
	}
	for _, x := range calls()[n:] {
		if strings.Contains(x.Path, "/31/") {
			t.Errorf("captureConsole false read %s", x.Path)
		}
	}
}

func TestExternalJobQueueDownstream(t *testing.T) {
	var bPolls atomic.Int32
	cause := func(up string, n int) []any {
		return []any{map[string]any{}, map[string]any{"causes": []any{map[string]any{"upstreamProject": up, "upstreamBuild": n}}}}
	}
	srv, calls := extServer(t, func(w http.ResponseWriter, r *http.Request) {
		switch p := r.URL.EscapedPath(); {
		case p == "/ci/job/build-all/build":
			w.Header().Set("Location", srv0(r)+"/ci/queue/item/1/")
			w.WriteHeader(http.StatusCreated)
		case p == "/ci/queue/item/1/api/json":
			t34JSON(w, map[string]any{"executable": map[string]any{"number": 3}})
		case extBuildAnswer(w, r, "/ci/job/build-all/3", "upstream log\n", "SUCCESS"):
		case p == "/ci/job/build-all/api/json":
			t34JSON(w, map[string]any{"fullName": "build-all", "downstreamProjects": []any{
				map[string]any{"fullName": "deploy/web"}, map[string]any{"fullName": "never"}}})
		case p == "/ci/job/deploy/job/web/api/json":
			// Not started at first, but queued; then a build of another upstream, and ours.
			if bPolls.Add(1) < 3 {
				t34JSON(w, map[string]any{"builds": []any{map[string]any{"number": 8, "actions": cause("build-all", 2)}}})
				return
			}
			t34JSON(w, map[string]any{"builds": []any{map[string]any{"number": 9, "actions": cause("build-all", 3)},
				map[string]any{"number": 8, "actions": cause("build-all", 2)}}})
		case p == "/ci/job/never/api/json":
			t34JSON(w, map[string]any{"builds": []any{}})
		case p == "/ci/queue/api/json":
			if bPolls.Load() < 3 {
				t34JSON(w, map[string]any{"items": []any{map[string]any{"task": map[string]any{"fullName": "deploy/web"}, "actions": cause("build-all", 3)}}})
				return
			}
			t34JSON(w, map[string]any{"items": []any{}})
		case extBuildAnswer(w, r, "/ci/job/deploy/job/web/9", "deploying\n", "FAILURE"):
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	})
	f, _ := extRun(t, srv.URL, "ExternalJobQueue", map[string]string{"serverEndpoint": "ci", "jobName": "build-all"})
	wantResults(t, f, protocol.Failed)
	if !issueWith(f, 1, "deploy/web #9 ended with FAILURE") {
		t.Errorf("issues %+v", f.record(1).Issues)
	}
	for _, want := range []string{"upstream log", "deploying", "Result of deploy/web #9: FAILURE",
		"The downstream job never did not start within 100ms of build-all #3, so it is not followed"} {
		if !hasLine(t, f, 1, want) {
			t.Errorf("no line %q in %q", want, f.stepOutput(t, 1))
		}
	}
	for _, x := range calls() {
		if x.Path == "/ci/job/deploy/job/web/8/api/json" || x.Path == "/ci/job/deploy/job/web/api/json" && !strings.Contains(x.Query, "builds") {
			t.Errorf("unexpected call %+v", x)
		}
	}

	// capturePipeline: false follows nothing downstream.
	n := len(calls())
	f, _ = extRun(t, srv.URL, "ExternalJobQueue", map[string]string{"serverEndpoint": "ci", "jobName": "build-all", "capturePipeline": "false"})
	wantResults(t, f, protocol.Succeeded)
	for _, x := range calls()[n:] {
		if strings.Contains(x.Path, "deploy") || x.Path == "/ci/job/build-all/api/json" {
			t.Errorf("capturePipeline false called %s", x.Path)
		}
	}
}

// srv0 is the scheme and host the request came to.
func srv0(r *http.Request) string { return "http://" + r.Host }

func TestExternalJobQueueCancel(t *testing.T) {
	var reading atomic.Bool
	srv, _ := extServer(t, func(w http.ResponseWriter, r *http.Request) {
		switch p := r.URL.EscapedPath(); {
		case p == "/ci/job/long/build":
			w.Header().Set("Location", "/ci/queue/item/2/")
			w.WriteHeader(http.StatusCreated)
		case p == "/ci/queue/item/2/api/json":
			t34JSON(w, map[string]any{"executable": map[string]any{"number": 1}})
		case p == "/ci/job/long/1/logText/progressiveText":
			reading.Store(true)
			w.Header().Set("X-More-Data", "true")
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	})
	f := &fakeReports{}
	ctl := NewControl(time.Hour, 5*time.Minute)
	run := startJob(t, f, ctl, extMessage(srv.URL, installStep("ExternalJobQueue", map[string]string{"serverEndpoint": "ci", "jobName": "long"})))
	eventually(t, "the console read", reading.Load)
	ctl.Cancel()
	run.wait(t)
	wantResults(t, f, protocol.Canceled)
}

func TestExternalJobQueueErrors(t *testing.T) {
	var posts, items atomic.Int32
	srv, calls := extServer(t, func(w http.ResponseWriter, r *http.Request) {
		switch p := r.URL.EscapedPath(); {
		case strings.HasPrefix(p, "/ci/job/locked/"):
			w.WriteHeader(http.StatusUnauthorized)
			io.WriteString(w, "<html>bad credentials for bot:api-tok-123</html>")
		case p == "/ci/job/repo/job/release%252F1.2/build":
			// The branch's item name is release%2F1.2, escaped once more in the path. A proxy
			// error on the first queue request: it may have queued the job, so it is not retried.
			if posts.Add(1) == 1 {
				w.WriteHeader(http.StatusBadGateway)
				return
			}
			w.Header().Set("Location", "/ci/queue/item/4/")
			w.WriteHeader(http.StatusCreated)
		case p == "/ci/queue/item/4/api/json":
			// A proxy error on the first read: a GET is tried again after delayBetweenRetries.
			if items.Add(1) == 1 {
				w.WriteHeader(http.StatusBadGateway)
				return
			}
			t34JSON(w, map[string]any{"cancelled": true})
		case p == "/ci/crumbIssuer/api/json" && r.Header.Get("Authorization") == "Bearer bearer-tok-9":
			w.WriteHeader(http.StatusForbidden)
			io.WriteString(w, "no access with bearer-tok-9")
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	})
	for _, c := range []struct {
		in    map[string]string
		issue string
	}{
		{map[string]string{"serverEndpoint": "tok", "jobName": "x"}, "the external CI server refused the credentials of connection 'tok'"},
		{map[string]string{"serverEndpoint": "ci", "jobName": "locked"}, "refused the credentials of connection 'ci': POST " + srv.URL + "/ci/job/locked/build answered 401 Unauthorized: <html>bad credentials for "},
		{map[string]string{"serverEndpoint": "ci", "jobName": "missing"}, "the external CI server has no job 'missing'"},
		{map[string]string{"serverEndpoint": "ci", "jobName": "repo", "isMultibranchJob": "true", "multibranchPipelineBranch": "release/1.2",
			"retryCount": "1", "delayBetweenRetries": "0"}, "POST " + srv.URL + "/ci/job/repo/job/release%252F1.2/build answered 502 Bad Gateway"},
		{map[string]string{"serverEndpoint": "ci", "jobName": "repo", "isMultibranchJob": "true", "multibranchPipelineBranch": "release/1.2",
			"retryCount": "1", "delayBetweenRetries": "0"}, "the job was cancelled in the external CI server's queue"},
		{map[string]string{"serverEndpoint": "ci", "jobName": "repo", "isMultibranchJob": "true"}, "multibranchPipelineBranch is required"},
		{map[string]string{"serverEndpoint": "ci", "jobName": "p", "isParameterizedJob": "true", "jobParameters": "a=1\njust-a-name"}, "line 2 of jobParameters is not name=value"},
		{map[string]string{"serverEndpoint": "nope", "jobName": "p"}, "did not receive generic connection 'nope'"},
	} {
		f, _ := extRun(t, srv.URL, "ExternalJobQueue", c.in)
		wantResults(t, f, protocol.Failed)
		if !issueWith(f, 1, c.issue) {
			t.Errorf("%v: issues %+v, want %q", c.in, f.record(1).Issues, c.issue)
		}
		for _, is := range f.record(1).Issues {
			if strings.Contains(is.Message, "api-tok-123") || strings.Contains(is.Message, "bearer-tok-9") {
				t.Errorf("issue %q shows a secret", is.Message)
			}
		}
		if hasLine(t, f, 1, "api-tok-123") || hasLine(t, f, 1, "bearer-tok-9") {
			t.Errorf("log %q", f.stepOutput(t, 1))
		}
	}
	if posts.Load() != 2 || items.Load() != 2 {
		t.Errorf("multibranch queue calls %d, want 2 (one per run, no retry); queue item reads %d, want 2 (one retry)", posts.Load(), items.Load())
	}
	for _, x := range calls() {
		if strings.Contains(x.Path, "wrong") {
			t.Errorf("call %+v", x)
		}
	}
}
