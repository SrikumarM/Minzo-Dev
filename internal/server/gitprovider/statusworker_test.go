// SPDX-License-Identifier: Apache-2.0

package gitprovider

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/batikair/pipelines/internal/server/store"
)

// deliveryEnv is a statusEnv with a status worker whose host calls go to answer.
type deliveryEnv struct {
	*statusEnv
	w      *StatusWorker
	mu     sync.Mutex
	posts  []hostPost
	answer func(*http.Request) (*http.Response, error) // 201 when nil
}

// hostPost is one post the host received.
type hostPost struct {
	url  string
	body map[string]any
}

func newDeliveryEnv(t *testing.T, kind string) *deliveryEnv {
	t.Helper()
	e := &deliveryEnv{statusEnv: newStatusEnv(t, kind)}
	e.w = NewStatusWorker(e.pool, e.sealer, &http.Client{Transport: roundTrip(e.host)}, slog.New(slog.DiscardHandler),
		StatusOptions{})
	return e
}

func (e *deliveryEnv) host(r *http.Request) (*http.Response, error) {
	var body map[string]any
	b, _ := io.ReadAll(r.Body)
	if err := json.Unmarshal(b, &body); err != nil {
		e.t.Errorf("body %s: %v", b, err)
	}
	e.mu.Lock()
	e.posts = append(e.posts, hostPost{r.URL.String(), body})
	answer := e.answer
	e.mu.Unlock()
	if answer == nil {
		return respond(http.StatusCreated, nil, ""), nil
	}
	return answer(r)
}

// respond is a host answer with status code, headers h and body.
func respond(code int, h map[string]string, body string) *http.Response {
	rec := httptest.NewRecorder()
	for k, v := range h {
		rec.Header().Set(k, v)
	}
	rec.WriteHeader(code)
	rec.WriteString(body)
	return rec.Result()
}

// answerWith makes the host answer every post with code, headers h and body.
func (e *deliveryEnv) answerWith(code int, h map[string]string, body string) {
	e.answer = func(*http.Request) (*http.Response, error) { return respond(code, h, body), nil }
}

// key is the status key of e's pipeline on commit sha for pull request pull (0: the commit).
func (e *deliveryEnv) key(sha string, pull int) store.StatusKey {
	return store.StatusKey{ConnectionID: e.conn.ID, RepositoryID: e.repo, PipelineID: e.pipeline.ID, SHA: sha,
		StatusName: e.pipeline.StatusName, PullNumber: pull}
}

// status upserts the status of commit sha for pull and returns its row id.
func (e *deliveryEnv) status(sha string, pull int, state, desc string) int64 {
	e.t.Helper()
	if _, err := store.UpsertStatus(e.ctx, e.pool, e.key(sha, pull), store.StatusValue{State: state, Description: desc,
		Link: "https://ci.example/runs/7", Ref: "feature"}); err != nil {
		e.t.Fatal(err)
	}
	var id int64
	if err := e.pool.QueryRow(e.ctx, "SELECT id FROM git_status_outbox WHERE connection_id = $1 AND sha = $2 AND pull_number = $3",
		e.conn.ID, sha, pull).Scan(&id); err != nil {
		e.t.Fatal(err)
	}
	return id
}

// deliver runs one round of the worker and reports whether a row was due.
func (e *deliveryEnv) deliver() bool {
	e.t.Helper()
	ok, err := e.w.once(e.ctx)
	if err != nil {
		e.t.Fatal(err)
	}
	return ok
}

func (e *deliveryEnv) sent() []hostPost {
	e.mu.Lock()
	defer e.mu.Unlock()
	return append([]hostPost(nil), e.posts...)
}

// deliveryRow is what a test reads of an outbox row.
type deliveryRow struct {
	delivered                     bool // delivered_version = state_version
	deliveredState, deliveredDesc string
	stopped, failed               bool // stopped_at, first_failed_at set
	lastError                     string
	dueIn                         float64 // seconds from now
	attempts                      int
}

func (e *deliveryEnv) row(id int64) deliveryRow {
	e.t.Helper()
	var r deliveryRow
	if err := e.pool.QueryRow(e.ctx, `SELECT delivered_version = state_version, delivered_state, delivered_description,
			stopped_at IS NOT NULL, first_failed_at IS NOT NULL, last_error, extract(epoch FROM due_at - now())::float8, attempts
		FROM git_status_outbox WHERE id = $1`, id).Scan(&r.delivered, &r.deliveredState, &r.deliveredDesc, &r.stopped,
		&r.failed, &r.lastError, &r.dueIn, &r.attempts); err != nil {
		e.t.Fatal(err)
	}
	return r
}

