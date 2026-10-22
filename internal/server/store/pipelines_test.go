// SPDX-License-Identifier: Apache-2.0

package store_test

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/batikair/pipelines/internal/server/store"
	"github.com/batikair/pipelines/internal/server/store/storetest"
	"github.com/jackc/pgx/v5"
)

// mustPipeline registers p, on branch main with pipeline.yml and its name as status name unless
// p says otherwise.
func mustPipeline(t *testing.T, db store.DB, p store.NewPipeline) store.Pipeline {
	t.Helper()
	if p.DefaultBranch == "" {
		p.DefaultBranch = "main"
	}
	if p.YAMLPath == "" {
		p.YAMLPath = "pipeline.yml"
	}
	if p.StatusName == "" {
		p.StatusName = p.Name
	}
	got, err := store.CreatePipeline(ctx, db, p)
	if err != nil {
		t.Fatal(err)
	}
	return got
}

func newPipeline(project, name string, repo int64, status string) store.NewPipeline {
	return store.NewPipeline{Project: project, Name: name, RepositoryID: repo, DefaultBranch: "main",
		YAMLPath: "pipeline.yml", StatusName: status}
}

func TestCreatePipeline(t *testing.T) {
	pool := storetest.New(t)
	c := mustConnection(t, pool, "platform", "repos", "github", "https://Git.Example", "webhook")
	r := mustRepository(t, pool, c.ID, "platform/app")
	p := mustPipeline(t, pool, store.NewPipeline{Project: "platform", Name: "App", RepositoryID: r.ID,
		Variables: map[string]string{"appTier": "web"}})
	if p.Connection != "repos" || p.Repo != "platform/app" || p.DefaultBranch != "main" || p.StatusName != "App" ||
		p.Variables["appTier"] != "web" || p.Project != "platform" {
		t.Fatalf("created %+v", p)
	}
	if _, err := store.CreatePipeline(ctx, pool, newPipeline("platform", "app", r.ID, "other")); !errors.Is(err, store.ErrConflict) {
		t.Fatalf("name in another case: err = %v", err)
	}
	mustConnection(t, pool, "payments", "repos", "github", "https://git.example", "webhook")
	if _, err := store.CreatePipeline(ctx, pool, newPipeline("payments", "x", r.ID, "x")); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("repository of another project: err = %v", err)
	}

	// The same host repository through another project's connection: the status name collides on a
	// reporting kind, in any case of host, path or name.
	other := mustConnection(t, pool, "payments", "gh", "github", "https://git.example/", "webhook")
	otherRepo := mustRepository(t, pool, other.ID, "Platform/App")
	if _, err := store.CreatePipeline(ctx, pool, newPipeline("payments", "app", otherRepo.ID, "APP")); !errors.Is(err, store.ErrConflict) {
		t.Fatalf("status name on the same host repository: err = %v", err)
	}
	mustPipeline(t, pool, newPipeline("payments", "app", otherRepo.ID, "app-payments"))

	// generic-git reports no status, so it never collides.
	gg := mustConnection(t, pool, "payments", "gg", "generic-git", "https://git.example", "webhook")
	ggRepo := mustRepository(t, pool, gg.ID, "platform/app")
	mustPipeline(t, pool, newPipeline("payments", "gg-1", ggRepo.ID, "App"))
	mustPipeline(t, pool, newPipeline("payments", "gg-2", ggRepo.ID, "App"))

	if ps, err := store.ListPipelines(ctx, pool, "payments", 0, 10); err != nil || len(ps) != 3 {
		t.Fatalf("payments pipelines %+v, %v", ps, err)
	}
}

func TestPipelineByName(t *testing.T) {
	pool := storetest.New(t)
	c := mustConnection(t, pool, "platform", "repos", "github", "https://git.example", "webhook")
	p := mustPipeline(t, pool, store.NewPipeline{Project: "platform", Name: "Orders-API", RepositoryID: mustRepository(t, pool, c.ID, "platform/app").ID})
	mustProject(t, pool, "payments")
	if got, err := store.PipelineByName(ctx, pool, "platform", "orders-api"); err != nil || got.ID != p.ID {
		t.Fatalf("by name in another case: %+v, %v", got, err)
	}
	if _, err := store.PipelineByName(ctx, pool, "payments", "Orders-API"); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("another project: err = %v", err)
	}
}

