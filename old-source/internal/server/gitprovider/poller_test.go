// SPDX-License-Identifier: Apache-2.0

package gitprovider

import (
	"context"
	"encoding/base64"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/batikair/pipelines/internal/server/gitprovider/gittest"
)

// pollEnv is a github connection to a test host serving team/app, with a fake pull request API
// and the repository in the poll set.
type pollEnv struct {
	*recordEnv
	srv   *gittest.Server
	host  *gittest.Repo
	api   http.HandlerFunc // the pull request API; it lists none by default
	p     *Poller
	woken atomic.Int32
}

type roundTrip func(*http.Request) (*http.Response, error)

func (f roundTrip) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func newPollEnv(t *testing.T) *pollEnv {
	t.Helper()
	srv := gittest.New(t, "Basic "+base64.StdEncoding.EncodeToString([]byte("x-access-token:"+testToken)))
	e := &pollEnv{recordEnv: newRecordEnv(t, GitHub, srv.URL, Auth{Token: testToken}), srv: srv, host: srv.Repo(t, "team/app")}
	e.host.Commit("main", "first", map[string]string{"f": "1"})
	e.inPollSet(e.repo)
	e.api = func(w http.ResponseWriter, r *http.Request) { w.Write([]byte("[]")) }
	e.p = e.poller()
	return e
}

// poller returns a poller of e's database; its pull request calls go to e.api.
func (e *pollEnv) poller() *Poller {
	hc := &http.Client{Transport: roundTrip(func(r *http.Request) (*http.Response, error) {
		rec := httptest.NewRecorder()
		e.api(rec, r)
		return rec.Result(), nil
	})}
	return NewPoller(e.pool, &Mirrors{Dir: e.t.TempDir(), CAFile: e.srv.CAFile}, e.sealer, hc,
		slog.New(slog.DiscardHandler), PollerOptions{Wake: func() { e.woken.Add(1) }, Idle: 10 * time.Millisecond})
}

func (e *pollEnv) inPollSet(repo int64) {
	e.t.Helper()
	if _, err := e.pool.Exec(e.ctx, "INSERT INTO repo_poll_state (repository_id) VALUES ($1)", repo); err != nil {
		e.t.Fatal(err)
	}
}

// due makes every repository due for a poll.
func (e *pollEnv) due() {
	e.t.Helper()
	if _, err := e.pool.Exec(e.ctx, "UPDATE repo_poll_state SET next_poll_at = now()"); err != nil {
		e.t.Fatal(err)
	}
}

func (e *pollEnv) poll() bool {
	e.t.Helper()
	ok, err := e.p.once(e.ctx)
	if err != nil {
		e.t.Fatal(err)
	}
	return ok
}

type pollRow struct {
	baselined      bool
	pullsBaselined bool
	result         *string
	lastError      *string
	etag           string
	interval       *time.Duration // next poll minus last poll
}

func (e *pollEnv) state(repo int64) pollRow {
	e.t.Helper()
	var r pollRow
	var micros *int64
	err := e.pool.QueryRow(e.ctx, `SELECT baselined, pulls_baselined, last_result, last_error, etag,
			(extract(epoch FROM next_poll_at - last_poll_at) * 1000000)::bigint
		FROM repo_poll_state WHERE repository_id = $1`, repo).Scan(&r.baselined, &r.pullsBaselined, &r.result,
		&r.lastError, &r.etag, &micros)
	if err != nil {
		e.t.Fatal(err)
	}
	if micros != nil {
		d := time.Duration(*micros) * time.Microsecond
		r.interval = &d
	}
	return r
}

func (e *pollEnv) events() int {
	e.t.Helper()
	var n int
	if err := e.pool.QueryRow(e.ctx, "SELECT count(*) FROM trigger_events").Scan(&n); err != nil {
		e.t.Fatal(err)
	}
	return n
}

func listPulls(t *testing.T, pulls ...map[string]any) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v3/repos/team/app/pulls" || r.Header.Get("Authorization") != "Bearer "+testToken {
			t.Errorf("unexpected pull request call %s %v", r.URL, r.Header)
		}
		writeJSON(t, w, pulls)
	}
}

func str(p *string) string {
	if p == nil {
		return "<nil>"
	}
	return *p
}

