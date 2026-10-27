// SPDX-License-Identifier: Apache-2.0

package auditchain_test

import (
	"bytes"
	"context"
	"encoding/hex"
	"log/slog"
	"strings"
	"sync"
	"testing"
	"testing/fstest"
	"time"

	"github.com/batikair/pipelines/internal/server/auditchain"
	"github.com/batikair/pipelines/internal/server/store"
	"github.com/batikair/pipelines/internal/server/store/storetest"
	"github.com/batikair/pipelines/migrations"
)

// TestSealUpgrade covers AE13 (R42, R43): 2,000 rows written at migration 0010 get sequences 1 to
// 2,000 in id order on the first pass after the upgrade, and the chain verifies.
func TestSealUpgrade(t *testing.T) {
	pool, err := store.Open(ctx, storetest.Database(t, false), 10*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	old := fstest.MapFS{}
	entries, _ := migrations.FS.ReadDir(".")
	for _, e := range entries {
		if strings.HasSuffix(e.Name(), ".sql") && e.Name() < "0011" {
			b, _ := migrations.FS.ReadFile(e.Name())
			old[e.Name()] = &fstest.MapFile{Data: b}
		}
	}
	if _, err := store.Migrate(ctx, pool, old); err != nil {
		t.Fatal(err)
	}
	addRows(t, pool, 2000)
	if _, err := store.Migrate(ctx, pool, migrations.FS); err != nil {
		t.Fatal(err)
	}

	if n := seal(t, pool); n != 2000 {
		t.Fatalf("sealed %d rows, want 2000", n)
	}
	var inOrder int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM (SELECT seq, row_number() OVER (ORDER BY id) AS n FROM audit_log) x
		WHERE seq = n`).Scan(&inOrder); err != nil || inOrder != 2000 {
		t.Fatalf("%d rows in id order, %v; want 2000", inOrder, err)
	}
	if r := verify(t, pool, nil); !r.OK() || r.Count != 2000 || r.Head.Seq != 2000 {
		t.Fatalf("verify %+v", r)
	}
}

// TestSealConcurrent covers R42: two sealers started at once leave one gap-free chain.
func TestSealConcurrent(t *testing.T) {
	pool := storetest.New(t)
	addRows(t, pool, 3000)
	var wg sync.WaitGroup
	sealed := make([]int, 2)
	errs := make([]error, 2)
	for i := range 2 {
		wg.Go(func() {
			sealed[i], errs[i] = auditchain.NewSealer(pool, discard, auditchain.Options{Batch: 100}).Pass(ctx)
		})
	}
	wg.Wait()
	if errs[0] != nil || errs[1] != nil || sealed[0]+sealed[1] != 3000 {
		t.Fatalf("sealed %v, errors %v", sealed, errs)
	}
	if r := verify(t, pool, nil); !r.OK() || r.Count != 3000 || r.Unsealed != 0 {
		t.Fatalf("verify %+v", r)
	}
}

// TestSealLateCommit covers R42: rows are sealed in the order the sealer first sees them, so a
// row committed after a later id was sealed gets the next sequence.
func TestSealLateCommit(t *testing.T) {
	pool := storetest.New(t)
	tx, err := pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback(ctx)
	if err := store.Audit(ctx, tx, store.Event{Action: "late"}); err != nil {
		t.Fatal(err)
	}
	if err := store.Audit(ctx, pool, store.Event{Action: "early"}); err != nil {
		t.Fatal(err)
	}
	if n := seal(t, pool); n != 1 {
		t.Fatalf("first pass sealed %d rows, want 1", n)
	}
	if err := tx.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	if n := seal(t, pool); n != 1 {
		t.Fatalf("second pass sealed %d rows, want 1", n)
	}
	var got string
	pool.QueryRow(ctx, "SELECT string_agg(action || ':' || seq, ' ' ORDER BY id) FROM audit_log").Scan(&got)
	if got != "late:2 early:1" {
		t.Fatalf("rows by id %q, want late:2 early:1", got)
	}
	if r := verify(t, pool, nil); !r.OK() || r.Count != 2 {
		t.Fatalf("verify %+v", r)
	}
}

// TestSealerLogsHead covers R46: the sealer logs the head, the operator's anchor, when its term
// starts.
func TestSealerLogsHead(t *testing.T) {
	pool := storetest.New(t)
	addRows(t, pool, 3)
	var buf syncBuffer
	ctx, cancel := context.WithCancel(ctx)
	done := make(chan struct{})
	go func() {
		auditchain.NewSealer(pool, slog.New(slog.NewTextHandler(&buf, nil)), auditchain.Options{Tick: 10 * time.Millisecond}).Run(ctx)
		close(done)
	}()
	for deadline := time.Now().Add(10 * time.Second); !strings.Contains(buf.String(), "audit head") && time.Now().Before(deadline); {
		time.Sleep(10 * time.Millisecond)
	}
	cancel()
	<-done
	head, err := store.AuditHead(context.Background(), pool)
	if err != nil {
		t.Fatal(err)
	}
	if log := buf.String(); strings.Count(log, "audit head") != 1 || !strings.Contains(log, "seq=3 hash="+hex.EncodeToString(head.Hash)) {
		t.Fatalf("log %q, want one head line at seq 3", log)
	}
}

type syncBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (s *syncBuffer) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.Write(p)
}
func (s *syncBuffer) String() string { s.mu.Lock(); defer s.mu.Unlock(); return s.b.String() }
