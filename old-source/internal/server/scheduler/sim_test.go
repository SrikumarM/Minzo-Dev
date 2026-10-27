// SPDX-License-Identifier: Apache-2.0

package scheduler

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/batikair/pipelines/internal/pipeline/plan"
	"github.com/batikair/pipelines/internal/protocol"
	"github.com/batikair/pipelines/internal/server/store"
)

// Simulations with fake agents (KTD22): runs built from Plans, agents that claim through
// store.QueuedCandidates and store.Claim and report through store.Complete, and time that moves
// by updating rows.

// rows returns the dispatches of run as "hook/batch/target" -> "status result @pinned codes", with
// agents naming the pinned agent ids, "-" for no result or no pin, and the issue codes after.
func (f *fixture) rows(run int64, agents map[int64]string) map[string]string {
	f.t.Helper()
	out := map[string]string{}
	for _, d := range f.dispatches(run) {
		result, pin := "-", "-"
		if d.Result != nil {
			result = *d.Result
		}
		if d.PinnedAgentID != nil {
			pin = agents[*d.PinnedAgentID]
		}
		v := fmt.Sprintf("%s %s @%s", d.Status, result, pin)
		for _, is := range d.Issues {
			if is.Code != "" {
				v += " " + is.Code
			}
		}
		out[fmt.Sprintf("%s/%d/%s", d.Hook, d.BatchNo, d.TargetName)] = v
	}
	return out
}

func lines(m map[string]string) string {
	var out []string
	for _, k := range slices.Sorted(maps.Keys(m)) {
		out = append(out, k+": "+m[k])
	}
	return strings.Join(out, "\n")
}