func TestPollBaselineThenOneEvent(t *testing.T) {
	e := newPollEnv(t)
	a := e.host.Commit("main", "a", map[string]string{"f": "a"})
	tag := e.host.Tag("v1", a)
	e.api = listPulls(t, githubPR(1, false))
	if !e.poll() {
		t.Fatal("no repository was due")
	}
	if n := e.events(); n != 0 {
		t.Fatalf("the first poll queued %d events", n)
	}
	if got := e.ref("branch", mainRef); got.SHA != a {
		t.Errorf("baseline main %+v", got)
	}
	if got := e.ref("tag", "refs/tags/v1"); got.SHA != tag {
		t.Errorf("baseline tag %+v, want the tag object %s", got, tag)
	}
	if got := e.ref("pr", "1"); got.SHA != shaC || got.Target != mainRef || got.Deleted {
		t.Errorf("baseline pull request %+v", got)
	}
	if s := e.state(e.repo); !s.baselined || !s.pullsBaselined || str(s.result) != "baseline" {
		t.Fatalf("poll state %+v, result %s", s, str(s.result))
	}

	b := e.host.Commit("main", "b", map[string]string{"f": "b"})
	e.due()
	e.poll()
	evs := e.refEvents()
	if len(evs) != 1 || evs[0].Change.After != b || evs[0].Change.Before != a || e.events() != 1 {
		t.Fatalf("ref events %+v, want one of main A->B", evs)
	}
	if s := e.state(e.repo); str(s.result) != "changed" {
		t.Errorf("result %s, want changed", str(s.result))
	}
	if n := e.woken.Load(); n != 1 {
		t.Errorf("woken %d times, want once", n)
	}
}

func TestPollClosesMissingPullRequest(t *testing.T) {
	e := newPollEnv(t)
	e.api = listPulls(t, githubPR(1, false), githubPR(2, false), githubPR(3, false))
	e.poll()

	// The next list misses 2 and 3; a webhook moves 3 while the poll runs.
	list := listPulls(t, githubPR(1, false))
	e.api = func(w http.ResponseWriter, r *http.Request) {
		if o := e.record(pull(3, shaC, shaD, false)); o != Recorded {
			t.Errorf("webhook during the poll: %v", o)
		}
		list(w, r)
	}
	e.due()
	e.poll()
	if got := e.ref("pr", "2"); !got.Deleted {
		t.Errorf("pull request 2 %+v, want closed", got)
	}
	if got := e.ref("pr", "3"); got.Deleted || got.SHA != shaD {
		t.Errorf("pull request 3 %+v, want open at D", got)
	}
	if got := e.ref("pr", "1"); got.Deleted || got.SHA != shaC {
		t.Errorf("pull request 1 %+v, want open at C", got)
	}
	evs := e.refEvents()
	if len(evs) != 2 || evs[0].Change.Pull.Number != 3 || evs[1].Change.Pull.Number != 2 || !evs[1].Change.Closed {
		t.Errorf("ref events %+v, want the webhook's 3 and the close of 2", evs)
	}
}

func TestPollRateLimitHoldsTheConnection(t *testing.T) {
	e := newPollEnv(t)
	e.srv.Repo(t, "team/lib").Commit("main", "lib", map[string]string{"f": "1"})
	lib := e.repository("team/lib")
	e.inPollSet(lib)
	e.api = func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Retry-After", "3600")
		w.WriteHeader(http.StatusTooManyRequests)
	}
	if !e.poll() {
		t.Fatal("no repository was due")
	}
	if e.poll() {
		t.Fatal("the other repository of a rate-limited connection was polled")
	}
	var held bool
	if err := e.pool.QueryRow(e.ctx, "SELECT rate_limited_until > now() + interval '50 minutes' FROM connections WHERE id = $1",
		e.conn.ID).Scan(&held); err != nil || !held {
		t.Fatalf("rate_limited_until not moved: %v", err)
	}
	app, other := e.state(e.repo), e.state(lib)
	if other.result != nil {
		app, other = other, app
	}
	if str(app.result) != "rate_limited" || app.interval == nil || *app.interval < 50*time.Minute || other.result != nil {
		t.Errorf("polled %s next in %v; other %s", str(app.result), app.interval, str(other.result))
	}
}

func TestPollJitter(t *testing.T) {
	e := newPollEnv(t)
	if _, err := e.pool.Exec(e.ctx, "UPDATE connections SET poll_interval_seconds = 100"); err != nil {
		t.Fatal(err)
	}
	for _, tt := range []struct {
		rand float64
		want time.Duration
	}{{0, 90 * time.Second}, {0.5, 100 * time.Second}, {0.99, 109800 * time.Millisecond}} {
		e.p.rand = func() float64 { return tt.rand }
		e.due()
		e.poll()
		if s := e.state(e.repo); s.interval == nil || (*s.interval-tt.want).Abs() > time.Millisecond {
			t.Errorf("rand %v: next poll in %v, want %v", tt.rand, s.interval, tt.want)
		}
	}
}

