// SPDX-License-Identifier: Apache-2.0

package store_test

import (
	"errors"
	"testing"
	"time"

	"github.com/batikair/pipelines/internal/server/store"
	"github.com/batikair/pipelines/internal/server/store/storetest"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// mustConnection creates connection name of kind in project, creating the project when missing.
func mustConnection(t *testing.T, db store.DB, project, name, kind, url, mode string) store.Connection {
	t.Helper()
	if _, err := store.CreateProject(ctx, db, project); err != nil && !errors.Is(err, store.ErrConflict) {
		t.Fatal(err)
	}
	c, err := store.CreateConnection(ctx, db, store.Connection{Project: project, Name: name, Kind: kind, URL: url,
		Auth: []byte("sealed-auth"), TriggerMode: mode, PollIntervalSeconds: 60})
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func mustRepository(t *testing.T, db store.DB, conn int64, path string) store.Repository {
	t.Helper()
	r, err := store.UpsertRepository(ctx, db, conn, path)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func updateConnection(t *testing.T, pool *pgxpool.Pool, c store.Connection) error {
	t.Helper()
	return store.InTx(ctx, pool, func(tx pgx.Tx) error { return store.UpdateConnection(ctx, tx, c) })
}

func TestConnectionNames(t *testing.T) {
	pool := storetest.New(t)
	c := mustConnection(t, pool, "platform", "Repos", "github", "https://git.example", "webhook")
	if _, err := store.CreateConnection(ctx, pool, store.Connection{Project: "platform", Name: "repos", Kind: "github",
		URL: "https://git.example", Auth: []byte("x"), TriggerMode: "webhook", PollIntervalSeconds: 60}); !errors.Is(err, store.ErrConflict) {
		t.Fatalf("same name in another case: err = %v", err)
	}
	mustConnection(t, pool, "payments", "repos", "github", "https://git.example", "webhook") // other project
	if _, err := store.CreateConnection(ctx, pool, store.Connection{Project: "nope", Name: "x", Kind: "github",
		URL: "https://git.example", Auth: []byte("x"), TriggerMode: "webhook", PollIntervalSeconds: 60}); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("missing project: err = %v", err)
	}
	got, err := store.ConnectionByName(ctx, pool, "platform", "REPOS")
	if err != nil || got.ID != c.ID || string(got.Auth) != "sealed-auth" || got.WebhookSecret != nil || got.Poll.LastResult != nil {
		t.Fatalf("by name: %+v, %v", got, err)
	}
	only, err := store.ListConnections(ctx, pool, store.Visibility{Global: "none", Projects: map[string]string{"payments": "all"}}, 0, 10)
	if err != nil || len(only) != 1 || only[0].Project != "payments" {
		t.Fatalf("payments only: %+v, %v", only, err)
	}
}

// TestRepositoryPathKeys: paths differing in case are one repository except on generic-git, and
// two connections to one host repository get two repositories, so two mirrors.
func TestRepositoryPathKeys(t *testing.T) {
	pool := storetest.New(t)
	gh := mustConnection(t, pool, "platform", "gh", "github", "https://git.example", "webhook")
	gh2 := mustConnection(t, pool, "platform", "gh2", "github", "https://git.example", "webhook")
	gg := mustConnection(t, pool, "platform", "gg", "generic-git", "https://git.example", "webhook")

	a := mustRepository(t, pool, gh.ID, "Platform/App.git")
	if b := mustRepository(t, pool, gh.ID, "/platform/app/"); b.ID != a.ID || b.Path != "Platform/App.git" || b.PathKey != "platform/app" {
		t.Fatalf("github: %+v and %+v, want one repository", a, b)
	}
	if other := mustRepository(t, pool, gh2.ID, "platform/app"); other.ID == a.ID {
		t.Fatal("two connections share a repository")
	}
	if x, y := mustRepository(t, pool, gg.ID, "Platform/App"), mustRepository(t, pool, gg.ID, "platform/app"); x.ID == y.ID {
		t.Fatal("generic-git: paths differing in case are one repository")
	}
	for _, p := range []string{"PLATFORM/APP.git", "platform/app.GIT"} {
		if got, err := store.RepositoryByPath(ctx, pool, gh.ID, p); err != nil || got.ID != a.ID {
			t.Fatalf("by path %q: %+v, %v", p, got, err)
		}
	}
	if x, y := mustRepository(t, pool, gg.ID, "team/app.git"), mustRepository(t, pool, gg.ID, "team/app.GIT"); x.ID == y.ID {
		t.Fatal("generic-git: .GIT was stripped like .git")
	}
	if _, err := store.RepositoryByPath(ctx, pool, gh.ID, "platform/other"); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("unknown path: err = %v", err)
	}
	if _, err := store.UpsertRepository(ctx, pool, 999, "x"); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("missing connection: err = %v", err)
	}
}

