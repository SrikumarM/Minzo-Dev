// SPDX-License-Identifier: Apache-2.0

package executor

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/batikair/pipelines/internal/protocol"
)

// httpStep is an HttpRequest@1 step named call with inputs.
func httpStep(inputs map[string]string) map[string]any {
	return fakeStep(inputs, "task", map[string]string{"name": "HttpRequest", "version": "1.0.0"}, "name", "call")
}

// statusOutput is the statusCode output the job req completed with.
func statusOutput(t *testing.T, req protocol.CompleteRequest) string {
	t.Helper()
	var out map[string]string
	if err := json.Unmarshal(req.Outputs, &out); err != nil {
		t.Fatalf("outputs %s: %v", req.Outputs, err)
	}
	return out["call.statusCode"]
}

// Covers AE6: a 205 answer with body ok passes expectedStatus 200,204-206 and eq(root, 'ok'),
// and statusCode is 205.
func TestHTTPRequestAE6(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusResetContent)
		fmt.Fprint(w, "ok")
	}))
	defer srv.Close()
	f := &fakeReports{}
	req := runJob(t, f, fakeMessage(httpStep(map[string]string{"url": srv.URL, "method": "GET",
		"expectedStatus": "200,204-206", "successCriteria": "eq(root, 'ok')"})))
	if req.Result != protocol.Succeeded || statusOutput(t, req) != "205" {
		t.Fatalf("job %s, outputs %s, issues %q", req.Result, req.Outputs, issueTexts(f.record(1).Issues))
	}
}

// Covers R19, R21: the connection's token goes as a Bearer token, retries stop on the first
// success, and the logged body excerpt, which echoes the token, is masked.
func TestHTTPRequestConnectionRetries(t *testing.T) {
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if calls.Add(1) < 3 {
			w.WriteHeader(http.StatusServiceUnavailable)
		}
		fmt.Fprint(w, "auth="+r.Header.Get("Authorization")+" path="+r.URL.Path)
	}))
	defer srv.Close()
	f := &fakeReports{}
	msg := fakeMessage(httpStep(map[string]string{"serviceConnection": "api", "urlSuffix": "/health", "method": "GET",
		"retries": "5", "retryIntervalSeconds": "0"}))
	msg["connections"] = map[string]protocol.Connection{"api": {Kind: "generic", URL: srv.URL,
		Auth: protocol.ConnectionAuth{Token: "conn-token"}}}
	req := runJob(t, f, msg)
	if req.Result != protocol.Succeeded || calls.Load() != 3 || statusOutput(t, req) != "200" {
		t.Fatalf("job %s after %d calls, outputs %s", req.Result, calls.Load(), req.Outputs)
	}
	lines := f.stepOutput(t, 1)
	if text := stepText(t, f, 1, req); strings.Contains(text, "conn-token") ||
		!slices.Contains(lines, "auth=Bearer *** path=/health") || !slices.Contains(lines, "Attempt 3: HTTP 200") {
		t.Fatalf("lines %q", lines)
	}
}

// Covers R21: a status miss on the last attempt fails the step with the status and sets
// statusCode.
func TestHTTPRequestFails(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNotFound)
	}))
	defer srv.Close()
	f := &fakeReports{}
	req := runJob(t, f, fakeMessage(httpStep(map[string]string{"url": srv.URL, "retries": "1", "retryIntervalSeconds": "0"})))
	if req.Result != protocol.Failed || statusOutput(t, req) != "404" {
		t.Fatalf("job %s, outputs %s", req.Result, req.Outputs)
	}
	wantIssue(t, f, 1, "the request failed after 2 attempts: HTTP 404, expected 2xx")
}
