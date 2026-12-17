// SPDX-License-Identifier: Apache-2.0

package retention

import (
	"context"
	"io"
	"log/slog"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"minzo.dev/minzo/internal/server/store"
	"minzo.dev/minzo/internal/server/store/storetest"
)

var ctx = context.Background()

// fixture holds dispatches of one pool, made through SQL so their age can be set.
type fixture struct {
	t        *testing.T
	pool     *pgxpool.Pool
	p        int64 // the pool
	pipeline int64 // of every run, created by the first newRun
}

func newFixture(t *testing.T) *fixture {
	pool := storetest.New(t)
	p, err := store.CreatePool(ctx, pool, "p", "", false)
	if err != nil {
		t.Fatal(err)
	}
	return &fixture{t: t, pool: pool, p: p.ID}
}

func (f *fixture) exec(sql string, args ...any) {
	f.t.Helper()
	if _, err := f.pool.Exec(ctx, sql, args...); err != nil {
		f.t.Fatal(err)
	}
}

func (f *fixture) count(sql string, args ...any) int {
	f.t.Helper()
	var n int
	if err := f.pool.QueryRow(ctx, sql, args...).Scan(&n); err != nil {
		f.t.Fatal(err)
	}
	return n
}

// newRun creates a run, completed or queued, of a pipeline created on first use.
func (f *fixture) newRun(completed bool) int64 {
	f.t.Helper()
	if f.pipeline == 0 {
		store.CreateProject(ctx, f.pool, "platform")
		c, err := store.CreateConnection(ctx, f.pool, store.Connection{Project: "platform", Name: "c", Kind: "generic-git",
			URL: "https://git.example", Auth: []byte("sealed"), TriggerMode: "webhook", PollIntervalSeconds: 60})
		if err != nil {
			f.t.Fatal(err)
		}
		r, err := store.UpsertRepository(ctx, f.pool, c.ID, "team/app")
		if err != nil {
			f.t.Fatal(err)
		}
		pl, err := store.CreatePipeline(ctx, f.pool, store.NewPipeline{Project: "platform", Name: "app", RepositoryID: r.ID,
			DefaultBranch: "main", YAMLPath: "pipeline.yml", StatusName: "app"})
		if err != nil {
			f.t.Fatal(err)
		}
		f.pipeline = pl.ID
	}
	nr := store.NewRun{PipelineID: f.pipeline, Reason: "Manual", SourceBranch: "refs/heads/main"}
	if completed {
		nr.Result = "Failed"
	}
	var run store.Run
	if err := store.InTx(ctx, f.pool, func(tx pgx.Tx) (err error) {
		if _, err = store.LockPipeline(ctx, tx, f.pipeline); err != nil {
			return err
		}
		run, err = store.CreateRun(ctx, tx, nr)
		return err
	}); err != nil {
		f.t.Fatal(err)
	}
	return run.ID
}

// dispatch creates a dispatch of run (0: none) finished ago (""; still running) with lines log
// lines and one variable.
func (f *fixture) dispatch(run int64, ago string, lines int) int64 {
	f.t.Helper()
	var id int64
	if err := f.pool.QueryRow(ctx, `INSERT INTO dispatches (pool_id, run_id, status, finished_at)
		VALUES ($1, nullif($2, 0), CASE WHEN $3 = '' THEN 'running' ELSE 'finished' END, now() - nullif($3, '')::interval)
		RETURNING id`, f.p, run, ago).Scan(&id); err != nil {
		f.t.Fatal(err)
	}
	f.exec(`INSERT INTO log_lines (dispatch_id, step_seq, line_no, ts, text) SELECT $1, 1, n, now(), 'x' FROM generate_series(1, $2) n`, id, lines)
	f.exec(`INSERT INTO run_variables (dispatch_id, step_name, name, run_id, is_output, sealed) VALUES ($1, '', 'v', nullif($2, 0), false, '\x01')`, id, run)
	return id
}

func (f *fixture) lines(id int64) int {
	return f.count("SELECT count(*) FROM log_lines WHERE dispatch_id = $1", id)
}
func (f *fixture) vars(id int64) int {
	return f.count("SELECT count(*) FROM run_variables WHERE dispatch_id = $1", id)
}

