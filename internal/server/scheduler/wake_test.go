// SPDX-License-Identifier: Apache-2.0

package scheduler

import (
	"context"
	"testing"

	"github.com/jackc/pgx/v5"
)

// A reconcile that recomputed the git status wakes the status workers once, after its commit; one
// that recomputed nothing does not (KTD16).
func TestStatusWakeAfterCommit(t *testing.T) {
	f := newFixture(t)
	f.s.o.Recompute = func(context.Context, pgx.Tx, int64, string) error { return nil }
	run := f.newRun(newPlan(stage("Build", nil, job("Compile"))))
	var seen []string // the run's status as another connection sees it at each wake
	f.s.o.StatusWake = func() { seen = append(seen, f.run(run.ID).Status) }

	f.reconcile(run.ID) // the run and its first instance start: one recompute
	if len(seen) != 1 || seen[0] != "running" {
		t.Fatalf("wakes after the start saw %v, want one that sees the committed running run", seen)
	}
	f.reconcile(run.ID) // nothing changed: no recompute
	if len(seen) != 1 {
		t.Fatalf("%d wakes after a reconcile that recomputed nothing, want 1 in all", len(seen))
	}
}
