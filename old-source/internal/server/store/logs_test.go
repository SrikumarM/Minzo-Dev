// SPDX-License-Identifier: Apache-2.0

package store_test

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/batikair/pipelines/internal/protocol"
	"github.com/batikair/pipelines/internal/server/auth"
	"github.com/batikair/pipelines/internal/server/store"
	"github.com/batikair/pipelines/internal/server/store/storetest"
	"github.com/jackc/pgx/v5/pgxpool"
)

// reporting registers a new agent in a new pool and returns a dispatch of run (nil: none) running
// and started on it, with a job message of steps steps.
func reporting(t *testing.T, pool *pgxpool.Pool, run *int64, steps int) store.JobKey {
	t.Helper()
	name := fmt.Sprintf("p%d", time.Now().UnixNano())
	p := mustPool(t, pool, name)
	r, _ := mustRegister(t, pool, mustRegToken(t, pool, store.RegToken{Name: name, AllowedPools: []string{name}}), "a-"+name, name)
	id, err := store.CreateDispatch(ctx, pool, store.NewDispatch{PoolID: p.ID, RunID: run, Message: map[string]any{"steps": make([]any, steps)}})
	if err != nil {
		t.Fatal(err)
	}
	_, h := auth.NewJobToken()
	if _, err := pool.Exec(ctx, `UPDATE dispatches SET status = 'running', agent_id = $2, claimed_at = now(), started_at = now(),
		job_token_hash = $3, timeout_at = now() + interval '1 hour' WHERE id = $1`, id, r.AgentID, h); err != nil {
		t.Fatal(err)
	}
	return store.JobKey{Dispatch: id, Agent: r.AgentID, TokenHash: h}
}

// lines returns n log lines whose text is "line <from+i>".
func lines(from, n int) []protocol.LogLine {
	out := make([]protocol.LogLine, n)
	for i := range out {
		out[i] = protocol.LogLine{TS: time.Now(), Text: fmt.Sprintf("line %d", from+i)}
	}
	return out
}

func allLines(t *testing.T, pool *pgxpool.Pool, dispatch int64) []store.StoredLine {
	t.Helper()
	got, err := store.LogPage(ctx, pool, dispatch, 0, 0, 2_000_000)
	if err != nil {
		t.Fatal(err)
	}
	return got
}

