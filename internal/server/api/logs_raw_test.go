// SPDX-License-Identifier: Apache-2.0

package api

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/batikair/pipelines/internal/server/store"
)

// TestDispatchLogsStepSearchRaw covers ADR 0026: ?step= pages one step (step 0 included) by line
// number, ?q= answers the numbers of the lines of a step that hold the text in any case, and
// ?format=raw downloads the lines as text, a step's or all, with ?ts=1 each behind its timestamp,
// over more than one internal page. Bad parameters are 400.
func TestDispatchLogsStepSearchRaw(t *testing.T) {
	e, _, _ := queueEnv(t)
	r := runOf(e, nil, false)
	id, err := store.CreateDispatch(ctx, e.pool, store.NewDispatch{PoolID: e.poolID("linux"), RunID: &r.ID})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.pool.Exec(ctx, `INSERT INTO log_lines (dispatch_id, step_seq, line_no, ts, text)
		SELECT $1::bigint, 0, n, '2026-10-20T08:41:02.12Z'::timestamptz, 'init ' || n FROM generate_series(1, 3) n
		UNION ALL SELECT $1, 1, n, '2026-10-20T08:41:03Z', CASE WHEN n % 2 = 0 THEN 'Compile step ' ELSE 'other ' END || n FROM generate_series(1, 6) n
		UNION ALL SELECT $1, 2, n, '2026-10-20T08:41:04Z', 'bulk ' || n FROM generate_series(1, 2500) n`, id); err != nil {
		t.Fatal(err)
	}
	reader := e.token(e.user("reader", store.Assignment{Role: "viewer", Project: "platform"}))
	path := fmt.Sprintf("/api/dispatches/%d/logs", id)
	get := func(q string) resp { return e.do(req{method: "GET", path: path + q, bearer: reader}) }
	texts := func(q string) (out []string, next string) {
		t.Helper()
		var page struct {
			Items      []struct{ Text string }
			NextCursor *string
		}
		if err := json.Unmarshal(get(q).want(http.StatusOK).Body.Bytes(), &page); err != nil {
			t.Fatal(err)
		}
		for _, l := range page.Items {
			out = append(out, l.Text)
		}
		if page.NextCursor != nil {
			next = *page.NextCursor
		}
		return out, next
	}

	got, next := texts("?step=0&limit=2")
	if fmt.Sprint(got) != "[init 1 init 2]" || next == "" {
		t.Fatalf("step 0 page: %v %q", got, next)
	}
	if got, next = texts("?step=0&limit=2&cursor=" + next); fmt.Sprint(got) != "[init 3]" || next != "" {
		t.Fatalf("step 0 second page: %v %q", got, next)
	}
	if got, _ = texts("?step=1&limit=100"); len(got) != 6 || got[0] != "other 1" {
		t.Fatalf("step 1: %v", got)
	}
	// A cursor on step 0 continues in step 0, and into step 1 when no step is named.
	cur := base64.RawURLEncoding.EncodeToString([]byte(`{"s":0,"l":2}`))
	if got, _ = texts("?limit=2&cursor=" + cur); fmt.Sprint(got) != "[init 3 other 1]" {
		t.Fatalf("cursor on step 0: %v", got)
	}

	var hits struct {
		Step  int
		Lines []int
		More  bool
	}
	for q, want := range map[string]string{"compile": "[2 4 6]", "COMPILE%20STEP%204": "[4]", "nothing": "[]"} {
		if err := json.Unmarshal(get("?step=1&q="+q).want(http.StatusOK).Body.Bytes(), &hits); err != nil || fmt.Sprint(hits.Lines) != want || hits.More || hits.Step != 1 {
			t.Fatalf("search %s: %+v %v", q, hits, err)
		}
	}
	if err := json.Unmarshal(get("?step=2&q=bulk").want(http.StatusOK).Body.Bytes(), &hits); err != nil || len(hits.Lines) != 200 || !hits.More || hits.Lines[199] != 200 {
		t.Fatalf("search past 200 hits: %d lines, more %v, %v", len(hits.Lines), hits.More, err)
	}

	raw := get("?step=1&format=raw").want(http.StatusOK)
	if ct := raw.Header().Get("Content-Type"); ct != "text/plain; charset=utf-8" || !strings.HasPrefix(raw.Header().Get("Content-Disposition"), "attachment") ||
		!strings.Contains(raw.Header().Get("Content-Disposition"), "-step-1.log") {
		t.Fatalf("raw headers %v", raw.Header())
	}
	if want := strings.Join([]string{"other 1", "Compile step 2", "other 3", "Compile step 4", "other 5", "Compile step 6", ""}, "\n"); raw.Body.String() != want {
		t.Fatalf("raw step 1: %q", raw.Body.String())
	}
	if got := get("?step=0&format=raw&ts=1").want(http.StatusOK).Body.String(); !strings.HasPrefix(got, "2026-10-20T08:41:02.12Z init 1\n") {
		t.Fatalf("raw with timestamps: %q", got)
	}
	all := strings.Split(strings.TrimSuffix(get("?format=raw").want(http.StatusOK).Body.String(), "\n"), "\n")
	if len(all) != 3+6+2500 || all[0] != "init 1" || all[3] != "other 1" || all[len(all)-1] != "bulk 2500" {
		t.Fatalf("raw log: %d lines, first %q, last %q", len(all), all[0], all[len(all)-1])
	}

	for _, q := range []string{"?q=x", "?step=-1", "?step=x", "?step=1&format=csv", "?step=1&q=" + strings.Repeat("a", 201),
		"?cursor=" + base64.RawURLEncoding.EncodeToString([]byte(`{"s":-1,"l":1}`))} {
		if got := get(q); got.Code != http.StatusBadRequest {
			t.Errorf("%s: %d %s", q, got.Code, got.Body.String())
		}
	}
}
