// SPDX-License-Identifier: Apache-2.0

package executor

import (
	"context"
	"sync"
	"time"
)

// controlTiming holds the waits of job control (KTD3, KTD4); tests shorten them.
type controlTiming struct {
	stopGrace     time.Duration // how long the current step may run after the first stop (R37)
	stopReport    time.Duration // from the first stop to the end of the final report
	drainMargin   time.Duration // left for complete when the drain must end under a stop
	cancelMargin  time.Duration // taken off cancelTimeoutInMinutes, so the report beats TimedOut
	killComplete  time.Duration // the one complete after a kill
	cancelRecords time.Duration // the longest wait for step records to be posted after a cancel
	minute        time.Duration // the unit of a step's timeoutInMinutes
}

var controlTimes = controlTiming{stopGrace: 4 * time.Minute, stopReport: 290 * time.Second,
	drainMargin: 15 * time.Second, cancelMargin: 30 * time.Second, killComplete: 5 * time.Second,
	cancelRecords: 15 * time.Second, minute: time.Minute}

// Control carries one job's three one-way signals (KTD3, ADR 0016). Cancel comes from a heartbeat
// that lists the dispatch, or from the job's own timeout; Stop from the first stop signal; Kill
// from a second stop signal, a Windows Shutdown, or a 401 on a job route. Each method may be
// called any number of times, from any goroutine.
type Control struct {
	received      time.Time
	timeout       time.Duration
	cancelTimeout time.Duration
	timer         *time.Timer

	cancel, stop, kill chan struct{}

	mu         sync.Mutex
	canceledAt time.Time
	stoppedAt  time.Time
	restart    *Restart
}

// Restart is a machine restart a step asked for with task.restart. The agent restarts the
// machine Delay after the job's result is sent, and waits PostDelay after it is back before it
// takes a job.
type Restart struct {
	Delay, PostDelay time.Duration
	Message          string // masked
}

// Restart returns the restart the job asked for, the last one when several steps asked.
func (c *Control) Restart() (Restart, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.restart == nil {
		return Restart{}, false
	}
	return *c.restart, true
}

func (c *Control) setRestart(r Restart) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.restart = &r
}

// NewControl returns the control of a job just received, whose envelope gives timeout and
// cancelTimeout. The job timeout counts from now and then acts as Cancel; 0 means none.
func NewControl(timeout, cancelTimeout time.Duration) *Control {
	c := &Control{received: time.Now(), timeout: timeout, cancelTimeout: cancelTimeout,
		cancel: make(chan struct{}), stop: make(chan struct{}), kill: make(chan struct{})}
	if timeout > 0 {
		c.timer = time.AfterFunc(timeout, c.Cancel)
	}
	return c
}

// Cancel asks the job to stop its current step and run only the steps whose condition holds
// under canceled(), then complete Canceled.
func (c *Control) Cancel() {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.canceledAt.IsZero() {
		c.canceledAt = time.Now()
		close(c.cancel)
	}
}

// Stop is a stop signal: the first lets the current step finish within the stop grace and runs
// nothing more; the second is Kill.
func (c *Control) Stop() {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.stoppedAt.IsZero() {
		c.stoppedAt = time.Now()
		close(c.stop)
		return
	}
	c.killLocked()
}

// Kill ends the job's process trees at once and skips the drain.
func (c *Control) Kill() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.killLocked()
}

func (c *Control) killLocked() {
	if !closed(c.kill) {
		close(c.kill)
	}
}

// IsKilled reports whether the job was killed.
func (c *Control) IsKilled() bool { return c.killed() }

// CompleteContext returns the context to send the job's complete under (KTD4). Stop does not
// cancel it: it ends at the job token's longest life (receipt plus the job and cancel timeouts),
// at the stop deadline (the first stop plus 290 s) once a stop came, and 5 s after a kill.
func (c *Control) CompleteContext(parent context.Context) (context.Context, context.CancelFunc) {
	return c.reportContext(parent, 0, controlTimes.killComplete)
}

// reportContext returns a context that parent's cancel does not reach. It ends at the job token's
// longest life, margin before the stop deadline once a stop came, and afterKill after a kill.
func (c *Control) reportContext(parent context.Context, margin, afterKill time.Duration) (context.Context, context.CancelFunc) {
	base := context.WithoutCancel(parent)
	var ctx context.Context
	var cancel context.CancelFunc
	if c.timeout > 0 {
		ctx, cancel = context.WithDeadline(base, c.received.Add(c.timeout+c.cancelTimeout))
	} else {
		ctx, cancel = context.WithCancel(base)
	}
	report := controlTimes.stopReport - margin
	go func() {
		stop, kill := c.stop, c.kill
		var stopEnd, killEnd <-chan time.Time
		for {
			select {
			case <-ctx.Done():
				return
			case <-stop:
				stop = nil
				c.mu.Lock()
				t := time.NewTimer(time.Until(c.stoppedAt.Add(report)))
				c.mu.Unlock()
				defer t.Stop()
				stopEnd = t.C
			case <-kill:
				kill = nil
				t := time.NewTimer(afterKill)
				defer t.Stop()
				killEnd = t.C
			case <-stopEnd:
				cancel()
				return
			case <-killEnd:
				cancel()
				return
			}
		}
	}()
	return ctx, cancel
}

// end stops the job timer once the job is over.
func (c *Control) end() {
	if c.timer != nil {
		c.timer.Stop()
	}
}

func (c *Control) canceled() bool { return closed(c.cancel) }
func (c *Control) stopped() bool  { return closed(c.stop) }
func (c *Control) killed() bool   { return closed(c.kill) }

// budgetEnd is when steps run after a cancel must be done: cancelTimeoutInMinutes minus a margin
// after the cancel, so the report lands before the server fails the dispatch with TimedOut.
func (c *Control) budgetEnd() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.canceledAt.Add(c.cancelTimeout - controlTimes.cancelMargin)
}

// graceEnd is when the current step is killed after the first stop.
func (c *Control) graceEnd() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.stoppedAt.Add(controlTimes.stopGrace)
}

func closed(ch <-chan struct{}) bool {
	select {
	case <-ch:
		return true
	default:
		return false
	}
}
