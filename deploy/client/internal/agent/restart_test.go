// SPDX-License-Identifier: Apache-2.0

package agent

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"testing"
	"time"

	"minzo.dev/minzo/internal/agent/executor"
	"minzo.dev/minzo/internal/protocol"
)

// restartLoop is executorLoop with an agent that may restart: Restart is a fake that never
// restarts anything, the marker lives in a temporary folder, and every wait is recorded.
type restartLoop struct {
	*Loop
	mu     sync.Mutex
	sleeps []time.Duration
	calls  []restartCall
}

type restartCall struct {
	msg       string
	completes int    // complete calls the server had answered when the restart was called
	marker    string // the marker's content then
	current   int64  // the dispatch the agent said it ran then
}

func newRestartLoop(t *testing.T, f *fakeServer, restart func(l *restartLoop) error) *restartLoop {
	if runtime.GOOS == "windows" {
		t.Skip("the restart task's handler is a shell script")
	}
	l := &restartLoop{Loop: newLoop(startFake(t, f), &warnings{})}
	// Only a plugin task may restart the machine: its bundle goes in the task cache, so the job
	// needs no download.
	work := t.TempDir()
	cache := filepath.Join(work, "_tasks", "Reboot_"+restartTaskID)
	if err := os.MkdirAll(cache, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(cache, "1.0.0.zip"), restartZip, 0o644); err != nil {
		t.Fatal(err)
	}
	cfg := executor.Config{Client: l.Client, Work: work, Secret: "mzs_test", CanRestart: func() error { return nil }}
	l.Runner = func(ctx context.Context, ctl *executor.Control, raw json.RawMessage) (protocol.CompleteRequest, bool) {
		return executor.Run(ctx, cfg, ctl, raw)
	}
	l.Marker = filepath.Join(t.TempDir(), "restart.json")
	sleep := l.Sleep
	l.Sleep = func(ctx context.Context, d time.Duration) {
		l.mu.Lock()
		l.sleeps = append(l.sleeps, d)
		l.mu.Unlock()
		sleep(ctx, d)
	}
	l.Restart = func(msg string) error {
		b, _ := os.ReadFile(l.Marker)
		l.mu.Lock()
		l.calls = append(l.calls, restartCall{msg: msg, completes: f.count("complete"), marker: string(b), current: l.current.Load()})
		l.mu.Unlock()
		return restart(l)
	}
	return l
}

func (l *restartLoop) restarts() []restartCall {
	l.mu.Lock()
	defer l.mu.Unlock()
	return append([]restartCall(nil), l.calls...)
}

func (l *restartLoop) slept(d time.Duration) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	for _, s := range l.sleeps {
		if s == d {
			return true
		}
	}
	return false
}

const restartTaskID = "7f3c2a64-8c0e-4b8a-9d38-5b8f0d1c2e12"

// restartZip is the bundle of plugin task Reboot 1.0.0, whose handler asks for a restart.
var restartZip = func() []byte {
	var b bytes.Buffer
	zw := zip.NewWriter(&b)
	h := &zip.FileHeader{Name: "run.sh", Method: zip.Deflate}
	h.SetMode(0o755)
	w, _ := zw.CreateHeader(h)
	w.Write([]byte("#!/bin/sh\necho '##mz[task.restart delay=3;postDelay=7]bye'\n"))
	zw.Close()
	return b.Bytes()
}()

var restartStep = func() map[string]any {
	sum := sha256.Sum256(restartZip)
	return map[string]any{"kind": "task", "condition": "succeeded()", "displayName": "Reboot", "inputs": map[string]string{},
		"task": protocol.StepTask{Name: "Reboot", Version: "1.0.0", Handler: "process", ID: restartTaskID, SHA256: hex.EncodeToString(sum[:]),
			MinimumAgentVersion: "1.0.0", Execution: map[string]protocol.TaskHandler{"process": {Target: "run.sh",
				Platforms: []string{"linux-x64", "linux-arm64", "darwin-arm64", "darwin-x64"}}}}}
}()

