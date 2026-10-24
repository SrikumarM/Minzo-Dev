// SPDX-License-Identifier: Apache-2.0

package executor

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/batikair/pipelines/internal/mask"
	"github.com/batikair/pipelines/internal/protocol"
)

// statusErr is a server answer, as agent.APIError reports it.
type statusErr int

func (s statusErr) Error() string   { return fmt.Sprintf("server answered %d", int(s)) }
func (s statusErr) StatusCode() int { return int(s) }

// fakeReports stores reports as the server does: the first copy of each line, records keyed by
// seq that never go from completed back to running. answer, when set, can fail a call before or
// after it is stored.
type fakeReports struct {
	mu       sync.Mutex
	calls    map[string]int
	lines    map[[2]int]string
	order    [][2]int
	posts    []protocol.LogBatch // without their lines
	maxBody  int
	records  map[int]protocol.TimelineRecord
	history  []protocol.TimelineRecord // every record posted, in order
	recPosts int
	vars     []protocol.Variable
	// answer returns the error of call n of kind; stored reports whether the call is stored first.
	answer        func(kind string, n int) (err error, stored bool)
	fakeArtifacts // artifacts_test.go
	fakeCache     // cache_test.go
}

func (f *fakeReports) call(kind string, body any, store func()) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.calls == nil {
		f.calls = map[string]int{}
		f.lines = map[[2]int]string{}
		f.records = map[int]protocol.TimelineRecord{}
	}
	f.calls[kind]++
	f.maxBody = max(f.maxBody, reportEncodedLen(body))
	var err error
	stored := true
	if f.answer != nil {
		err, stored = f.answer(kind, f.calls[kind])
	}
	if err == nil || stored {
		store()
	}
	return err
}

func (f *fakeReports) Logs(_ context.Context, _ int64, _ string, b protocol.LogBatch) error {
	return f.call("logs", b, func() {
		f.posts = append(f.posts, protocol.LogBatch{StepSeq: b.StepSeq, FromLine: b.FromLine, Lines: make([]protocol.LogLine, len(b.Lines))})
		for i, l := range b.Lines {
			k := [2]int{b.StepSeq, b.FromLine + i}
			if _, ok := f.lines[k]; !ok {
				f.lines[k] = l.Text
				f.order = append(f.order, k)
			}
		}
	})
}

func (f *fakeReports) Timeline(_ context.Context, _ int64, _ string, recs []protocol.TimelineRecord) error {
	return f.call("timeline", recs, func() {
		f.recPosts++
		f.history = append(f.history, recs...)
		for _, r := range recs {
			if old, ok := f.records[r.Seq]; !ok || old.Status != protocol.StepCompleted || r.Status == protocol.StepCompleted {
				f.records[r.Seq] = r
			}
		}
	})
}

func (f *fakeReports) Variables(_ context.Context, _ int64, _ string, vars []protocol.Variable) error {
	return f.call("variables", vars, func() { f.vars = append(f.vars, vars...) })
}

func (f *fakeReports) count(kind string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.calls[kind]
}

// stepLines returns the stored lines of step in line order, checking they are numbered from 1.
func (f *fakeReports) stepLines(t *testing.T, step int) []string {
	t.Helper()
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []string
	for i := 1; ; i++ {
		s, ok := f.lines[[2]int{step, i}]
		if !ok {
			break
		}
		out = append(out, s)
	}
	n := 0
	for k := range f.lines {
		if k[0] == step {
			n++
		}
	}
	if n != len(out) {
		t.Fatalf("step %d: %d lines stored, %d numbered from 1 without a gap", step, n, len(out))
	}
	return out
}

// scriptTasks are the tasks whose Starting block holds their script as ##[command] lines.
var scriptTasks = []string{"Task: CommandLine@", "Task: BashScript@", "Task: PowerShellScript@", "Task: PythonRun@"}

// stepOutput is stepLines without the frame a job puts around a step's own output: the Starting
// block (its section line, the Task line, a script task's ##[command] lines) and the Finishing block.
func (f *fakeReports) stepOutput(t *testing.T, step int) []string {
	t.Helper()
	ls := f.stepLines(t, step)
	if len(ls) > 0 && strings.HasPrefix(ls[0], "##[section]Starting: ") {
		ls = ls[1:]
	}
	if len(ls) > 0 && strings.HasPrefix(ls[0], "Task: ") {
		script := false
		for _, p := range scriptTasks {
			script = script || strings.HasPrefix(ls[0], p)
		}
		ls = ls[1:]
		for script && len(ls) > 0 && strings.HasPrefix(ls[0], "##[command]") {
			ls = ls[1:]
		}
	}
	for i := len(ls) - 1; i >= 0; i-- {
		if strings.HasPrefix(ls[i], "##[section]Finishing: ") {
			return ls[:i]
		}
	}
	return ls
}

