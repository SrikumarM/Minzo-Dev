// SPDX-License-Identifier: Apache-2.0

package retention

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"minzo.dev/minzo/internal/server/objects/objectstest"
	"minzo.dev/minzo/internal/server/store"
)

// artifactRun makes a Succeeded run that finished days ago, with artifact drop in the fake store
// under key k/<run>.
func (f *fixture) artifactRun(objs *objectstest.Fake, days int) int64 {
	f.t.Helper()
	run := f.newRun(false)
	f.exec("UPDATE runs SET status = 'completed', result = 'Succeeded', finished_at = now() - make_interval(days => $2) WHERE id = $1", run, days)
	d := f.dispatch(run, "1 hour", 0)
	key := fmt.Sprint("k/", run)
	f.exec(`INSERT INTO artifacts (run_id, dispatch_id, name, object_key, sha256, size) VALUES ($1, $2, 'drop', $3, $4, 1)`,
		run, d, key, strings.Repeat("a", 64))
	objs.Put(key, []byte("x"))
	return run
}

func (f *fixture) redeployOf(src int64) int64 {
	f.t.Helper()
	var id int64
	if err := store.InTx(ctx, f.pool, func(tx pgx.Tx) error {
		r, err := store.CreateRun(ctx, tx, store.NewRun{PipelineID: f.pipeline, Reason: "Redeploy", SourceBranch: "refs/heads/main",
			Result: "Succeeded", RedeployOfRunID: src})
		id = r.ID
		return err
	}); err != nil {
		f.t.Fatal(err)
	}
	return id
}

func pruner(f *fixture, objs *objectstest.Fake, days, keep int) *ArtifactPruner {
	// The window and kept-runs count are admin settings now, read from the DB each pass.
	if err := store.SetArtifactRetention(ctx, f.pool, days, keep, 0); err != nil {
		f.t.Fatal(err)
	}
	// Pause 1 ms, not the 100 ms default, so a pass over a handful of test runs does not sleep.
	return NewArtifactPruner(f.pool, objs, slog.New(slog.NewTextHandler(io.Discard, nil)), ArtifactOptions{Pause: time.Millisecond})
}

// due ages every deletion mark past the sweep's wait.
func (f *fixture) due() { f.exec("UPDATE object_deletions SET due_at = now() - interval '10 minutes'") }

func (f *fixture) pruned(run int64) bool {
	return f.count("SELECT count(*) FROM artifacts WHERE run_id = $1 AND pruned_at IS NOT NULL", run) == 1
}

// TestArtifactRetention covers AE11.
func TestArtifactRetention(t *testing.T) {
	f := newFixture(t)
	objs := objectstest.New(t)
	var old []int64
	for range 4 {
		old = append(old, f.artifactRun(objs, 40))
	}
	f.redeployOf(old[0])
	p := pruner(f, objs, 30, 2)
	if _, err := p.Pass(ctx); err != nil {
		t.Fatal(err)
	}
	for i, run := range old {
		if got := f.pruned(run); got != (i == 1) {
			t.Errorf("run %d pruned %v", i, got)
		}
	}
	f.due()
	if _, err := p.Pass(ctx); err != nil {
		t.Fatal(err)
	}
	if _, ok := objs.Get(fmt.Sprint("k/", old[1])); ok {
		t.Error("pruned object not deleted")
	}
	for _, i := range []int{0, 2, 3} {
		if _, ok := objs.Get(fmt.Sprint("k/", old[i])); !ok {
			t.Errorf("kept object %d deleted", i)
		}
	}
}

// TestArtifactRetentionSetting: with no row the built-in defaults apply (30 days, 10 runs), and an
// admin value overrides either field independently, including a later log-retention write leaving
// the artifact columns alone.
func TestArtifactRetentionSetting(t *testing.T) {
	f := newFixture(t)
	if d, k, err := store.ArtifactRetention(ctx, f.pool); err != nil || d != store.DefaultArtifactRetentionDays || k != store.DefaultArtifactKeepRuns {
		t.Fatalf("default: %d, %d, %v", d, k, err)
	}
	if err := store.SetArtifactRetention(ctx, f.pool, 0, 5, 0); err != nil {
		t.Fatal(err)
	}
	if err := store.SetLogRetentionDays(ctx, f.pool, 7, 0); err != nil { // must not clobber the artifact columns
		t.Fatal(err)
	}
	if d, k, err := store.ArtifactRetention(ctx, f.pool); err != nil || d != 0 || k != 5 {
		t.Fatalf("override: %d, %d, %v", d, k, err)
	}
	if d, set, err := store.LogRetentionDays(ctx, f.pool); err != nil || !set || d != 7 {
		t.Fatalf("log days: %d, %v, %v", d, set, err)
	}
}

// TestArtifactSweep: with Days 0 nothing is pruned, but an expired upload is still deleted; a
// committed object never is; a failed delete is retried next pass; a fresh mark waits.
func TestArtifactSweep(t *testing.T) {
	f := newFixture(t)
	objs := objectstest.New(t)
	run := f.artifactRun(objs, 400)
	objs.Put("orphan", []byte("x"))
	objs.Put("fresh", []byte("x"))
	f.exec("INSERT INTO object_deletions VALUES ('orphan', now() - interval '1 hour'), ('fresh', now() - interval '1 minute'), ($1, now() - interval '1 hour')",
		fmt.Sprint("k/", run))
	failing := &failingStore{Fake: objs, fail: 1}
	if err := store.SetArtifactRetention(ctx, f.pool, 0, 10, 0); err != nil {
		t.Fatal(err)
	}
	p := NewArtifactPruner(f.pool, failing, slog.New(slog.NewTextHandler(io.Discard, nil)), ArtifactOptions{})
	if _, err := p.Pass(ctx); err != nil {
		t.Fatal(err)
	}
	if _, ok := objs.Get("orphan"); !ok {
		t.Fatal("a failed delete removed the object")
	}
	if _, err := p.Pass(ctx); err != nil {
		t.Fatal(err)
	}
	if _, ok := objs.Get("orphan"); ok {
		t.Error("orphan upload not deleted on the next pass")
	}
	for _, key := range []string{"fresh", fmt.Sprint("k/", run)} {
		if _, ok := objs.Get(key); !ok {
			t.Errorf("%s deleted", key)
		}
	}
	if f.pruned(run) {
		t.Error("Days 0 pruned a run")
	}
}

