// SPDX-License-Identifier: Apache-2.0

package api

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/batikair/pipelines/internal/protocol"
	"github.com/batikair/pipelines/internal/server/auth"
	"github.com/batikair/pipelines/internal/server/store"
)

// streamFixture is a dispatch of a run of project platform, running on an agent with three steps,
// the API served over HTTP, and the session of a viewer of platform.
type streamFixture struct {
	*jobFixture
	srv    *httptest.Server
	reader string // session cookie value
	stop   context.CancelFunc
}

// newStreamFixture sets the stream's tick, keepalive and lifetime for the test.
func newStreamFixture(t *testing.T, tick, keepalive, life time.Duration) *streamFixture {
	t.Helper()
	oldTick, oldKeep, oldLife := streamTick, streamKeepalive, streamLife
	streamTick, streamKeepalive, streamLife = tick, keepalive, life
	t.Cleanup(func() { streamTick, streamKeepalive, streamLife = oldTick, oldKeep, oldLife })
	e, _, _ := queueEnv(t)
	r := runOf(e, nil, false)
	agent, secret := e.agent(e.regToken(store.RegToken{Name: "t", AllowedPools: []string{"linux"}}), "build-01", "linux")
	id, err := store.CreateDispatch(ctx, e.pool, store.NewDispatch{PoolID: e.poolID("linux"), RunID: &r.ID,
		Message: map[string]any{"steps": make([]any, 3)}})
	if err != nil {
		t.Fatal(err)
	}
	token, h := auth.NewJobToken()
	if _, err := e.pool.Exec(ctx, `UPDATE dispatches SET status = 'running', agent_id = $2, claimed_at = now(), started_at = now(),
		job_token_hash = $3, timeout_at = now() + interval '1 hour' WHERE id = $1`, id, agent, h); err != nil {
		t.Fatal(err)
	}
	stop, cancel := context.WithCancel(ctx)
	e.s.opts.PollStop = stop
	srv := httptest.NewServer(e.s)
	t.Cleanup(srv.Close)
	t.Cleanup(cancel) // runs before srv.Close, which waits for the open streams
	return &streamFixture{jobFixture: &jobFixture{env: e.env, sealer: e.sealer, secret: secret, id: id, token: token}, srv: srv,
		reader: e.session(e.user("reader", store.Assignment{Role: "viewer", Project: "platform"})), stop: cancel}
}

func (f *streamFixture) path() string { return fmt.Sprintf("/api/dispatches/%d/logs?stream=1", f.id) }

// lines stores lines 1 to n of step with the text "s:l".
func (f *streamFixture) lines(step, n int) {
	f.t.Helper()
	if _, err := f.pool.Exec(ctx, `INSERT INTO log_lines (dispatch_id, step_seq, line_no, ts, text)
		SELECT $1, $2::integer, n, '2026-10-20T08:41:09.002Z', $2::integer || ':' || n FROM generate_series(1, $3) n`, f.id, step, n); err != nil {
		f.t.Fatal(err)
	}
}

func (f *streamFixture) finish() {
	f.t.Helper()
	if _, err := f.pool.Exec(ctx, "UPDATE dispatches SET status = 'finished', result = 'Succeeded', finished_at = now() WHERE id = $1", f.id); err != nil {
		f.t.Fatal(err)
	}
}

// sseStream reads one open stream event by event.
type sseStream struct {
	t    *testing.T
	resp *http.Response
	r    *bufio.Reader
}

// open opens the stream at path with the session cookie and headers, and reads its first block.
func (f *streamFixture) open(path, cookie string, headers map[string]string) *sseStream {
	f.t.Helper()
	s, err := f.dial(path, cookie, headers)
	if err != nil {
		f.t.Fatal(err)
	}
	return s
}

// dial is open for any goroutine: it returns an error where open fails the test.
func (f *streamFixture) dial(path, cookie string, headers map[string]string) (*sseStream, error) {
	c, cancel := context.WithTimeout(ctx, 20*time.Second)
	f.t.Cleanup(cancel)
	hr, _ := http.NewRequestWithContext(c, "GET", f.srv.URL+path, nil)
	hr.AddCookie(&http.Cookie{Name: auth.CookieName, Value: cookie})
	for k, v := range headers {
		hr.Header.Set(k, v)
	}
	resp, err := f.srv.Client().Do(hr)
	if err != nil {
		return nil, err
	}
	f.t.Cleanup(func() { resp.Body.Close() })
	if resp.StatusCode != http.StatusOK || resp.Header.Get("Content-Type") != "text/event-stream" ||
		resp.Header.Get("Cache-Control") != "no-store" || resp.Header.Get("X-Accel-Buffering") != "no" {
		b, _ := io.ReadAll(resp.Body)
		return nil, fmt.Errorf("stream answer %d %v: %s", resp.StatusCode, resp.Header, b)
	}
	s := &sseStream{t: f.t, resp: resp, r: bufio.NewReader(resp.Body)}
	if got, err := s.read(); err != nil || got != "retry: 2000" {
		return nil, fmt.Errorf("first block %q, %v", got, err)
	}
	return s, nil
}

