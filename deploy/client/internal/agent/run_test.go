// SPDX-License-Identifier: Apache-2.0

package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"runtime"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/batikair/pipelines/internal/agent/executor"
	"github.com/batikair/pipelines/internal/protocol"
)

// fakeServer is the agent API as a script. Each handler gets the call's number (from 1) and
// answers with a status and a body; events records every answered call in order, with " failed"
// after a refused one. Scripts run one at a time.
type fakeServer struct {
	mu        sync.Mutex
	events    []string
	counts    map[string]int
	heartbeat func(n int, r protocol.HeartbeatRequest) (int, any)
	next      func(n int) (int, any)
	complete  func(n int, id string, token string, r protocol.CompleteRequest) (int, any)
	// report answers the timeline, logs and variables routes; nil is 204.
	report  func(n int, route string) (int, any)
	records []protocol.TimelineRecord // every step record posted, in order
}

func (f *fakeServer) call(kind, event string, script func(n int) (int, any)) (int, any) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.counts[kind]++
	status, body := script(f.counts[kind])
	if status >= 400 {
		event += " failed"
	}
	f.events = append(f.events, event)
	return status, body
}

func (f *fakeServer) log() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.events...)
}

func (f *fakeServer) count(kind string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.counts[kind]
}

func reply(w http.ResponseWriter) func(int, any) {
	return func(status int, body any) {
		if body == nil {
			w.WriteHeader(status)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		json.NewEncoder(w).Encode(body)
	}
}

func errBody(code string) any {
	return map[string]any{"error": map[string]string{"code": code, "message": code}}
}

func idle(int) (int, any) { time.Sleep(5 * time.Millisecond); return http.StatusNoContent, nil }

func ok(int, protocol.HeartbeatRequest) (int, any) {
	return http.StatusOK, protocol.HeartbeatResponse{Cancel: []int64{}}
}

func startFake(t *testing.T, f *fakeServer) *Client {
	f.counts = map[string]int{}
	if f.report == nil {
		f.report = func(int, string) (int, any) { return http.StatusNoContent, nil }
	}
	if f.heartbeat == nil {
		f.heartbeat = ok
	}
	if f.next == nil {
		f.next = idle
	}
	if f.complete == nil {
		f.complete = func(int, string, string, protocol.CompleteRequest) (int, any) { return http.StatusNoContent, nil }
	}
	mux := http.NewServeMux()
	mux.HandleFunc("POST /api/agent/v1/heartbeat", func(w http.ResponseWriter, r *http.Request) {
		var b protocol.HeartbeatRequest
		json.NewDecoder(r.Body).Decode(&b)
		ev := "hb " + b.Status
		if b.DispatchID != nil {
			ev += fmt.Sprint(" ", *b.DispatchID)
		}
		if b.Capabilities != nil {
			ev += " caps"
		}
		reply(w)(f.call("hb", ev, func(n int) (int, any) { return f.heartbeat(n, b) }))
	})
	mux.HandleFunc("GET /api/agent/v1/jobs/next", func(w http.ResponseWriter, r *http.Request) {
		reply(w)(f.call("poll", "poll", f.next))
	})
	mux.HandleFunc("POST /api/agent/v1/dispatches/{id}/complete", func(w http.ResponseWriter, r *http.Request) {
		var b protocol.CompleteRequest
		json.NewDecoder(r.Body).Decode(&b)
		reply(w)(f.call("complete", "complete "+r.PathValue("id")+" "+b.Result, func(n int) (int, any) {
			return f.complete(n, r.PathValue("id"), r.Header.Get(protocol.JobTokenHeader), b)
		}))
	})
	mux.HandleFunc("POST /api/agent/v1/dispatches/{id}/{route}", func(w http.ResponseWriter, r *http.Request) {
		route := r.PathValue("route")
		if route == "timeline" {
			var recs []protocol.TimelineRecord
			json.NewDecoder(r.Body).Decode(&recs)
			f.mu.Lock()
			f.records = append(f.records, recs...)
			f.mu.Unlock()
		}
		reply(w)(f.call("report", "report "+route, func(n int) (int, any) { return f.report(n, route) }))
	})
	s := httptest.NewServer(mux)
	t.Cleanup(s.Close)
	return NewClient(s.URL, "cas_test")
}

// warnings counts warning records.
type warnings struct {
	slog.Handler
	mu sync.Mutex
	n  int
}

func (w *warnings) Enabled(context.Context, slog.Level) bool { return true }
func (w *warnings) Handle(_ context.Context, r slog.Record) error {
	if r.Level == slog.LevelWarn {
		w.mu.Lock()
		w.n++
		w.mu.Unlock()
	}
	return nil
}
func (w *warnings) WithAttrs([]slog.Attr) slog.Handler { return w }
func (w *warnings) WithGroup(string) slog.Handler      { return w }

func newLoop(c *Client, h slog.Handler) *Loop {
	return &Loop{Client: c, Log: slog.New(h), Caps: map[string]string{"Agent.OS": "Linux"}, Heartbeat: 20 * time.Millisecond,
		PollWait: time.Second, Runner: failJob,
		Sleep: func(ctx context.Context, d time.Duration) {
			select {
			case <-ctx.Done():
			case <-time.After(min(d, 5*time.Millisecond)):
			}
		}}
}

// failJob fails every job at once.
func failJob(context.Context, *executor.Control, json.RawMessage) (protocol.CompleteRequest, bool) {
	return protocol.CompleteRequest{Result: protocol.Failed, Issues: []protocol.Issue{{Type: "error", Message: "test job"}}}, true
}

// run runs l until until() holds or 5 s pass, then stops it and returns Run's error.
func run(t *testing.T, l *Loop, until func() bool) error {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- l.Run(ctx) }()
	deadline := time.Now().Add(5 * time.Second)
	for !until() {
		select {
		case err := <-done:
			cancel()
			return err
		case <-time.After(5 * time.Millisecond):
		}
		if time.Now().After(deadline) {
			cancel()
			<-done
			t.Fatal("timed out")
		}
	}
	cancel()
	return <-done
}

