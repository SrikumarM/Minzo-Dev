// SPDX-License-Identifier: Apache-2.0

package store_test

import (
	"errors"
	"fmt"
	"slices"
	"sync"
	"testing"

	"github.com/jackc/pgx/v5"
	"minzo.dev/minzo/internal/server/store"
	"minzo.dev/minzo/internal/server/store/storetest"
)

// leaseKinds returns the kinds of the leases of run, sorted.
func leaseKinds(t *testing.T, db store.DB, run int64, keep int) []string {
	t.Helper()
	ls, err := store.RunLeases(ctx, db, run, keep)
	if err != nil {
		t.Fatal(err)
	}
	var kinds []string
	for _, l := range ls {
		kinds = append(kinds, l.Kind)
	}
	slices.Sort(kinds)
	return kinds
}

// TestLeases covers ADR 0026: the derived lease kinds and the pin, over the fixtures the pruner
// reads, agree with PruneCandidates (the screen cannot disagree with the pruner); a pin survives
// PruneRun and the log purge; and the caps and repeats of PinRun.
func TestLeases(t *testing.T) {
	pool := storetest.New(t)
	pl := runPipeline(t, pool)
	user := mustUser(t, pool, "keeper")
	const keep = 2
	var runs []store.Run
	for i := range 7 {
		r, err := createRun(t, pool, store.NewRun{PipelineID: pl.ID, BuildNumber: fmt.Sprint(i), Reason: "Manual", SourceBranch: "refs/heads/main"})
		if err != nil {
			t.Fatal(err)
		}
		publish(t, pool, reporting(t, pool, &r.ID, 1), "drop", sha1, 1)
		finishRun(t, pool, r.ID, "Succeeded", 40)
		runs = append(runs, r)
	}
	source, resource, deployed, pinned, plain, recentA, recentB := runs[0], runs[1], runs[2], runs[3], runs[4], runs[5], runs[6]

	// source: a redeploy run exists. resource: an unfinished run pins it. deployed: its deployment
	// job to production passed, and no other run deployed there.
	re, err := createRun(t, pool, store.NewRun{PipelineID: pl.ID, Reason: "Redeploy", SourceBranch: "refs/heads/main", RedeployOfRunID: source.ID})
	if err != nil {
		t.Fatal(err)
	}
	finishRun(t, pool, re.ID, "Succeeded", 0)
	open, err := createRun(t, pool, store.NewRun{PipelineID: pl.ID, Reason: "Manual", SourceBranch: "refs/heads/main",
		Resources: map[string]any{"up": map[string]any{"pipeline": pl.ID, "run": resource.ID}}})
	if err != nil {
		t.Fatal(err)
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
	if _, created, err := store.PinRun(ctx, pool, pinned.ID, user.ID, "release 1"); err != nil || !created {
		t.Fatalf("pin: %v %v", created, err)
	}

	want := map[int64][]string{
		source.ID: {store.LeaseRedeploySource}, resource.ID: {"pinned_resource"}, deployed.ID: {store.LeaseEnvironment},
		pinned.ID: {store.LeasePin}, plain.ID: nil, recentA.ID: {store.LeaseRecent}, recentB.ID: {store.LeaseRecent},
	}
	for id, kinds := range want {
		if got := leaseKinds(t, pool, id, keep); !slices.Equal(got, kinds) {
			t.Errorf("run %d leases %v, want %v", id, got, kinds)
		}
	}
	ls, _ := store.RunLeases(ctx, pool, source.ID, keep)
	if len(ls) != 1 || ls[0].ByRunID != re.ID || ls[0].ByNumber != re.Number || ls[0].ID != nil {
		t.Errorf("redeploy source lease %+v", ls)
	}
	if ls, _ = store.RunLeases(ctx, pool, resource.ID, keep); len(ls) != 1 || ls[0].ByRunID != open.ID {
		t.Errorf("pinned resource lease %+v", ls)
	}
	if ls, _ = store.RunLeases(ctx, pool, deployed.ID, keep); len(ls) != 1 || ls[0].Ref != "production" {
		t.Errorf("environment lease %+v", ls)
	}
	if ls, _ = store.RunLeases(ctx, pool, pinned.ID, keep); len(ls) != 1 || ls[0].ID == nil || ls[0].User != "keeper" || ls[0].Note != "release 1" || ls[0].CreatedAt == nil {
		t.Errorf("pin lease %+v", ls)
	}

	// The pruner agrees: exactly the runs with no lease, and no more, are candidates.
	candidates := func() []int64 {
		ids, err := store.PruneCandidates(ctx, pool, 30, keep, 0, 100)
		if err != nil {
			t.Fatal(err)
		}
		return ids
	}
	if got := candidates(); !slices.Equal(got, []int64{plain.ID}) {
		t.Fatalf("candidates %v, want [%d]", got, plain.ID)
	}
	for _, r := range runs {
		if (len(leaseKinds(t, pool, r.ID, keep)) == 0) != slices.Contains(candidates(), r.ID) {
			t.Errorf("run %d: leases and the pruner disagree", r.ID)
		}
	}

	// A pin survives PruneRun and the log purge; releasing it hands the run to both.
	prune := func(id int64) (keys []string) {
		t.Helper()
		err := store.InTx(ctx, pool, func(tx pgx.Tx) (err error) {
			if _, err = store.LockRun(ctx, tx, id); err == nil {
				keys, err = store.PruneRun(ctx, tx, id)
			}
			return err
		})
		if err != nil {
			t.Fatal(err)
		}
		return keys
	}
	k := reporting(t, pool, &pinned.ID, 1)
	if _, err := pool.Exec(ctx, "UPDATE dispatches SET status = 'finished', finished_at = now() - interval '40 days' WHERE id = $1", k.Dispatch); err != nil {
		t.Fatal(err)
	}
	purge := func() bool {
		ids, err := store.PurgeCandidates(ctx, pool, 30, 0, 1000)
		if err != nil {
			t.Fatal(err)
		}
		return slices.Contains(ids, k.Dispatch)
	}
	if keys := prune(pinned.ID); len(keys) != 0 || purge() {
		t.Fatalf("a pinned run: pruned %v, logs purgeable %v", keys, purge())
	}
	if err := store.ReleasePin(ctx, pool, pinned.ID, *ls[0].ID); err != nil {
		t.Fatal(err)
	}
	if err := store.ReleasePin(ctx, pool, pinned.ID, *ls[0].ID); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("release twice: %v", err)
	}
	if !purge() || !slices.Contains(candidates(), pinned.ID) || len(prune(pinned.ID)) != 1 {
		t.Fatal("a released run should be purgeable, a candidate and prunable")
	}

	// PinRun: one pin per user (a repeat is the same pin), completed runs only, 100 pins a pipeline.
	if _, _, err := store.PinRun(ctx, pool, open.ID, user.ID, ""); !errors.Is(err, store.ErrConflict) {
		t.Fatalf("pin of an unfinished run: %v", err)
	}
	if _, _, err := store.PinRun(ctx, pool, 999999, user.ID, ""); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("pin of no run: %v", err)
	}
	first, _, _ := store.PinRun(ctx, pool, plain.ID, user.ID, "a")
	again, created, err := store.PinRun(ctx, pool, plain.ID, user.ID, "b")
	if err != nil || created || *again.ID != *first.ID || again.Note != "a" {
		t.Fatalf("repeat pin: %+v %v %v", again, created, err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO users (username, password_hash) SELECT 'u' || n, 'h' FROM generate_series(1, $1) n`, store.MaxPinsPerPipeline); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO run_leases (run_id, kind, created_by_user_id) SELECT $1, 'pin', id FROM users WHERE username LIKE 'u%'
		AND id <> $2 LIMIT $3`, recentA.ID, user.ID, store.MaxPinsPerPipeline-1); err != nil {
		t.Fatal(err)
	}
	if _, _, err := store.PinRun(ctx, pool, recentB.ID, user.ID, ""); !errors.Is(err, store.ErrTooMany) {
		t.Fatalf("101st pin: %v", err)
	}
	if _, created, err := store.PinRun(ctx, pool, plain.ID, user.ID, ""); err != nil || created {
		t.Fatalf("a repeat at the cap: %v %v", created, err)
	}
}