func TestPollError(t *testing.T) {
	e := newPollEnv(t)
	if _, err := e.pool.Exec(e.ctx, "UPDATE connections SET auth_enc = $1", SealAuth(e.sealer, Auth{Token: "wrong"})); err != nil {
		t.Fatal(err)
	}
	e.poll()
	if s := e.state(e.repo); str(s.result) != "error" || s.lastError == nil || s.baselined {
		t.Errorf("poll state %+v, result %s, error %s", s, str(s.result), str(s.lastError))
	}
}

// A pull request list the token may not read leaves only the pull requests unbaselined: pushes
// still start runs, and the open pull requests are baselined once the list works.
func TestPollPullListFailureBaselinesRefs(t *testing.T) {
	e := newPollEnv(t)
	a := e.host.Commit("main", "a", map[string]string{"f": "a"})
	e.api = func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, `{"message": "Resource not accessible"}`, http.StatusForbidden)
	}
	e.poll()
	if s := e.state(e.repo); !s.baselined || s.pullsBaselined || str(s.result) != "error" || e.events() != 0 {
		t.Fatalf("after a baseline poll whose list failed: state %+v, result %s, %d events", s, str(s.result), e.events())
	}

	b := e.host.Commit("main", "b", map[string]string{"f": "b"})
	e.due()
	e.poll()
	evs := e.refEvents()
	if len(evs) != 1 || evs[0].Change.Before != a || evs[0].Change.After != b {
		t.Fatalf("ref events %+v, want one of main A->B", evs)
	}

	e.api = listPulls(t, githubPR(1, false))
	e.due()
	e.poll()
	if n := e.events(); n != 1 {
		t.Errorf("the list's first full read queued %d more events, want none", n-1)
	}
	if got := e.ref("pr", "1"); got.SHA != shaC || got.Deleted {
		t.Errorf("pull request 1 %+v, want stored open at C", got)
	}
	if s := e.state(e.repo); !s.pullsBaselined || str(s.result) != "baseline" {
		t.Errorf("poll state %+v, result %s", s, str(s.result))
	}
}

// A poll that read a new list but failed before recording it keeps the old ETag, so the next poll
// reads the list in full instead of getting a 304 for changes it never recorded.
func TestPollFailureKeepsETag(t *testing.T) {
	e := newPollEnv(t)
	etagged := func(etag string, after func()) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("ETag", etag)
			writeJSON(t, w, []any{githubPR(1, false)})
			after()
		}
	}
	e.api = etagged(`"v1"`, func() {})
	e.poll()
	if s := e.state(e.repo); s.etag != `"v1"` {
		t.Fatalf("etag after the baseline %q, want \"v1\"", s.etag)
	}
	e.api = etagged(`"v2"`, func() {
		if _, err := e.pool.Exec(e.ctx, "ALTER TABLE repo_refs RENAME TO repo_refs_gone"); err != nil {
			t.Error(err)
		}
	})
	e.due()
	e.poll()
	if s := e.state(e.repo); str(s.result) != "error" || s.etag != `"v1"` {
		t.Errorf("after a failed poll: result %s, etag %q; want error, \"v1\"", str(s.result), s.etag)
	}
}

func TestTwoPollersOneRepository(t *testing.T) {
	e := newPollEnv(t)
	polled := make(chan bool, 2)
	for _, p := range []*Poller{e.p, e.poller()} {
		go func() {
			ok, err := p.once(e.ctx)
			if err != nil {
				t.Error(err)
			}
			polled <- ok
		}()
	}
	if a, b := <-polled, <-polled; a == b {
		t.Errorf("polled %v and %v, want exactly one", a, b)
	}
}

func TestRunPollsUntilCancelled(t *testing.T) {
	e := newPollEnv(t)
	e.srv.Repo(t, "team/lib").Commit("main", "lib", map[string]string{"f": "1"})
	lib := e.repository("team/lib")
	e.inPollSet(lib)
	ctx, cancel := context.WithCancel(e.ctx)
	done := make(chan struct{})
	go func() { e.p.Run(ctx); close(done) }()
	for deadline := time.Now().Add(30 * time.Second); !e.state(e.repo).baselined || !e.state(lib).baselined; {
		if time.Now().After(deadline) {
			t.Fatal("Run did not poll both repositories")
		}
		time.Sleep(20 * time.Millisecond)
	}
	cancel()
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("Run did not return after cancel")
	}
}
