// SPDX-License-Identifier: Apache-2.0

package store_test

import (
	"fmt"
	"slices"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"
	"minzo.dev/minzo/internal/server/store"
	"minzo.dev/minzo/internal/server/store/storetest"
)

func ip(n int) *int { return &n }

// ageRuns creates one Failed run per entry of days, oldest id first, each finished that many days ago.
func ageRuns(t *testing.T, pool *pgxpool.Pool, pl store.Pipeline, days ...int) []store.Run {
	t.Helper()
	var out []store.Run
	for i, d := range days {
		r, err := createRun(t, pool, store.NewRun{PipelineID: pl.ID, BuildNumber: fmt.Sprint(i), Reason: "Manual", SourceBranch: "refs/heads/main"})
		if err != nil {
			t.Fatal(err)
		}
		finishRun(t, pool, r.ID, "Failed", d)
		out = append(out, r)
	}
	return out
}

func retentionCandidates(t *testing.T, pool *pgxpool.Pool) []int64 {
	t.Helper()
	ids, err := store.RetentionCandidates(ctx, pool, store.RetentionScope{}, 0, 1000)
	if err != nil {
		t.Fatal(err)
	}
	return ids
}

// TestRetentionCombination covers how N (keepRuns) and D (keepDays) combine (ADR 0037): a run is
// deleted only when it is outside every limit that is set; a policy that sets neither deletes nothing.
func TestRetentionCombination(t *testing.T) {
	for _, c := range []struct {
		name       string
		runs, days *int
		deleted    []int // indexes of the ten runs, oldest 0 (100 days) to newest 9 (10 days)
	}{
		{"neither", nil, nil, nil},
		{"zero is no limit", ip(0), ip(0), nil},
		{"N only", ip(3), nil, []int{0, 1, 2, 3, 4, 5, 6}},
		{"D only", nil, ip(45), []int{0, 1, 2, 3, 4, 5}},
		{"both: N is the stricter keep", ip(8), ip(45), []int{0, 1}},
		{"both: D is the stricter keep", ip(3), ip(45), []int{0, 1, 2, 3, 4, 5}},
		{"N larger than the runs", ip(50), nil, nil},
		{"D older than every run", nil, ip(365), nil},
	} {
		t.Run(c.name, func(t *testing.T) {
			pool := storetest.New(t)
			pl := runPipeline(t, pool)
			runs := ageRuns(t, pool, pl, 100, 90, 80, 70, 60, 50, 40, 30, 20, 10)
			if err := store.SetPolicy(ctx, pool, store.RetentionScope{}, store.Policy{KeepRuns: c.runs, KeepDays: c.days}, 0); err != nil {
				t.Fatal(err)
			}
			var want []int64
			for _, i := range c.deleted {
				want = append(want, runs[i].ID)
			}
			if got := retentionCandidates(t, pool); !slices.Equal(got, want) {
				t.Errorf("candidates %v, want %v", got, want)
			}
		})
	}
}

// TestRetentionProtected: with the strictest policy (the newest run only), a pin, an environment's
// current deployment, a redeploy source, a run a running run pins as a resource, the newest
// successful run and an unfinished run are never candidates; a plain old run is.
func TestRetentionProtected(t *testing.T) {
	pool := storetest.New(t)
	pl := runPipeline(t, pool)
	user := mustUser(t, pool, "keeper")
	runs := ageRuns(t, pool, pl, 90, 90, 90, 90, 90, 90, 90, 10)
	plain, pinned, deployed, source, resource, success := runs[0], runs[1], runs[2], runs[3], runs[4], runs[5]
	finishRun(t, pool, success.ID, "Succeeded", 90)

	if _, created, err := store.PinRun(ctx, pool, pinned.ID, user.ID, "release"); err != nil || !created {
		t.Fatalf("pin: %v %v", created, err)
	}
	if err := store.CreateStages(ctx, pool, deployed.ID, []string{"Deploy"}); err != nil {
		t.Fatal(err)
	}
	stages, _ := store.StagesOfRun(ctx, pool, deployed.ID)
	if err := store.CreateJobs(ctx, pool, deployed.ID, []store.NewJob{{StageID: stages[0].ID, Name: "Web", Position: 1, Total: 1,
		Kind: "deployment", Environment: "production"}}); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `UPDATE run_jobs SET status = 'completed', result = 'Succeeded', started_at = now() WHERE run_id = $1`, deployed.ID); err != nil {
		t.Fatal(err)
	}
	re, err := createRun(t, pool, store.NewRun{PipelineID: pl.ID, Reason: "Redeploy", SourceBranch: "refs/heads/main", RedeployOfRunID: source.ID})
	if err != nil {
		t.Fatal(err)
	}
	finishRun(t, pool, re.ID, "Succeeded", 5)
	open, err := createRun(t, pool, store.NewRun{PipelineID: pl.ID, Reason: "Manual", SourceBranch: "refs/heads/main",
		Resources: map[string]any{"up": map[string]any{"pipeline": pl.ID, "run": resource.ID}}})
	if err != nil {
		t.Fatal(err)
	}
	if err := store.SetPolicy(ctx, pool, store.RetentionScope{}, store.Policy{KeepRuns: ip(1)}, 0); err != nil {
		t.Fatal(err)
	}

	got := retentionCandidates(t, pool)
	if !slices.Contains(got, plain.ID) {
		t.Errorf("the plain old run is not a candidate: %v", got)
	}
	for name, id := range map[string]int64{"pinned": pinned.ID, "current deployment": deployed.ID, "redeploy source": source.ID,
		"pinned resource": resource.ID, "newest successful": success.ID, "unfinished": open.ID, "newest finished (the redeploy run)": re.ID} {
		if slices.Contains(got, id) {
			t.Errorf("%s run %d is a candidate", name, id)
		}
	}
	// runs[7] is the second newest finished run, outside N=1, and nothing protects it.
	if !slices.Contains(got, runs[7].ID) {
		t.Errorf("the second newest run is not a candidate: %v", got)
	}
}

