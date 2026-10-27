// SPDX-License-Identifier: Apache-2.0

package store_test

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/batikair/pipelines/internal/protocol"
	"github.com/batikair/pipelines/internal/server/store"
	"github.com/batikair/pipelines/internal/server/store/storetest"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

const sha1 = "1111111111111111111111111111111111111111111111111111111111111111"
const sha2 = "2222222222222222222222222222222222222222222222222222222222222222"

// publish marks and commits artifact name of dispatch k under key name/<dispatch>.
func publish(t *testing.T, pool *pgxpool.Pool, k store.JobKey, name, sha string, size int64) {
	t.Helper()
	key := artifactKey(k, name)
	if err := store.MarkUpload(ctx, pool, k, name, key, size); err != nil {
		t.Fatalf("mark %s: %v", name, err)
	}
	if created, err := store.CommitArtifact(ctx, pool, k, store.NewArtifact{Name: name, ObjectKey: key, SHA256: sha, Size: size}); err != nil || !created {
		t.Fatalf("commit %s: %v %v", name, created, err)
	}
}

func artifactKey(k store.JobKey, name string) string {
	return fmt.Sprintf("p/app/%s/%d", name, k.Dispatch)
}

// finishRun completes run with result, finished days ago.
func finishRun(t *testing.T, db store.DB, run int64, result string, days int) {
	t.Helper()
	if _, err := db.Exec(ctx, `UPDATE runs SET status = 'completed', result = $2, finished_at = now() - make_interval(days => $3)
		WHERE id = $1`, run, result, days); err != nil {
		t.Fatal(err)
	}
}

func dueAt(t *testing.T, db store.DB, key string) (time.Time, bool) {
	t.Helper()
	var due time.Time
	err := db.QueryRow(ctx, "SELECT due_at FROM object_deletions WHERE object_key = $1", key).Scan(&due)
	if errors.Is(err, pgx.ErrNoRows) {
		return due, false
	} else if err != nil {
		t.Fatal(err)
	}
	return due, true
}

func TestArtifactsImmutable(t *testing.T) {
	pool := storetest.New(t)
	run, _ := runWithJob(t, pool, "job")
	k := reporting(t, pool, &run.ID, 1)
	publish(t, pool, k, "drop", sha1, 10)

	for _, sql := range []string{"UPDATE artifacts SET sha256 = '" + sha2 + "'", "DELETE FROM artifacts", "TRUNCATE artifacts",
		"UPDATE artifacts SET pruned_at = now()"} {
		if _, err := pool.Exec(ctx, sql); err == nil || !strings.Contains(err.Error(), "artifacts are immutable") {
			t.Errorf("%s: %v", sql, err)
		}
	}

	// A rolled-back admin_prune leaves no flag on the pooled connection.
	conn, err := pool.Acquire(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Release()
	tx, err := conn.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := tx.Exec(ctx, "SELECT admin_prune($1)", run.ID); err != nil {
		t.Fatal(err)
	}
	if err := tx.Rollback(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := conn.Exec(ctx, "UPDATE artifacts SET pruned_at = now()"); err == nil {
		t.Error("update after a rolled-back admin_prune succeeded")
	}
	// Inside one transaction, the flag is off again once admin_prune returns.
	err = store.InTx(ctx, pool, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, "SELECT admin_prune($1)", -1); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, "UPDATE artifacts SET pruned_at = now()")
		return err
	})
	if err == nil {
		t.Error("update after admin_prune in the same transaction succeeded")
	}

	var keys []string
	err = store.InTx(ctx, pool, func(tx pgx.Tx) error {
		var err error
		keys, err = store.PruneRun(ctx, tx, run.ID)
		return err
	})
	if err != nil || len(keys) != 1 || keys[0] != artifactKey(k, "drop") {
		t.Fatalf("prune: %v %v", keys, err)
	}
	err = store.InTx(ctx, pool, func(tx pgx.Tx) error {
		var err error
		keys, err = store.PruneRun(ctx, tx, run.ID)
		return err
	})
	if err != nil || len(keys) != 0 {
		t.Fatalf("second prune: %v %v", keys, err)
	}
	if a, err := store.RunArtifact(ctx, pool, run.ID, "DROP"); err != nil || a.PrunedAt == nil || a.SHA256 != sha1 {
		t.Fatalf("pruned artifact: %+v %v", a, err)
	}
	if _, ok := dueAt(t, pool, artifactKey(k, "drop")); !ok {
		t.Error("pruned object not marked for deletion")
	}
}