func logLineCount(t *testing.T, pool *pgxpool.Pool, dispatch int64) int {
	t.Helper()
	var n int
	if err := pool.QueryRow(ctx, "SELECT log_line_count FROM dispatches WHERE id = $1", dispatch).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

// TestAddLogLines covers R28 and R46: a resent batch stores nothing twice, NUL is replaced, a long
// line is cut, and the count holds only stored lines.
func TestAddLogLines(t *testing.T) {
	pool := storetest.New(t)
	k := reporting(t, pool, nil, 2)
	if err := store.AddLogLines(ctx, pool, k, 1, 1, lines(1, 200)); err != nil {
		t.Fatal(err)
	}
	if err := store.AddLogLines(ctx, pool, k, 1, 101, lines(101, 200)); err != nil {
		t.Fatal(err)
	}
	if err := store.AddLogLines(ctx, pool, k, 1, 1, lines(1, 200)); err != nil {
		t.Fatalf("resent batch: %v", err)
	}
	got := allLines(t, pool, k.Dispatch)
	if len(got) != 300 || logLineCount(t, pool, k.Dispatch) != 300 {
		t.Fatalf("%d lines, count %d; want 300", len(got), logLineCount(t, pool, k.Dispatch))
	}
	for i, l := range got {
		if l.StepSeq != 1 || l.LineNo != i+1 || l.Text != fmt.Sprintf("line %d", i+1) {
			t.Fatalf("line %d: %+v", i, l)
		}
	}

	long := strings.Repeat("é", 50<<10) // 100 KiB
	if err := store.AddLogLines(ctx, pool, k, 2, 1, []protocol.LogLine{{TS: time.Now(), Text: "a\x00b"}, {TS: time.Now(), Text: long}}); err != nil {
		t.Fatal(err)
	}
	got, _ = store.LogPage(ctx, pool, k.Dispatch, 1, 300, 10)
	if len(got) != 2 || got[0].Text != "a�b" || got[1].Text != long[:protocol.MaxLineBytes] {
		t.Fatalf("step 2 lines %+v", got)
	}

	// Step 0 (init) and steps+1 (finalize) are steps of the job (ADR 0026); nothing past them is.
	for _, step := range []int{0, 3} {
		if err := store.AddLogLines(ctx, pool, k, step, 1, lines(1, 1)); err != nil {
			t.Fatalf("step %d: %v", step, err)
		}
	}
	for _, step := range []int{4, -1} {
		if err := store.AddLogLines(ctx, pool, k, step, 1, lines(1, 1)); !errors.Is(err, store.ErrInvalid) {
			t.Fatalf("step %d beyond the job: %v", step, err)
		}
	}
}

// TestLogLineCap covers R43: a batch that would take the dispatch past its cap stores nothing,
// while a resend of stored lines still succeeds.
func TestLogLineCap(t *testing.T) {
	pool := storetest.New(t)
	k := reporting(t, pool, nil, 1)
	if err := store.AddLogLines(ctx, pool, k, 1, 1, lines(1, 10)); err != nil {
		t.Fatal(err)
	}
	pool.Exec(ctx, "UPDATE dispatches SET log_line_count = $2 WHERE id = $1", k.Dispatch, protocol.MaxDispatchLines-5)
	if err := store.AddLogLines(ctx, pool, k, 1, 1, lines(1, 10)); err != nil {
		t.Fatalf("resend at the cap: %v", err)
	}
	if err := store.AddLogLines(ctx, pool, k, 1, 5, lines(5, 12)); !errors.Is(err, store.ErrTooLarge) {
		t.Fatalf("past the cap: %v", err)
	}
	if n := len(allLines(t, pool, k.Dispatch)); n != 10 || logLineCount(t, pool, k.Dispatch) != protocol.MaxDispatchLines-5 {
		t.Fatalf("%d lines, count %d after the refused batch", n, logLineCount(t, pool, k.Dispatch))
	}
	if err := store.AddLogLines(ctx, pool, k, 1, 11, lines(11, 5)); err != nil {
		t.Fatalf("up to the cap: %v", err)
	}
	if n := logLineCount(t, pool, k.Dispatch); n != protocol.MaxDispatchLines {
		t.Fatalf("count %d, want the cap", n)
	}
}

// TestJobGate covers KTD14: a write with the wrong token, from another agent, on a finished
// dispatch or on one not started yet changes nothing.
func TestJobGate(t *testing.T) {
	pool := storetest.New(t)
	k := reporting(t, pool, nil, 1)
	other := reporting(t, pool, nil, 1)
	write := func(k store.JobKey) []error {
		return []error{
			store.AddLogLines(ctx, pool, k, 1, 1, lines(1, 1)),
			store.UpsertTimeline(ctx, pool, k, []protocol.TimelineRecord{{Seq: 1, Name: "s", Status: protocol.StepRunning}}),
			store.SetRunVariables(ctx, pool, k, []store.RunVariable{{Name: "x", Sealed: []byte{1}}}),
		}
	}
	check := func(name string, k store.JobKey) {
		t.Helper()
		for i, err := range write(k) {
			if !errors.Is(err, store.ErrNotFound) {
				t.Errorf("%s, write %d: err = %v", name, i, err)
			}
		}
	}
	check("wrong token", store.JobKey{Dispatch: k.Dispatch, Agent: k.Agent, TokenHash: auth.Hash("jt_wrong")})
	check("other agent", store.JobKey{Dispatch: k.Dispatch, Agent: other.Agent, TokenHash: k.TokenHash})
	pool.Exec(ctx, "UPDATE dispatches SET started_at = NULL WHERE id = $1", k.Dispatch)
	check("not started", k)
	pool.Exec(ctx, "UPDATE dispatches SET started_at = now() WHERE id = $1", k.Dispatch)
	if err := store.Complete(ctx, pool, k.Dispatch, k.Agent, k.TokenHash, protocol.Succeeded, nil, nil); err != nil {
		t.Fatal(err)
	}
	pool.Exec(ctx, "UPDATE dispatches SET job_token_hash = $2 WHERE id = $1", k.Dispatch, k.TokenHash)
	check("finished", k)
	var n int
	pool.QueryRow(ctx, `SELECT (SELECT count(*) FROM log_lines) + (SELECT count(*) FROM timeline) + (SELECT count(*) FROM run_variables)`).Scan(&n)
	if n != 0 {
		t.Fatalf("%d rows stored by refused writes", n)
	}
}

// TestLogWriteAfterFinish: a finish that holds the dispatch row commits first; the log write
// waiting on the row then stores nothing.
func TestLogWriteAfterFinish(t *testing.T) {
	pool := storetest.New(t)
	k := reporting(t, pool, nil, 1)
	tx, err := pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.Complete(ctx, tx, k.Dispatch, k.Agent, k.TokenHash, protocol.Succeeded, nil, nil); err != nil {
		t.Fatal(err)
	}
	done := make(chan error)
	go func() { done <- store.AddLogLines(ctx, pool, k, 1, 1, lines(1, 5)) }()
	select {
	case err := <-done:
		t.Fatalf("log write did not wait for the finish: %v", err)
	case <-time.After(200 * time.Millisecond):
	}
	if err := tx.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	if err := <-done; !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("log write after the finish: %v", err)
	}
	if n := len(allLines(t, pool, k.Dispatch)); n != 0 {
		t.Fatalf("%d lines stored after the finish", n)
	}
}

