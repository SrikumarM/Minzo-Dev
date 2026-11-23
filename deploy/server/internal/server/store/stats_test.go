// SPDX-License-Identifier: Apache-2.0

package store_test

import (
	"testing"
	"time"

	"minzo.dev/minzo/internal/server/store"
	"minzo.dev/minzo/internal/server/store/storetest"
)

// TestPipelineStatsOwnScope covers plan R18 inside the health row: the pipeline's newest runs are
// numbered under the visibility the runs are read with, so a caller who sees only their own runs is
// answered their own newest runs, their rate and their median, not a shorter strip with gaps where
// another user's runs were.
func TestPipelineStatsOwnScope(t *testing.T) {
	pool := storetest.New(t)
	p := runPipeline(t, pool) // created by nobody, so a run is only its requester's
	mine := mustUser(t, pool, "own.user").ID
	other := mustUser(t, pool, "other.user").ID
	// Oldest first, so the ids rise with the runs; the other user's runs are the long ones and the
	// only failure, so a leak moves the rate, the median and the strip at once.
	for _, r := range []struct {
		user   int64
		result string
		secs   int
	}{
		{mine, "Succeeded", 10}, {other, "Failed", 900}, {mine, "Succeeded", 20},
		{other, "Succeeded", 1000}, {mine, "Succeeded", 30}, {other, "Succeeded", 1100},
	} {
		run, err := createRun(t, pool, store.NewRun{PipelineID: p.ID, Reason: "Manual", SourceBranch: "refs/heads/main",
			RequestedByUserID: r.user})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := pool.Exec(ctx, `UPDATE runs SET status = 'completed', result = $2, started_at = now(),
			finished_at = now() + make_interval(secs => $3) WHERE id = $1`, run.ID, r.result, r.secs); err != nil {
			t.Fatal(err)
		}
	}
	all, own := store.Visibility{Global: "all"}, store.Visibility{Global: "own", User: mine}
	rows, err := store.PipelineStats(ctx, pool, "platform", all, own)
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 1 {
		t.Fatalf("%d rows, want 1", len(rows))
	}
	got := rows[0]
	if len(got.Runs) != 3 || got.Passed != 3 || got.Judged != 3 {
		t.Errorf("an Own caller's row is %+v, want their three runs only", got)
	}
	if got.MedianSeconds == nil || *got.MedianSeconds != 20 {
		t.Errorf("median %v, want 20: the other user's runs took 900 s and more", got.MedianSeconds)
	}
	if got.LastRunAt.IsZero() {
		t.Error("lastRunAt is not set")
	}
	// The same fixture at All scope proves the other user's runs really are there.
	rows, err = store.PipelineStats(ctx, pool, "platform", all, all)
	if err != nil {
		t.Fatal(err)
	}
	if len(rows[0].Runs) != 6 || rows[0].Judged != 6 || rows[0].Passed != 5 {
		t.Errorf("at All scope the row is %+v, want all six runs", rows[0])
	}
}

// TestRunStatsUnknownTimeZone covers the day boundary's one refusal: a zone PostgreSQL cannot cut a
// day on is named back to the caller instead of failing deep inside the aggregate.
func TestRunStatsUnknownTimeZone(t *testing.T) {
	pool := storetest.New(t)
	w := store.StatsWindow{Days: 7, TimeZone: "Mars/Olympus", Environment: "production"}
	if _, err := store.RunStats(ctx, pool, w, store.Visibility{Global: "all"}); err != store.ErrUnknownTimeZone {
		t.Errorf("RunStats in Mars/Olympus: %v, want ErrUnknownTimeZone", err)
	}
	w.TimeZone = "Asia/Kuala_Lumpur"
	st, err := store.RunStats(ctx, pool, w, store.Visibility{Global: "all"})
	if err != nil {
		t.Fatal(err)
	}
	if len(st.Days) != 14 {
		t.Errorf("%d buckets, want 14", len(st.Days))
	}
	// The series ends on today in that zone, not on the server's today.
	want := time.Now().In(time.FixedZone("MYT", 8*3600)).Format(time.DateOnly)
	if last := st.Days[13].Day; last == nil || last.Format(time.DateOnly) != want {
		t.Errorf("the last bucket is %v, want %s", last, want)
	}
}