// next returns the next block of lines without its blank line, or "EOF" when the stream closed.
func (s *sseStream) next() string {
	s.t.Helper()
	b, err := s.read()
	if err != nil {
		s.t.Fatal(err)
	}
	return b
}

func (s *sseStream) read() (string, error) {
	var lines []string
	for {
		l, err := s.r.ReadString('\n')
		if err == io.EOF && l == "" && len(lines) == 0 {
			return "EOF", nil
		}
		if err != nil {
			return "", fmt.Errorf("read stream: %w after %q", err, lines)
		}
		if l == "\n" {
			return strings.Join(lines, "\n"), nil
		}
		lines = append(lines, strings.TrimSuffix(l, "\n"))
	}
}

// logID returns the id of a log block, or "" for another block.
func logID(block string) string {
	if id, ok := strings.CutPrefix(block, "event: log\nid: "); ok {
		return id[:strings.IndexByte(id, '\n')]
	}
	return ""
}

// until reads log blocks up to and including the one with id last, and returns their ids.
func (s *sseStream) until(last string) []string {
	s.t.Helper()
	var ids []string
	for {
		b := s.next()
		id := logID(b)
		if id == "" {
			s.t.Fatalf("block %q before %s, after %v", b, last, ids)
		}
		ids = append(ids, id)
		if id == last {
			return ids
		}
	}
}

// TestLogStreamResume covers AE4 and R41: a stream that drops after 3:41 resumes at 3:42 from
// Last-Event-ID or ?after=, with no line repeated or skipped; the header wins over ?after=.
func TestLogStreamResume(t *testing.T) {
	f := newStreamFixture(t, 20*time.Millisecond, time.Minute, time.Minute)
	f.lines(1, 2)
	f.lines(3, 45)
	var want []string
	for _, s := range []struct{ step, n int }{{1, 2}, {3, 45}} {
		for l := 1; l <= s.n; l++ {
			want = append(want, fmt.Sprintf("%d:%d", s.step, l))
		}
	}

	first := f.open(f.path(), f.reader, nil)
	got := first.until("3:41")
	first.resp.Body.Close() // the stream drops
	got = append(got, f.open(f.path(), f.reader, map[string]string{"Last-Event-ID": "3:41"}).until("3:45")...)
	if strings.Join(got, " ") != strings.Join(want, " ") {
		t.Fatalf("lines across the reconnect %v, want %v", got, want)
	}

	if got := f.open(f.path()+"&after=3:41", f.reader, nil).next(); got !=
		`event: log`+"\nid: 3:42\n"+`data: {"stepSeq":3,"lineNo":42,"ts":"2026-10-20T08:41:09.002Z","text":"3:42"}` {
		t.Fatalf("after=3:41: %q", got)
	}
	if got := logID(f.open(f.path()+"&after=3:41", f.reader, map[string]string{"Last-Event-ID": "3:43"}).next()); got != "3:44" {
		t.Fatalf("header and after=: first line %s, want 3:44", got)
	}
	for _, h := range []map[string]string{{"Last-Event-ID": "x"}, {"Last-Event-ID": "3:0"}} {
		if got := f.do(req{method: "GET", path: f.path(), cookie: f.reader, headers: h}); got.Code != http.StatusBadRequest || got.code() != "bad_request" {
			t.Errorf("%v: %d %s", h, got.Code, got.Body.String())
		}
	}
}

// TestLogStreamLive covers R30 and R41: lines an agent sends while the stream is open arrive in
// order, then the step record, then end once the dispatch completes, and the stream closes.
func TestLogStreamLive(t *testing.T) {
	f := newStreamFixture(t, 20*time.Millisecond, time.Minute, time.Minute)
	s := f.open(f.path(), f.reader, nil)
	at := time.Date(2026, 10, 20, 8, 41, 9, 2e6, time.UTC)
	f.post("logs", f.token, protocol.LogBatch{StepSeq: 1, FromLine: 1, Lines: []protocol.LogLine{{TS: at, Text: "Cloning"}, {TS: at, Text: "Done"}}}).
		want(http.StatusNoContent)
	f.post("timeline", f.token, []protocol.TimelineRecord{{Seq: 1, Name: "Checkout", Status: protocol.StepCompleted,
		Result: protocol.Succeeded}}).want(http.StatusNoContent)
	f.post("complete", f.token, protocol.CompleteRequest{Result: protocol.Succeeded}).want(http.StatusNoContent)
	var got []string
	for b := s.next(); b != "EOF"; b = s.next() {
		got = append(got, b)
	}
	want := []string{
		"event: log\nid: 1:1\n" + `data: {"stepSeq":1,"lineNo":1,"ts":"2026-10-20T08:41:09.002Z","text":"Cloning"}`,
		"event: log\nid: 1:2\n" + `data: {"stepSeq":1,"lineNo":2,"ts":"2026-10-20T08:41:09.002Z","text":"Done"}`,
		"event: step\n" + `data: {"seq":1,"name":"Checkout","kind":"task","status":"completed","result":"Succeeded"}`,
		"event: end\n" + `data: {"status":"completed","result":"Succeeded"}`,
	}
	if strings.Join(got, "\n\n") != strings.Join(want, "\n\n") {
		t.Fatalf("events\n%s\nwant\n%s", strings.Join(got, "\n\n"), strings.Join(want, "\n\n"))
	}
}