// TestRetentionInheritance: a pipeline override beats the project's, which beats the global default;
// clearing an override gives the wider level back; the SQL and Effective agree.
func TestRetentionInheritance(t *testing.T) {
	pool := storetest.New(t)
	pl := runPipeline(t, pool)
	project, err := store.ProjectID(ctx, pool, pl.Project)
	if err != nil {
		t.Fatal(err)
	}
	other := mustPipeline(t, pool, store.NewPipeline{Project: "platform", Name: "other", RepositoryID: pl.RepositoryID})
	ageRuns(t, pool, pl, 100, 90, 80, 70)
	ageRuns(t, pool, other, 100, 90, 80, 70)
	global, proj, pipe := store.RetentionScope{}, store.RetentionScope{Project: project}, store.RetentionScope{Project: project, Pipeline: pl.ID}
	set := func(s store.RetentionScope, p store.Policy) {
		t.Helper()
		if err := store.SetPolicy(ctx, pool, s, p, 0); err != nil {
			t.Fatal(err)
		}
	}
	perPipeline := func() (a, b int) {
		ids := retentionCandidates(t, pool)
		for _, id := range ids {
			var p int64
			pool.QueryRow(ctx, "SELECT pipeline_id FROM runs WHERE id = $1", id).Scan(&p)
			if p == pl.ID {
				a++
			} else {
				b++
			}
		}
		return
	}

	set(global, store.Policy{KeepRuns: ip(3)}) // both pipelines: 1 deletable
	if a, b := perPipeline(); a != 1 || b != 1 {
		t.Fatalf("global N=3: %d, %d", a, b)
	}
	set(proj, store.Policy{KeepRuns: ip(2)}) // project beats global
	if a, b := perPipeline(); a != 2 || b != 2 {
		t.Fatalf("project N=2: %d, %d", a, b)
	}
	set(pipe, store.Policy{KeepRuns: ip(0)}) // pipeline: no limit, though the project says 2
	if a, b := perPipeline(); a != 0 || b != 2 {
		t.Fatalf("pipeline N=0: %d, %d", a, b)
	}
	eff, inh, err := store.EffectivePolicy(ctx, pool, pipe)
	if err != nil || *eff.KeepRuns != 0 || *inh.KeepRuns != 2 || *eff.CacheDays != 7 {
		t.Fatalf("effective %+v inherited %+v: %v", eff, inh, err)
	}
	set(pipe, store.Policy{}) // an empty override removes the row
	if p, _ := store.PolicyAt(ctx, pool, pipe); !p.Empty() {
		t.Errorf("override kept: %+v", p)
	}
	if a, b := perPipeline(); a != 2 || b != 2 {
		t.Fatalf("pipeline cleared: %d, %d", a, b)
	}
}

// TestRetentionPreview: the dry run reads the pruner's query, with a proposed policy that is rolled
// back, and filters by project and pipeline.
func TestRetentionPreview(t *testing.T) {
	pool := storetest.New(t)
	pl := runPipeline(t, pool)
	project, _ := store.ProjectID(ctx, pool, pl.Project)
	ageRuns(t, pool, pl, 100, 90, 80, 70)
	proj := store.RetentionScope{Project: project}
	if _, err := store.CreateProject(ctx, pool, "other"); err != nil {
		t.Fatal(err)
	}
	otherProject, _ := store.ProjectID(ctx, pool, "other")
	ids, err := store.PreviewCandidates(ctx, pool, proj, &store.Policy{KeepRuns: ip(1)}, 100)
	if err != nil || len(ids) != 3 {
		t.Fatalf("proposed N=1: %v %v", ids, err)
	}
	if p, _ := store.PolicyAt(ctx, pool, proj); !p.Empty() {
		t.Errorf("preview stored the policy: %+v", p)
	}
	if got := retentionCandidates(t, pool); len(got) != 0 {
		t.Errorf("preview changed the pruner: %v", got)
	}
	if ids, err = store.PreviewCandidates(ctx, pool, store.RetentionScope{Project: project, Pipeline: pl.ID}, &store.Policy{KeepRuns: ip(2)}, 100); err != nil || len(ids) != 2 {
		t.Errorf("pipeline N=2: %v %v", ids, err)
	}
	if ids, err = store.PreviewCandidates(ctx, pool, store.RetentionScope{Project: otherProject}, &store.Policy{KeepRuns: ip(1)}, 100); err != nil || len(ids) != 0 {
		t.Errorf("other project: %v %v", ids, err)
	}
}