// startReporter returns a reporter of dispatch 7 with short waits, and a channel kill closes.
func startReporter(t *testing.T, f *fakeReports) (*jobReporter, chan struct{}) {
	t.Helper()
	saved := reportTimes
	reportTimes = reportTiming{batchWait: 20 * time.Millisecond, backoffMin: time.Millisecond, backoffMax: 20 * time.Millisecond}
	killed := make(chan struct{})
	r, err := newJobReporter(context.Background(), f, 7, "cjt_x", t.TempDir(), mask.New("s3cr3t"), func() { close(killed) })
	reportTimes = saved
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { r.flush(context.Background()) })
	return r, killed
}

func flushed(t *testing.T, r *jobReporter) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	if err := r.flush(ctx); err != nil {
		t.Fatalf("flush: %v", err)
	}
	if n := r.unsentLines(); n != 0 {
		t.Fatalf("%d lines unsent", n)
	}
}

func eventually(t *testing.T, what string, cond func() bool) {
	t.Helper()
	for end := time.Now().Add(10 * time.Second); !cond(); time.Sleep(2 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatalf("timed out waiting for %s", what)
		}
	}
}

func TestReporterOutage(t *testing.T) { // AE9
	upAt := time.Now().Add(300 * time.Millisecond)
	f := &fakeReports{answer: func(string, int) (error, bool) {
		if time.Now().Before(upAt) {
			return errors.New("connection refused"), false
		}
		return nil, true
	}}
	r, _ := startReporter(t, f)
	for i := 1; i <= 1000; i++ {
		r.line(1, fmt.Sprint("line ", i))
	}
	r.endStep(1)
	flushed(t, r)
	got := f.stepLines(t, 1)
	if len(got) != 1000 || got[0] != "line 1" || got[999] != "line 1000" {
		t.Fatalf("%d lines, first %q", len(got), got[0])
	}
	for i, k := range f.order {
		if k != [2]int{1, i + 1} {
			t.Fatalf("line %d stored as %v", i+1, k)
		}
	}
	if len(r.warnings()) != 0 {
		t.Fatalf("warnings %v", r.warnings())
	}
}

func TestReporterResendsSameLines(t *testing.T) {
	f := &fakeReports{answer: func(_ string, n int) (error, bool) {
		if n == 1 {
			return context.DeadlineExceeded, true // stored, but the answer never came
		}
		return nil, true
	}}
	r, _ := startReporter(t, f)
	r.line(1, "a")
	r.line(1, "b")
	r.endStep(1)
	flushed(t, r)
	if len(f.posts) < 2 || f.posts[0].FromLine != 1 || f.posts[1].FromLine != 1 || len(f.posts[1].Lines) != len(f.posts[0].Lines) {
		t.Fatalf("posts %+v", f.posts)
	}
	if got := f.stepLines(t, 1); strings.Join(got, ",") != "a,b" {
		t.Fatalf("lines %q", got)
	}
}

func TestReporterLargeLines(t *testing.T) { // AE16
	f := &fakeReports{}
	r, _ := startReporter(t, f)
	r.line(1, "nul\x00here")
	tag := strings.Repeat("<tag>", 6<<10) // 30 KiB
	for range 40 {
		r.line(1, tag)
	}
	r.endStep(1)
	flushed(t, r)
	got := f.stepLines(t, 1)
	if len(got) != 41 || got[0] != "nul\x00here" || got[40] != tag {
		t.Fatalf("%d lines", len(got))
	}
	if len(f.posts) < 2 || f.maxBody > reportBodyMax {
		t.Fatalf("%d posts, largest body %d bytes", len(f.posts), f.maxBody)
	}
}

func TestReporterKillOn401(t *testing.T) { // AE10
	f := &fakeReports{answer: func(kind string, _ int) (error, bool) {
		if kind == "logs" {
			return statusErr(401), false
		}
		return nil, true
	}}
	r, killed := startReporter(t, f)
	r.line(1, "a")
	r.endStep(1)
	select {
	case <-killed:
	case <-time.After(10 * time.Second):
		t.Fatal("a 401 did not kill the job")
	}
	r.stepRecord(protocol.TimelineRecord{Seq: 1, Name: "x", Status: protocol.StepRunning})
	if err := r.flush(context.Background()); !errors.Is(err, errJobGone) {
		t.Fatalf("flush: %v", err)
	}
	if f.count("logs") != 1 || f.count("timeline") != 0 {
		t.Fatalf("calls %v", f.calls)
	}
}

func TestReporterDropsRefusedBatch(t *testing.T) {
	f := &fakeReports{answer: func(kind string, n int) (error, bool) {
		if kind == "logs" && n == 1 {
			return statusErr(400), false
		}
		return nil, true
	}}
	r, _ := startReporter(t, f)
	r.line(1, "bad")
	r.endStep(1)
	eventually(t, "the first post", func() bool { return f.count("logs") == 1 })
	r.line(2, "good")
	r.endStep(2)
	flushed(t, r)
	if len(f.stepLines(t, 1)) != 0 || strings.Join(f.stepLines(t, 2), ",") != "good" {
		t.Fatalf("lines %v", f.lines)
	}
	if w := r.warnings(); len(w) != 1 || !strings.Contains(w[0].Message, "1 log lines of step 1") {
		t.Fatalf("warnings %v", w)
	}
}

