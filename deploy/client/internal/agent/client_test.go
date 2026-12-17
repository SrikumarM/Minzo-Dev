// SPDX-License-Identifier: Apache-2.0

package agent

import (
	"context"
	"crypto/ed25519"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"minzo.dev/minzo/internal/agent/executor"
	"minzo.dev/minzo/internal/protocol"
)

var _ executor.ReportClient = (*Client)(nil)

func TestJobReportCalls(t *testing.T) {
	var got []string
	mux := http.NewServeMux()
	mux.HandleFunc("POST /api/agent/v1/dispatches/{id}/{route}", func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		got = append(got, r.PathValue("id")+" "+r.PathValue("route")+" "+r.Header.Get(protocol.JobTokenHeader)+" "+strings.TrimSpace(string(b)))
		if r.PathValue("route") == "variables" {
			reply(w)(http.StatusRequestEntityTooLarge, errBody("too_large"))
			return
		}
		w.WriteHeader(http.StatusNoContent)
	})
	s := httptest.NewServer(mux)
	t.Cleanup(s.Close)
	c := NewClient(s.URL, "mzs_test")
	ctx := context.Background()
	ts := time.Date(2026, 10, 22, 0, 0, 0, 0, time.UTC)
	if err := c.Timeline(ctx, 9, "mzj_a", []protocol.TimelineRecord{{Seq: 1, Name: "a", Status: protocol.StepRunning}}); err != nil {
		t.Fatal(err)
	}
	if err := c.Logs(ctx, 9, "mzj_a", protocol.LogBatch{StepSeq: 1, FromLine: 1, Lines: []protocol.LogLine{{TS: ts, Text: "<tag>&"}}}); err != nil {
		t.Fatal(err)
	}
	err := c.Variables(ctx, 9, "mzj_a", []protocol.Variable{{Name: "pw", Value: "v", IsSecret: true}})
	var se interface{ StatusCode() int }
	if !errors.As(err, &se) || se.StatusCode() != http.StatusRequestEntityTooLarge || Retryable(err) {
		t.Fatalf("variables: %v", err)
	}
	want := []string{
		`9 timeline mzj_a [{"seq":1,"name":"a","status":"running"}]`,
		`9 logs mzj_a {"stepSeq":1,"fromLine":1,"lines":[{"ts":"2026-10-22T00:00:00Z","text":"<tag>&"}]}`,
		`9 variables mzj_a [{"name":"pw","value":"v","isSecret":true,"isOutput":false,"stepName":""}]`,
	}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Fatalf("calls:\n%s", strings.Join(got, "\n"))
	}
}

// TestTokenRequestTimesOut: a server that never answers the token request does not hold the agent.
func TestTokenRequestTimesOut(t *testing.T) {
	release := make(chan struct{})
	s := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { <-release }))
	t.Cleanup(s.Close)
	t.Cleanup(func() { close(release) })
	old := tokenTimeout
	tokenTimeout = 50 * time.Millisecond
	t.Cleanup(func() { tokenTimeout = old })
	_, key, _ := ed25519.GenerateKey(nil)
	c := NewClient(s.URL, "")
	c.key = key
	if err := c.ensureAccess(context.Background()); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("got %v", err)
	}
}

func TestArtifactCalls(t *testing.T) {
	var got []string
	mux := http.NewServeMux()
	mux.HandleFunc("POST /api/agent/v1/artifacts/{route}", func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		got = append(got, r.PathValue("route")+" "+r.Header.Get("Authorization")+" "+r.Header.Get(protocol.JobTokenHeader)+" "+strings.TrimSpace(string(b)))
		switch r.PathValue("route") {
		case "presign":
			if strings.Contains(string(b), `"op":"put"`) {
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(http.StatusConflict)
				io.WriteString(w, `{"error":{"code":"conflict","message":"the run already has the artifact drop"},"committedBy":41}`)
				return
			}
			io.WriteString(w, `{"url":"http://s/k?X-Amz-Signature=x","sha256":"ab","size":3}`)
		case "commit":
			w.WriteHeader(http.StatusCreated)
		case "resolve":
			io.WriteString(w, `{"runId":500,"buildNumber":"20261022.1","artifacts":[{"name":"drop","sha256":"ab","size":3}]}`)
		}
	})
	s := httptest.NewServer(mux)
	t.Cleanup(s.Close)
	c := NewClient(s.URL, "mzs_test")
	ctx := context.Background()
	_, err := c.Presign(ctx, "mzj_a", protocol.PresignRequest{DispatchID: 9, Op: protocol.ArtifactPut, Artifact: "drop", Size: 3})
	var ce interface{ CommittedBy() int64 }
	if !errors.As(err, &ce) || ce.CommittedBy() != 41 || Retryable(err) {
		t.Fatalf("put presign: %v", err)
	}
	p, err := c.Presign(ctx, "mzj_a", protocol.PresignRequest{DispatchID: 9, Op: protocol.ArtifactGet, Artifact: "drop", RunID: 500})
	if err != nil || p.URL != "http://s/k?X-Amz-Signature=x" || p.SHA256 != "ab" || p.Size != 3 {
		t.Fatalf("get presign %+v: %v", p, err)
	}
	if err := c.Commit(ctx, "mzj_a", protocol.CommitRequest{DispatchID: 9, Artifact: "drop", SHA256: "ab", Size: 3}); err != nil {
		t.Fatal(err)
	}
	res, err := c.Resolve(ctx, "mzj_a", protocol.ResolveRequest{DispatchID: 9, BuildType: "current"})
	if err != nil || res.RunID != 500 || len(res.Artifacts) != 1 || res.Artifacts[0].Name != "drop" {
		t.Fatalf("resolve %+v: %v", res, err)
	}
	want := []string{
		`presign Bearer mzs_test mzj_a {"dispatchId":9,"op":"put","artifact":"drop","size":3}`,
		`presign Bearer mzs_test mzj_a {"dispatchId":9,"op":"get","artifact":"drop","runId":500}`,
		`commit Bearer mzs_test mzj_a {"dispatchId":9,"artifact":"drop","sha256":"ab","size":3}`,
		`resolve Bearer mzs_test mzj_a {"dispatchId":9,"buildType":"current"}`,
	}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Fatalf("calls:\n%s", strings.Join(got, "\n"))
	}
}
