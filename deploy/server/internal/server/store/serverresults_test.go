// SPDX-License-Identifier: Apache-2.0

package store_test

import (
	"errors"
	"testing"

	"github.com/batikair/pipelines/internal/server/store"
	"github.com/batikair/pipelines/internal/server/store/storetest"
)

// TestServerResults covers KTD10: an attempt has no result until one is added, and the first
// result of an attempt wins.
func TestServerResults(t *testing.T) {
	pool := storetest.New(t)
	_, job := runWithJob(t, pool, "server")
	if _, err := store.ServerResultOf(ctx, pool, job.ID, 0, 1); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("no result yet: err %v", err)
	}
	first := store.ServerResult{Status: 200, Passed: true, Message: "HTTP 200"}
	for _, r := range []store.ServerResult{first, {Status: 0, Message: "timeout"}} {
		if err := store.AddServerResult(ctx, pool, job.ID, 0, 1, r); err != nil {
			t.Fatal(err)
		}
	}
	if got, err := store.ServerResultOf(ctx, pool, job.ID, 0, 1); err != nil || got != first {
		t.Fatalf("result %+v, err %v; want %+v", got, err, first)
	}
	if _, err := store.ServerResultOf(ctx, pool, job.ID, 0, 2); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("another attempt: err %v", err)
	}
}
