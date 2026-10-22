// SPDX-License-Identifier: Apache-2.0

package executor

import (
	"context"
	"testing"
	"time"
)

// shortControl shortens the waits of job control for one test.
func shortControl(t *testing.T, ct controlTiming) {
	t.Helper()
	saved := controlTimes
	controlTimes = ct
	t.Cleanup(func() { controlTimes = saved })
}

func TestControlSignals(t *testing.T) {
	c := NewControl(0, time.Minute)
	c.Cancel()
	c.Cancel()
	if !c.canceled() || c.stopped() || c.killed() {
		t.Fatal("cancel")
	}
	c.Stop()
	if !c.stopped() || c.killed() {
		t.Fatal("first stop")
	}
	c.Stop()
	if !c.killed() {
		t.Fatal("second stop did not kill")
	}
	c.Kill()
	select {
	case <-c.Killed():
	default:
		t.Fatal("Killed is open")
	}
}

func TestControlJobTimeout(t *testing.T) {
	c := NewControl(20*time.Millisecond, time.Minute)
	select {
	case <-c.cancel:
	case <-time.After(5 * time.Second):
		t.Fatal("the job timeout did not cancel")
	}
	if b := c.budgetEnd().Sub(c.canceledAt); b != 30*time.Second {
		t.Fatalf("cancel budget %v", b)
	}
}

func TestReportContextStop(t *testing.T) {
	shortControl(t, controlTiming{stopReport: 200 * time.Millisecond, killComplete: 50 * time.Millisecond})
	c := NewControl(time.Hour, time.Minute)
	ctx, cancel := c.reportContext(context.Background(), 100*time.Millisecond, 0)
	defer cancel()
	if d, ok := ctx.Deadline(); !ok || time.Until(d) < 59*time.Minute {
		t.Fatalf("deadline %v %v, want the token's life", d, ok)
	}
	begin := time.Now()
	c.Stop()
	<-ctx.Done()
	if took := time.Since(begin); took < 80*time.Millisecond || took > 2*time.Second {
		t.Fatalf("ended %v after the stop, want the stop deadline less the margin", took)
	}

	c = NewControl(time.Hour, time.Minute)
	ctx, cancel = c.CompleteContext(context.Background())
	defer cancel()
	c.Kill()
	begin = time.Now()
	<-ctx.Done()
	if took := time.Since(begin); took < 30*time.Millisecond {
		t.Fatalf("complete context ended %v after a kill", took)
	}
}

func TestReportContextIgnoresParentCancel(t *testing.T) {
	c := NewControl(0, 0)
	parent, stopParent := context.WithCancel(context.Background())
	ctx, cancel := c.reportContext(parent, 0, 0)
	defer cancel()
	stopParent()
	select {
	case <-ctx.Done():
		t.Fatal("the parent's cancel reached the report context")
	case <-time.After(20 * time.Millisecond):
	}
	c.Kill()
	<-ctx.Done()
}
