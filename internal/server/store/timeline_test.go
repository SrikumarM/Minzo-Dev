// SPDX-License-Identifier: Apache-2.0

package store_test

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/batikair/pipelines/internal/protocol"
	"github.com/batikair/pipelines/internal/server/store"
	"github.com/batikair/pipelines/internal/server/store/storetest"
)

// TestUpsertTimeline covers R29 and KTD14: a completed record is never replaced by a running one,
// a later completed record replaces it, and the record limits hold.
func TestUpsertTimeline(t *testing.T) {
	pool := storetest.New(t)
	run, _ := runWithJob(t, pool, "job")
	k := reporting(t, pool, &run.ID, 3)
	now := time.Now().UTC().Truncate(time.Second)
	upsert := func(recs ...protocol.TimelineRecord) {
		t.Helper()
		if err := store.UpsertTimeline(ctx, pool, k, recs); err != nil {
			t.Fatal(err)
		}
	}
	steps := func() []protocol.TimelineRecord {
		t.Helper()
		got, err := store.StepsOfRun(ctx, pool, run.ID)
		if err != nil {
			t.Fatal(err)
		}
		return got[k.Dispatch]
	}

	upsert(protocol.TimelineRecord{Seq: 1, Name: "Checkout", Status: protocol.StepRunning, StartedAt: &now})
	upsert(protocol.TimelineRecord{Seq: 1, Name: "Checkout", Status: protocol.StepCompleted, Result: protocol.Failed,
		StartedAt: &now, FinishedAt: &now, Issues: []protocol.Issue{{Type: "error", Message: "boom", SourcePath: "a.sh", LineNumber: 3}}})
	upsert(protocol.TimelineRecord{Seq: 1, Name: "Checkout", Status: protocol.StepRunning, StartedAt: &now}) // stale: skipped
	got := steps()
	if len(got) != 1 || got[0].Status != protocol.StepCompleted || got[0].Result != protocol.Failed || !got[0].FinishedAt.Equal(now) ||
		len(got[0].Issues) != 1 || got[0].Issues[0] != (protocol.Issue{Type: "error", Message: "boom", SourcePath: "a.sh", LineNumber: 3}) {
		t.Fatalf("after a stale running record: %+v", got)
	}
	upsert(protocol.TimelineRecord{Seq: 1, Name: "Checkout", Status: protocol.StepCompleted, Result: protocol.Succeeded})
	if got := steps(); got[0].Result != protocol.Succeeded || len(got[0].Issues) != 0 {
		t.Fatalf("after a later completed record: %+v", got)
	}

	// Limits: 150 issues keep 100, a 10 KiB message is cut, NUL is replaced, a long name is cut.
	var issues []protocol.Issue
	for range 150 {
		issues = append(issues, protocol.Issue{Type: "warning", Message: strings.Repeat("m", 10<<10)})
	}
	issues[0].Message = "a\x00b"
	upsert(protocol.TimelineRecord{Seq: 2, Name: strings.Repeat("n", 300), Status: protocol.StepRunning, Issues: issues},
		protocol.TimelineRecord{Seq: 3, Name: "Skipped", Status: protocol.StepCompleted, Result: protocol.Skipped})
	got = steps()
	if len(got) != 3 || len(got[1].Issues) != protocol.MaxRecordIssues || got[1].Issues[0].Message != "a�b" ||
		len(got[1].Issues[1].Message) != protocol.MaxIssueMessage || len(got[1].Name) != protocol.MaxNameLength ||
		got[2].Result != protocol.Skipped {
		t.Fatalf("limits: %d records, record 2 %d issues", len(got), len(got[1].Issues))
	}

	if err := store.UpsertTimeline(ctx, pool, k, []protocol.TimelineRecord{{Seq: 4, Status: protocol.StepRunning}}); !errors.Is(err, store.ErrInvalid) {
		t.Fatalf("seq beyond the job: %v", err)
	}
	if err := store.UpsertTimeline(ctx, pool, k, []protocol.TimelineRecord{{Seq: 0, Status: protocol.StepRunning}}); !errors.Is(err, store.ErrInvalid) {
		t.Fatalf("seq 0: %v", err)
	}

	// Once the dispatch finished, its running record reads as completed with no result.
	if err := store.Complete(ctx, pool, k.Dispatch, k.Agent, k.TokenHash, protocol.Failed, nil, nil); err != nil {
		t.Fatal(err)
	}
	if got := steps(); got[1].Status != protocol.StepCompleted || got[1].Result != "" {
		t.Fatalf("running record of a finished dispatch %+v", got[1])
	}
}