// limitedIn returns how many seconds from now connection id is rate limited; ok is false when it
// is not.
func (e *deliveryEnv) limitedIn(id int64) (secs float64, ok bool) {
	e.t.Helper()
	var s *float64
	if err := e.pool.QueryRow(e.ctx, "SELECT extract(epoch FROM rate_limited_until - now())::float8 FROM connections WHERE id = $1",
		id).Scan(&s); err != nil {
		e.t.Fatal(err)
	}
	if s == nil || *s <= 0 {
		return 0, false
	}
	return *s, true
}

func near(got, want float64) bool { return got > want-5 && got <= want+1 }

// TestStatusMSGitPullRequest covers docs/git-hosts.md section 6: an ms-git-repos pull request run
// is posted to both the pull request and the commit.
func TestStatusMSGitPullRequest(t *testing.T) {
	e := newDeliveryEnv(t, MSGit)
	commit, pull := e.status(shaA, 0, "succeeded", DescSucceeded), e.status(shaA, 7, "succeeded", DescSucceeded)
	for i, due := range []bool{true, true, false} {
		if e.deliver() != due {
			t.Fatalf("round %d: due %v, want %v", i+1, !due, due)
		}
	}
	base := "https://git.example/team/_apis/git/repositories/app/"
	posts := e.sent()
	if len(posts) != 2 || posts[0].url != base+"commits/"+shaA+"/statuses?api-version=7.1" ||
		posts[1].url != base+"pullRequests/7/statuses?api-version=7.1" {
		t.Fatalf("posts %+v", posts)
	}
	for _, p := range posts {
		if p.body["state"] != "succeeded" || p.body["description"] != DescSucceeded {
			t.Errorf("posted %v", p.body)
		}
	}
	for _, id := range []int64{commit, pull} {
		if r := e.row(id); !r.delivered || r.deliveredState != "succeeded" || r.deliveredDesc != DescSucceeded {
			t.Errorf("row %d: %+v", id, r)
		}
	}
}

// TestStatusRetry covers AE12 and the retry table of docs/git-hosts.md section 5.4: a 503 is
// retried after backoff, a Retry-After is honoured, and the next success delivers.
func TestStatusRetry(t *testing.T) {
	e := newDeliveryEnv(t, GitHub)
	id := e.status(shaA, 0, "failed", "Failed: Build")
	e.answerWith(http.StatusServiceUnavailable, nil, "")
	e.deliver()
	if r := e.row(id); r.delivered || r.stopped || !r.failed || !strings.Contains(r.lastError, "503") || !near(r.dueIn, 10) {
		t.Fatalf("after a 503: %+v", r)
	}
	if e.deliver() {
		t.Fatal("a row waiting for its backoff was posted")
	}
	if _, limited := e.limitedIn(e.conn.ID); limited {
		t.Error("a 503 rate limits the connection")
	}

	e.sql("UPDATE git_status_outbox SET due_at = now()")
	e.answerWith(http.StatusServiceUnavailable, map[string]string{"Retry-After": "120"}, "")
	e.deliver()
	if r := e.row(id); r.delivered || r.stopped || r.attempts != 2 || !near(r.dueIn, 120) {
		t.Fatalf("after a 503 with Retry-After: %+v", r)
	}

	e.sql("UPDATE git_status_outbox SET due_at = now()")
	e.answer = nil
	e.deliver()
	if r := e.row(id); !r.delivered || r.deliveredState != "failure" || len(e.sent()) != 3 {
		t.Fatalf("after a 201: %+v, %d posts", r, len(e.sent()))
	}
}

// TestStatusStop covers AE12 and docs/git-hosts.md section 5.4: a 401 stops the row with its
// error, and so do 24 hours of failures.
func TestStatusStop(t *testing.T) {
	e := newDeliveryEnv(t, GitHub)
	id := e.status(shaA, 0, "failed", "Failed: Build")
	e.answerWith(http.StatusUnauthorized, nil, `{"message":"Bad credentials"}`)
	e.deliver()
	if r := e.row(id); r.delivered || !r.stopped || !strings.Contains(r.lastError, "401 Unauthorized") {
		t.Fatalf("after a 401: %+v", r)
	}
	if e.deliver() {
		t.Fatal("a stopped row was posted")
	}

	id = e.status(shaB, 0, "failed", "Failed: Build")
	e.sql("UPDATE git_status_outbox SET first_failed_at = now() - interval '25 hours' WHERE id = $1", id)
	e.answerWith(http.StatusServiceUnavailable, nil, "")
	e.deliver()
	if r := e.row(id); r.delivered || !r.stopped || !strings.Contains(r.lastError, "24 hours") ||
		!strings.Contains(r.lastError, "503") {
		t.Fatalf("after 24 hours of failures: %+v", r)
	}
}