// TestPruneFlagName keeps the trigger's escape hatch out of every other file: only admin_prune
// may set it.
func TestPruneFlagName(t *testing.T) {
	root := filepath.Join("..", "..", "..")
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || (!strings.HasSuffix(path, ".go") && !strings.HasSuffix(path, ".sql")) ||
			strings.HasSuffix(path, "0006_artifacts.sql") || strings.HasSuffix(path, "artifacts_test.go") {
			return err
		}
		b, err := os.ReadFile(path)
		if err == nil && strings.Contains(string(b), "ci.artifact_"+"prune") {
			t.Errorf("%s names the prune flag", path)
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
}

func TestRedeployCheck(t *testing.T) {
	pool := storetest.New(t)
	pl := runPipeline(t, pool)
	src, err := createRun(t, pool, store.NewRun{PipelineID: pl.ID, Reason: "Manual", SourceBranch: "refs/heads/main"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := createRun(t, pool, store.NewRun{PipelineID: pl.ID, Reason: "Redeploy", SourceBranch: "refs/heads/main"}); err == nil {
		t.Error("Redeploy without a source accepted")
	}
	if _, err := createRun(t, pool, store.NewRun{PipelineID: pl.ID, Reason: "Manual", SourceBranch: "refs/heads/main", RedeployOfRunID: src.ID}); err == nil {
		t.Error("a source without reason Redeploy accepted")
	}
	r, err := createRun(t, pool, store.NewRun{PipelineID: pl.ID, Reason: "Redeploy", SourceBranch: "refs/heads/main", RedeployOfRunID: src.ID})
	if err != nil || r.RedeployOfRunID == nil || *r.RedeployOfRunID != src.ID {
		t.Fatalf("redeploy run: %+v %v", r.RedeployOfRunID, err)
	}
}

func TestCommitArtifact(t *testing.T) {
	pool := storetest.New(t)
	run, _ := runWithJob(t, pool, "job")
	k := reporting(t, pool, &run.ID, 1)
	other := reporting(t, pool, &run.ID, 1)

	// Covers AE1.
	publish(t, pool, k, "drop", sha1, 10)
	if created, err := store.CommitArtifact(ctx, pool, k, store.NewArtifact{Name: "drop", ObjectKey: artifactKey(k, "drop"), SHA256: sha1, Size: 10}); err != nil || created {
		t.Fatalf("repeated commit: %v %v", created, err)
	}
	if _, ok := dueAt(t, pool, artifactKey(k, "drop")); ok {
		t.Error("a repeated commit left a deletion mark")
	}
	for _, c := range []struct {
		k   store.JobKey
		sha string
	}{{k, sha2}, {other, sha1}} {
		_, err := store.CommitArtifact(ctx, pool, c.k, store.NewArtifact{Name: "drop", ObjectKey: artifactKey(c.k, "drop"), SHA256: c.sha, Size: 10})
		var p *store.Published
		if !errors.As(err, &p) || p.CommittedBy != k.Dispatch {
			t.Errorf("dispatch %d sha %s: %v", c.k.Dispatch, c.sha[:4], err)
		}
	}
	for _, name := range []string{"drop", "Drop"} {
		var p *store.Published
		if err := store.MarkUpload(ctx, pool, other, name, artifactKey(other, name), 10); !errors.As(err, &p) || p.CommittedBy != k.Dispatch {
			t.Errorf("mark %s for a committed name: %v", name, err)
		}
	}

	// A commit without a live mark expires and marks the key due now.
	_, err := store.CommitArtifact(ctx, pool, k, store.NewArtifact{Name: "late", ObjectKey: artifactKey(k, "late"), SHA256: sha1, Size: 1})
	if !errors.Is(err, store.ErrExpired) {
		t.Fatalf("commit without a mark: %v", err)
	}
	if due, ok := dueAt(t, pool, artifactKey(k, "late")); !ok || time.Until(due) > time.Second {
		t.Errorf("expired key due %v %v", due, ok)
	}
	if err := store.MarkUpload(ctx, pool, k, "past", artifactKey(k, "past"), 1); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, "UPDATE object_deletions SET due_at = now() - interval '1 second' WHERE object_key = $1", artifactKey(k, "past")); err != nil {
		t.Fatal(err)
	}
	if _, err := store.CommitArtifact(ctx, pool, k, store.NewArtifact{Name: "past", ObjectKey: artifactKey(k, "past"), SHA256: sha1, Size: 1}); !errors.Is(err, store.ErrExpired) {
		t.Fatalf("commit with a due mark: %v", err)
	}

	// The deletion mark of a large upload comes due later.
	if err := store.MarkUpload(ctx, pool, k, "small", artifactKey(k, "small"), 1<<20); err != nil {
		t.Fatal(err)
	}
	if err := store.MarkUpload(ctx, pool, k, "large", artifactKey(k, "large"), 5<<30); err != nil {
		t.Fatal(err)
	}
	small, _ := dueAt(t, pool, artifactKey(k, "small"))
	large, _ := dueAt(t, pool, artifactKey(k, "large"))
	if !large.After(small.Add(20 * time.Minute)) {
		t.Errorf("due 1 MiB %v, 5 GiB %v", small, large)
	}

	// A wrong token, a finished dispatch or another agent finds nothing.
	bad := k
	bad.TokenHash = []byte("wrong")
	if err := store.MarkUpload(ctx, pool, bad, "x", "x", 1); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("wrong token: %v", err)
	}
	bad = k
	bad.Agent = other.Agent
	if _, err := store.CommitArtifact(ctx, pool, bad, store.NewArtifact{Name: "drop", ObjectKey: "x", SHA256: sha1, Size: 1}); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("other agent: %v", err)
	}
	if _, err := pool.Exec(ctx, "UPDATE dispatches SET status = 'finished', job_token_hash = NULL WHERE id = $1", other.Dispatch); err != nil {
		t.Fatal(err)
	}
	if _, err := store.JobRun(ctx, pool, other); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("finished dispatch: %v", err)
	}
	if r, err := store.JobRun(ctx, pool, k); err != nil || r.ID != run.ID {
		t.Errorf("JobRun = %d %v", r.ID, err)
	}
}

