// SPDX-License-Identifier: Apache-2.0

package auditchain_test

import (
	"context"
	"io"
	"log/slog"
	"testing"
	"time"

	"github.com/batikair/pipelines/internal/server/auditchain"
	"github.com/batikair/pipelines/internal/server/store"
	"github.com/jackc/pgx/v5/pgxpool"
)

var ctx = context.Background()

var discard = slog.New(slog.NewTextHandler(io.Discard, nil))

// TestCanonicalGolden pins the canonical bytes of plan R41: fields in fixed order, a null actor,
// data keys sorted at every depth, numbers as stored, no HTML escaping, and at in UTC with
// microseconds.
func TestCanonicalGolden(t *testing.T) {
	r := store.ChainRow{Seq: 7, ID: 42, At: time.Date(2026, 10, 23, 9, 0, 0, 123456000, time.FixedZone("MYT", 8*3600)),
		Action: "user.update", TargetType: "user", TargetID: "3",
		Data: []byte(`{"z": {"b": 2.50, "a": [1, {"y": null, "x": "<&>"}]}, "a": 1e2, "m": -0.000100}`)}
	got, err := auditchain.Canonical(r)
	if err != nil {
		t.Fatal(err)
	}
	const want = `{"seq":7,"id":42,"at":"2026-10-23T01:00:00.123456Z","actor":null,"action":"user.update","targetType":"user",` +
		`"targetId":"3","data":{"a":1e2,"m":-0.000100,"z":{"a":[1,{"x":"<&>","y":null}],"b":2.50}}}`
	if string(got) != want {
		t.Fatalf("canonical\n got %s\nwant %s", got, want)
	}
	r.ActorID, r.At = 5, time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	got, _ = auditchain.Canonical(r)
	if want := `{"seq":7,"id":42,"at":"2026-01-02T03:04:05.000000Z","actor":5,`; string(got[:len(want)]) != want {
		t.Fatalf("canonical %s, want prefix %s", got, want)
	}
}

// addRows writes n audit rows with nested data and a decimal number, like the writers do.
func addRows(t *testing.T, pool *pgxpool.Pool, n int) {
	t.Helper()
	if _, err := pool.Exec(ctx, `INSERT INTO audit_log (action, target_type, target_id, data)
		SELECT 'test.event', 'test', g::text, jsonb_build_object('n', g, 'price', 1.50, 'nested', jsonb_build_object('b', 'x', 'a', g))
		FROM generate_series(1, $1) g`, n); err != nil {
		t.Fatal(err)
	}
}

// seal runs one sealer pass and returns how many rows it sealed.
func seal(t *testing.T, pool *pgxpool.Pool) int {
	t.Helper()
	n, err := auditchain.NewSealer(pool, discard, auditchain.Options{}).Pass(ctx)
	if err != nil {
		t.Fatal(err)
	}
	return n
}

func verify(t *testing.T, pool *pgxpool.Pool, anchor *auditchain.Anchor) auditchain.Report {
	t.Helper()
	r, err := auditchain.Verify(ctx, pool, anchor)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

// tamper runs sql with the append-only trigger off, as a database superuser could.
func tamper(t *testing.T, pool *pgxpool.Pool, sql string) {
	t.Helper()
	for _, s := range []string{"ALTER TABLE audit_log DISABLE TRIGGER audit_log_append_only", sql,
		"ALTER TABLE audit_log ENABLE TRIGGER audit_log_append_only"} {
		if _, err := pool.Exec(ctx, s); err != nil {
			t.Fatalf("%s: %v", s, err)
		}
	}
}