// TestStatusRateLimit covers docs/git-hosts.md section 5.4: a github 403 with
// x-ratelimit-remaining 0 waits for the reset and holds back the connection's other rows.
func TestStatusRateLimit(t *testing.T) {
	e := newDeliveryEnv(t, GitHub)
	id := e.status(shaA, 0, "pending", DescQueued)
	e.status(shaB, 0, "pending", DescQueued)
	reset := time.Now().Add(time.Hour).Unix()
	e.answerWith(http.StatusForbidden, map[string]string{"X-Ratelimit-Remaining": "0",
		"X-Ratelimit-Reset": strconv.FormatInt(reset, 10)}, "")
	e.deliver()
	if r := e.row(id); r.delivered || r.stopped || !near(r.dueIn, 3600) {
		t.Fatalf("after the rate limit: %+v", r)
	}
	if secs, limited := e.limitedIn(e.conn.ID); !limited || !near(secs, 3600) {
		t.Fatalf("connection limited %v for %.0f s, want until the reset", limited, secs)
	}
	if e.deliver() {
		t.Fatal("a row of a rate-limited connection was posted")
	}
}

// TestStatusGitLab covers gitlab's forward-only rule (docs/git-hosts.md section 6, AS8).
func TestStatusGitLab(t *testing.T) {
	e := newDeliveryEnv(t, GitLab)
	delivered := func(id int64, state, desc string) {
		e.sql("UPDATE git_status_outbox SET delivered_state = $2, delivered_description = $3 WHERE id = $1", id, state, desc)
	}

	id := e.status(shaA, 0, "pending", DescWaitingForApproval+"prod")
	delivered(id, "running", DescRunning)
	e.deliver()
	if p := e.sent(); len(p) != 1 || p[0].body["state"] != "running" || p[0].body["description"] != DescWaitingForApproval+"prod" {
		t.Fatalf("pending after running posted %+v", p)
	}
	if r := e.row(id); !r.delivered || r.deliveredState != "running" {
		t.Fatalf("pending after running: %+v", r)
	}

	id = e.status(shaB, 0, "running", DescRunning)
	delivered(id, "running", DescRunning)
	if !e.deliver() || len(e.sent()) != 1 {
		t.Fatalf("an equal state and description was posted: %+v", e.sent())
	}
	if r := e.row(id); !r.delivered {
		t.Fatalf("equal state: %+v", r)
	}

	id = e.status(shaC, 0, "pending", DescQueued)
	delivered(id, "pending", DescWaitingForLock+"prod")
	e.answerWith(http.StatusBadRequest, nil, `{"message":"Cannot transition status via :enqueue from :pending (Reason(s): Status cannot transition via \"enqueue\")"}`)
	e.deliver()
	if r := e.row(id); !r.delivered || r.stopped || r.deliveredDesc != DescQueued {
		t.Fatalf("a refused state change: %+v", r)
	}

	id = e.status(shaD, 0, "failed", "Failed: Build")
	e.answerWith(http.StatusBadRequest, nil, `{"message":{"ref":["is invalid"]}}`)
	e.deliver()
	if r := e.row(id); r.delivered || !r.stopped {
		t.Fatalf("another 400: %+v", r)
	}
}

// TestStatusReportingOff covers docs/git-hosts.md section 5.5: a row written before reporting was
// switched off is not posted.
func TestStatusReportingOff(t *testing.T) {
	e := newDeliveryEnv(t, GitHub)
	id := e.status(shaA, 0, "pending", DescQueued)
	e.sql("UPDATE connections SET report_status = false")
	if !e.deliver() || len(e.sent()) != 0 {
		t.Fatalf("posted %+v", e.sent())
	}
	if r := e.row(id); !r.delivered || r.deliveredState != "" {
		t.Fatalf("row %+v", r)
	}
}