// TestCommitArtifactConcurrent: two overlapping commits from one dispatch both report success.
func TestCommitArtifactConcurrent(t *testing.T) {
	pool := storetest.New(t)
	run, _ := runWithJob(t, pool, "job")
	k := reporting(t, pool, &run.ID, 1)
	key := artifactKey(k, "drop")
	if err := store.MarkUpload(ctx, pool, k, "drop", key, 10); err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	errs := make([]error, 2)
	for i := range errs {
		wg.Go(func() {
			_, errs[i] = store.CommitArtifact(ctx, pool, k, store.NewArtifact{Name: "drop", ObjectKey: key, SHA256: sha1, Size: 10})
		})
	}
	wg.Wait()
	if errs[0] != nil || errs[1] != nil {
		t.Fatalf("commits: %v", errs)
	}
	if n := count(t, pool, "artifacts"); n != 1 {
		t.Fatalf("%d artifacts", n)
	}
}

func TestArtifactCaps(t *testing.T) {
	pool := storetest.New(t)
	run, _ := runWithJob(t, pool, "job")
	k := reporting(t, pool, &run.ID, 1)
	for i := range protocol.MaxDispatchUploads {
		if err := store.MarkUpload(ctx, pool, k, fmt.Sprint("a", i), fmt.Sprint("k", i), 1); err != nil {
			t.Fatal(err)
		}
	}
	if err := store.MarkUpload(ctx, pool, k, "one-more", "k-more", 1); !errors.Is(err, store.ErrTooLarge) || !strings.Contains(err.Error(), "uploads") {
		t.Fatalf("upload %d: %v", protocol.MaxDispatchUploads+1, err)
	}

	// The run cap: fill the run with rows of other dispatches directly.
	k2 := reporting(t, pool, &run.ID, 1)
	if _, err := pool.Exec(ctx, `INSERT INTO artifacts (run_id, dispatch_id, name, object_key, sha256, size)
		SELECT $1, $2, 'n' || i, 'key' || i, $3, 1 FROM generate_series(1, $4) i`, run.ID, k2.Dispatch, sha1, protocol.MaxRunArtifacts); err != nil {
		t.Fatal(err)
	}
	if err := store.MarkUpload(ctx, pool, k2, "last", "k-last", 1); !errors.Is(err, store.ErrTooLarge) || !strings.Contains(err.Error(), "artifacts") {
		t.Fatalf("artifact %d: %v", protocol.MaxRunArtifacts+1, err)
	}
}