// TestLogPage: pages come in step and line order and continue exactly after the last item.
func TestLogPage(t *testing.T) {
	pool := storetest.New(t)
	k := reporting(t, pool, nil, 2)
	store.AddLogLines(ctx, pool, k, 2, 1, lines(1, 3))
	store.AddLogLines(ctx, pool, k, 1, 1, lines(1, 4))
	var got []string
	s, l := 0, 0
	for {
		page, err := store.LogPage(ctx, pool, k.Dispatch, s, l, 3)
		if err != nil {
			t.Fatal(err)
		}
		for _, x := range page {
			got = append(got, fmt.Sprintf("%d:%d", x.StepSeq, x.LineNo))
		}
		if len(page) < 3 {
			break
		}
		s, l = page[2].StepSeq, page[2].LineNo
	}
	if want := "1:1 1:2 1:3 1:4 2:1 2:2 2:3"; strings.Join(got, " ") != want {
		t.Fatalf("pages %v, want %s", got, want)
	}
}

// TestRunOfDispatch: the run of a dispatch; a dispatch without a run is not found.
func TestRunOfDispatch(t *testing.T) {
	pool := storetest.New(t)
	run, _ := runWithJob(t, pool, "job")
	with := reporting(t, pool, &run.ID, 1)
	without := reporting(t, pool, nil, 1)
	if r, err := store.RunOfDispatch(ctx, pool, with.Dispatch); err != nil || r.ID != run.ID || r.Project != run.Project {
		t.Fatalf("run %+v, %v; want %d of %q", r, err, run.ID, run.Project)
	}
	for _, id := range []int64{without.Dispatch, 1 << 40} {
		if _, err := store.RunOfDispatch(ctx, pool, id); !errors.Is(err, store.ErrNotFound) {
			t.Errorf("dispatch %d: err = %v", id, err)
		}
	}
}