func pollRow(t *testing.T, db store.DB, repo int64) (exists, refs, pulls bool) {
	t.Helper()
	err := db.QueryRow(ctx, "SELECT baselined, pulls_baselined FROM repo_poll_state WHERE repository_id = $1",
		repo).Scan(&refs, &pulls)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, false, false
	}
	if err != nil {
		t.Fatal(err)
	}
	return true, refs, pulls
}

func TestSyncPollSet(t *testing.T) {
	pool := storetest.New(t)
	c := mustConnection(t, pool, "platform", "repos", "github", "https://git.example", "poll")
	own := mustRepository(t, pool, c.ID, "platform/app")
	lib := mustRepository(t, pool, c.ID, "platform/lib")
	unused := mustRepository(t, pool, c.ID, "platform/unused")
	p := mustPipeline(t, pool, store.NewPipeline{Project: "platform", Name: "app", RepositoryID: own.ID})
	if err := store.SetRules(ctx, pool, p.ID, "a", map[string]any{}, []int64{lib.ID}); err != nil {
		t.Fatal(err)
	}
	sync := func() {
		t.Helper()
		if err := store.SyncPollSet(ctx, pool); err != nil {
			t.Fatal(err)
		}
	}
	sync()
	for _, r := range []store.Repository{own, lib} {
		if in, refs, pulls := pollRow(t, pool, r.ID); !in || refs || pulls {
			t.Fatalf("%s: in poll set %v, baselined %v, %v; want true, false", r.Path, in, refs, pulls)
		}
	}
	if in, _, _ := pollRow(t, pool, unused.ID); in {
		t.Fatal("a repository no pipeline uses is polled")
	}

	// A baselined repository stays baselined while the mode moves between poll and both.
	if err := store.FinishPoll(ctx, pool, own.ID, store.PollResult{Result: "baseline", Next: time.Minute,
		Baselined: true, PullsBaselined: true}); err != nil {
		t.Fatal(err)
	}
	c.TriggerMode = "both"
	if err := updateConnection(t, pool, c); err != nil {
		t.Fatal(err)
	}
	sync()
	if in, refs, pulls := pollRow(t, pool, own.ID); !in || !refs || !pulls {
		t.Fatalf("after poll to both: in %v, baselined %v, %v", in, refs, pulls)
	}

	// webhook leaves the poll set; coming back starts unbaselined.
	c.TriggerMode = "webhook"
	if err := updateConnection(t, pool, c); err != nil {
		t.Fatal(err)
	}
	sync()
	if in, _, _ := pollRow(t, pool, own.ID); in {
		t.Fatal("webhook mode is still polled")
	}
	c.TriggerMode = "poll"
	if err := updateConnection(t, pool, c); err != nil {
		t.Fatal(err)
	}
	sync()
	if in, refs, pulls := pollRow(t, pool, own.ID); !in || refs || pulls {
		t.Fatalf("back to poll: in %v, baselined %v, %v; want true, false", in, refs, pulls)
	}
}