// rollout drives a rolling deployment of 10 targets at 25% through reconcile, with a fake agent per
// target, and checks the whole dispatch set after each step. Batch 1 succeeds. In batch 2 web-04
// succeeds, web-05 fails and web-06's agent goes offline while it runs the job, so the watchdog
// fails it with AgentLost. The halt rule then skips batches 3 and 4 and queues on.failure for
// web-05 and web-06 only, each on its own agent. web-06's hook waits for its agent, which comes
// back within the job timeout and runs it, and the job ends Failed once both hooks are final
// (AE1, AE2, AE3). It returns the final dispatch set.
func rollout(t *testing.T, f *fixture, reconcile func(run int64)) map[string]string {
	t.Helper()
	var names []string
	for i := 1; i <= 10; i++ {
		names = append(names, fmt.Sprintf("web-%02d", i))
	}
	vms := f.fleet(names...)
	agents := map[int64]string{}
	for n, v := range vms {
		agents[v.agent] = n
	}
	run := f.newRun(newPlan(stage("Deploy", nil, deployment("Web", vmEnv("iis,web"), "rolling", "25%"))))

	want := map[string]string{}
	// set expects hook of batch for targets with status and result, pinned to each target's agent,
	// or to none for a Skipped row.
	set := func(hook string, batch int, status, result string, targets ...string) {
		for _, n := range targets {
			pin := n
			if result == protocol.Skipped {
				pin = "-"
			}
			want[fmt.Sprintf("%s/%d/%s", hook, batch, n)] = fmt.Sprintf("%s %s @%s", status, result, pin)
		}
	}
	check := func(step string) {
		t.Helper()
		if got := f.rows(run.ID, agents); !maps.Equal(got, want) {
			t.Fatalf("%s: dispatches\n%s\nwant\n%s", step, lines(got), lines(want))
		}
	}
	// of returns the dispatch of hook for target.
	of := func(hook, target string) store.Dispatch {
		t.Helper()
		for _, d := range f.hook(run.ID, hook) {
			if d.TargetName == target {
				return d
			}
		}
		t.Fatalf("no %s dispatch for %s", hook, target)
		return store.Dispatch{}
	}

	reconcile(run.ID)
	set("lifecycle", 1, "queued", "-", "web-01", "web-02", "web-03")
	check("start")
	for _, n := range []string{"web-01", "web-02", "web-03"} {
		f.runAs(vms[n], of("lifecycle", n).ID, protocol.Succeeded)
	}
	set("lifecycle", 1, "finished", protocol.Succeeded, "web-01", "web-02", "web-03")
	check("batch 1 succeeded")
	reconcile(run.ID)
	set("lifecycle", 2, "queued", "-", "web-04", "web-05", "web-06")
	check("batch 2 queued")

	f.runAs(vms["web-04"], of("lifecycle", "web-04").ID, protocol.Succeeded)
	f.runAs(vms["web-05"], of("lifecycle", "web-05").ID, protocol.Failed)
	f.claimAs(vms["web-06"], of("lifecycle", "web-06").ID)
	set("lifecycle", 2, "finished", protocol.Succeeded, "web-04")
	set("lifecycle", 2, "finished", protocol.Failed, "web-05")
	set("lifecycle", 2, "running", "-", "web-06")
	reconcile(run.ID)
	check("batch 2 waits for web-06")

	// web-06 stops sending heartbeats: the watchdog marks it offline and fails its job.
	f.exec("UPDATE agents SET online = false, offline_at = now() WHERE id = $1", vms["web-06"].agent)
	if _, err := store.FailOrphaned(ctx, f.db); err != nil {
		t.Fatal(err)
	}
	set("lifecycle", 2, "finished", protocol.Failed, "web-06")
	want["lifecycle/2/web-06"] += " " + protocol.IssueAgentLost
	check("web-06 lost")

	reconcile(run.ID)
	set("lifecycle", 3, "finished", protocol.Skipped, "web-07", "web-08", "web-09")
	set("lifecycle", 4, "finished", protocol.Skipped, "web-10")
	set("on_failure", 2, "queued", "-", "web-05", "web-06")
	check("halted at batch 2")
	f.wantDeploy(run.ID, "running", "", 2)
	for _, n := range []string{"web-05", "web-06"} {
		f.wantTarget(of("on_failure", n), vms[n], "on_failure", 2)
	}

	// The watchdog's other steps leave web-06's hook waiting for its agent (R17).
	for _, step := range []func(context.Context, store.DB) (int64, error){
		func(ctx context.Context, db store.DB) (int64, error) { return store.FailPinnedToOffline(ctx, db, 0) },
		store.FailTargetRemoved, store.FailPinnedToDisabled,
	} {
		if n, err := step(ctx, f.db); err != nil || n != 0 {
			t.Fatalf("watchdog step failed %d dispatches: %v", n, err)
		}
	}
	f.runAs(vms["web-05"], of("on_failure", "web-05").ID, protocol.Succeeded)
	reconcile(run.ID)
	set("on_failure", 2, "finished", protocol.Succeeded, "web-05")
	check("web-06's on.failure waits for its agent")
	f.wantDeploy(run.ID, "running", "", 2)

	// web-06 comes back within the job timeout and runs its on.failure (AE3).
	f.exec("UPDATE agents SET online = true, offline_at = NULL WHERE id = $1", vms["web-06"].agent)
	f.runAs(vms["web-06"], of("on_failure", "web-06").ID, protocol.Succeeded)
	reconcile(run.ID)
	set("on_failure", 2, "finished", protocol.Succeeded, "web-06")
	check("hooks final")
	f.wantDeploy(run.ID, "completed", protocol.Failed, 2)
	f.wantRun(run.ID, "completed", protocol.Failed)
	return want
}

// Covers AE1, AE2, AE3, AE15 and the leader-change criterion: the rollout ends with the same
// dispatches with one leader, with the leader changing at every reconcile, and with two leaders
// reconciling at the same time.
func TestRollingSimulation(t *testing.T) {
	var first map[string]string
	for _, c := range []struct {
		name string
		// leaders returns how the rollout reconciles a run of f.
		leaders func(f *fixture) func(run int64)
	}{
		{"one leader", func(f *fixture) func(int64) { return f.reconcile }},
		{"leader change at every reconcile", func(f *fixture) func(int64) {
			ss, n := []*Scheduler{f.s, New(f.db, f.s.log, Options{})}, 0
			return func(run int64) {
				f.t.Helper()
				if err := ss[n%2].Reconcile(ctx, run); err != nil {
					f.t.Fatal(err)
				}
				n++
			}
		}},
		{"two leaders at once", func(f *fixture) func(int64) {
			other := New(f.db, f.s.log, Options{})
			return func(run int64) {
				f.t.Helper()
				var wg sync.WaitGroup
				errs := make([]error, 4)
				for i, s := range []*Scheduler{f.s, other, f.s, other} {
					wg.Go(func() { errs[i] = s.Reconcile(ctx, run) })
				}
				wg.Wait()
				if err := errors.Join(errs...); err != nil {
					f.t.Fatal(err)
				}
			}
		}},
	} {
		t.Run(c.name, func(t *testing.T) {
			f := newFixture(t)
			got := rollout(t, f, c.leaders(f))
			if first == nil {
				first = got
			} else if !maps.Equal(got, first) {
				t.Fatalf("dispatches\n%s\nwant those of one leader\n%s", lines(got), lines(first))
			}
		})
	}
}