type failingStore struct {
	*objectstest.Fake
	mu   sync.Mutex
	fail int
}

func (s *failingStore) Delete(ctx context.Context, key string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.fail > 0 {
		s.fail--
		return errors.New("store down")
	}
	return s.Fake.Delete(ctx, key)
}

// TestArtifactRetentionPins: a run pinned as a pipeline resource by an unfinished run, by a run of
// the keep set, or by a redeploy source keeps its artifacts; a redeploy created after the candidate
// query keeps them too.
func TestArtifactRetentionPins(t *testing.T) {
	f := newFixture(t)
	objs := objectstest.New(t)
	byRunning, byKept, bySource, raced := f.artifactRun(objs, 40), f.artifactRun(objs, 40), f.artifactRun(objs, 40), f.artifactRun(objs, 40)
	pin := func(pinner, pinned int64) {
		f.exec(`UPDATE runs SET resources = jsonb_build_object('up', jsonb_build_object('pipeline', pipeline_id, 'run', $2::bigint))
			WHERE id = $1`, pinner, pinned)
	}
	pin(f.newRun(false), byRunning)
	kept := f.artifactRun(objs, 1)
	pin(kept, byKept)
	source := f.artifactRun(objs, 40)
	f.redeployOf(source)
	pin(source, bySource)

	ids, err := store.PruneCandidates(ctx, f.pool, 30, 2, 0, 100)
	if err != nil {
		t.Fatal(err)
	}
	if len(ids) != 1 || ids[0] != raced {
		t.Fatalf("candidates %v, want [%d]", ids, raced)
	}
	// A redeploy of raced lands between the candidate query and its prune.
	f.redeployOf(raced)
	if _, err := pruner(f, objs, 30, 2).Pass(ctx); err != nil {
		t.Fatal(err)
	}
	for _, run := range []int64{byRunning, byKept, bySource, raced, kept, source} {
		if f.pruned(run) {
			t.Errorf("run %d pruned", run)
		}
	}
}

// TestArtifactRetentionCap: a pass prunes at most PassRuns runs and reports how many it considered,
// so the next pass takes the rest and one pass can never run unbounded (the per-pass cap).
func TestArtifactRetentionCap(t *testing.T) {
	f := newFixture(t)
	objs := objectstest.New(t)
	var runs []int64
	for range 4 {
		runs = append(runs, f.artifactRun(objs, 40))
	}
	pruned := func() (n int) {
		for _, r := range runs {
			if f.pruned(r) {
				n++
			}
		}
		return
	}
	// Keep 0 keeps no run, so all four finished-long-ago runs are candidates.
	if err := store.SetArtifactRetention(ctx, f.pool, 30, 0, 0); err != nil {
		t.Fatal(err)
	}
	p := NewArtifactPruner(f.pool, objs, slog.New(slog.NewTextHandler(io.Discard, nil)),
		ArtifactOptions{PassRuns: 2, Pause: time.Millisecond})
	n, err := p.Pass(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if n != 2 || pruned() != 2 {
		t.Fatalf("first pass considered %d and pruned %d runs, want 2 and 2 (the cap)", n, pruned())
	}
	if _, err := p.Pass(ctx); err != nil {
		t.Fatal(err)
	}
	if pruned() != 4 {
		t.Fatalf("after the second pass %d of 4 runs pruned, want all", pruned())
	}
}

// TestCacheRetention covers R14: an entry saved more than 7 days ago goes, whatever Days says, and
// the sweep deletes its object; a younger entry and its object stay.
func TestCacheRetention(t *testing.T) {
	f := newFixture(t)
	objs := objectstest.New(t)
	f.newRun(false)
	for key, age := range map[string]string{"cache/old": "8 days", "cache/live": "6 days"} {
		f.exec(`INSERT INTO cache_entries (pipeline_id, scope, key, object_key, size, created_at)
			VALUES ($1, 'refs/heads/main', $2, $2, 1, now() - $3::interval)`, f.pipeline, key, age)
		objs.Put(key, []byte("x"))
	}
	p := pruner(f, objs, 0, 10)
	if _, err := p.Pass(ctx); err != nil {
		t.Fatal(err)
	}
	if n := f.count("SELECT count(*) FROM cache_entries WHERE object_key = 'cache/old'"); n != 0 {
		t.Error("the old entry was kept")
	}
	f.due()
	if _, err := p.Pass(ctx); err != nil {
		t.Fatal(err)
	}
	if _, ok := objs.Get("cache/old"); ok {
		t.Error("the old entry's object was not deleted")
	}
	if _, ok := objs.Get("cache/live"); !ok || f.count("SELECT count(*) FROM cache_entries WHERE object_key = 'cache/live'") != 1 {
		t.Error("the live entry or its object was deleted")
	}
}