// TestCachePolicy: cache_days follows the policy, cache_max_mb evicts the least recently used first.
func TestCachePolicy(t *testing.T) {
	pool := storetest.New(t)
	pl := runPipeline(t, pool)
	add := func(key string, mb, ageDays int, usedDaysAgo *int) {
		t.Helper()
		if _, err := pool.Exec(ctx, `INSERT INTO cache_entries (pipeline_id, scope, key, object_key, size, created_at, last_used_at)
			VALUES ($1, 'refs/heads/main', $2, $2, $3::bigint * 1048576, now() - make_interval(days => $4),
			CASE WHEN $5::int IS NULL THEN NULL ELSE now() - make_interval(days => $5::int) END)`, pl.ID, key, mb, ageDays, usedDaysAgo); err != nil {
			t.Fatal(err)
		}
	}
	keys := func() []string {
		rows, _ := pool.Query(ctx, "SELECT key FROM cache_entries ORDER BY key")
		defer rows.Close()
		var out []string
		for rows.Next() {
			var k string
			rows.Scan(&k)
			out = append(out, k)
		}
		return out
	}
	add("old", 1, 10, nil)
	add("young", 1, 2, nil)
	if n, err := store.ExpireCache(ctx, pool, 7); err != nil || n != 1 || !slices.Equal(keys(), []string{"young"}) {
		t.Fatalf("default 7 days: %d %v %v", n, keys(), err)
	}
	if err := store.SetPolicy(ctx, pool, store.RetentionScope{}, store.Policy{CacheDays: ip(1)}, 0); err != nil {
		t.Fatal(err)
	}
	if n, _ := store.ExpireCache(ctx, pool, 7); n != 1 || len(keys()) != 0 {
		t.Fatalf("policy 1 day: %d %v", n, keys())
	}
	if err := store.SetPolicy(ctx, pool, store.RetentionScope{}, store.Policy{CacheDays: ip(0), CacheMaxMB: ip(10)}, 0); err != nil {
		t.Fatal(err)
	}
	three := 3
	add("a-used-long-ago", 6, 30, nil) // saved 30 days ago, never restored
	add("b-restored", 6, 30, &three)   // saved 30 days ago, restored 3 days ago: more recently used
	if n, _ := store.ExpireCache(ctx, pool, 7); n != 0 {
		t.Fatalf("cache_days 0 never expires: %d", n)
	}
	if n, err := store.EvictCache(ctx, pool); err != nil || n != 1 || !slices.Equal(keys(), []string{"b-restored"}) {
		t.Fatalf("size cap 10 MB: %d %v %v", n, keys(), err)
	}
	var queued int
	pool.QueryRow(ctx, "SELECT count(*) FROM object_deletions WHERE object_key IN ('old', 'young', 'a-used-long-ago')").Scan(&queued)
	if queued != 3 {
		t.Errorf("objects queued for deletion: %d", queued)
	}
}

// TestProjectStorage: bytes of artifacts and cache per pipeline, and the log lines behind the estimate.
func TestProjectStorage(t *testing.T) {
	pool := storetest.New(t)
	pl := runPipeline(t, pool)
	project, _ := store.ProjectID(ctx, pool, pl.Project)
	r := ageRuns(t, pool, pl, 5)[0]
	publish(t, pool, reporting(t, pool, &r.ID, 1), "drop", sha1, 1234)
	pool.Exec(ctx, `UPDATE dispatches SET log_line_count = 40 WHERE run_id = $1`, r.ID)
	pool.Exec(ctx, `INSERT INTO cache_entries (pipeline_id, scope, key, object_key, size) VALUES ($1, 's', 'k', 'ok', 500)`, pl.ID)
	rows, err := store.ProjectStorage(ctx, pool, project, store.Visibility{Global: "all"})
	if err != nil || len(rows) != 1 {
		t.Fatalf("%v %v", rows, err)
	}
	if u := rows[0]; u.Runs != 1 || u.ArtifactBytes != 1234 || u.CacheBytes != 500 || u.LogLines != 40 {
		t.Errorf("usage %+v", u)
	}
	// Own-scope visibility for a user who owns none of these runs hides the run-based figures (F32);
	// cache is pipeline-keyed so it stays.
	own, err := store.ProjectStorage(ctx, pool, project, store.Visibility{Global: "own", User: 999999})
	if err != nil || len(own) != 1 {
		t.Fatalf("%v %v", own, err)
	}
	if u := own[0]; u.Runs != 0 || u.ArtifactBytes != 0 || u.LogLines != 0 {
		t.Errorf("unscoped run figures leaked: %+v", u)
	}
}
