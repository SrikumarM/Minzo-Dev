// SPDX-License-Identifier: Apache-2.0

package api

import (
	"net/http"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"minzo.dev/minzo/internal/server/store"
)

// TestParallelTrialsDoNotBlock: many guarded deletes at once, on a pool with few free connections,
// all answer. Each trial holds a transaction while its handler reads; were those reads to take a
// second connection without a bound, the trials would wait on each other for ever.
func TestParallelTrialsDoNotBlock(t *testing.T) {
	e := newEnv(t)
	ann, _ := e.user("ann", global("admin")), e.user("bob", global("admin"))
	cookie := e.session(ann)
	if _, err := store.CreateProject(ctx, e.pool, "web"); err != nil {
		t.Fatal(err)
	}
	e.do(req{method: "PUT", path: "/api/approval-requests/settings", body: map[string]any{"approvals": 1, "kinds": []string{"pipeline.delete"}},
		cookie: cookie, csrf: true}).want(http.StatusOK)

	var held []*pgxpool.Conn
	for e.pool.Stat().MaxConns()-int32(len(held)) > 3 {
		c, err := e.pool.Acquire(ctx)
		if err != nil {
			t.Fatal(err)
		}
		held = append(held, c)
	}
	defer func() {
		for _, c := range held {
			c.Release()
		}
	}()

	codes := make([]int, 20)
	var wg sync.WaitGroup
	for i := range codes {
		wg.Go(func() {
			codes[i] = e.do(req{method: "DELETE", path: "/api/projects/web/pipelines/999", cookie: cookie, csrf: true}).Code
		})
	}
	done := make(chan struct{})
	go func() { wg.Wait(); close(done) }()
	select {
	case <-done:
	case <-time.After(30 * time.Second):
		t.Fatal("parallel guarded deletes did not answer: the trials wait on each other for a connection")
	}
	for i, c := range codes {
		if c != http.StatusNotFound {
			t.Fatalf("delete %d: %d, want 404", i, c)
		}
	}
}
