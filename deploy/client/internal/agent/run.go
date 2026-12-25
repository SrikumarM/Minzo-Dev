// SPDX-License-Identifier: Apache-2.0

package agent

import (
	"context"
	"crypto/ecdh"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"math/rand/v2"
	"os"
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
	// Restart restarts the machine for a job's task.restart; nil never restarts it. Marker is the
	// file that tells the agent, when it starts again, how long to wait before it takes a job.
	Restart func(msg string) error
	Marker  string
	// SealKey opens a job message's sealed secrets, which the server binds to AgentID; nil: the
	// agent has none, and a sealed job fails.
	SealKey *ecdh.PrivateKey
	AgentID int64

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
	l.afterRestart(pctx) // heartbeats go on meanwhile, so the agent shows online and idle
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
	msg, openErr := openSealed(msg, job, l.SealKey, l.AgentID)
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
	case openErr != nil: // no step runs, and no secret of the job is used
		log.Error("the job's sealed secrets could not be opened", "err", openErr)
		result = protocol.CompleteRequest{Result: protocol.Failed, Issues: []protocol.Issue{{Type: protocol.IssueError,
			Message: "the job's secrets could not be opened with this agent's seal key, so no step ran: " + openErr.Error() +
				". Run configure again on the agent if its " + SealKeyFile + " was lost or replaced"}}}
	default:
		log.Info("job started")
		var send bool
		if result, send = l.Runner(ctx, ctl, msg); !send {
			log.Warn("the server no longer accepts this job; dropping its result")
			return
		}
	}
	sent := l.complete(ctx, ctl, cancel, job, result, log)
	if r, ok := ctl.Restart(); ok {
		switch {
		case !sent:
			log.Warn("the machine is not restarted: the job's result was not sent")
		case result.Result == protocol.Canceled:
			log.Warn("the machine is not restarted: the job was canceled")
		case result.Result == protocol.Failed:
			log.Warn("the machine is not restarted: the job failed")
		default:
			l.setControl(nil) // the job is over: heartbeats say idle, and an update may come
			l.current.Store(0)
			l.restart(pctx, r, log)
		}
	}
}

// complete sends the job's result within ctl's report bounds (KTD4): again and again until it
// lands, the job token is refused or the bound passes; once only after a kill. It reports
// whether the server took the result.
func (l *Loop) complete(ctx context.Context, ctl *executor.Control, cancel context.CancelCauseFunc,
	job protocol.JobMessage, result protocol.CompleteRequest, log *slog.Logger) bool {
	defer context.AfterFunc(ctx, ctl.Kill)()
	cctx, done := ctl.CompleteContext(ctx)
	defer done()
	var b Backoff
	for {
		err := l.Client.Complete(cctx, job.DispatchID, job.JobToken, result)
		switch {
		case err == nil:
			log.Info("job finished", "result", result.Result)
			return true
		case JobTokenInvalid(err):
			log.Warn("the server no longer accepts this job; dropping its result", "err", err)
			return false
		case Refused(err):
			cancel(ErrRefused)
			return false
		case cctx.Err() != nil || ctl.IsKilled() || !Retryable(err):
			log.Error("could not report the job's result", "err", err)
			return false
		}
		l.sleep(cctx, b.Next())
	}
}

// restartWait is how long the agent takes no job after a restart call succeeded, waiting for the
// machine to stop it; then it takes jobs again.
var restartWait = 10 * time.Minute

// restartMarker is the marker file: how long to wait after the restart, and when it began.
type restartMarker struct {
	PostDelay int       `json:"postDelay"` // seconds
	Time      time.Time `json:"time"`
}

// restart restarts the machine for a task.restart of the job just reported. The loop runs one
// job at a time, so no job runs now, and none is claimed until this returns. A stop signal, or
// an update staged during the delay, drops the restart.
func (l *Loop) restart(pctx context.Context, r executor.Restart, log *slog.Logger) {
	log.Info("the job asked to restart the machine", "delay", r.Delay, "postDelay", r.PostDelay)
	l.sleep(pctx, r.Delay)
	if pctx.Err() != nil {
		log.Warn("the machine is not restarted: the agent is stopping")
		return
	}
	log.Info("restarting the machine: " + r.Message)
	if l.Marker != "" {
		b, _ := json.Marshal(restartMarker{PostDelay: int(r.PostDelay / time.Second), Time: time.Now().UTC()})
		if err := os.WriteFile(l.Marker, b, 0o600); err != nil {
			log.Warn("the restart marker could not be written, so the agent will not wait after the restart", "err", err)
		}
	}
	err := errors.New("this agent cannot restart the machine")
	if l.Restart != nil {
		err = l.Restart(r.Message)
	}
	if err == nil {
		// The call returns before the machine stops the agent: claim nothing until it does.
		if l.sleep(pctx, restartWait); pctx.Err() != nil {
			return
		}
		err = fmt.Errorf("the machine did not restart within %s", restartWait)
	}
	log.Error("the machine could not be restarted; taking jobs again", "err", err)
	l.removeMarker()
}

// afterRestart waits the postDelay of the marker a restart left, then removes it.
func (l *Loop) afterRestart(pctx context.Context) {
	if l.Marker == "" {
		return
	}
	b, err := os.ReadFile(l.Marker)
	if errors.Is(err, os.ErrNotExist) {
		return
	}
	var m restartMarker
	if err == nil {
		err = json.Unmarshal(b, &m)
	}
	if err != nil {
		l.Log.Warn("the restart marker could not be read, so the agent does not wait", "err", err)
	} else {
		d := time.Duration(min(max(m.PostDelay, 0), 3600)) * time.Second
		l.Log.Info("back after a restart", "restartedAt", m.Time, "postDelay", d)
		l.sleep(pctx, d)
	}
	l.removeMarker()
}

func (l *Loop) removeMarker() {
	if l.Marker == "" {
		return
	}
	if err := os.Remove(l.Marker); err != nil && !errors.Is(err, os.ErrNotExist) {
		l.Log.Warn("the restart marker could not be removed", "err", err)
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