// TestStatusNewerStateDuringPost covers docs/git-hosts.md section 5.4 rule 3: a state that arrives
// while the host answers stays due, and the next post sends it.
func TestStatusNewerStateDuringPost(t *testing.T) {
	e := newDeliveryEnv(t, GitHub)
	id := e.status(shaA, 0, "pending", DescQueued)
	e.answer = func(*http.Request) (*http.Response, error) {
		e.answer = nil
		e.status(shaA, 0, "running", DescRunning)
		return respond(http.StatusCreated, nil, ""), nil
	}
	e.deliver()
	if r := e.row(id); r.delivered || r.deliveredDesc != DescQueued || r.dueIn > 0 {
		t.Fatalf("after a post overtaken by a newer state: %+v", r)
	}
	e.deliver()
	if p := e.sent(); len(p) != 2 || p[1].body["description"] != DescRunning {
		t.Fatalf("posts %+v", p)
	}
	if r := e.row(id); !r.delivered || r.deliveredDesc != DescRunning {
		t.Fatalf("after the newer state's post: %+v", r)
	}
}

// TestStatusHangingHost covers KTD16: a host that hangs past the post timeout holds back its own
// connection until its row is due again, so the other connection's rows are delivered meanwhile.
func TestStatusHangingHost(t *testing.T) {
	e := newDeliveryEnv(t, GitHub)
	hang, err := store.CreateConnection(e.ctx, e.pool, store.Connection{Project: "p", Name: "hang", Kind: GitHub,
		URL: "https://hang.example", Auth: SealAuth(e.sealer, Auth{Token: testToken}), TriggerMode: "both",
		PollIntervalSeconds: 60, ReportStatus: true})
	if err != nil {
		t.Fatal(err)
	}
	repo, err := store.UpsertRepository(e.ctx, e.pool, hang.ID, "team/app")
	if err != nil {
		t.Fatal(err)
	}
	pl, err := store.CreatePipeline(e.ctx, e.pool, store.NewPipeline{Project: "p", Name: "hang", RepositoryID: repo.ID,
		DefaultBranch: "main", YAMLPath: "pipeline.yml", StatusName: "app"})
	if err != nil {
		t.Fatal(err)
	}
	var hanging []int64
	for _, sha := range []string{shaA, shaB, shaC, shaD} {
		k := store.StatusKey{ConnectionID: hang.ID, RepositoryID: repo.ID, PipelineID: pl.ID, SHA: sha, StatusName: "app"}
		if _, err := store.UpsertStatus(e.ctx, e.pool, k, store.StatusValue{State: "pending", Description: DescQueued}); err != nil {
			t.Fatal(err)
		}
		var id int64
		if err := e.pool.QueryRow(e.ctx, "SELECT id FROM git_status_outbox WHERE connection_id = $1 AND sha = $2", hang.ID,
			sha).Scan(&id); err != nil {
			t.Fatal(err)
		}
		hanging = append(hanging, id)
	}
	healthy := e.status(shaA, 0, "pending", DescQueued) // due after every hanging row
	e.answer = func(r *http.Request) (*http.Response, error) {
		if r.URL.Host == "hang.example" {
			<-r.Context().Done()
			return nil, r.Context().Err()
		}
		return respond(http.StatusCreated, nil, ""), nil
	}
	e.w.o.Timeout = 300 * time.Millisecond
	e.w.o.Idle = 10 * time.Millisecond

	ctx, cancel := context.WithCancel(e.ctx)
	done := make(chan struct{})
	go func() { e.w.Run(ctx); close(done) }()
	// Wait for the healthy row, and for every post still hanging to time out and release its row.
	held := func() bool {
		var n int
		if err := e.pool.QueryRow(e.ctx, "SELECT count(*) FROM git_status_outbox WHERE claimed_until IS NOT NULL").Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n > 0
	}
	for deadline := time.Now().Add(10 * time.Second); !e.row(healthy).delivered || held(); {
		if time.Now().After(deadline) {
			t.Fatalf("healthy row %+v; rows still claimed: %v", e.row(healthy), held())
		}
		time.Sleep(20 * time.Millisecond)
	}
	cancel()
	<-done

	tried, lastDue := 0, 0.0
	for _, id := range hanging {
		if r := e.row(id); r.attempts > 0 {
			tried, lastDue = tried+1, max(lastDue, r.dueIn)
			if r.delivered || r.stopped || !strings.Contains(r.lastError, "deadline exceeded") {
				t.Errorf("hanging row %d: %+v", id, r)
			}
		}
	}
	if tried == 0 || tried > e.w.o.Workers {
		t.Errorf("%d hanging rows tried before the healthy row, want 1 to %d", tried, e.w.o.Workers)
	}
	if secs, limited := e.limitedIn(hang.ID); !limited || secs < lastDue-1 || secs > lastDue+1 {
		t.Errorf("hanging connection limited %v for %.1f s, want until its row is due in %.1f s", limited, secs, lastDue)
	}
	if _, limited := e.limitedIn(e.conn.ID); limited {
		t.Error("the healthy connection is rate limited")
	}
}