func index(events []string, prefix string) int {
	for i, e := range events {
		if strings.HasPrefix(e, prefix) {
			return i
		}
	}
	return -1
}

// TestFirstHeartbeat covers AS14 and AS18: capabilities ride along until a heartbeat is
// accepted, and no poll goes out before that.
func TestFirstHeartbeat(t *testing.T) {
	f := &fakeServer{heartbeat: func(n int, r protocol.HeartbeatRequest) (int, any) {
		if n == 1 {
			return http.StatusInternalServerError, errBody("internal")
		}
		return ok(n, r)
	}}
	w := &warnings{}
	if err := run(t, newLoop(startFake(t, f), w), func() bool { return f.count("hb") >= 3 && f.count("poll") >= 1 }); err != nil {
		t.Fatal(err)
	}
	ev := f.log()
	if ev[0] != "hb idle caps failed" || ev[1] != "hb idle caps" || index(ev, "poll") < 2 {
		t.Fatalf("events %q: want a failed and an accepted heartbeat with capabilities before any poll", ev)
	}
	for _, e := range ev[2:] {
		if strings.HasSuffix(e, "caps") {
			t.Fatalf("capabilities sent after an accepted heartbeat: %q", ev)
		}
	}
	if w.n != 0 {
		t.Fatalf("%d warnings after one failure", w.n)
	}
}

// TestJob covers AS1 and R21: busy heartbeat accepted, then one Failed completion, then polling.
func TestJob(t *testing.T) {
	var got protocol.CompleteRequest
	var token string
	f := &fakeServer{
		next: func(n int) (int, any) {
			if n == 1 {
				return http.StatusOK, map[string]any{"protocol": "v1", "dispatchId": 7, "jobToken": "jt_x", "timeoutInMinutes": 60}
			}
			return idle(n)
		},
		complete: func(_ int, _ string, tok string, r protocol.CompleteRequest) (int, any) {
			got, token = r, tok
			return http.StatusNoContent, nil
		},
	}
	busy := 0
	f.heartbeat = func(n int, r protocol.HeartbeatRequest) (int, any) {
		if r.Status == protocol.StatusBusy {
			if busy++; busy == 1 {
				return http.StatusServiceUnavailable, errBody("internal")
			}
		}
		return ok(n, r)
	}
	if err := run(t, newLoop(startFake(t, f), &warnings{}), func() bool { return f.count("complete") == 1 && f.count("poll") >= 2 }); err != nil {
		t.Fatal(err)
	}
	ev := f.log()
	failed, accepted, done := index(ev, "hb busy 7 failed"), slices.Index(ev, "hb busy 7"), index(ev, "complete 7 Failed")
	if failed < 0 || accepted < failed || done < accepted || index(ev[done:], "poll") < 0 {
		t.Fatalf("events %q", ev)
	}
	if token != "jt_x" || got.Issues[0].Message != "test job" {
		t.Fatalf("complete %+v with token %q", got, token)
	}
}

