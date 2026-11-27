// SPDX-License-Identifier: Apache-2.0

package store_test

import (
	"slices"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"
	"minzo.dev/minzo/internal/server/store"
	"minzo.dev/minzo/internal/server/store/storetest"
)

// releaseRun creates a Succeeded run that deployed to env (its started deployment job passed), with
// one artifact, finished days ago: a release of env in the sense derivedLeases uses (ADR 0061).
func releaseRun(t *testing.T, pool *pgxpool.Pool, pl store.Pipeline, env string, days int) store.Run {
	t.Helper()
	r, err := createRun(t, pool, store.NewRun{PipelineID: pl.ID, Reason: "Manual", SourceBranch: "refs/heads/main"})
	if err != nil {
		t.Fatal(err)
	}
	publish(t, pool, reporting(t, pool, &r.ID, 1), "drop", sha1, 1)
	if err := store.CreateStages(ctx, pool, r.ID, []string{"Deploy"}); err != nil {
		t.Fatal(err)
	}
	st, _ := store.StagesOfRun(ctx, pool, r.ID)
	if err := store.CreateJobs(ctx, pool, r.ID, []store.NewJob{{StageID: st[0].ID, Name: "Web", Position: 1, Total: 1,
		Kind: "deployment", Environment: env}}); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `UPDATE run_jobs SET status = 'completed', result = 'Succeeded', started_at = now() WHERE run_id = $1`, r.ID); err != nil {
		t.Fatal(err)
	}
	finishRun(t, pool, r.ID, "Succeeded", days)
	return r
}

// TestEnvironmentKeepReleases covers ADR 0061: the newest N passing releases of an environment keep
// their run row and their artifacts past the time and count limits, with N resolved from the
// environment, the production default, or the built-in floor 1.
func TestEnvironmentKeepReleases(t *testing.T) {
	pool := storetest.New(t)
	pl := runPipeline(t, pool)
	if _, err := store.CreateEnvironmentBy(ctx, pool, "platform", "prod", nil, true); err != nil {
		t.Fatal(err)
	}
	// Three releases of prod, oldest id first; r3 is the current deployment.
	r1 := releaseRun(t, pool, pl, "prod", 40)
	r2 := releaseRun(t, pool, pl, "prod", 40)
	r3 := releaseRun(t, pool, pl, "prod", 40)

	// setN sets the environment's keep_releases (nil clears it) and the global policy: keep_runs 1,
	// so RetentionCandidates keeps only the newest run of the pipeline by count and the rest is left
	// to the leases, plus the production default keep_prod_releases.
	setN := func(envKeep, prodDefault *int) {
		if _, err := pool.Exec(ctx, "UPDATE environments SET keep_releases = $1 WHERE name = 'prod'", envKeep); err != nil {
			t.Fatal(err)
		}
		if err := store.SetPolicy(ctx, pool, store.RetentionScope{}, store.Policy{KeepRuns: ip(1), KeepProdReleases: prodDefault}, 0); err != nil {
			t.Fatal(err)
		}
	}
	// pruneCands is the artifact pruner's candidates with recent-keep 1 (so only r3 holds a recent
	// lease); retentionCands is the run pruner's.
	pruneCands := func() []int64 {
		ids, err := store.PruneCandidates(ctx, pool, 30, 1, 0, 100)
		if err != nil {
			t.Fatal(err)
		}
		return ids
	}

	for _, c := range []struct {
		name                 string
		envKeep, prodDefault *int
		r1Kinds, r2Kinds     []string // r3 is always {environment}; recent-keep 1 keeps r3 only
		candidates           []int64  // both pruners: the runs neither the policy nor a lease keeps
	}{
		{"default is N=1 (pre-upgrade behaviour)", nil, nil, nil, nil, []int64{r1.ID, r2.ID}},
		{"environment keep_releases=2 keeps the second release", ip(2), nil, nil, []string{store.LeaseEnvironmentKeep}, []int64{r1.ID}},
		{"production default keep_prod_releases=2 is inherited", nil, ip(2), nil, []string{store.LeaseEnvironmentKeep}, []int64{r1.ID}},
		{"environment keep_releases=0 overrides the default and keeps only the current deployment", ip(0), ip(2), nil, nil, []int64{r1.ID, r2.ID}},
	} {
		t.Run(c.name, func(t *testing.T) {
			setN(c.envKeep, c.prodDefault)
			// r3 is the current deployment (environment) and, as the newest Succeeded run with
			// recent-keep 1, also recent; leaseKinds sorts, so environment comes before recent.
			if got := leaseKinds(t, pool, r3.ID, 1); !slices.Equal(got, []string{store.LeaseEnvironment, store.LeaseRecent}) {
				t.Errorf("r3 (current deployment) leases %v, want [environment recent]", got)
			}
			if got := leaseKinds(t, pool, r2.ID, 1); !slices.Equal(got, c.r2Kinds) {
				t.Errorf("r2 leases %v, want %v", got, c.r2Kinds)
			}
			if got := leaseKinds(t, pool, r1.ID, 1); !slices.Equal(got, c.r1Kinds) {
				t.Errorf("r1 leases %v, want %v", got, c.r1Kinds)
			}
			// The artifact pruner and the run pruner both honour the lease: the kept releases are not
			// candidates, the unkept ones are.
			if got := pruneCands(); !slices.Equal(got, c.candidates) {
				t.Errorf("artifact prune candidates %v, want %v", got, c.candidates)
			}
			if got := retentionCandidates(t, pool); !slices.Equal(got, c.candidates) {
				t.Errorf("run retention candidates %v, want %v", got, c.candidates)
			}
			// The leases route and the pruner agree (ADR 0026): a run with a derived lease is never an
			// artifact-prune candidate, and one without is.
			for _, r := range []store.Run{r1, r2, r3} {
				if (len(leaseKinds(t, pool, r.ID, 1)) == 0) != slices.Contains(pruneCands(), r.ID) {
					t.Errorf("run %d: the lease list and the pruner disagree", r.ID)
				}
			}
		})
	}

	// The environment_keep lease carries N and names the environment, so the banner reads "One of the
	// N newest releases to <environment>".
	setN(ip(2), nil)
	ls, err := store.RunLeases(ctx, pool, r2.ID, 1)
	if err != nil {
		t.Fatal(err)
	}
	if len(ls) != 1 || ls[0].Kind != store.LeaseEnvironmentKeep || ls[0].Ref != "prod" || ls[0].Keep != 2 {
		t.Fatalf("environment_keep lease %+v", ls)
	}
}