// The machine restarts only after the job's result is sent, after the delay, with the marker
// written; a failed restart call removes the marker and the agent takes jobs again.
func TestRestartAfterComplete(t *testing.T) {
	f := &fakeServer{next: jobOf(restartStep)}
	l := newRestartLoop(t, f, func(*restartLoop) error { return errors.New("fake: no restart") })
	if err := run(t, l.Loop, func() bool { return len(l.restarts()) == 1 && f.count("poll") >= 3 }); err != nil {
		t.Fatal(err)
	}
	c := l.restarts()[0]
	if c.msg != "bye" || c.completes != 1 || c.current != 0 || !l.slept(3*time.Second) {
		t.Fatalf("restart %+v, sleeps %v; want bye after the one complete and a 3 s wait, idle", c, l.sleeps)
	}
	var m restartMarker
	if err := json.Unmarshal([]byte(c.marker), &m); err != nil || m.PostDelay != 7 || time.Since(m.Time) > time.Minute {
		t.Fatalf("marker %q: %+v, %v", c.marker, m, err)
	}
	if _, err := os.Stat(l.Marker); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("the marker stays after the failed restart: %v", err)
	}
}

// After a restart call that worked, the agent claims no job until the machine stops it, and the
// marker stays for the next start.
func TestRestartTakesNoJob(t *testing.T) {
	f := &fakeServer{next: jobOf(restartStep)}
	var polls int
	l := newRestartLoop(t, f, func(l *restartLoop) error {
		polls = f.count("poll")
		go func() { time.Sleep(50 * time.Millisecond); l.Stop() }() // the machine stops the service
		return nil
	})
	saved := restartWait
	restartWait = time.Hour
	t.Cleanup(func() { restartWait = saved })
	l.Sleep = func(ctx context.Context, d time.Duration) { // the real wait for restartWait, short ones for the rest
		if d == restartWait {
			<-ctx.Done()
			return
		}
		select {
		case <-ctx.Done():
		case <-time.After(min(d, 5*time.Millisecond)):
		}
	}
	ended(t, start(l.Loop))
	if len(l.restarts()) != 1 || f.count("poll") != polls {
		t.Fatalf("%d restarts; polls %d at the restart, %d at the end", len(l.restarts()), polls, f.count("poll"))
	}
	if _, err := os.Stat(l.Marker); err != nil {
		t.Fatalf("the marker is gone: %v", err)
	}
}

// A job whose result the server did not take restarts nothing.
func TestRestartNotWhenResultNotSent(t *testing.T) {
	f := &fakeServer{next: jobOf(restartStep), complete: func(int, string, string, protocol.CompleteRequest) (int, any) {
		return http.StatusUnauthorized, errBody(protocol.CodeJobTokenInvalid)
	}}
	l := newRestartLoop(t, f, func(*restartLoop) error { return nil })
	if err := run(t, l.Loop, func() bool { return f.count("complete") == 1 && f.count("poll") >= 3 }); err != nil {
		t.Fatal(err)
	}
	if n := len(l.restarts()); n != 0 {
		t.Fatalf("%d restarts after a refused result", n)
	}
}

// A job that fails after asking for a restart restarts nothing.
func TestRestartNotWhenJobFailed(t *testing.T) {
	f := &fakeServer{next: jobOf(restartStep, commandLine("exit 3"))}
	l := newRestartLoop(t, f, func(*restartLoop) error { return nil })
	if err := run(t, l.Loop, func() bool { return f.count("complete") == 1 && f.count("poll") >= 3 }); err != nil {
		t.Fatal(err)
	}
	if n := len(l.restarts()); n != 0 {
		t.Fatalf("%d restarts after a failed job", n)
	}
}

// On start a marker makes the agent wait its postDelay before the first poll, then it is removed;
// a marker that cannot be read is removed without a wait.
func TestAfterRestartMarker(t *testing.T) {
	for _, tc := range []struct {
		body string
		wait time.Duration
	}{{`{"postDelay":7,"time":"2026-12-25T10:00:00Z"}`, 7 * time.Second}, {`{"postDelay":99999}`, time.Hour}, {`not json`, 0}} {
		f := &fakeServer{}
		l := newRestartLoop(t, f, func(*restartLoop) error { t.Error("restart called"); return nil })
		if err := os.WriteFile(l.Marker, []byte(tc.body), 0o600); err != nil {
			t.Fatal(err)
		}
		var pollsAtWait = -1
		sleep := l.Sleep
		l.Sleep = func(ctx context.Context, d time.Duration) {
			if d == tc.wait && pollsAtWait < 0 {
				pollsAtWait = f.count("poll")
			}
			sleep(ctx, d)
		}
		if err := run(t, l.Loop, func() bool { return f.count("poll") >= 1 }); err != nil {
			t.Fatal(err)
		}
		if tc.wait > 0 && pollsAtWait != 0 {
			t.Fatalf("%s: polls before the %s wait: %d (-1: no wait)", tc.body, tc.wait, pollsAtWait)
		}
		if _, err := os.Stat(l.Marker); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("%s: the marker stays: %v", tc.body, err)
		}
	}
}