// firstJob hands out dispatch 7 on the first poll and no work after.
func firstJob(n int) (int, any) {
	if n == 1 {
		return http.StatusOK, map[string]any{"protocol": "v1", "dispatchId": 7, "jobToken": "jt_x", "timeoutInMinutes": 60}
	}
	return idle(n)
}

// TestJobCancelledBeforeStart: when the accepted start heartbeat lists the claimed dispatch in
// cancel, the server failed or requeued it meanwhile, so the agent neither runs nor completes it.
func TestJobCancelledBeforeStart(t *testing.T) {
	f := &fakeServer{
		next: firstJob,
		heartbeat: func(n int, r protocol.HeartbeatRequest) (int, any) {
			if r.DispatchID != nil {
				return http.StatusOK, protocol.HeartbeatResponse{Cancel: []int64{*r.DispatchID}}
			}
			return ok(n, r)
		},
	}
	l := newLoop(startFake(t, f), &warnings{})
	var ran atomic.Bool
	l.Runner = func(ctx context.Context, ctl *executor.Control, msg json.RawMessage) (protocol.CompleteRequest, bool) {
		ran.Store(true)
		return failJob(ctx, ctl, msg)
	}
	if err := run(t, l, func() bool { return f.count("poll") >= 2 }); err != nil {
		t.Fatal(err)
	}
	if ran.Load() || f.count("complete") != 0 {
		t.Fatalf("cancelled job ran (%v) or completed; events %q", ran.Load(), f.log())
	}
}

// TestCompleteRetries: without a stop, a result is retried on 5xx answers until it lands (KTD4),
// and the agent polls again after it.
func TestCompleteRetries(t *testing.T) {
	for _, tc := range []struct{ fails, want int }{{2, 3}, {12, 13}} {
		f := &fakeServer{next: firstJob, complete: func(n int, _, _ string, _ protocol.CompleteRequest) (int, any) {
			if n <= tc.fails {
				return http.StatusServiceUnavailable, errBody("internal")
			}
			return http.StatusNoContent, nil
		}}
		if err := run(t, newLoop(startFake(t, f), &warnings{}), func() bool { return f.count("poll") >= 2 }); err != nil {
			t.Fatal(err)
		}
		if n := f.count("complete"); n != tc.want {
			t.Fatalf("%d failures: %d complete calls, want %d; events %q", tc.fails, n, tc.want, f.log())
		}
	}
}

func TestDrain(t *testing.T) {
	var drain atomic.Bool
	drain.Store(true)
	f := &fakeServer{heartbeat: func(n int, r protocol.HeartbeatRequest) (int, any) {
		return http.StatusOK, protocol.HeartbeatResponse{Cancel: []int64{}, Drain: drain.Load()}
	}}
	start := time.Now()
	run(t, newLoop(startFake(t, f), &warnings{}), func() bool {
		if time.Since(start) > 200*time.Millisecond && drain.Load() {
			if f.count("poll") > 0 {
				t.Error("polled while drained")
			}
			drain.Store(false)
		}
		return f.count("poll") > 0
	})
	if drain.Load() {
		t.Fatal("the agent never resumed polling")
	}
}

// TestRefusals covers AS2: a refused secret ends Run; a refused job token does not.
func TestRefusals(t *testing.T) {
	f := &fakeServer{heartbeat: func(n int, r protocol.HeartbeatRequest) (int, any) {
		if n == 3 {
			return http.StatusUnauthorized, errBody(protocol.CodeUnauthorized)
		}
		return ok(n, r)
	}}
	if err := run(t, newLoop(startFake(t, f), &warnings{}), func() bool { return false }); err != ErrRefused {
		t.Fatalf("Run = %v, want ErrRefused", err)
	}

	g := &fakeServer{
		next: func(n int) (int, any) {
			if n == 1 {
				return http.StatusOK, map[string]any{"dispatchId": 9, "jobToken": "jt_old"}
			}
			return idle(n)
		},
		complete: func(int, string, string, protocol.CompleteRequest) (int, any) {
			return http.StatusUnauthorized, errBody(protocol.CodeJobTokenInvalid)
		},
	}
	if err := run(t, newLoop(startFake(t, g), &warnings{}), func() bool { return g.count("complete") == 1 && g.count("poll") >= 3 }); err != nil {
		t.Fatalf("Run after a refused job token = %v", err)
	}
}