// selectableRuns makes, on pipeline pl, runs: a Succeeded branch build, then a newer Succeeded
// fork pull request run, a newer redeploy of the first, and a running run.
func selectableRuns(t *testing.T, pool *pgxpool.Pool, pl store.Pipeline) (build store.Run) {
	t.Helper()
	build, err := createRun(t, pool, store.NewRun{PipelineID: pl.ID, BuildNumber: "20261020.1", Reason: "Manual", SourceBranch: "refs/heads/main"})
	if err != nil {
		t.Fatal(err)
	}
	finishRun(t, pool, build.ID, "Succeeded", 0)
	fork, err := createRun(t, pool, store.NewRun{PipelineID: pl.ID, BuildNumber: "20261020.1", Reason: "PullRequest", SourceBranch: "refs/heads/main",
		PullRequest: map[string]any{"number": 7, "isFork": true}})
	if err != nil {
		t.Fatal(err)
	}
	finishRun(t, pool, fork.ID, "Succeeded", 0)
	re, err := createRun(t, pool, store.NewRun{PipelineID: pl.ID, BuildNumber: "20261020.1", Reason: "Redeploy", SourceBranch: "refs/heads/main",
		RedeployOfRunID: build.ID})
	if err != nil {
		t.Fatal(err)
	}
	finishRun(t, pool, re.ID, "Succeeded", 0)
	if _, err := createRun(t, pool, store.NewRun{PipelineID: pl.ID, BuildNumber: "20261020.1", Reason: "Manual", SourceBranch: "refs/heads/main"}); err != nil {
		t.Fatal(err)
	}
	return build
}

// TestSelectableRuns covers AE14 and R36.
func TestSelectableRuns(t *testing.T) {
	pool := storetest.New(t)
	pl := runPipeline(t, pool)
	build := selectableRuns(t, pool, pl)
	if r, err := store.NewestSucceededRun(ctx, pool, "platform", "APP", "refs/heads/main"); err != nil || r.ID != build.ID {
		t.Errorf("NewestSucceededRun = %d %v, want %d", r.ID, err, build.ID)
	}
	if r, err := store.NewestRun(ctx, pool, pl.ID, "", []string{"Succeeded"}); err != nil || r.ID != build.ID {
		t.Errorf("NewestRun = %d %v, want %d", r.ID, err, build.ID)
	}
	if r, err := store.RunByBuildNumber(ctx, pool, pl.ID, "20261020.1"); err != nil || r.ID != build.ID {
		t.Errorf("RunByBuildNumber = %d %v, want %d", r.ID, err, build.ID)
	}
	if _, err := store.RunByBuildNumber(ctx, pool, pl.ID, "20261099.9"); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("unknown build number: %v", err)
	}
	if _, err := store.NewestRun(ctx, pool, pl.ID, "refs/heads/other", []string{"Succeeded"}); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("other branch: %v", err)
	}
}