func TestReporterRetries404And429(t *testing.T) {
	f := &fakeReports{answer: func(_ string, n int) (error, bool) {
		switch n {
		case 1:
			return statusErr(404), false
		case 2:
			return statusErr(429), false
		}
		return nil, true
	}}
	r, _ := startReporter(t, f)
	r.line(1, "a")
	r.endStep(1)
	flushed(t, r)
	if f.count("logs") != 3 || len(f.stepLines(t, 1)) != 1 || len(r.warnings()) != 0 {
		t.Fatalf("calls %v, warnings %v", f.calls, r.warnings())
	}
}

func TestReporterRecordLimits(t *testing.T) {
	f := &fakeReports{}
	r, _ := startReporter(t, f)
	issues := make([]protocol.Issue, 500)
	for i := range issues {
		issues[i] = protocol.Issue{Type: "error", Message: "s3cr3t " + strings.Repeat("é", 16<<10)}
	}
	for seq := 1; seq <= 3; seq++ {
		r.stepRecord(protocol.TimelineRecord{Seq: seq, Name: "deploy s3cr3t " + strings.Repeat("n", 300),
			Status: protocol.StepCompleted, Result: protocol.Failed, Issues: issues})
	}
	flushed(t, r)
	if len(f.records) != 3 || f.recPosts < 2 || f.maxBody > reportBodyMax {
		t.Fatalf("%d records in %d posts, largest body %d", len(f.records), f.recPosts, f.maxBody)
	}
	rec := f.records[2]
	if len(rec.Issues) != protocol.MaxRecordIssues || len([]rune(rec.Name)) != protocol.MaxNameLength ||
		!strings.HasPrefix(rec.Name, "deploy *** ") {
		t.Fatalf("record: %d issues, name %q", len(rec.Issues), rec.Name)
	}
	for _, is := range rec.Issues {
		if len(is.Message) > protocol.MaxIssueMessage || !strings.HasPrefix(is.Message, "*** ") || strings.HasSuffix(is.Message, "\xc3") {
			t.Fatalf("issue message %d bytes: %q", len(is.Message), is.Message[:20])
		}
	}
	if len(issues[0].Message) < 32<<10 {
		t.Fatal("the caller's issues were changed")
	}
}

func TestReporterRecordsAfterOutage(t *testing.T) {
	var mu sync.Mutex
	down := true
	f := &fakeReports{answer: func(string, int) (error, bool) {
		mu.Lock()
		defer mu.Unlock()
		if down {
			return statusErr(503), false
		}
		return nil, true
	}}
	r, _ := startReporter(t, f)
	r.stepRecord(protocol.TimelineRecord{Seq: 1, Name: "a", Status: protocol.StepRunning})
	eventually(t, "a failed record post", func() bool { return f.count("timeline") > 0 })
	r.stepRecord(protocol.TimelineRecord{Seq: 1, Name: "a", Status: protocol.StepCompleted, Result: protocol.Succeeded})
	r.stepRecord(protocol.TimelineRecord{Seq: 2, Name: "b", Status: protocol.StepRunning})
	mu.Lock()
	down = false
	mu.Unlock()
	flushed(t, r)
	if f.records[1].Status != protocol.StepCompleted || f.records[2].Status != protocol.StepRunning {
		t.Fatalf("records %+v", f.records)
	}
}

func TestReporterVariables(t *testing.T) {
	f := &fakeReports{}
	r, _ := startReporter(t, f)
	r.secretVariables(
		protocol.Variable{Name: "pw", Value: "s3cr3t", IsSecret: true, StepName: "build"},
		protocol.Variable{Name: strings.Repeat("x", 300), Value: "v", IsSecret: true},
		protocol.Variable{Name: "big", Value: strings.Repeat("v", protocol.MaxVariableValue+1), IsSecret: true},
	)
	flushed(t, r)
	if len(f.vars) != 1 || f.vars[0].Value != "s3cr3t" || len(r.warnings()) != 2 {
		t.Fatalf("vars %+v, warnings %v", f.vars, r.warnings())
	}
}

func TestReporterFlushDeadline(t *testing.T) {
	f := &fakeReports{answer: func(string, int) (error, bool) { return errors.New("connection refused"), false }}
	r, _ := startReporter(t, f)
	r.line(1, "a")
	r.line(1, "b")
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	if err := r.flush(ctx); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("flush: %v", err)
	}
	if n := r.unsentLines(); n != 2 {
		t.Fatalf("unsent %d", n)
	}
}