// TestLogStreamQuietHTTP2: over HTTP/2 a stream that stays quiet past the write deadline is not
// reset, so its end still arrives.
func TestLogStreamQuietHTTP2(t *testing.T) {
	f := newStreamFixture(t, 20*time.Millisecond, time.Minute, time.Minute)
	old := streamWrite
	streamWrite = 100 * time.Millisecond
	t.Cleanup(func() { streamWrite = old })
	srv := httptest.NewUnstartedServer(f.s)
	srv.EnableHTTP2 = true
	srv.StartTLS()
	t.Cleanup(srv.Close)
	f.srv = srv
	s := f.open(f.path(), f.reader, nil)
	if s.resp.ProtoMajor != 2 {
		t.Fatalf("stream over %s, want HTTP/2", s.resp.Proto)
	}
	time.Sleep(400 * time.Millisecond)
	f.post("complete", f.token, protocol.CompleteRequest{Result: protocol.Succeeded}).want(http.StatusNoContent)
	var last string
	for b := s.next(); b != "EOF"; b = s.next() {
		last = b
	}
	if !strings.HasPrefix(last, "event: end\n") {
		t.Fatalf("last event %q, want end", last)
	}
}

// TestLogStreamBacklog: a finished dispatch's 450 lines arrive in full and in order before end.
func TestLogStreamBacklog(t *testing.T) {
	f := newStreamFixture(t, 20*time.Millisecond, time.Minute, time.Minute)
	f.lines(2, 450)
	f.finish()
	s := f.open(f.path(), f.reader, nil)
	for l := 1; l <= 450; l++ {
		if got := logID(s.next()); got != fmt.Sprintf("2:%d", l) {
			t.Fatalf("line %d: id %q", l, got)
		}
	}
	if got := s.next(); got != "event: end\n"+`data: {"status":"completed","result":"Succeeded"}` {
		t.Fatalf("after the backlog %q", got)
	}
	if got := s.next(); got != "EOF" {
		t.Fatalf("after end %q", got)
	}
}

// TestLogStreamGates covers R42: an outsider gets the paged route's JSON 404 and no session gets
// the JSON 401, before any stream byte.
func TestLogStreamGates(t *testing.T) {
	f := newStreamFixture(t, 20*time.Millisecond, time.Minute, time.Minute)
	outsider := f.session(f.user("outsider", store.Assignment{Role: "admin", Project: "other"}))
	paged := f.do(req{method: "GET", path: fmt.Sprintf("/api/dispatches/%d/logs", f.id), cookie: outsider}).want(http.StatusNotFound)
	got := f.do(req{method: "GET", path: f.path(), cookie: outsider}).want(http.StatusNotFound)
	if got.Body.String() != paged.Body.String() || got.Header().Get("Content-Type") != "application/json" {
		t.Fatalf("outsider: %v %s", got.Header(), got.Body.String())
	}
	if got := f.do(req{method: "GET", path: f.path()}); got.Code != http.StatusUnauthorized || got.code() != "unauthorized" {
		t.Fatalf("no session: %d %s", got.Code, got.Body.String())
	}
}

// TestLogStreamEnds: PollStop and the lifetime each close a running dispatch's stream with no end
// event, and a silent stream sends a keepalive comment.
func TestLogStreamEnds(t *testing.T) {
	f := newStreamFixture(t, 20*time.Millisecond, 100*time.Millisecond, 400*time.Millisecond)
	s := f.open(f.path(), f.reader, nil)
	if got := s.next(); got != ": keepalive" {
		t.Fatalf("silent stream sent %q", got)
	}
	start := time.Now()
	for b := s.next(); b != "EOF"; b = s.next() {
		if b != ": keepalive" {
			t.Fatalf("before the lifetime ended: %q", b)
		}
	}
	if d := time.Since(start); d > 2*time.Second {
		t.Fatalf("lifetime ended the stream after %v", d)
	}

	streamLife = time.Minute
	s = f.open(f.path(), f.reader, nil)
	f.stop()
	for b := s.next(); b != "EOF"; b = s.next() {
		if b != ": keepalive" {
			t.Fatalf("after PollStop: %q", b)
		}
	}
}