// TestPolls covers the claim (lease, rate limit) and the pollState summary.
func TestPolls(t *testing.T) {
	pool := storetest.New(t)
	c := mustConnection(t, pool, "platform", "repos", "github", "https://git.example", "poll")
	a := mustRepository(t, pool, c.ID, "platform/a")
	b := mustRepository(t, pool, c.ID, "platform/b")
	for _, r := range []store.Repository{a, b} {
		mustPipeline(t, pool, store.NewPipeline{Project: "platform", Name: r.Path[9:], RepositoryID: r.ID})
	}
	if err := store.SyncPollSet(ctx, pool); err != nil {
		t.Fatal(err)
	}

	first, err := store.ClaimPoll(ctx, pool, time.Minute)
	if err != nil || first.Baselined {
		t.Fatalf("claim: %+v, %v", first, err)
	}
	second, err := store.ClaimPoll(ctx, pool, time.Minute)
	if err != nil || second.Repository.ID == first.Repository.ID {
		t.Fatalf("second claim: %+v, %v; want the other repository", second, err)
	}
	if _, err := store.ClaimPoll(ctx, pool, time.Minute); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("both held: err = %v", err)
	}
	if err := store.FinishPoll(ctx, pool, a.ID, store.PollResult{Result: "unchanged", ETag: `W/"1"`}); err != nil {
		t.Fatal(err)
	}
	if err := store.FinishPoll(ctx, pool, b.ID, store.PollResult{Result: "error", Error: "ls-remote: 403"}); err != nil {
		t.Fatal(err)
	}

	got, _ := store.ConnectionByID(ctx, pool, c.ID)
	if s := got.Poll; s.LastPollAt == nil || s.NextPollAt == nil || s.LastResult == nil || *s.LastResult != "error" ||
		s.LastError == nil || *s.LastError != "platform/b: ls-remote: 403" {
		t.Fatalf("poll state %+v", s)
	}

	// Due again, but the connection is rate limited.
	if err := store.RateLimitConnection(ctx, pool, c.ID, time.Hour); err != nil {
		t.Fatal(err)
	}
	if _, err := store.ClaimPoll(ctx, pool, time.Minute); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("rate limited: err = %v", err)
	}
	pool.Exec(ctx, "UPDATE connections SET rate_limited_until = now() - interval '1 second'")
	job, err := store.ClaimPoll(ctx, pool, time.Minute)
	if err != nil || job.Repository.ID != a.ID || job.ETag != `W/"1"` {
		t.Fatalf("after the limit: %+v, %v", job, err)
	}
}

func TestUpdateAndDeleteConnection(t *testing.T) {
	pool := storetest.New(t)
	c := mustConnection(t, pool, "platform", "repos", "github", "https://old.example", "poll")
	r := mustRepository(t, pool, c.ID, "platform/app")
	mustPipeline(t, pool, store.NewPipeline{Project: "platform", Name: "app", RepositoryID: r.ID, StatusName: "app"})
	store.SyncPollSet(ctx, pool)
	store.FinishPoll(ctx, pool, r.ID, store.PollResult{Result: "baseline", Baselined: true, PullsBaselined: true})

	// Another project already posts "app" to the same repository on the new host.
	other := mustConnection(t, pool, "payments", "repos", "github", "https://new.example", "webhook")
	mustPipeline(t, pool, store.NewPipeline{Project: "payments", Name: "app", StatusName: "app",
		RepositoryID: mustRepository(t, pool, other.ID, "platform/app").ID})
	c.URL = "https://new.example"
	if err := updateConnection(t, pool, c); !errors.Is(err, store.ErrConflict) {
		t.Fatalf("status key collision: err = %v", err)
	}
	if got, _ := store.ConnectionByID(ctx, pool, c.ID); got.URL != "https://old.example" {
		t.Fatalf("url changed to %s", got.URL)
	}

	c.URL = "https://third.example"
	c.WebhookSecret = []byte("sealed-secret")
	if err := updateConnection(t, pool, c); err != nil {
		t.Fatal(err)
	}
	if _, refs, pulls := pollRow(t, pool, r.ID); refs || pulls {
		t.Fatal("a new URL keeps the old baseline")
	}
	if got, _ := store.ConnectionByID(ctx, pool, c.ID); got.URL != c.URL || string(got.WebhookSecret) != "sealed-secret" {
		t.Fatalf("updated %+v", got)
	}

	if err := store.DeleteConnection(ctx, pool, c.ID); !errors.Is(err, store.ErrConflict) {
		t.Fatalf("delete in use: err = %v", err)
	}
	// A connection named only by a repository trigger is in use too.
	lib := mustConnection(t, pool, "platform", "lib", "github", "https://git.example", "webhook")
	libRepo := mustRepository(t, pool, lib.ID, "platform/lib")
	pipes, _ := store.ListPipelines(ctx, pool, "platform", store.Visibility{Global: "all"}, 0, 10)
	if err := store.SetRules(ctx, pool, pipes[0].ID, "a", map[string]any{}, []int64{libRepo.ID}); err != nil {
		t.Fatal(err)
	}
	if err := store.DeleteConnection(ctx, pool, lib.ID); !errors.Is(err, store.ErrConflict) {
		t.Fatalf("delete named by a trigger: err = %v", err)
	}
	unused := mustConnection(t, pool, "platform", "unused", "github", "https://git.example", "webhook")
	mustRepository(t, pool, unused.ID, "platform/unused")
	if err := store.DeleteConnection(ctx, pool, unused.ID); err != nil {
		t.Fatal(err)
	}
	if err := store.DeleteConnection(ctx, pool, unused.ID); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("delete again: err = %v", err)
	}
}

