// SPDX-License-Identifier: Apache-2.0

package api

import (
	"encoding/json"
	"fmt"
	"net/http"
	"testing"

	"github.com/batikair/pipelines/internal/server/store"
)

// TestDispatchLogs covers R28: a reader of the run's project pages through a dispatch's lines; an
// outsider, an unknown dispatch and a dispatch without a run all get the same 404.
func TestDispatchLogs(t *testing.T) {
	e, _, _ := queueEnv(t)
	r := runOf(e, nil, false)
	id, err := store.CreateDispatch(ctx, e.pool, store.NewDispatch{PoolID: e.poolID("linux"), RunID: &r.ID})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.pool.Exec(ctx, `INSERT INTO log_lines (dispatch_id, step_seq, line_no, ts, text)
		SELECT $1, s, n, '2026-10-20T08:41:02.12Z', 'line ' || s || ':' || n FROM generate_series(1, 2) s, generate_series(1, 3) n`, id); err != nil {
		t.Fatal(err)
	}
	reader := e.token(e.user("reader", store.Assignment{Role: "viewer", Project: "platform"}))
	path := fmt.Sprintf("/api/dispatches/%d/logs", id)

	var got []string
	next := path + "?limit=4"
	for next != "" {
		var page struct {
			Items []struct {
				StepSeq, LineNo int
				TS, Text        string
			}
			NextCursor *string
		}
		if err := json.Unmarshal(e.do(req{method: "GET", path: next, bearer: reader}).want(http.StatusOK).Body.Bytes(), &page); err != nil {
			t.Fatal(err)
		}
		for _, l := range page.Items {
			if l.TS != "2026-10-20T08:41:02.120Z" || l.Text != fmt.Sprintf("line %d:%d", l.StepSeq, l.LineNo) {
				t.Fatalf("line %+v", l)
			}
			got = append(got, l.Text)
		}
		next = ""
		if page.NextCursor != nil {
			next = path + "?limit=4&cursor=" + *page.NextCursor
		}
	}
	if fmt.Sprint(got) != "[line 1:1 line 1:2 line 1:3 line 2:1 line 2:2 line 2:3]" {
		t.Fatalf("lines %v", got)
	}
	e.do(req{method: "GET", path: path + "?cursor=nope", bearer: reader}).want(http.StatusBadRequest)

	noRun, err := store.CreateDispatch(ctx, e.pool, store.NewDispatch{PoolID: e.poolID("linux")})
	if err != nil {
		t.Fatal(err)
	}
	other := e.token(e.user("other", store.Assignment{Role: "admin", Project: "other"}))
	var bodies []string
	for _, c := range []struct{ path, token string }{
		{path, other},
		{"/api/dispatches/999999/logs", e.admin},
		{fmt.Sprintf("/api/dispatches/%d/logs", noRun), e.admin},
	} {
		bodies = append(bodies, e.do(req{method: "GET", path: c.path, bearer: c.token}).want(http.StatusNotFound).Body.String())
	}
	if bodies[0] != bodies[1] || bodies[1] != bodies[2] {
		t.Fatalf("404 bodies differ: %q", bodies)
	}
}

// TestDispatchLogsOwn covers plan R18 and R20: the log of a run outside the caller's Own scope is
// not found, read or streamed; the log of a run they requested is read.
func TestDispatchLogsOwn(t *testing.T) {
	e, _, _ := queueEnv(t)
	r := runOf(e, nil, false) // of the admin's pipeline, with no requester
	id, err := store.CreateDispatch(ctx, e.pool, store.NewDispatch{PoolID: e.poolID("linux"), RunID: &r.ID})
	if err != nil {
		t.Fatal(err)
	}
	devTan := e.user("dev.tan", store.Assignment{Role: "own", Project: "platform"})
	tok := e.token(devTan)
	path := fmt.Sprintf("/api/dispatches/%d/logs", id)
	for _, q := range []string{"", "?stream=1", "?step=1&q=x", "?format=raw"} {
		e.do(req{method: "GET", path: path + q, bearer: tok}).want(http.StatusNotFound)
	}
	if _, err := e.pool.Exec(ctx, "UPDATE runs SET requested_by_user_id = $2 WHERE id = $1", r.ID, devTan.ID); err != nil {
		t.Fatal(err)
	}
	e.do(req{method: "GET", path: path, bearer: tok}).want(http.StatusOK)
	e.do(req{method: "GET", path: path + "?format=raw", bearer: tok}).want(http.StatusOK)
}

// TestLogSearchRejectsUnstorableText: a q with NUL or invalid UTF-8 is a 400, not a 500; a good one is 200.
func TestLogSearchRejectsUnstorableText(t *testing.T) {
	e, _, _ := queueEnv(t)
	r := runOf(e, nil, false)
	id, err := store.CreateDispatch(ctx, e.pool, store.NewDispatch{PoolID: e.poolID("linux"), RunID: &r.ID})
	if err != nil {
		t.Fatal(err)
	}
	path := fmt.Sprintf("/api/dispatches/%d/logs?step=1&q=", id)
	for _, q := range []string{"%00", "a%00b", "%ff", "%c3%28", "ok%e2%82"} {
		e.call("GET", path+q, nil).want(http.StatusBadRequest)
	}
	e.call("GET", path+"caf%C3%A9", nil).want(http.StatusOK)
}
