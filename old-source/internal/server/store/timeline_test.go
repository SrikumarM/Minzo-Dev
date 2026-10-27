// SPDX-License-Identifier: Apache-2.0

package store_test

import (
	"errors"
	"fmt"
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

	// Seq 0 (init) and steps+1 (finalize) are records of the job (ADR 0026); nothing past them is.
	for _, seq := range []int{0, 4} {
		if err := store.UpsertTimeline(ctx, pool, k, []protocol.TimelineRecord{{Seq: seq, Status: protocol.StepRunning}}); err != nil {
			t.Fatalf("seq %d: %v", seq, err)
		}
	}
	for _, seq := range []int{5, -1} {
		if err := store.UpsertTimeline(ctx, pool, k, []protocol.TimelineRecord{{Seq: seq, Status: protocol.StepRunning}}); !errors.Is(err, store.ErrInvalid) {
			t.Fatalf("seq %d beyond the job: %v", seq, err)
		}
	}

	if err := store.Complete(ctx, pool, k.Dispatch, k.Agent, k.TokenHash, protocol.Failed, nil, nil); err != nil {
		t.Fatal(err)
	}
	if got := steps(); got[2].Seq != 2 || got[2].Status != protocol.StepCompleted || got[2].Result != "" {
		t.Fatalf("running record of a finished dispatch %+v", got[2])
	}
}

// TestTimelineKindInputs covers ADR 0026: a record stores its kind (none: task; an unknown kind is
// refused) and its inputs, cut to 50 entries of 4 KiB with NUL replaced; a later record without
// inputs or kind keeps what the running record gave, and a completed record is not replaced by a
// running one.
func TestTimelineKindInputs(t *testing.T) {
	pool := storetest.New(t)
	run, _ := runWithJob(t, pool, "job")
	k := reporting(t, pool, &run.ID, 2)
	rec := func(seq int) protocol.TimelineRecord {
		got, err := store.StepsOfRun(ctx, pool, run.ID)
		if err != nil {
			t.Fatal(err)
		}
		for _, r := range got[k.Dispatch] {
			if r.Seq == seq {
				return r
			}
		}
		t.Fatalf("no record %d", seq)
		return protocol.TimelineRecord{}
	}
	upsert := func(recs ...protocol.TimelineRecord) {
		t.Helper()
		if err := store.UpsertTimeline(ctx, pool, k, recs); err != nil {
			t.Fatal(err)
		}
	}
	many := map[string]string{}
	for i := range 60 {
		many[fmt.Sprintf("in%02d", i)] = "v"
	}
	many["in00"] = strings.Repeat("x", protocol.MaxInputValue+10) + "tail"
	many["in01"] = "a\x00b"
	upsert(protocol.TimelineRecord{Seq: 0, Name: "Initialize job", Kind: protocol.KindInit, Status: protocol.StepCompleted, Result: protocol.Succeeded},
		protocol.TimelineRecord{Seq: 1, Name: "Run", Kind: protocol.KindTask, Status: protocol.StepRunning, Inputs: many},
		protocol.TimelineRecord{Seq: 2, Name: "old agent", Status: protocol.StepRunning})
	if r := rec(0); r.Kind != protocol.KindInit || len(r.Inputs) != 0 {
		t.Fatalf("init record %+v", r)
	}
	r := rec(1)
	if len(r.Inputs) != protocol.MaxRecordInputs || len(r.Inputs["in00"]) != protocol.MaxInputValue || r.Inputs["in01"] != "a\uFFFDb" || r.Inputs["in59"] != "" {
		t.Fatalf("inputs: %d entries, in00 %d bytes, in01 %q, in59 %q", len(r.Inputs), len(r.Inputs["in00"]), r.Inputs["in01"], r.Inputs["in59"])
	}
	if rec(2).Kind != protocol.KindTask {
		t.Fatalf("a record without a kind is a task: %+v", rec(2))
	}

	// The completed record has no inputs and no kind, as an old completion would: both stay.
	upsert(protocol.TimelineRecord{Seq: 1, Name: "Run", Status: protocol.StepCompleted, Result: protocol.Succeeded})
	if r := rec(1); r.Status != protocol.StepCompleted || len(r.Inputs) != protocol.MaxRecordInputs || r.Kind != protocol.KindTask {
		t.Fatalf("after completion: %+v", r)
	}
	upsert(protocol.TimelineRecord{Seq: 1, Name: "Run", Kind: protocol.KindCheckout, Status: protocol.StepRunning, Inputs: map[string]string{"z": "1"}})
	if r := rec(1); r.Status != protocol.StepCompleted || len(r.Inputs) != protocol.MaxRecordInputs {
		t.Fatalf("a running record replaced a completed one: %+v", r)
	}
	// Two records of one seq in one batch merge the same way.
	upsert(protocol.TimelineRecord{Seq: 2, Name: "s", Kind: protocol.KindPost, Status: protocol.StepRunning, Inputs: map[string]string{"a": "1"}},
		protocol.TimelineRecord{Seq: 2, Name: "s", Status: protocol.StepRunning})
	if r := rec(2); r.Kind != protocol.KindPost || r.Inputs["a"] != "1" {
		t.Fatalf("batch of two: %+v", r)
	}
	if err := store.UpsertTimeline(ctx, pool, k, []protocol.TimelineRecord{{Seq: 1, Kind: "deploy", Status: protocol.StepRunning}}); !errors.Is(err, store.ErrInvalid) {
		t.Fatalf("unknown kind: %v", err)
	}
}