// TestPass covers R31 and KTD16.
func TestPass(t *testing.T) {
	f := newFixture(t)
	done, waiting := f.newRun(true), f.newRun(false)
	old := f.dispatch(done, "31 days", 25_000)
	young := f.dispatch(done, "29 days", 5)
	running := f.dispatch(0, "", 5)
	oldWaiting := f.dispatch(waiting, "31 days", 5)
	noRun := f.dispatch(0, "40 days", 5)

	p := New(f.pool, slog.New(slog.NewTextHandler(io.Discard, nil)), Options{Days: 30, Chunk: 10_000})
	if err := p.Pass(ctx); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		name        string
		id          int64
		lines, vars int
		purged      bool
	}{
		{"31 days, completed run", old, 0, 0, true},
		{"29 days", young, 5, 1, false},
		{"running", running, 5, 1, false},
		{"31 days, run still running", oldWaiting, 0, 1, false},
		{"40 days, no run", noRun, 0, 0, true},
	} {
		purged := f.count("SELECT count(*) FROM dispatches WHERE id = $1 AND logs_purged_at IS NOT NULL", c.id) == 1
		if f.lines(c.id) != c.lines || f.vars(c.id) != c.vars || purged != c.purged {
			t.Errorf("%s: %d lines, %d variables, purged %v", c.name, f.lines(c.id), f.vars(c.id), purged)
		}
	}

	// A second pass visits no purged dispatch: a line added to one stays.
	f.exec(`INSERT INTO log_lines (dispatch_id, step_seq, line_no, ts, text) VALUES ($1, 9, 1, now(), 'late')`, old)
	if err := p.Pass(ctx); err != nil {
		t.Fatal(err)
	}
	if f.lines(old) != 1 || f.lines(young) != 5 {
		t.Fatalf("second pass: old %d lines, young %d", f.lines(old), f.lines(young))
	}
}

// TestDisabled: Days 0 deletes nothing.
func TestDisabled(t *testing.T) {
	f := newFixture(t)
	old := f.dispatch(0, "400 days", 5)
	p := New(f.pool, slog.New(slog.NewTextHandler(io.Discard, nil)), Options{})
	if err := p.Pass(ctx); err != nil {
		t.Fatal(err)
	}
	if f.lines(old) != 5 || f.vars(old) != 1 {
		t.Fatalf("%d lines, %d variables", f.lines(old), f.vars(old))
	}
}

// TestOverride covers the admin log-retention setting (rebrand): it overrides MZ_LOG_RETENTION_DAYS
// both ways. It purges when the env fallback is 0 (keep for ever), and 0 keeps logs for ever even
// when the fallback would purge.
func TestOverride(t *testing.T) {
	f := newFixture(t)
	done := f.newRun(true)
	old := f.dispatch(done, "31 days", 5)
	if err := store.SetLogRetentionDays(ctx, f.pool, 30, 0); err != nil {
		t.Fatal(err)
	}
	p := New(f.pool, slog.New(slog.NewTextHandler(io.Discard, nil)), Options{Chunk: 10_000}) // env fallback 0
	if err := p.Pass(ctx); err != nil {
		t.Fatal(err)
	}
	if f.lines(old) != 0 {
		t.Fatalf("the admin setting did not override the env fallback of 0: %d lines left", f.lines(old))
	}
	if err := store.SetLogRetentionDays(ctx, f.pool, 0, 0); err != nil {
		t.Fatal(err)
	}
	kept := f.dispatch(done, "31 days", 5)
	p2 := New(f.pool, slog.New(slog.NewTextHandler(io.Discard, nil)), Options{Days: 30, Chunk: 10_000})
	if err := p2.Pass(ctx); err != nil {
		t.Fatal(err)
	}
	if f.lines(kept) != 5 {
		t.Fatalf("the admin setting of 0 did not keep logs over the env fallback of 30: %d lines left", f.lines(kept))
	}
}

// TestUnreadableSetting: a pass that cannot read the admin's window deletes nothing, rather than
// falling back to MZ_LOG_RETENTION_DAYS.
func TestUnreadableSetting(t *testing.T) {
	f := newFixture(t)
	old := f.dispatch(f.newRun(true), "31 days", 5)
	f.exec("ALTER TABLE retention_settings RENAME TO retention_settings_gone")
	p := New(f.pool, slog.New(slog.NewTextHandler(io.Discard, nil)), Options{Days: 30, Chunk: 10_000})
	if err := p.Pass(ctx); err == nil || f.lines(old) != 5 {
		t.Fatalf("pass: %v, %d lines left; want an error and 5", err, f.lines(old))
	}
}
