// SPDX-License-Identifier: Apache-2.0

package runs

import (
	"context"
	"encoding/base64"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"testing"
	"time"

	"minzo.dev/minzo/internal/server/gitprovider"
	"minzo.dev/minzo/internal/server/gitprovider/gittest"
	"minzo.dev/minzo/internal/server/store"
)

// A host API that lists no pull requests, for a connection whose host cannot be reached by webhook.
type noPulls struct{ calls *[]string }

func (n noPulls) RoundTrip(r *http.Request) (*http.Response, error) {
	*n.calls = append(*n.calls, r.URL.Path+"?"+r.URL.RawQuery)
	return &http.Response{StatusCode: 200, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(`{"value":[]}`)), Request: r}, nil
}

// pollUntil runs a poller of f's database until cond holds, making every repository due first.
func (f *fixture) pollUntil(t *testing.T, calls *[]string, cond func() bool) {
	t.Helper()
	p := gitprovider.NewPoller(f.pool, f.c.Mirrors, f.c.Sealer, &http.Client{Transport: noPulls{calls}}, slog.New(slog.DiscardHandler),
		gitprovider.PollerOptions{Idle: 10 * time.Millisecond, Workers: 1})
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	done := make(chan struct{})
	go func() { p.Run(ctx); close(done) }()
	defer func() { cancel(); <-done }()
	for !cond() {
		if ctx.Err() != nil {
			t.Fatal("the poller did not get there")
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func (f *fixture) pollState(repo int64) (baselined bool, result, lastErr string) {
	f.t.Helper()
	if err := f.pool.QueryRow(ctx, `SELECT baselined, coalesce(last_result, ''), coalesce(last_error, '') FROM repo_poll_state
		WHERE repository_id = $1`, repo).Scan(&baselined, &result, &lastErr); err != nil {
		f.t.Fatal(err)
	}
	return
}

// A connection to the cloud git host in poll mode, a pipeline file with no trigger section: the first
// poll records the baseline, a later push to any branch queues an event, and the queue worker starts
// a run of that branch.
func TestMSGitPollStartsARun(t *testing.T) {
	const token = "pat0"
	f := fixtureOn(t, gittest.New(t, "Basic "+base64.StdEncoding.EncodeToString([]byte(":"+token))))
	conn := f.connection(store.Connection{Name: "azure", Kind: gitprovider.MSGit, URL: f.host.URL, TriggerMode: "poll",
		Auth: gitprovider.SealAuth(f.c.Sealer, gitprovider.Auth{Token: token})})
	repo := f.host.Repo(t, "proj/_git/app") // the host serves <org>/<project>/_git/<repo>
	repo.Commit("main", "base", map[string]string{"pipeline.yml": minimal})
	pl := f.pipeline(conn, "app", "proj/app")
	if err := store.SyncPollSet(ctx, f.pool); err != nil {
		t.Fatal(err)
	}
	var calls []string
	f.pollUntil(t, &calls, func() bool { b, r, _ := f.pollState(pl.RepositoryID); return b && r == "baseline" })
	if n := len(f.runsOf(pl.ID)); n != 0 {
		t.Fatalf("the baseline poll started %d runs", n)
	}

	feature := repo.Commit("feature/x", "work", map[string]string{"pipeline.yml": minimal})
	if _, err := f.pool.Exec(ctx, "UPDATE repo_poll_state SET next_poll_at = now()"); err != nil {
		t.Fatal(err)
	}
	// The poller records the event and then, in a later statement, the poll result: wait for both.
	f.pollUntil(t, &calls, func() bool {
		var n int
		f.pool.QueryRow(ctx, "SELECT count(*) FROM trigger_events WHERE kind = 'ref'").Scan(&n)
		_, r, _ := f.pollState(pl.RepositoryID)
		return n > 0 && r != "baseline"
	})
	if _, r, e := f.pollState(pl.RepositoryID); r != "changed" || e != "" {
		t.Fatalf("poll result %q, error %q", r, e)
	}
	drain(t, f.worker())
	if s := summary(f.runsOf(pl.ID)); s != "IndividualCI@refs/heads/feature/x@"+feature[:7]+" queued" {
		t.Fatalf("runs %s", s)
	}
}