// Covers the latency criterion: with the scheduler running at its default 2 s tick, the dispatch
// of a job exists within 3 s of the complete of the job it depends on. The complete's ci_run
// notification wakes the scheduler, so the tick is only the fallback.
func TestDependentDispatchLatency(t *testing.T) {
	f := newFixture(t)
	builder := f.online(f.pool, "builder")
	jobs := []*plan.Job{job("J1")}
	for i := 2; i <= 5; i++ {
		jobs = append(jobs, job(fmt.Sprintf("J%d", i), fmt.Sprintf("J%d", i-1)))
	}
	running, stop := context.WithCancel(ctx)
	done := make(chan struct{})
	go func() { f.s.Run(running); close(done) }()
	defer func() { stop(); <-done }()
	run := f.newRun(newPlan(stage("Build", nil, jobs...)))

	// next waits for the queued dispatch of job name and returns it with the time since began.
	next := func(name string, began time.Time) (store.Dispatch, time.Duration) {
		t.Helper()
		for {
			for _, d := range f.dispatches(run.ID) {
				if d.Status == "queued" {
					if j := f.instance(run.ID, name, ""); d.JobID == nil || *d.JobID != j.ID {
						t.Fatalf("queued dispatch %+v, want one of %s", d, name)
					}
					return d, time.Since(began)
				}
			}
			if time.Since(began) > 10*time.Second {
				t.Fatalf("no dispatch of %s after 10 s", name)
			}
			time.Sleep(5 * time.Millisecond)
		}
	}
	d, _ := next("J1", time.Now())
	var worst time.Duration
	for i := 2; i <= 5; i++ {
		began := time.Now()
		f.runAs(builder, d.ID, protocol.Succeeded)
		var took time.Duration
		d, took = next(fmt.Sprintf("J%d", i), began)
		worst = max(worst, took)
	}
	t.Logf("slowest of 4 dependent dispatches came %v after the complete", worst)
	if worst > 3*time.Second {
		t.Fatalf("a dependent dispatch came %v after the complete, want at most 3 s", worst)
	}
}

// Covers the sweep risk (KTD3, TD-47): with 300 runs waiting on a manual stage and 5 active runs,
// one tick reconciles the active runs only, in well under its 2 s period.
func TestTickSkipsWaitingRuns(t *testing.T) {
	const waiting, active = 300, 5
	f := newFixture(t)
	release := stage("Release", nil, job("Ship"))
	release.Trigger = "manual"
	setup := time.Now()
	for range waiting {
		f.reconcile(f.newRun(newPlan(release)).ID)
	}
	var n int
	if err := f.db.QueryRow(ctx, "SELECT count(*) FROM runs WHERE status = 'running' AND waiting_reason = 'manual'").Scan(&n); err != nil ||
		n != waiting {
		t.Fatalf("%d runs wait on a manual stage, want %d: %v", n, waiting, err)
	}
	var ids []int64
	for range active {
		r := f.newRun(newPlan(stage("Build", nil, job("Compile"))))
		f.reconcile(r.ID)
		ids = append(ids, r.ID)
	}
	t.Logf("setup took %v", time.Since(setup))

	var seen []int64
	f.s.fault = func(id int64) error { seen = append(seen, id); return nil }
	tick := time.Now()
	due, err := store.TickRunIDs(ctx, f.db)
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range due {
		f.reconcile(id)
	}
	took := time.Since(tick)
	t.Logf("one tick over %d waiting and %d active runs took %v", waiting, active, took)
	if !slices.Equal(seen, ids) {
		t.Fatalf("the tick reconciled runs %v, want the active runs %v", seen, ids)
	}
	if took > time.Second {
		t.Fatalf("one tick took %v, want well under the 2 s tick (at most 1 s)", took)
	}
}
