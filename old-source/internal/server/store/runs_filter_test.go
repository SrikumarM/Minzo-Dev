// SPDX-License-Identifier: Apache-2.0

package store_test

import (
	"slices"
	"testing"

	"github.com/batikair/pipelines/internal/server/store"
	"github.com/batikair/pipelines/internal/server/store/storetest"
)

// TestListRunsFiltered covers ADR 0026: each filter of the runs list on its own and together, the
// q rules (names, build number, whole run number, case), the states, paging under a filter, Own
// scope, and the facets, over the same runs.
func TestListRunsFiltered(t *testing.T) {
	pool := storetest.New(t)
	app := runPipeline(t, pool)
	lib := mustPipeline(t, pool, store.NewPipeline{Project: "platform", Name: "Library",
		RepositoryID: mustRepository(t, pool, app.ConnectionID, "platform/lib").ID})
	ann := mustUser(t, pool, "ann.lee")
	if _, err := pool.Exec(ctx, "UPDATE users SET display_name = 'Ann Lee' WHERE id = $1", ann.ID); err != nil {
		t.Fatal(err)
	}
	mk := func(p store.Pipeline, build, name, branch, by string, user int64, result string) store.Run {
		t.Helper()
		r, err := createRun(t, pool, store.NewRun{PipelineID: p.ID, BuildNumber: build, Name: name, Reason: "Manual",
			SourceBranch: branch, RequestedFor: by, RequestedByUserID: user})
		if err != nil {
			t.Fatal(err)
		}
		if result != "" {
			finishRun(t, pool, r.ID, result, 0)
		}
		return r
	}
	r1 := mk(app, "20261024.1", "20261024.1 Fix login", "refs/heads/main", "octo", 0, "Succeeded")
	r2 := mk(app, "20261024.2", "20261024.2 Add cart", "refs/heads/feature/cart", "Ann Lee", ann.ID, "Failed")
	r3 := mk(lib, "7", "7 Bump deps", "refs/heads/main", "bot", 0, "Canceled")
	r4 := mk(lib, "8", "8 Release", "refs/heads/release", "octo", 0, "SucceededWithIssues")
	r5 := mk(app, "20261024.3", "20261024.3 Queued one", "refs/heads/main", "octo", 0, "")
	r6 := mk(app, "20261024.4", "20261024.4 Running one", "refs/heads/main", "octo", 0, "")
	r7 := mk(app, "20261024.5", "20261024.5 Waiting one", "refs/heads/main", "octo", 0, "")
	for _, id := range []int64{r6.ID, r7.ID} {
		if err := store.StartRun(ctx, pool, id); err != nil {
			t.Fatal(err)
		}
	}
	if err := store.SetRunWaiting(ctx, pool, r7.ID, "manual"); err != nil {
		t.Fatal(err)
	}
	if _, _, err := store.PinRun(ctx, pool, r3.ID, ann.ID, ""); err != nil {
		t.Fatal(err)
	}
	all := store.Visibility{Global: "all"}
	list := func(vis store.Visibility, f store.RunFilter, before int64, limit int) []int64 {
		t.Helper()
		rs, err := store.ListRunsFiltered(ctx, pool, "platform", vis, f, before, limit)
		if err != nil {
			t.Fatal(err)
		}
		var got []int64
		for _, r := range rs {
			got = append(got, r.ID)
		}
		return got
	}
	for _, c := range []struct {
		name string
		f    store.RunFilter
		want []int64
	}{
		{"none", store.RunFilter{}, []int64{r7.ID, r6.ID, r5.ID, r4.ID, r3.ID, r2.ID, r1.ID}},
		{"q name, any case", store.RunFilter{Q: "LOGIN"}, []int64{r1.ID}},
		{"q pipeline name", store.RunFilter{Q: "library"}, []int64{r4.ID, r3.ID}},
		{"q build number", store.RunFilter{Q: "20261024.2"}, []int64{r2.ID}},
		{"q whole number is a run number too", store.RunFilter{Q: "2"}, []int64{r7.ID, r6.ID, r5.ID, r4.ID, r2.ID, r1.ID}},
		{"q with a hash", store.RunFilter{Q: "#7"}, []int64{r3.ID}},
		{"state queued", store.RunFilter{State: "queued"}, []int64{r5.ID}},
		{"state running", store.RunFilter{State: "running"}, []int64{r6.ID}},
		{"state waiting", store.RunFilter{State: "waiting"}, []int64{r7.ID}},
		{"state succeeded", store.RunFilter{State: "succeeded"}, []int64{r4.ID, r1.ID}},
		{"state failed", store.RunFilter{State: "failed"}, []int64{r2.ID}},
		{"state canceled", store.RunFilter{State: "canceled"}, []int64{r3.ID}},
		{"repository, any case", store.RunFilter{Repository: "PLATFORM/App"}, []int64{r7.ID, r6.ID, r5.ID, r2.ID, r1.ID}},
		{"repository of another", store.RunFilter{Repository: "platform/lib"}, []int64{r4.ID, r3.ID}},
		{"requestedFor text", store.RunFilter{RequestedFor: "OCT"}, []int64{r7.ID, r6.ID, r5.ID, r4.ID, r1.ID}},
		{"requestedFor user name", store.RunFilter{RequestedFor: "ann.l"}, []int64{r2.ID}},
		{"requestedFor display name", store.RunFilter{RequestedFor: "ann lee"}, []int64{r2.ID}},
		{"branch is the short name", store.RunFilter{Branch: "feature/cart"}, []int64{r2.ID}},
		{"branch and state", store.RunFilter{Branch: "main", State: "succeeded"}, []int64{r1.ID}},
		{"pinned", store.RunFilter{Pinned: true}, []int64{r3.ID}},
		{"pipeline and state", store.RunFilter{Pipeline: lib.ID, State: "succeeded"}, []int64{r4.ID}},
		{"none match", store.RunFilter{Q: "zzz"}, nil},
	} {
		if got := list(all, c.f, 0, 50); !slices.Equal(got, c.want) {
			t.Errorf("%s: %v, want %v", c.name, got, c.want)
		}
	}
	if got := list(all, store.RunFilter{Q: "2"}, r5.ID, 2); !slices.Equal(got, []int64{r4.ID, r2.ID}) {
		t.Errorf("q after a cursor: %v", got)
	}
	if got := list(all, store.RunFilter{Branch: "main"}, 0, 2); !slices.Equal(got, []int64{r7.ID, r6.ID}) {
		t.Errorf("a page under a filter: %v", got)
	}
	own := store.Visibility{Projects: map[string]string{"platform": "own"}, User: ann.ID}
	if got := list(own, store.RunFilter{}, 0, 50); !slices.Equal(got, []int64{r2.ID}) {
		t.Errorf("own scope: %v", got)
	}

	f, err := store.RunFacetsOf(ctx, pool, "platform", all)
	if err != nil || !slices.Equal(f.Repositories, []string{"platform/app", "platform/lib"}) ||
		!slices.Equal(f.Requesters, []string{"Ann Lee", "bot", "octo"}) || !slices.Equal(f.Branches, []string{"feature/cart", "main", "release"}) {
		t.Errorf("facets %+v %v", f, err)
	}
	if f, err = store.RunFacetsOf(ctx, pool, "platform", own); err != nil ||
		!slices.Equal(f.Requesters, []string{"Ann Lee"}) || !slices.Equal(f.Branches, []string{"feature/cart"}) {
		t.Errorf("own facets %+v %v", f, err)
	}
	if f, err = store.RunFacetsOf(ctx, pool, "nothing", all); err != nil || f.Repositories == nil || len(f.Branches) != 0 {
		t.Errorf("empty facets %+v %v", f, err)
	}
}