func TestStatusRunsSkipRedeploy(t *testing.T) {
	pool := storetest.New(t)
	pl := runPipeline(t, pool)
	src, err := createRun(t, pool, store.NewRun{PipelineID: pl.ID, Reason: "Manual", SourceBranch: "refs/heads/main", SourceSHA: "abc"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := createRun(t, pool, store.NewRun{PipelineID: pl.ID, Reason: "Redeploy", SourceBranch: "refs/heads/main", SourceSHA: "abc",
		RedeployOfRunID: src.ID}); err != nil {
		t.Fatal(err)
	}
	runs, err := store.StatusRuns(ctx, pool, pl.ID, "abc")
	if err != nil || len(runs) != 1 || runs[0].ID != src.ID {
		t.Fatalf("StatusRuns = %+v %v", runs, err)
	}
}

// TestPruneCandidates covers AE11's selection and the pins of R31.
func TestPruneCandidates(t *testing.T) {
	pool := storetest.New(t)
	pl := runPipeline(t, pool)
	var old []store.Run
	for i := range 4 {
		r, err := createRun(t, pool, store.NewRun{PipelineID: pl.ID, BuildNumber: fmt.Sprint(i), Reason: "Manual", SourceBranch: "refs/heads/main"})
		if err != nil {
			t.Fatal(err)
		}
		k := reporting(t, pool, &r.ID, 1)
		publish(t, pool, k, "drop", sha1, 1)
		finishRun(t, pool, r.ID, "Succeeded", 40)
		old = append(old, r)
	}
	// The oldest is a redeploy source.
	re, err := createRun(t, pool, store.NewRun{PipelineID: pl.ID, Reason: "Redeploy", SourceBranch: "refs/heads/main", RedeployOfRunID: old[0].ID})
	if err != nil {
		t.Fatal(err)
	}
	finishRun(t, pool, re.ID, "Succeeded", 0)

	ids, err := store.PruneCandidates(ctx, pool, 30, 2, 0, 100)
	if err != nil || len(ids) != 1 || ids[0] != old[1].ID {
		t.Fatalf("keep 2: %v %v, want [%d]", ids, err, old[1].ID)
	}
	if ids, err = store.PruneCandidates(ctx, pool, 50, 0, 0, 100); err != nil || len(ids) != 0 {
		t.Fatalf("older than 50 days: %v %v", ids, err)
	}
	if ids, err = store.PruneCandidates(ctx, pool, 30, 0, 0, 100); err != nil || len(ids) != 3 {
		t.Fatalf("keep 0: %v %v", ids, err)
	}
	if ids, err = store.PruneCandidates(ctx, pool, 30, 0, old[2].ID, 100); err != nil || len(ids) != 1 || ids[0] != old[3].ID {
		t.Fatalf("after: %v %v", ids, err)
	}

	// A run that is not completed pins old[1]: it is no longer a candidate, and PruneRun refuses it.
	if _, err := createRun(t, pool, store.NewRun{PipelineID: pl.ID, Reason: "Manual", SourceBranch: "refs/heads/main",
		Resources: map[string]any{"up": map[string]any{"pipeline": pl.ID, "run": old[1].ID}}}); err != nil {
		t.Fatal(err)
	}
	if ids, err = store.PruneCandidates(ctx, pool, 30, 2, 0, 100); err != nil || len(ids) != 0 {
		t.Fatalf("pinned by a running run: %v %v", ids, err)
	}
	for _, id := range []int64{old[0].ID, old[1].ID} {
		var keys []string
		err := store.InTx(ctx, pool, func(tx pgx.Tx) error {
			if _, err := store.LockRun(ctx, tx, id); err != nil {
				return err
			}
			var err error
			keys, err = store.PruneRun(ctx, tx, id)
			return err
		})
		if err != nil || len(keys) != 0 {
			t.Errorf("PruneRun %d: %v %v", id, keys, err)
		}
	}
}

func TestSweepDeletion(t *testing.T) {
	pool := storetest.New(t)
	run, _ := runWithJob(t, pool, "job")
	k := reporting(t, pool, &run.ID, 1)
	publish(t, pool, k, "drop", sha1, 1)
	for key, due := range map[string]string{"old": "10 minutes", "fresh": "1 minute", artifactKey(k, "drop"): "10 minutes"} {
		if _, err := pool.Exec(ctx, `INSERT INTO object_deletions VALUES ($1, now() - $2::interval)
			ON CONFLICT (object_key) DO UPDATE SET due_at = excluded.due_at`, key, due); err != nil {
			t.Fatal(err)
		}
	}
	keys, err := store.DueDeletions(ctx, pool, "", 10)
	if err != nil || len(keys) != 2 {
		t.Fatalf("due: %v %v", keys, err)
	}
	var deleted []string
	del := func(_ context.Context, key string) error {
		deleted = append(deleted, key)
		return nil
	}
	fail := func(context.Context, string) error { return errors.New("store down") }
	if err := store.SweepDeletion(ctx, pool, "old", fail); err == nil {
		t.Fatal("a failed delete was not reported")
	}
	if _, ok := dueAt(t, pool, "old"); !ok {
		t.Fatal("a failed delete removed the mark")
	}
	for _, key := range append(keys, "fresh") {
		if err := store.SweepDeletion(ctx, pool, key, del); err != nil {
			t.Fatal(err)
		}
	}
	// The committed key loses its mark but keeps its object; the fresh mark waits.
	if len(deleted) != 1 || deleted[0] != "old" {
		t.Errorf("deleted %v", deleted)
	}
	for key, want := range map[string]bool{"old": false, artifactKey(k, "drop"): false, "fresh": true} {
		if _, ok := dueAt(t, pool, key); ok != want {
			t.Errorf("%s marked %v, want %v", key, ok, want)
		}
	}
}
