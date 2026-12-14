// SPDX-License-Identifier: Apache-2.0

package agent

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"math/rand/v2"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"minzo.dev/minzo/internal/agent/executor"
	"minzo.dev/minzo/internal/agent/product"
	"minzo.dev/minzo/internal/protocol"
)

// ErrRefused ends Run when the server refuses the agent's credential; the agent then exits 3.
var ErrRefused = errors.New("the server refused this agent's credential; run " + product.Exe() + " configure again")

// ErrUpdateReady asks the command to exit after a verified replacement has been staged.
var ErrUpdateReady = errors.New("an agent update is ready; restart the service")

// Loop is a running agent: a heartbeat every Heartbeat, and one job poll at a time while idle.
type Loop struct {
	Client    *Client
	Log       *slog.Logger
	Caps      map[string]string // sent with heartbeats until one is accepted (AS14)
	Heartbeat time.Duration
	PollWait  time.Duration
	Runner    Runner
	Version   string
	Update    func(context.Context, protocol.AgentUpdate) error // stages the new executable (ADR 0034); nil ignores updates

	// Sleep waits d or until ctx ends; nil is a real wait. Tests replace it.
	Sleep func(ctx context.Context, d time.Duration)

	current  atomic.Int64 // the dispatch being run, or 0
	drained  atomic.Bool
	capsSent atomic.Bool
	mu       sync.Mutex
	failures int               // heartbeat failures in a row
	ctl      *executor.Control // the current job's control, or nil
	stops    int               // stop signals received
	killed   bool
	stopped  chan struct{}             // closed by the first stop signal
	updFail  protocol.HeartbeatRequest // the last failed update, sent until a heartbeat is accepted
}

// Runner runs a claimed job under ctl and returns the request to complete it with, and false
// when nothing more may be sent for it. executor.Run with the agent's Config is one.
type Runner func(ctx context.Context, ctl *executor.Control, raw json.RawMessage) (protocol.CompleteRequest, bool)

func (l *Loop) sleep(ctx context.Context, d time.Duration) {
	if l.Sleep != nil {
		l.Sleep(ctx, d)
		return
	}
	select {
	case <-ctx.Done():
	case <-time.After(d):
	}
}

// Stop is a stop signal (KTD18): the first claims no new job and lets the current one end as
// R37 says, the second kills it.
func (l *Loop) Stop() {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.stops++; l.stops == 1 {
		close(l.stopChanLocked())
	}
	if l.ctl != nil {
		l.ctl.Stop()
	}
}

// Kill kills the current job at once and claims no new job (a Windows Shutdown).
func (l *Loop) Kill() {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.killed = true; l.stops == 0 {
		l.stops = 1
		close(l.stopChanLocked())
	}
	if l.ctl != nil {
		l.ctl.Kill()
	}
}

func (l *Loop) stopChanLocked() chan struct{} {
	if l.stopped == nil {
		l.stopped = make(chan struct{})
	}
	return l.stopped
}

// setControl makes ctl the current job's control and gives it the signals that came before.
func (l *Loop) setControl(ctl *executor.Control) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.ctl = ctl; ctl == nil {
		return
	}
	for range min(l.stops, 2) {
		ctl.Stop()
	}
	if l.killed {
		ctl.Kill()
	}
}

// Run runs until ctx ends, or a stop signal came and the current job is reported, which return
// nil, or until the server refuses the secret, which returns ErrRefused. A claim needs the agent
// online, so it polls only after its first heartbeat is accepted (AS18). A stop ends only the
// polling: the heartbeats and the current job go on until its report is done (KTD18).
func (l *Loop) Run(ctx context.Context) error {
	ctx, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)
	l.mu.Lock()
	stopped := l.stopChanLocked()
	l.mu.Unlock()
	pctx, stopPolling := context.WithCancel(ctx)
	defer stopPolling()
	go func() {
		select {
		case <-stopped:
			stopPolling()
		case <-pctx.Done():
		}
	}()
	if _, err := l.beatUntilAccepted(pctx); err != nil {
		return refusedOrNil(err)
	}
	l.Log.Info("agent online", "pollWait", l.PollWait)
	var wg sync.WaitGroup
	wg.Go(func() {
		t := time.NewTicker(l.Heartbeat)
		defer t.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-t.C:
				if _, err := l.beat(ctx); errors.Is(err, ErrRefused) || errors.Is(err, ErrUpdateReady) {
					cancel(err)
					return
				}
			}
		}
	})
	l.poll(ctx, pctx, cancel)
	cancel(nil)
	wg.Wait()
	return refusedOrNil(context.Cause(ctx))
}