// TestDispatchStream covers R41: the final flag, the result and the step records in seq order; a
// running record of a finished dispatch reads as completed; an unknown dispatch is not found.
func TestDispatchStream(t *testing.T) {
	pool := storetest.New(t)
	k := reporting(t, pool, nil, 3)
	if final, result, steps, err := store.DispatchStream(ctx, pool, k.Dispatch); err != nil || final || result != "" || len(steps) != 0 {
		t.Fatalf("new dispatch: %v %q %+v %v", final, result, steps, err)
	}
	if err := store.UpsertTimeline(ctx, pool, k, []protocol.TimelineRecord{
		{Seq: 2, Name: "Build", Status: protocol.StepRunning},
		{Seq: 1, Name: "Checkout", Status: protocol.StepCompleted, Result: protocol.Succeeded},
	}); err != nil {
		t.Fatal(err)
	}
	show := func(steps []protocol.TimelineRecord) string {
		var out []string
		for _, s := range steps {
			out = append(out, fmt.Sprintf("%d %s %s %s", s.Seq, s.Name, s.Status, s.Result))
		}
		return strings.Join(out, "; ")
	}
	final, result, steps, err := store.DispatchStream(ctx, pool, k.Dispatch)
	if want := "1 Checkout completed Succeeded; 2 Build running "; err != nil || final || show(steps) != want {
		t.Fatalf("running: %v %q %q %v; want steps %q", final, result, show(steps), err, want)
	}
	if _, err := pool.Exec(ctx, "UPDATE dispatches SET status = 'finished', result = 'Failed', finished_at = now() WHERE id = $1", k.Dispatch); err != nil {
		t.Fatal(err)
	}
	final, result, steps, err = store.DispatchStream(ctx, pool, k.Dispatch)
	if want := "1 Checkout completed Succeeded; 2 Build completed "; err != nil || !final || result != protocol.Failed || show(steps) != want {
		t.Fatalf("finished: %v %q %q %v; want steps %q", final, result, show(steps), err, want)
	}
	if _, _, _, err := store.DispatchStream(ctx, pool, 1<<40); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("unknown dispatch: %v", err)
	}
}

// TestLogStepPageAndSearch covers ADR 0026: a step's lines page by line number on their own, step 0
// holds lines like any step, and the search returns the numbers of the first 200 lines that hold
// the text in any case, with whether more match.
func TestLogStepPageAndSearch(t *testing.T) {
	pool := storetest.New(t)
	run, _ := runWithJob(t, pool, "job")
	k := reporting(t, pool, &run.ID, 2)
	add := func(step int, texts ...string) {
		t.Helper()
		ls := make([]protocol.LogLine, len(texts))
		for i, s := range texts {
			ls[i] = protocol.LogLine{TS: time.Now(), Text: s}
		}
		if err := store.AddLogLines(ctx, pool, k, step, 1, ls); err != nil {
			t.Fatal(err)
		}
	}
	add(0, "agent start", "pool linux")
	add(1, "Compile OK", "WARNING: slow", "compile again")
	var many []string
	for i := range 250 {
		many = append(many, fmt.Sprintf("noise %d", i))
	}
	add(2, many...)

	got, err := store.LogStepPage(ctx, pool, k.Dispatch, 0, 0, 10)
	if err != nil || len(got) != 2 || got[0].StepSeq != 0 || got[1].Text != "pool linux" {
		t.Fatalf("step 0: %+v %v", got, err)
	}
	if got, _ = store.LogStepPage(ctx, pool, k.Dispatch, 1, 1, 10); len(got) != 2 || got[0].LineNo != 2 {
		t.Fatalf("step 1 after line 1: %+v", got)
	}
	if got, _ = store.LogStepPage(ctx, pool, k.Dispatch, 2, 0, 100); len(got) != 100 || got[99].LineNo != 100 {
		t.Fatalf("step 2 first page: %d lines", len(got))
	}
	if got, _ = store.LogPage(ctx, pool, k.Dispatch, 0, 2, 2); len(got) != 2 || got[0].StepSeq != 1 || got[0].LineNo != 1 {
		t.Fatalf("a cursor on step 0 continues into step 1: %+v", got)
	}

	for _, c := range []struct {
		step int
		q    string
		want []int
		more bool
	}{
		{1, "compile", []int{1, 3}, false},
		{1, "WARNING", []int{2}, false},
		{1, "nothing", []int{}, false},
		{0, "POOL", []int{2}, false},
		{2, "noise", nil, true},
	} {
		lines, more, err := store.SearchLog(ctx, pool, k.Dispatch, c.step, c.q)
		if err != nil || more != c.more || (c.want != nil && !slices.Equal(lines, c.want)) || (c.want == nil && len(lines) != store.SearchLimit) {
			t.Errorf("search %d %q: %v more=%v, %v", c.step, c.q, lines, more, err)
		}
	}
}
