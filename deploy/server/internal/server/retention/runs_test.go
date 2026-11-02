// SPDX-License-Identifier: Apache-2.0

package retention

import (
	"fmt"
	"io"
	"log/slog"
	"slices"
	"testing"
	"time"

	"github.com/batikair/pipelines/internal/server/objects/objectstest"
	"github.com/batikair/pipelines/internal/server/store"
)

func runPruner(f *fixture, objs *objectstest.Fake, o RunOptions) *RunPruner {
	o.Pause = time.Millisecond
	return NewRunPruner(f.pool, objs, slog.New(slog.NewTextHandler(io.Discard, nil)), o)
}

func (f *fixture) runIDs() []int64 {
	f.t.Helper()
	rows, err := f.pool.Query(ctx, "SELECT id FROM runs ORDER BY id")
	if err != nil {
		f.t.Fatal(err)
	}
	defer rows.Close()
	var out []int64
	for rows.Next() {
		var id int64
		rows.Scan(&id)
		out = append(out, id)
	}
	return out
}

func intPtr(v int) *int { return &v }

// TestRunPruner: the pruner deletes exactly the runs the dry run listed, through the run delete
// path (rows and artifacts gone, objects queued, then swept, each deletion audited), and keeps a
// pinned run, an unfinished run and the runs the policy keeps.
func TestRunPruner(t *testing.T) {
	f := newFixture(t)
	objs := objectstest.New(t)
	var old []int64
	for range 6 {
		old = append(old, f.artifactRun(objs, 40))
	}
	pinned := old[1]
	user, err := store.CreateUser(ctx, f.pool, "keeper", "", "", "hash", false)
	if err != nil {
		t.Fatal(err)
	}
	f.exec(`INSERT INTO run_leases (run_id, kind, created_by_user_id, note) VALUES ($1, 'pin', $2, '')`, pinned, user.ID)
	open := f.newRun(false)

	p := runPruner(f, objs, RunOptions{Batch: 2})
	if n, err := p.Pass(ctx); err != nil || n != 0 {
		t.Fatalf("no policy: deleted %d: %v", n, err)
	}
	if got := f.runIDs(); len(got) != 7 {
		t.Fatalf("no policy deleted runs: %v", got)
	}

	policy := store.Policy{KeepRuns: intPtr(2)}
	if err := store.SetPolicy(ctx, f.pool, store.RetentionScope{}, policy, 0); err != nil {
		t.Fatal(err)
	}
	preview, err := store.PreviewCandidates(ctx, f.pool, store.RetentionScope{}, nil, 1000)
	if err != nil {
		t.Fatal(err)
	}
	// Newest two (old[4], old[5]) are kept, the pin (old[1]) is kept, the unfinished run is not counted.
	if want := []int64{old[0], old[2], old[3]}; !slices.Equal(preview, want) {
		t.Fatalf("dry run %v, want %v", preview, want)
	}

	got, err := p.Pass(ctx)
	if err != nil || got != len(preview) {
		t.Fatalf("deleted %d, dry run %d: %v", got, len(preview), err)
	}
	if left := f.runIDs(); !slices.Equal(left, []int64{old[1], old[4], old[5], open}) {
		t.Errorf("runs left %v", left)
	}
	if f.count("SELECT count(*) FROM artifacts WHERE run_id = ANY($1)", preview) != 0 {
		t.Error("artifacts of deleted runs remain")
	}
	if f.count("SELECT count(*) FROM object_deletions WHERE object_key = ANY($1)", []string{fmt.Sprint("k/", old[0]), fmt.Sprint("k/", old[2]), fmt.Sprint("k/", old[3])}) != 3 {
		t.Error("objects not queued for deletion")
	}
	if f.count("SELECT count(*) FROM audit_log WHERE action = 'run.delete' AND actor_user_id IS NULL AND data ->> 'by' = 'retention'") != 3 ||
		f.count("SELECT count(*) FROM audit_log WHERE action = 'retention.pass'") != 1 {
		t.Error("deletions or the pass summary not audited")
	}

	// The queued objects are deleted by the sweep that follows once the marks are due.
	f.due()
	if n, err := p.Pass(ctx); err != nil || n != 0 {
		t.Fatalf("second pass deleted %d: %v", n, err)
	}
	for _, i := range []int{0, 2, 3} {
		if _, ok := objs.Get(fmt.Sprint("k/", old[i])); ok {
			t.Errorf("object of run %d not swept", i)
		}
	}
	for _, i := range []int{1, 4, 5} {
		if _, ok := objs.Get(fmt.Sprint("k/", old[i])); !ok {
			t.Errorf("object of kept run %d deleted", i)
		}
	}
}

// TestRunPrunerBounds: a pass deletes at most PassRuns runs, the rest wait for the next pass.
func TestRunPrunerBounds(t *testing.T) {
	f := newFixture(t)
	objs := objectstest.New(t)
	for range 8 {
		f.artifactRun(objs, 40)
	}
	if err := store.SetPolicy(ctx, f.pool, store.RetentionScope{}, store.Policy{KeepRuns: intPtr(1)}, 0); err != nil {
		t.Fatal(err)
	}
	p := runPruner(f, objs, RunOptions{PassRuns: 3, Batch: 2})
	if got, err := p.Pass(ctx); err != nil || got != 3 {
		t.Fatalf("first pass deleted %d: %v", got, err)
	}
	if got, err := p.Pass(ctx); err != nil || got != 3 {
		t.Fatalf("second pass deleted %d: %v", got, err)
	}
	if got, err := p.Pass(ctx); err != nil || got != 1 || len(f.runIDs()) != 1 {
		t.Fatalf("third pass deleted %d, %d runs left: %v", got, len(f.runIDs()), err)
	}
}