func refusedOrNil(err error) error {
	if errors.Is(err, ErrRefused) || errors.Is(err, ErrUpdateReady) {
		return err
	}
	return nil
}

// beat sends one heartbeat with the agent's status, handles the answer and returns its cancel
// list. A cancel naming the running dispatch cancels its job (R36).
func (l *Loop) beat(ctx context.Context) ([]int64, error) {
	l.mu.Lock()
	req := protocol.HeartbeatRequest{Status: protocol.StatusIdle, Version: l.Version, UpdateVersion: l.updFail.UpdateVersion,
		UpdateStatus: l.updFail.UpdateStatus, UpdateError: l.updFail.UpdateError}
	l.mu.Unlock()
	if id := l.current.Load(); id != 0 {
		req.Status, req.DispatchID = protocol.StatusBusy, &id
	}
	sendCaps := !l.capsSent.Load()
	if sendCaps {
		req.Capabilities = l.Caps
	}
	resp, err := l.Client.Heartbeat(ctx, req)
	l.mu.Lock()
	if err != nil && ctx.Err() == nil && !Refused(err) {
		if l.failures++; l.failures == 3 {
			l.Log.Warn("heartbeats are failing", "inARow", 3, "err", err)
		}
	} else if err == nil {
		l.failures = 0
	}
	l.mu.Unlock()
	if Refused(err) {
		return nil, ErrRefused
	}
	if err != nil {
		return nil, err
	}
	l.mu.Lock()
	l.updFail = protocol.HeartbeatRequest{} // the server has the failure now
	l.mu.Unlock()
	if sendCaps {
		l.capsSent.Store(true)
	}
	// An update is taken only while no job runs; the server holds back claims from an agent with
	// an update requested, so none starts meanwhile.
	if resp.Update != nil && l.current.Load() == 0 && l.Update != nil {
		l.drained.Store(true)
		if err := l.Update(ctx, *resp.Update); err != nil {
			l.mu.Lock()
			l.updFail = protocol.HeartbeatRequest{UpdateVersion: resp.Update.Version, UpdateStatus: "failed", UpdateError: err.Error()}
			l.mu.Unlock()
			l.Log.Error("agent update failed", "version", resp.Update.Version, "err", err)
			return nil, err
		}
		// A claim already in flight when the update was asked for may have started a job during the
		// download; the new executable then waits for the next restart instead of killing the job.
		if l.current.Load() == 0 {
			return nil, ErrUpdateReady
		}
	}
	if was := l.drained.Swap(resp.Drain); was != resp.Drain {
		l.Log.Info("drain changed", "drained", resp.Drain)
	}
	if id := l.current.Load(); id != 0 && slices.Contains(resp.Cancel, id) {
		l.mu.Lock()
		if l.ctl != nil {
			l.Log.Info("cancel requested", "dispatch", id)
			l.ctl.Cancel()
		}
		l.mu.Unlock()
	}
	return resp.Cancel, nil
}

// beatUntilAccepted heartbeats, backing off on errors, until one is accepted, returning its cancel
// list, or the secret is refused or ctx ends.
func (l *Loop) beatUntilAccepted(ctx context.Context) ([]int64, error) {
	var b Backoff
	for {
		cancel, err := l.beat(ctx)
		if err == nil || errors.Is(err, ErrRefused) || errors.Is(err, ErrUpdateReady) {
			return cancel, err
		}
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		l.sleep(ctx, b.Next())
	}
}

