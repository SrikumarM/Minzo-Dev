// SPDX-License-Identifier: Apache-2.0

package agent

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/batikair/pipelines/internal/agent/executor"
	"github.com/batikair/pipelines/internal/protocol"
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
	c := NewClient(s.URL, "cas_test")
	ctx := context.Background()
	ts := time.Date(2026, 10, 22, 0, 0, 0, 0, time.UTC)
	if err := c.Timeline(ctx, 9, "cjt_a", []protocol.TimelineRecord{{Seq: 1, Name: "a", Status: protocol.StepRunning}}); err != nil {
		t.Fatal(err)
	}
	if err := c.Logs(ctx, 9, "cjt_a", protocol.LogBatch{StepSeq: 1, FromLine: 1, Lines: []protocol.LogLine{{TS: ts, Text: "<tag>&"}}}); err != nil {
		t.Fatal(err)
	}
	err := c.Variables(ctx, 9, "cjt_a", []protocol.Variable{{Name: "pw", Value: "v", IsSecret: true}})
	var se interface{ StatusCode() int }
	if !errors.As(err, &se) || se.StatusCode() != http.StatusRequestEntityTooLarge || Retryable(err) {
		t.Fatalf("variables: %v", err)
	}
	want := []string{
		`9 timeline cjt_a [{"seq":1,"name":"a","status":"running"}]`,
		`9 logs cjt_a {"stepSeq":1,"fromLine":1,"lines":[{"ts":"2026-10-22T00:00:00Z","text":"<tag>&"}]}`,
		`9 variables cjt_a [{"name":"pw","value":"v","isSecret":true,"isOutput":false,"stepName":""}]`,
	}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Fatalf("calls:\n%s", strings.Join(got, "\n"))
	}
}