// TestLockPipelineLetsReferencesIn covers KTD15: while run creation holds the pipeline lock, an
// insert that only references the pipeline, such as a counter row, does not wait for it.
func TestLockPipelineLetsReferencesIn(t *testing.T) {
	pool := storetest.New(t)
	p := runPipeline(t, pool)
	tx, err := pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback(ctx)
	if _, err := store.LockPipeline(ctx, tx, p.ID); err != nil {
		t.Fatal(err)
	}
	wait, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	if _, err := pool.Exec(wait, "INSERT INTO pipeline_counters (pipeline_id, prefix, value) VALUES ($1, 'v', 1)", p.ID); err != nil {
		t.Fatalf("insert referencing the locked pipeline: %v", err)
	}
	// Another run creation still waits for the lock.
	second, cancel2 := context.WithTimeout(ctx, 500*time.Millisecond)
	defer cancel2()
	if err := store.InTx(second, pool, func(tx pgx.Tx) error {
		_, err := store.LockPipeline(second, tx, p.ID)
		return err
	}); err == nil {
		t.Fatal("a second LockPipeline did not wait")
	}
}

func TestRules(t *testing.T) {
	pool := storetest.New(t)
	c := mustConnection(t, pool, "platform", "repos", "github", "https://git.example", "webhook")
	app := mustRepository(t, pool, c.ID, "platform/app")
	lib := mustRepository(t, pool, c.ID, "platform/lib")
	p := mustPipeline(t, pool, store.NewPipeline{Project: "platform", Name: "app", RepositoryID: app.ID})
	q := mustPipeline(t, pool, store.NewPipeline{Project: "platform", Name: "lib", RepositoryID: lib.ID})

	if r, err := store.RulesOf(ctx, pool, p.ID); err != nil || r.SHA != "" || r.Rules != nil {
		t.Fatalf("never read: %+v, %v", r, err)
	}
	if err := store.SetRules(ctx, pool, p.ID, "a", map[string]any{"schedules": []string{"0 2 * * *"}}, []int64{lib.ID}); err != nil {
		t.Fatal(err)
	}
	if err := store.SetRulesError(ctx, pool, p.ID, "b", "pipeline.yml:3:1: bad"); err != nil {
		t.Fatal(err)
	}
	r, err := store.RulesOf(ctx, pool, p.ID)
	var rules map[string][]string
	if err != nil || json.Unmarshal(r.Rules, &rules) != nil || rules["schedules"][0] != "0 2 * * *" || r.SHA != "b" ||
		r.Error != "pipeline.yml:3:1: bad" || len(r.RepositoryIDs) != 1 {
		t.Fatalf("after a failed read: %+v, %v", r, err)
	}
	if got, _ := store.PipelineByID(ctx, pool, p.ID); got.RulesError != r.Error {
		t.Fatalf("pipeline shows rules error %q", got.RulesError)
	}
	all, err := store.ListRules(ctx, pool)
	if err != nil || len(all) != 1 || all[0].PipelineID != p.ID {
		t.Fatalf("all rules %+v, %v", all, err)
	}

	// A change of lib concerns lib's own pipeline and the one whose repository trigger names it.
	ps, err := store.PipelinesForRepository(ctx, pool, lib.ID)
	if err != nil || len(ps) != 2 || ps[0].ID != p.ID || ps[1].ID != q.ID {
		t.Fatalf("pipelines for lib %+v, %v", ps, err)
	}
	if ps, _ := store.PipelinesForRepository(ctx, pool, app.ID); len(ps) != 1 || ps[0].ID != p.ID {
		t.Fatalf("pipelines for app %+v", ps)
	}
}