// TestLogStreamLoad covers TD-87's risk: one signed-in user holds the full cap of open streams on
// a pool of the production default size, an agent heartbeat and a log write still answer within
// 1 s, and one stream more is 503.
func TestLogStreamLoad(t *testing.T) {
	f := newStreamFixture(t, time.Second, 15*time.Second, time.Minute)
	if got, want := f.pool.Config().MaxConns, int32(max(4, runtime.NumCPU())); got != want {
		t.Fatalf("test pool of %d connections, production default %d", got, want)
	}
	start := time.Now()
	var wg sync.WaitGroup
	var failed atomic.Int32
	sem := make(chan struct{}, 50)
	for range streamCap {
		wg.Go(func() {
			sem <- struct{}{}
			defer func() { <-sem }()
			if _, err := f.dial(f.path(), f.reader, nil); err != nil && failed.Add(1) == 1 {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	if t.Failed() {
		t.FailNow()
	}
	t.Logf("%d streams open after %v on a pool of %d connections", streamCap, time.Since(start), f.pool.Config().MaxConns)
	var heartbeat, write time.Duration
	for i := range 3 {
		start := time.Now()
		f.heartbeat(f.secret, protocol.HeartbeatRequest{Status: protocol.StatusBusy, DispatchID: &f.id}).want(http.StatusOK)
		heartbeat = max(heartbeat, time.Since(start))
		start = time.Now()
		f.post("logs", f.token, protocol.LogBatch{StepSeq: 1, FromLine: i + 1, Lines: []protocol.LogLine{{TS: time.Now(), Text: "x"}}}).
			want(http.StatusNoContent)
		write = max(write, time.Since(start))
		time.Sleep(700 * time.Millisecond)
	}
	t.Logf("slowest heartbeat %v, slowest log write %v", heartbeat, write)
	if heartbeat > time.Second || write > time.Second {
		t.Fatalf("with %d streams open a heartbeat took %v and a log write %v", streamCap, heartbeat, write)
	}
	if got := f.do(req{method: "GET", path: f.path(), cookie: f.reader}); got.Code != http.StatusServiceUnavailable || got.code() != "unavailable" {
		t.Fatalf("stream %d: %d %s", streamCap+1, got.Code, got.Body.String())
	}
}

// TestLogStreamInitFinalize covers ADR 0026: the lines and step records of seq 0 (init) and steps+1
// (finalize) reach the stream, in step order, with their kinds, and a resume from 0:2 continues at 0:3.
func TestLogStreamInitFinalize(t *testing.T) {
	f := newStreamFixture(t, 20*time.Millisecond, time.Minute, time.Minute)
	at := time.Date(2026, 10, 20, 8, 41, 9, 2e6, time.UTC)
	f.post("logs", f.token, protocol.LogBatch{StepSeq: 0, FromLine: 1, Lines: []protocol.LogLine{{TS: at, Text: "a"}, {TS: at, Text: "b"}, {TS: at, Text: "c"}}}).
		want(http.StatusNoContent)
	f.post("logs", f.token, protocol.LogBatch{StepSeq: 4, FromLine: 1, Lines: []protocol.LogLine{{TS: at, Text: "z"}}}).want(http.StatusNoContent)
	f.post("timeline", f.token, []protocol.TimelineRecord{{Seq: 0, Name: "Initialize job", Kind: protocol.KindInit, Status: protocol.StepCompleted, Result: protocol.Succeeded},
		{Seq: 4, Name: "Finalize job", Kind: protocol.KindFinalize, Status: protocol.StepRunning}}).want(http.StatusNoContent)
	f.post("complete", f.token, protocol.CompleteRequest{Result: protocol.Succeeded}).want(http.StatusNoContent)
	var got []string
	for s := f.open(f.path(), f.reader, nil); ; {
		b := s.next()
		if b == "EOF" {
			break
		}
		got = append(got, strings.SplitN(b, "\ndata:", 2)[0])
	}
	want := []string{"event: log\nid: 0:1", "event: log\nid: 0:2", "event: log\nid: 0:3", "event: log\nid: 4:1", "event: step", "event: step", "event: end"}
	if fmt.Sprint(got) != fmt.Sprint(want) {
		t.Fatalf("events %q, want %q", got, want)
	}
	if got := logID(f.open(f.path(), f.reader, map[string]string{"Last-Event-ID": "0:2"}).next()); got != "0:3" {
		t.Fatalf("resume after 0:2 at %s", got)
	}
}