// poll claims and runs one job at a time while the agent is idle, not drained and not stopped.
// pctx is ctx also ended by the first stop signal; the job runs on ctx, which a stop leaves alone.
func (l *Loop) poll(ctx, pctx context.Context, cancel context.CancelCauseFunc) {
	var b Backoff
	for pctx.Err() == nil {
		if l.drained.Load() {
			l.sleep(pctx, l.Heartbeat)
			continue
		}
		msg, err := l.Client.Next(pctx, l.PollWait)
		switch {
		case Refused(err):
			cancel(ErrRefused)
			return
		case err != nil && pctx.Err() == nil:
			l.Log.Warn("job poll failed", "err", err)
			l.sleep(pctx, b.Next())
			continue
		case err != nil:
			return
		}
		b.Reset()
		if msg != nil {
			l.run(ctx, pctx, cancel, msg)
		}
	}
}

// run runs a claimed job. The agent starts it only once a busy heartbeat naming it is accepted
// and does not cancel it, so the server never runs it twice (AS1). A stop signal before that
// completes it Failed (R45).
func (l *Loop) run(ctx, pctx context.Context, cancel context.CancelCauseFunc, msg json.RawMessage) {
	var job protocol.JobMessage
	if err := json.Unmarshal(msg, &job); err != nil || job.DispatchID == 0 {
		l.Log.Error("unreadable job message", "err", err)
		return
	}
	log := l.Log.With("dispatch", job.DispatchID)
	ctl := executor.NewControl(time.Duration(job.TimeoutInMinutes)*time.Minute,
		time.Duration(job.CancelTimeoutInMinutes)*time.Minute)
	l.current.Store(job.DispatchID)
	l.setControl(ctl)
	defer func() {
		l.setControl(nil)
		l.current.Store(0)
	}()
	var result protocol.CompleteRequest
	cancelled, err := l.beatUntilAccepted(pctx)
	switch {
	case errors.Is(err, ErrRefused):
		cancel(err)
		return
	case err != nil && ctx.Err() == nil:
		log.Warn("the agent stopped before the job started")
		result = protocol.CompleteRequest{Result: protocol.Failed,
			Issues: []protocol.Issue{{Type: protocol.IssueError, Message: "the agent stopped before the job started"}}}
	case err != nil:
		return
	case slices.Contains(cancelled, job.DispatchID):
		log.Warn("the server no longer gives this job to the agent; dropping it")
		return
	default:
		log.Info("job started")
		var send bool
		if result, send = l.Runner(ctx, ctl, msg); !send {
			log.Warn("the server no longer accepts this job; dropping its result")
			return
		}
	}
	l.complete(ctx, ctl, cancel, job, result, log)
}

// complete sends the job's result within ctl's report bounds (KTD4): again and again until it
// lands, the job token is refused or the bound passes; once only after a kill.
func (l *Loop) complete(ctx context.Context, ctl *executor.Control, cancel context.CancelCauseFunc,
	job protocol.JobMessage, result protocol.CompleteRequest, log *slog.Logger) {
	defer context.AfterFunc(ctx, ctl.Kill)()
	cctx, done := ctl.CompleteContext(ctx)
	defer done()
	var b Backoff
	for {
		err := l.Client.Complete(cctx, job.DispatchID, job.JobToken, result)
		switch {
		case err == nil:
			log.Info("job finished", "result", result.Result)
			return
		case JobTokenInvalid(err):
			log.Warn("the server no longer accepts this job; dropping its result", "err", err)
			return
		case Refused(err):
			cancel(ErrRefused)
			return
		case cctx.Err() != nil || ctl.IsKilled() || !Retryable(err):
			log.Error("could not report the job's result", "err", err)
			return
		}
		l.sleep(cctx, b.Next())
	}
}

// Backoff is the wait after a failed call: 1 s doubling to at most 60 s, each with ±20% jitter.
type Backoff struct{ n int }

// Next returns the next wait.
func (b *Backoff) Next() time.Duration {
	d := min(time.Second<<b.n, time.Minute)
	if d < time.Minute {
		b.n++
	}
	return time.Duration(float64(d) * (0.8 + 0.4*rand.Float64()))
}

// Reset starts again from 1 s.
func (b *Backoff) Reset() { b.n = 0 }