// TestPinCapUnderConcurrency: with one pin short of the cap, parallel pins on different runs of the
// pipeline leave exactly MaxPinsPerPipeline.
func TestPinCapUnderConcurrency(t *testing.T) {
	pool := storetest.New(t)
	pl := runPipeline(t, pool)
	var runs []store.Run
	for i := range 8 {
		r, err := createRun(t, pool, store.NewRun{PipelineID: pl.ID, BuildNumber: fmt.Sprint(i), Reason: "Manual", SourceBranch: "refs/heads/main"})
		if err != nil {
			t.Fatal(err)
		}
		finishRun(t, pool, r.ID, "Succeeded", 0)
		runs = append(runs, r)
	}
	var users []store.User
	for i := range store.MaxPinsPerPipeline + 7 {
		users = append(users, mustUser(t, pool, fmt.Sprintf("pinner%03d", i)))
	}
	for _, u := range users[:store.MaxPinsPerPipeline-1] {
		if _, _, err := store.PinRun(ctx, pool, runs[0].ID, u.ID, ""); err != nil {
			t.Fatal(err)
		}
	}
	var wg sync.WaitGroup
	for i, u := range users[store.MaxPinsPerPipeline-1:] {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, _, err := store.PinRun(ctx, pool, runs[1+i%7].ID, u.ID, ""); err != nil && !errors.Is(err, store.ErrTooMany) {
				t.Error(err)
			}
		}()
	}
	wg.Wait()
	var n int
	if err := pool.QueryRow(ctx, "SELECT count(*) FROM run_leases").Scan(&n); err != nil || n != store.MaxPinsPerPipeline {
		t.Fatalf("%d pins, %v", n, err)
	}
}

// TestLeasePerPoolAgent: each agent of a pool resource keeps the run it last took, also when the
// newest run went to another agent of the pool.
func TestLeasePerPoolAgent(t *testing.T) {
	pool := storetest.New(t)
	pl := runPipeline(t, pool)
	deploy := mustPool(t, pool, "deploy")
	env := mustEnvironment(t, pool, "platform", "staging")
	tok := mustRegToken(t, pool, store.RegToken{Name: "t", AllowedPools: []string{"deploy"}})
	registerTagged(t, pool, tok, "a1", "deploy", nil)
	registerTagged(t, pool, tok, "a2", "deploy", nil)
	res, err := addPoolResource(pool, env.ID, deploy.ID)
	if err != nil {
		t.Fatal(err)
	}
	to := func(agent string) store.Run {
		r := deployRun(t, pool, pl, "staging", leg{"Succeeded", []target{{res.ID, "Succeeded", agent}}})
		finishRun(t, pool, r.ID, "Succeeded", 0)
		return r
	}
	replaced, first, second := to("a1"), to("a1"), to("a2")
	for _, c := range []struct {
		run  store.Run
		held bool
	}{{replaced, false}, {first, true}, {second, true}} {
		if got := leaseKinds(t, pool, c.run.ID, 0); slices.Contains(got, store.LeaseEnvironment) != c.held {
			t.Errorf("run %d leases %v, want an environment lease: %v", c.run.ID, got, c.held)
		}
	}
}
