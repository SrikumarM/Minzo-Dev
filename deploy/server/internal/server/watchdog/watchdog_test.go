// SPDX-License-Identifier: Apache-2.0

package watchdog

import (
	"context"
	"crypto/rand"
	"io"
	"log/slog"
	"testing"
	"time"

	"github.com/batikair/pipelines/internal/protocol"
	"github.com/batikair/pipelines/internal/server/store"
	"github.com/batikair/pipelines/internal/server/store/storetest"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

var ctx = context.Background()

type fixture struct {
	t     *testing.T
	db    *pgxpool.Pool
	w     *Watchdog
	clock time.Time
	pool  int64
	n     int
}

func newFixture(t *testing.T) *fixture {
	db := storetest.New(t)
	p, err := store.CreatePool(ctx, db, "linux", "", false)
	if err != nil {
		t.Fatal(err)
	}
	f := &fixture{t: t, db: db, pool: p.ID, clock: time.Now()}
	f.w = New(db, slog.New(slog.NewTextHandler(io.Discard, nil)), Options{})
	f.w.now = func() time.Time { return f.clock }
	return f
}

// pass runs a pass at the fixture's clock, then moves the clock on by d.
func (f *fixture) pass(d time.Duration) {
	f.t.Helper()
	if err := f.w.Pass(ctx); err != nil {
		f.t.Fatal(err)
	}
	f.clock = f.clock.Add(d)
}

// agent inserts an agent that last heartbeat ago. An offline one went offline then too.
func (f *fixture) agent(online bool, ago time.Duration) (id int64, secret []byte) {
	f.t.Helper()
	f.n++
	secret = make([]byte, 32)
	rand.Read(secret)
	err := f.db.QueryRow(ctx, `INSERT INTO agents (pool_id, name, secret_hash, enabled, online, offline_at, last_heartbeat_at)
		VALUES ($1, 'a' || $2::int, $3, true, $4, CASE WHEN $4 THEN NULL ELSE now() - make_interval(secs => $5) END,
			now() - make_interval(secs => $5)) RETURNING id`, f.pool, f.n, secret, online, ago.Seconds()).Scan(&id)
	if err != nil {
		f.t.Fatal(err)
	}
	return id, secret
}

// running starts a dispatch on agent.
func (f *fixture) running(agent int64) int64 {
	f.t.Helper()
	id, err := store.CreateDispatch(ctx, f.db, store.NewDispatch{PoolID: f.pool})
	if err == nil {
		_, err = f.db.Exec(ctx, `UPDATE dispatches SET status = 'running', agent_id = $2, claimed_at = now(), started_at = now(),
			timeout_at = now() + interval '1 hour' WHERE id = $1`, id, agent)
	}
	if err != nil {
		f.t.Fatal(err)
	}
	return id
}

func (f *fixture) online(agent int64) bool {
	f.t.Helper()
	a, err := store.AgentByID(ctx, f.db, agent)
	if err != nil {
		f.t.Fatal(err)
	}
	return a.State != "offline"
}

func (f *fixture) dispatch(id int64) store.Dispatch {
	f.t.Helper()
	d, err := store.DispatchByID(ctx, f.db, id)
	if err != nil {
		f.t.Fatal(err)
	}
	return d
}

func (f *fixture) lost(id int64) bool { return f.failed(id, protocol.IssueAgentLost) }

// failed reports whether dispatch id failed with an issue of code.
func (f *fixture) failed(id int64, code string) bool {
	d := f.dispatch(id)
	return d.Status == "finished" && *d.Result == protocol.Failed && d.Issues[0].Code == code
}

// queued queues d in the fixture's pool.
func (f *fixture) queued(d store.NewDispatch) int64 {
	f.t.Helper()
	d.PoolID = f.pool
	id, err := store.CreateDispatch(ctx, f.db, d)
	if err != nil {
		f.t.Fatal(err)
	}
	return id
}

// TestGrace covers AE7 and R17: no one is marked offline until the watchdog has run without a
// gap for one timeout, after it starts and after it misses passes.
func TestGrace(t *testing.T) {
	f := newFixture(t)
	tick := 15 * time.Second
	stale, _ := f.agent(true, 2*time.Minute)
	job := f.running(stale)
	for range 3 { // passes at 0, 15 and 30 s: inside the 45 s grace
		f.pass(tick)
		if !f.online(stale) || f.lost(job) {
			t.Fatal("an agent was marked offline during the start-up grace")
		}
	}
	f.pass(tick) // 45 s
	if f.online(stale) || !f.lost(job) {
		t.Fatal("after the grace, the silent agent is still online or its job still running")
	}

	// Missing two ticks starts a new grace.
	second, _ := f.agent(true, 2*time.Minute)
	f.clock = f.clock.Add(tick + time.Second) // last pass 31 s ago
	for range 3 {
		f.pass(tick)
		if !f.online(second) {
			t.Fatal("an agent was marked offline during the grace after a gap")
		}
	}
	f.pass(tick)
	if f.online(second) {
		t.Fatal("the grace after a gap did not end")
	}
}

// TestPassFailure: a failed pass does not count as a pass, so the next one sees the gap.
func TestPassFailure(t *testing.T) {
	f := newFixture(t)
	f.pass(time.Second)
	good := f.w.lastGood
	stopped, cancel := context.WithCancel(ctx)
	cancel()
	if err := f.w.Pass(stopped); err == nil || f.w.lastGood != good {
		t.Fatalf("cancelled pass: err %v, last good pass moved from %v to %v", err, good, f.w.lastGood)
	}
}

// TestSweeps covers R16's dispatch rules, AS5 and R18, and that a second pass changes nothing.
func TestSweeps(t *testing.T) {
	f := newFixture(t)
	// AS5: a running dispatch of an agent already offline fails, even during the grace.
	gone, goneSecret := f.agent(false, time.Minute)
	orphan := f.running(gone)
	// Pinned work fails once its agent has been offline for 5 minutes.
	long, _ := f.agent(false, 6*time.Minute)
	short, _ := f.agent(false, 4*time.Minute)
	pinnedLong, _ := store.CreateDispatch(ctx, f.db, store.NewDispatch{PoolID: f.pool, PinnedAgentID: &long})
	pinnedShort, _ := store.CreateDispatch(ctx, f.db, store.NewDispatch{PoolID: f.pool, PinnedAgentID: &short})
	// A dispatch past its timeout is cancelled, then failed after its cancel grace.
	live, _ := f.agent(true, time.Second)
	late := f.running(live)
	f.db.Exec(ctx, "UPDATE dispatches SET timeout_at = now() - interval '1 second' WHERE id = $1", late)

	f.pass(15 * time.Second)
	if !f.lost(orphan) || !f.lost(pinnedLong) || f.dispatch(pinnedShort).Status != "queued" {
		t.Fatal("offline agents' dispatches not settled as R16 says")
	}
	if d := f.dispatch(late); d.Status != "running" || d.CancelRequestedAt == nil {
		t.Fatalf("timed-out dispatch %+v, want running with a cancel request", d)
	}

	snapshot := func() string {
		var s string
		f.db.QueryRow(ctx, `SELECT (SELECT jsonb_agg(a ORDER BY id) FROM agents a)::text || (SELECT jsonb_agg(d ORDER BY id) FROM dispatches d)::text`).Scan(&s)
		return s
	}
	before := snapshot()
	f.pass(15 * time.Second)
	if snapshot() != before {
		t.Fatal("a second pass changed rows")
	}

	f.db.Exec(ctx, "UPDATE dispatches SET cancel_requested_at = now() - interval '6 minutes' WHERE id = $1", late)
	f.pass(15 * time.Second)
	if d := f.dispatch(late); d.Status != "finished" || d.Issues[0].Code != protocol.IssueTimedOut {
		t.Fatalf("dispatch past its cancel grace %+v", d)
	}

	// R18: an offline agent that heartbeats is online again.
	err := store.InTx(ctx, f.db, func(tx pgx.Tx) error {
		_, err := store.Heartbeat(ctx, tx, store.Beat{SecretHash: goneSecret, Status: protocol.StatusIdle, LostAfter: 30 * time.Second})
		return err
	})
	if err != nil || !f.online(gone) {
		t.Fatalf("heartbeat of an offline agent: %v", err)
	}
	if !f.lost(orphan) {
		t.Fatal("the returning agent revived its lost dispatch")
	}
}

// TestDeploymentSweeps covers R17, R46 and R18: an outcome hook outwaits the pinned-offline rule, a
// lifecycle dispatch pinned to a disabled agent fails with AgentDisabled, and a queued target that
// is no longer its agent's resource fails with TargetRemoved.
func TestDeploymentSweeps(t *testing.T) {
	f := newFixture(t)
	gone, _ := f.agent(false, 6*time.Minute)
	lifecycle := f.queued(store.NewDispatch{Hook: "lifecycle", PinnedAgentID: &gone})
	hook := f.queued(store.NewDispatch{Hook: "on_failure", PinnedAgentID: &gone})

	off, _ := f.agent(true, time.Second)
	f.db.Exec(ctx, "UPDATE agents SET enabled = false WHERE id = $1", off)
	disabled := f.queued(store.NewDispatch{Hook: "lifecycle", PinnedAgentID: &off})
	job := f.queued(store.NewDispatch{PinnedAgentID: &off})

	if _, err := store.CreateProject(ctx, f.db, "platform"); err != nil {
		t.Fatal(err)
	}
	e, err := store.CreateEnvironment(ctx, f.db, "platform", "production")
	if err != nil {
		t.Fatal(err)
	}
	targets := map[string]int64{}
	resources := map[string]int64{}
	agents := map[string]int64{}
	for _, name := range []string{"web-01", "web-02", "web-03"} {
		a, _ := f.agent(true, time.Second)
		var r int64
		if err := f.db.QueryRow(ctx, `INSERT INTO environment_resources (environment_id, agent_id, name) VALUES ($1, $2, $3)
			RETURNING id`, e.ID, a, name).Scan(&r); err != nil {
			t.Fatal(err)
		}
		agents[name], resources[name] = a, r
		targets[name] = f.queued(store.NewDispatch{Hook: "lifecycle", PinnedAgentID: &a, EnvironmentResourceID: &r, TargetName: name})
	}
	// web-01's resource is removed; web-02's now belongs to web-01's agent; web-03's is in place.
	f.db.Exec(ctx, "DELETE FROM environment_resources WHERE id = $1", resources["web-01"])
	f.db.Exec(ctx, "UPDATE environment_resources SET agent_id = $2 WHERE id = $1", resources["web-02"], agents["web-01"])

	f.pass(15 * time.Second)
	if !f.lost(lifecycle) || f.dispatch(hook).Status != "queued" {
		t.Fatal("pinned to an agent offline for 6 minutes: want the lifecycle dispatch lost and the outcome hook still queued")
	}
	if !f.failed(disabled, protocol.IssueAgentDisabled) || f.dispatch(job).Status != "queued" {
		t.Fatal("pinned to a disabled agent: want the lifecycle dispatch failed with AgentDisabled and the job still queued")
	}
	if !f.failed(targets["web-01"], protocol.IssueTargetRemoved) || !f.failed(targets["web-02"], protocol.IssueTargetRemoved) ||
		f.dispatch(targets["web-03"]).Status != "queued" {
		t.Fatal("want the removed and moved targets failed with TargetRemoved and the target in place still queued")
	}
}