// TestHeartbeatWarning covers R20: three failures in a row log one warning.
func TestHeartbeatWarning(t *testing.T) {
	f := &fakeServer{heartbeat: func(n int, r protocol.HeartbeatRequest) (int, any) {
		if n >= 2 && n <= 6 {
			return http.StatusBadGateway, nil
		}
		return ok(n, r)
	}}
	w := &warnings{}
	run(t, newLoop(startFake(t, f), w), func() bool { return f.count("hb") >= 8 })
	if w.n != 1 {
		t.Fatalf("%d warnings for 5 failures in a row, want 1", w.n)
	}
}

func TestBackoff(t *testing.T) {
	var b Backoff
	for _, want := range []float64{1, 2, 4, 8, 16, 32, 60, 60, 60} {
		if got := b.Next().Seconds(); got < want*0.8 || got > want*1.2 {
			t.Fatalf("wait %.2fs, want %vs ±20%%", got, want)
		}
	}
	b.Reset()
	if got := b.Next().Seconds(); got < 0.8 || got > 1.2 {
		t.Fatalf("after reset: %.2fs", got)
	}
}

func TestClientErrors(t *testing.T) {
	f := &fakeServer{heartbeat: func(int, protocol.HeartbeatRequest) (int, any) {
		return http.StatusUnauthorized, errBody(protocol.CodeUnauthorized)
	}}
	c := startFake(t, f)
	_, err := c.Heartbeat(context.Background(), protocol.HeartbeatRequest{Status: protocol.StatusIdle})
	if !Refused(err) || JobTokenInvalid(err) || Retryable(err) || !strings.Contains(err.Error(), "401 unauthorized") {
		t.Fatalf("err %v", err)
	}
	if msg, err := c.Next(context.Background(), time.Second); msg != nil || err != nil {
		t.Fatalf("204 poll: %s, %v", msg, err)
	}
	if !Retryable(fmt.Errorf("dial: %w", context.DeadlineExceeded)) || !Retryable(&APIError{Status: 503}) {
		t.Fatal("network errors and 5xx must be retryable")
	}
}

// commandLine is a CommandLine@1 step running text, with the extra fields kv (name, value pairs).
func commandLine(text string, kv ...any) map[string]any {
	s := map[string]any{"kind": "task", "task": map[string]string{"name": "CommandLine", "version": "1.0.0"},
		"inputs": map[string]string{"script": text}, "condition": "succeeded()", "displayName": text}
	for i := 0; i+1 < len(kv); i += 2 {
		s[kv[i].(string)] = kv[i+1]
	}
	return s
}

// jobOf hands out dispatch 7 with steps on the first poll and no work after.
func jobOf(steps ...map[string]any) func(int) (int, any) {
	for i, s := range steps {
		s["seq"] = i + 1
	}
	msg := map[string]any{"protocol": "v1", "dispatchId": 7, "jobToken": "jt_x", "timeoutInMinutes": 60,
		"cancelTimeoutInMinutes": 5, "job": map[string]any{"name": "Build"},
		"variables": map[string]string{"System.DefinitionId": "1"}, "steps": steps}
	return func(n int) (int, any) {
		if n == 1 {
			return http.StatusOK, msg
		}
		return idle(n)
	}
}

// executorLoop is newLoop running jobs with the real executor in a temporary work folder; the
// completions it sends go to got.
func executorLoop(t *testing.T, f *fakeServer, got *[]protocol.CompleteRequest) *Loop {
	answer := f.complete
	f.complete = func(n int, id, tok string, r protocol.CompleteRequest) (int, any) {
		*got = append(*got, r) // f.call holds f.mu
		if answer == nil {
			return http.StatusNoContent, nil
		}
		return answer(n, id, tok, r)
	}
	l := newLoop(startFake(t, f), &warnings{})
	cfg := executor.Config{Client: l.Client, Work: t.TempDir(), Secret: "cas_test"}
	l.Runner = func(ctx context.Context, ctl *executor.Control, raw json.RawMessage) (protocol.CompleteRequest, bool) {
		return executor.Run(ctx, cfg, ctl, raw)
	}
	return l
}

// record returns the last record of step seq posted, if any.
func (f *fakeServer) record(seq int) (protocol.TimelineRecord, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for i := len(f.records) - 1; i >= 0; i-- {
		if f.records[i].Seq == seq {
			return f.records[i], true
		}
	}
	return protocol.TimelineRecord{}, false
}

func waitFor(t *testing.T, what string, cond func() bool) {
	t.Helper()
	for deadline := time.Now().Add(10 * time.Second); !cond(); time.Sleep(5 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("timed out waiting for " + what)
		}
	}
}