// TestLockConnection: a second transaction cannot lock a connection another one holds.
func TestLockConnection(t *testing.T) {
	pool := storetest.New(t)
	c := mustConnection(t, pool, "platform", "repos", "github", "https://git.example", "webhook")
	tx, err := pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback(ctx)
	if got, err := store.LockConnection(ctx, tx, c.ID); err != nil || got.ID != c.ID || got.Project != "platform" {
		t.Fatalf("lock: %+v, %v", got, err)
	}
	err = store.InTx(ctx, pool, func(tx2 pgx.Tx) error {
		if _, err := tx2.Exec(ctx, "SET LOCAL lock_timeout = '100ms'"); err != nil {
			t.Fatal(err)
		}
		_, err := store.LockConnection(ctx, tx2, c.ID)
		return err
	})
	if err == nil {
		t.Fatal("a second transaction locked the held connection")
	}
	err = store.InTx(ctx, pool, func(tx2 pgx.Tx) error { _, err := store.LockConnection(ctx, tx2, c.ID+100); return err })
	if !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("missing connection: err = %v", err)
	}
}

// TestDispatchConnections covers R25 and KTD5: the refs of a dispatch find the connections of its
// run's project by name in any case and by kind. A ref whose name now holds a connection of
// another kind, a name of another project and a dispatch without refs find none; no refs are
// stored as NULL.
func TestDispatchConnections(t *testing.T) {
	pool := storetest.New(t)
	repos := mustConnection(t, pool, "platform", "repos", "github", "https://git.example", "webhook")
	acr := mustConnection(t, pool, "platform", "ACR", "registry", "https://acr.example", "webhook")
	mustConnection(t, pool, "platform", "api", "generic-git", "https://api.example", "webhook")
	mustConnection(t, pool, "payments", "hook", "generic", "https://hook.example", "webhook")
	pl := mustPipeline(t, pool, newPipeline("platform", "app", mustRepository(t, pool, repos.ID, "platform/app").ID, "app"))
	run, err := createRun(t, pool, store.NewRun{PipelineID: pl.ID, Reason: "Manual", SourceBranch: "refs/heads/main"})
	if err != nil {
		t.Fatal(err)
	}
	p := mustPool(t, pool, "linux")
	dispatch := func(refs map[string]string) int64 {
		t.Helper()
		id, err := store.CreateDispatch(ctx, pool, store.NewDispatch{PoolID: p.ID, RunID: &run.ID, ConnectionRefs: refs})
		if err != nil {
			t.Fatal(err)
		}
		return id
	}
	with := dispatch(map[string]string{"acr": "registry", "api": "generic", "hook": "generic"})
	got, err := store.DispatchConnections(ctx, pool, with)
	if err != nil || len(got) != 1 || got["acr"].ID != acr.ID || got["acr"].Name != "ACR" || got["acr"].Kind != "registry" ||
		got["acr"].URL != "https://acr.example" || string(got["acr"].Auth) != "sealed-auth" || got["acr"].Project != "platform" {
		t.Fatalf("connections %+v, %v", got, err)
	}

	without := dispatch(map[string]string{})
	var null bool
	if err := pool.QueryRow(ctx, "SELECT connection_refs IS NULL FROM dispatches WHERE id = $1", without).Scan(&null); err != nil || !null {
		t.Fatalf("empty refs stored as NULL: %v, %v", null, err)
	}
	if got, err := store.DispatchConnections(ctx, pool, without); err != nil || len(got) != 0 {
		t.Fatalf("a dispatch without refs found %+v, %v", got, err)
	}
}
