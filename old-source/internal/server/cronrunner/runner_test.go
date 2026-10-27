// SPDX-License-Identifier: Apache-2.0

package cronrunner

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/batikair/pipelines/internal/pipeline/schema"
	"github.com/batikair/pipelines/internal/server/store"
	"github.com/batikair/pipelines/internal/server/store/storetest"
)

var ctx = context.Background()

// pipeline registers a pipeline whose default-branch rules hold one schedule per cron, in order.
func pipeline(t *testing.T, db store.DB, crons ...string) (int64, []schema.Schedule) {
	t.Helper()
	if _, err := store.CreateProject(ctx, db, "platform"); err != nil {
		t.Fatal(err)
	}
	c, err := store.CreateConnection(ctx, db, store.Connection{Project: "platform", Name: "repos", Kind: "github",
		URL: "https://git.example", Auth: []byte("sealed-auth"), TriggerMode: "webhook", PollIntervalSeconds: 60})
	if err != nil {
		t.Fatal(err)
	}
	repo, err := store.UpsertRepository(ctx, db, c.ID, "platform/app")
	if err != nil {
		t.Fatal(err)
	}
	p, err := store.CreatePipeline(ctx, db, store.NewPipeline{Project: "platform", Name: "app", RepositoryID: repo.ID,
		DefaultBranch: "main", YAMLPath: "pipeline.yml", StatusName: "app"})
	if err != nil {
		t.Fatal(err)
	}
	var ss []schema.Schedule
	for _, c := range crons {
		ss = append(ss, schema.Schedule{Cron: c, Branches: schema.Filter{Include: []string{"main"}}})
	}
	if err := store.SetRules(ctx, db, p.ID, strings.Repeat("a", 40), Rules{Schedules: ss}, nil); err != nil {
		t.Fatal(err)
	}
	return p.ID, ss
}

// TestPass covers R26 and KTD15: each schedule firing is queued once, whichever runner sees its
// minute, and a runner catches up only on the minutes it missed in its own term.
func TestPass(t *testing.T) {
	type pass struct {
		runner int    // passes of one runner are one leadership term
		at     string // the database clock on 2026-10-22, UTC
	}
	tests := []struct {
		name   string
		crons  []string
		passes []pass
		want   []string // position@minute of each queued event, in queue order
	}{
		{"one event in the firing minute", []string{"0 2 * * *"},
			[]pass{{0, "02:00:10"}, {0, "02:00:40"}, {0, "02:01:05"}}, []string{"0@02:00"}},
		{"a leader change inside the minute", []string{"0 2 * * *"},
			[]pass{{0, "02:00:05"}, {1, "02:00:50"}}, []string{"0@02:00"}},
		{"a new term does not catch up", []string{"0 2 * * *"},
			[]pass{{0, "02:05:00"}, {0, "02:06:00"}}, nil},
		{"a gap inside a term", []string{"1-3 2 * * *"},
			[]pass{{0, "02:00:00"}, {0, "02:04:30"}}, []string{"0@02:01", "0@02:02", "0@02:03"}},
		{"an invalid cron", []string{"61 * * * *", "0 2 * * *"},
			[]pass{{0, "02:00:00"}}, []string{"1@02:00"}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			db := storetest.New(t)
			id, ss := pipeline(t, db, tc.crons...)
			var clock time.Time
			runners := map[int]*Runner{}
			for _, p := range tc.passes {
				r := runners[p.runner]
				if r == nil {
					r = New(db, slog.New(slog.NewTextHandler(io.Discard, nil)), Options{})
					r.now = func(context.Context) (time.Time, error) { return clock, nil }
					runners[p.runner] = r
				}
				var err error
				if clock, err = time.Parse(time.DateTime, "2026-10-22 "+p.at); err != nil {
					t.Fatal(err)
				}
				if err := r.Pass(ctx); err != nil {
					t.Fatal(err)
				}
			}

			rows, err := db.Query(ctx, `SELECT coalesce(pipeline_id, 0), payload FROM trigger_events WHERE kind = 'schedule'
				ORDER BY id`)
			if err != nil {
				t.Fatal(err)
			}
			defer rows.Close()
			var got []string
			for rows.Next() {
				var pipe int64
				var e Event
				var payload []byte
				if err := rows.Scan(&pipe, &payload); err != nil {
					t.Fatal(err)
				}
				if err := json.Unmarshal(payload, &e); err != nil {
					t.Fatal(err)
				}
				pos := slices.IndexFunc(ss, func(s schema.Schedule) bool { return s.Cron == e.Schedule.Cron })
				if pipe != id || pos < 0 || e.Key != Key(ss[pos], pos) || !slices.Equal(e.Schedule.Branches.Include, []string{"main"}) {
					t.Fatalf("event of pipeline %d: %s", pipe, payload)
				}
				got = append(got, fmt.Sprintf("%d@%s", pos, e.Minute.UTC().Format("15:04")))
			}
			if err := rows.Err(); err != nil {
				t.Fatal(err)
			}
			if !slices.Equal(got, tc.want) {
				t.Fatalf("queued %v, want %v", got, tc.want)
			}
		})
	}
}

// TestKey: the key changes with the cron, the branches, the display name and the position, and
// with nothing else.
func TestKey(t *testing.T) {
	base := schema.Schedule{Cron: "0 2 * * *", DisplayName: "nightly", Branches: schema.Filter{Include: []string{"main"}}}
	k := Key(base, 0)
	if Key(base, 0) != k {
		t.Fatal("the key is not stable")
	}
	for name, s := range map[string]schema.Schedule{
		"cron":         {Cron: "0 3 * * *", DisplayName: "nightly", Branches: base.Branches},
		"display name": {Cron: base.Cron, DisplayName: "nightly 2", Branches: base.Branches},
		"include":      {Cron: base.Cron, DisplayName: "nightly", Branches: schema.Filter{Include: []string{"release/*"}}},
		"exclude":      {Cron: base.Cron, DisplayName: "nightly", Branches: schema.Filter{Include: []string{"main"}, Exclude: []string{"main"}}},
	} {
		if Key(s, 0) == k {
			t.Errorf("changing the %s keeps the key", name)
		}
	}
	if Key(base, 1) == k {
		t.Error("changing the position keeps the key")
	}
	if Key(schema.Schedule{Cron: base.Cron, DisplayName: "nightly", Branches: base.Branches, Always: true, Batch: true}, 0) != k {
		t.Error("always and batch change the key")
	}
}