// TestRunStageSitesIgnoreSuperseded: the runs list's stage strip and the pipeline's stage view read
// the current attempt of a stage, not the one a rerun replaced (ADR 0026).
func TestRunStageSitesIgnoreSuperseded(t *testing.T) {
	pool := storetest.New(t)
	app := runPipeline(t, pool)
	run, err := createRun(t, pool, store.NewRun{PipelineID: app.ID, Reason: "Manual", SourceBranch: "refs/heads/main"})
	if err != nil {
		t.Fatal(err)
	}
	if err := store.CreateStages(ctx, pool, run.ID, []string{"Build", "Deploy"}); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `UPDATE run_stages SET status = 'completed', result = 'Failed', started_at = now(), superseded_at = now()
		WHERE run_id = $1 AND name = 'Build'`, run.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO run_stages (run_id, name, position, status, attempt, started_at) VALUES ($1, 'Build', 0, 'running', 2, now())`,
		run.ID); err != nil {
		t.Fatal(err)
	}
	strips, err := store.StagesOfRuns(ctx, pool, []int64{run.ID})
	if err != nil || len(strips[run.ID]) != 2 || strips[run.ID][0].Attempt != 2 || strips[run.ID][0].Status != "running" {
		t.Fatalf("stage strip %+v %v", strips[run.ID], err)
	}
	ran, notRun, err := store.PipelineStages(ctx, pool, app.ID, store.Visibility{Global: "all"})
	if err != nil || len(ran) != 1 || ran[0].Name != "Build" || ran[0].Status != "running" || !slices.Equal(notRun, []string{"Deploy"}) {
		t.Fatalf("pipeline stages %+v, not run %v, %v", ran, notRun, err)
	}
}