// start runs l in the background; the channel gets the error Run returns.
func start(l *Loop) <-chan error {
	done := make(chan error, 1)
	go func() { done <- l.Run(context.Background()) }()
	return done
}

func ended(t *testing.T, done <-chan error) {
	t.Helper()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(15 * time.Second):
		t.Fatal("the agent did not stop")
	}
}

// TestHeartbeatCancel covers R36: a heartbeat listing the running dispatch cancels its job, which
// kills the step, runs the always() step and completes Canceled.
func TestHeartbeatCancel(t *testing.T) {
	f := &fakeServer{next: jobOf(commandLine("sleep 30"), commandLine("echo after", "condition", "always()"))}
	f.heartbeat = func(n int, r protocol.HeartbeatRequest) (int, any) {
		if len(f.records) > 0 { // f.call holds f.mu; step 1 is running
			return http.StatusOK, protocol.HeartbeatResponse{Cancel: []int64{7}}
		}
		return ok(n, r)
	}
	var got []protocol.CompleteRequest
	l := executorLoop(t, f, &got)
	begin := time.Now()
	done := start(l)
	waitFor(t, "complete", func() bool { return f.count("complete") == 1 })
	l.Stop()
	ended(t, done)
	r1, _ := f.record(1)
	r2, _ := f.record(2)
	if got[0].Result != protocol.Canceled || r1.Result != protocol.Canceled || r2.Result != protocol.Succeeded {
		t.Fatalf("complete %+v, step records %+v %+v", got[0], r1, r2)
	}
	if d := time.Since(begin); d > 10*time.Second {
		t.Fatalf("the cancel took %v", d)
	}
}

// TestStopDuringJob covers AE8 and KTD18: one stop during step 2 of 4 lets step 2 finish, runs no
// further step, completes Failed with the agent-stopped error while heartbeats go on, and ends the
// loop without another poll.
func TestStopDuringJob(t *testing.T) {
	sleep := "sleep 1"
	if runtime.GOOS == "windows" {
		sleep = "ping -n 2 127.0.0.1 >nul"
	}
	f := &fakeServer{next: jobOf(commandLine("echo one"), commandLine(sleep), commandLine("echo three"), commandLine("echo four"))}
	var got []protocol.CompleteRequest
	l := executorLoop(t, f, &got)
	done := start(l)
	waitFor(t, "step 2", func() bool { r, ok := f.record(2); return ok && r.Status == "running" })
	stopAt := len(f.log())
	l.Stop()
	ended(t, done)
	ev := f.log()
	r2, _ := f.record(2)
	if _, ran := f.record(3); ran || r2.Result != protocol.Succeeded {
		t.Fatalf("step 2 %+v; step 3 ran %v", r2, ran)
	}
	if len(got) != 1 || got[0].Result != protocol.Failed || got[0].Issues[0].Message != "the agent stopped before the job finished" {
		t.Fatalf("complete %+v", got)
	}
	c := index(ev, "complete")
	if hb := index(ev[stopAt:], "hb busy 7"); hb < 0 || stopAt+hb > c || index(ev[c:], "poll") >= 0 {
		t.Fatalf("events after the stop %q", ev[stopAt:])
	}
}

// TestSecondStopKills covers R37 and KTD4: a second stop kills the step at once, and the agent
// sends one complete, even when it fails.
func TestSecondStopKills(t *testing.T) {
	f := &fakeServer{next: jobOf(commandLine("sleep 30")),
		complete: func(int, string, string, protocol.CompleteRequest) (int, any) {
			return http.StatusServiceUnavailable, errBody("internal")
		}}
	var got []protocol.CompleteRequest
	l := executorLoop(t, f, &got)
	done := start(l)
	waitFor(t, "step 1", func() bool { _, ok := f.record(1); return ok })
	begin := time.Now()
	l.Stop()
	l.Stop()
	ended(t, done)
	if d := time.Since(begin); d > 10*time.Second || f.count("complete") != 1 || got[0].Result != protocol.Failed {
		t.Fatalf("after %v: %d complete calls, %+v", d, f.count("complete"), got)
	}
}

// TestStopBeforeStart covers R45: a stop while the start heartbeat cannot get through completes
// the job Failed without running it.
func TestStopBeforeStart(t *testing.T) {
	var got protocol.CompleteRequest
	f := &fakeServer{next: firstJob,
		heartbeat: func(n int, r protocol.HeartbeatRequest) (int, any) {
			if r.DispatchID != nil {
				return http.StatusServiceUnavailable, errBody("internal")
			}
			return ok(n, r)
		},
		complete: func(_ int, _, _ string, r protocol.CompleteRequest) (int, any) {
			got = r
			return http.StatusNoContent, nil
		}}
	l := newLoop(startFake(t, f), &warnings{})
	var ran atomic.Bool
	l.Runner = func(ctx context.Context, ctl *executor.Control, msg json.RawMessage) (protocol.CompleteRequest, bool) {
		ran.Store(true)
		return failJob(ctx, ctl, msg)
	}
	done := start(l)
	waitFor(t, "a start heartbeat", func() bool { return index(f.log(), "hb busy 7 failed") >= 0 })
	l.Stop()
	ended(t, done)
	if ran.Load() || f.count("complete") != 1 || got.Result != protocol.Failed ||
		got.Issues[0].Message != "the agent stopped before the job started" {
		t.Fatalf("ran %v, complete %+v; events %q", ran.Load(), got, f.log())
	}
}

// TestJobGone covers R32: a job whose reports got 401 sends nothing more, complete included.
func TestJobGone(t *testing.T) {
	f := &fakeServer{next: firstJob}
	l := newLoop(startFake(t, f), &warnings{})
	l.Runner = func(context.Context, *executor.Control, json.RawMessage) (protocol.CompleteRequest, bool) {
		return protocol.CompleteRequest{}, false
	}
	if err := run(t, l, func() bool { return f.count("poll") >= 2 }); err != nil {
		t.Fatal(err)
	}
	if f.count("complete") != 0 {
		t.Fatalf("events %q", f.log())
	}
}

// TestStopIdle: a stop while idle ends the loop at once, during its long poll.
func TestStopIdle(t *testing.T) {
	f := &fakeServer{next: func(int) (int, any) { time.Sleep(200 * time.Millisecond); return http.StatusNoContent, nil }}
	l := newLoop(startFake(t, f), &warnings{})
	done := start(l)
	waitFor(t, "a poll", func() bool { return f.count("hb") >= 1 })
	l.Stop()
	ended(t, done)
}

// TestKillDuringJob covers a Windows Shutdown during a job: Kill ends the step at once, the agent
// sends one Failed complete, and the loop ends without another poll.
func TestKillDuringJob(t *testing.T) {
	f := &fakeServer{next: jobOf(commandLine("sleep 30"))}
	var got []protocol.CompleteRequest
	l := executorLoop(t, f, &got)
	done := start(l)
	waitFor(t, "step 1", func() bool { _, ok := f.record(1); return ok })
	begin := time.Now()
	l.Kill()
	ended(t, done)
	if d := time.Since(begin); d > 10*time.Second || f.count("complete") != 1 || got[0].Result != protocol.Failed {
		t.Fatalf("after %v: %d complete calls, %+v", d, f.count("complete"), got)
	}
	if ev := f.log(); index(ev[index(ev, "complete"):], "poll") >= 0 {
		t.Fatalf("polled after the kill: %q", ev)
	}
}

// TestKillBeforeJob covers a Windows Shutdown while no job runs: a job claimed after it starts
// killed, and the loop claims no further job.
func TestKillBeforeJob(t *testing.T) {
	var idleLoop Loop
	idleLoop.Kill()
	ctl := executor.NewControl(0, 0)
	idleLoop.setControl(ctl)
	if !ctl.IsKilled() {
		t.Fatal("a job claimed after Kill is not killed")
	}

	polled, release := make(chan struct{}), make(chan struct{})
	f := &fakeServer{next: func(n int) (int, any) {
		if n == 1 {
			close(polled)
			<-release
			return firstJob(n)
		}
		return idle(n)
	}}
	l := newLoop(startFake(t, f), &warnings{})
	var ranAlive atomic.Bool
	l.Runner = func(ctx context.Context, ctl *executor.Control, msg json.RawMessage) (protocol.CompleteRequest, bool) {
		ranAlive.Store(!ctl.IsKilled())
		return failJob(ctx, ctl, msg)
	}
	done := start(l)
	select {
	case <-polled:
	case <-time.After(10 * time.Second):
		t.Fatal("no poll")
	}
	l.Kill()
	close(release)
	ended(t, done)
	if ranAlive.Load() || f.count("poll") != 1 {
		t.Fatalf("job ran unkilled %v; events %q", ranAlive.Load(), f.log())
	}
}
