// SPDX-License-Identifier: Apache-2.0

//go:build !windows

package executor

import (
	"bytes"
	"os"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/batikair/pipelines/internal/protocol"
)

// startSh runs script with sh and returns its process and a channel of its output lines.
func startSh(t *testing.T, j *jobProcs, script string) (*stepProc, chan string) {
	t.Helper()
	lines := make(chan string, 100)
	p, err := j.start([]string{"sh", "-c", script}, t.TempDir(), os.Environ(),
		func(s string, _ bool) { lines <- s }, func() int { return 32 << 10 })
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(j.killAll)
	return p, lines
}

func nextLine(t *testing.T, lines chan string) string {
	t.Helper()
	select {
	case s := <-lines:
		return s
	case <-time.After(10 * time.Second):
		t.Fatal("no output line")
		return ""
	}
}

func readPid(t *testing.T, lines chan string) int {
	t.Helper()
	pid, err := strconv.Atoi(nextLine(t, lines))
	if err != nil {
		t.Fatal(err)
	}
	return pid
}

// procGone reports whether pid has exited; an unreaped zombie counts as gone.
func procGone(pid int) bool {
	b, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/stat")
	if err != nil {
		return true
	}
	i := bytes.LastIndexByte(b, ')')
	return i < 0 || i+2 >= len(b) || b[i+2] == 'Z'
}

func waitGone(t *testing.T, pid int, within time.Duration) {
	t.Helper()
	for deadline := time.Now().Add(within); !procGone(pid); time.Sleep(20 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("process %d still running after %v", pid, within)
		}
	}
}

func TestStopKillsProcessTree(t *testing.T) { // AE7
	var j jobProcs
	p, lines := startSh(t, &j, "sleep 300 & echo $!; sleep 300")
	child := readPid(t, lines)
	begin := time.Now()
	p.stop()
	r := p.wait()
	if !r.stopped || r.signal != "terminated" || r.err != nil {
		t.Fatalf("result %+v", r)
	}
	waitGone(t, child, 6*time.Second-time.Since(begin))
}

func TestStopSendsSIGKILLAfterGrace(t *testing.T) {
	var j jobProcs
	p, lines := startSh(t, &j, `trap "" TERM; sleep 300 & echo $!; sleep 300`)
	child := readPid(t, lines)
	begin := time.Now()
	p.stop()
	r := p.wait()
	if took := time.Since(begin); took < procKillGrace || took > procKillGrace+time.Second {
		t.Fatalf("stopped after %v", took)
	}
	if !r.stopped || r.signal != "killed" {
		t.Fatalf("result %+v", r)
	}
	waitGone(t, child, time.Second)
}

func TestBackgroundChildLivesUntilJobEnd(t *testing.T) {
	var j jobProcs
	p, lines := startSh(t, &j, "sleep 300 & echo $!") // the child keeps stdout open
	child := readPid(t, lines)
	begin := time.Now()
	r := p.wait()
	if took := time.Since(begin); took > procWaitDelay+time.Second {
		t.Fatalf("step took %v", took)
	}
	if r.exitCode != 0 || r.stopped || r.err != nil {
		t.Fatalf("result %+v", r)
	}
	next, _ := startSh(t, &j, "kill -0 "+strconv.Itoa(child))
	if r := next.wait(); r.exitCode != 0 {
		t.Fatalf("background child gone before the next step: %+v", r)
	}
	j.killAll()
	waitGone(t, child, time.Second)
}

func TestProcOutput(t *testing.T) {
	var j jobProcs
	p, lines := startSh(t, &j, `head -c 1048576 /dev/zero | tr '\0' a; echo; printf 'next\r\n'; echo err >&2; printf tail; exit 3`)
	r := p.wait()
	if r.exitCode != 3 || r.signal != "" || r.stopped || r.err != nil {
		t.Fatalf("result %+v", r)
	}
	close(lines)
	var got []string
	for s := range lines {
		got = append(got, s)
	}
	// stdout and stderr are read concurrently, so only stdout's own order is fixed.
	slices.Sort(got)
	if want := []string{strings.Repeat("a", 32<<10), "err", "next", "tail"}; !slices.Equal(got, want) {
		t.Fatalf("got %d lines: %.40q", len(got), got)
	}
}

func TestProcStderrCallback(t *testing.T) {
	var j jobProcs
	t.Cleanup(j.killAll)
	var out, errs []string
	p, err := j.startWith([]string{"sh", "-c", "echo out; echo err >&2"}, t.TempDir(), os.Environ(),
		func(s string, _ bool) { out = append(out, s) }, func() int { return 100 }, procOpts{onStderr: func(s string, _ bool) { errs = append(errs, s) }})
	if err != nil {
		t.Fatal(err)
	}
	if r := p.wait(); r.exitCode != 0 || !slices.Equal(out, []string{"out"}) || !slices.Equal(errs, []string{"err"}) {
		t.Fatalf("result %+v, stdout %q, stderr %q", r, out, errs)
	}
}

func TestStartFails(t *testing.T) {
	var j jobProcs
	if _, err := j.start([]string{"/no/such/program"}, t.TempDir(), nil, func(string, bool) {}, func() int { return 1 }); err == nil {
		t.Fatal("start succeeded")
	}
	if _, err := j.start(nil, "", nil, nil, nil); err == nil {
		t.Fatal("empty command started")
	}
}

// A background child that writes after its step ended keeps running into the next step, and none
// of its output reaches the ended step (KTD11).
func TestBackgroundChildWritesAfterStep(t *testing.T) {
	var j jobProcs
	t.Cleanup(j.killAll)
	var mu sync.Mutex
	var lines []string
	waited, late := false, 0
	p, err := j.start([]string{"sh", "-c", "(while sleep 0.05; do echo tick; done) & echo $!"}, t.TempDir(), os.Environ(),
		func(s string, _ bool) {
			mu.Lock()
			defer mu.Unlock()
			if waited {
				late++
			}
			lines = append(lines, s)
		}, func() int { return 1 << 10 })
	if err != nil {
		t.Fatal(err)
	}
	if r := p.wait(); r.exitCode != 0 || r.err != nil {
		t.Fatalf("result %+v", r)
	}
	mu.Lock()
	waited = true
	child := -1
	for _, l := range lines {
		if pid, err := strconv.Atoi(l); err == nil {
			child = pid
		}
	}
	mu.Unlock()
	if child < 0 {
		t.Fatalf("no pid in %q", lines)
	}
	time.Sleep(time.Second) // the child writes about 20 more lines
	if procGone(child) {
		t.Fatal("the background child died writing after its step")
	}
	mu.Lock()
	n := late
	mu.Unlock()
	if n != 0 {
		t.Fatalf("%d lines reached the step after wait returned", n)
	}
	j.killAll()
	waitGone(t, child, time.Second)
	select {
	case <-p.drained:
	default:
		t.Fatal("the step's pipes are still read after killAll")
	}
}

// A background process a step starts is gone once the job ends.
func TestJobEndKillsBackgroundProcess(t *testing.T) {
	newFakeTask(t)
	f := &fakeReports{}
	req := runJob(t, f, fakeMessage(fakeStep(map[string]string{"sh": "sleep 300 & echo $!"}), fakeStep(nil)))
	if req.Result != protocol.Succeeded {
		t.Fatalf("job %s, issues %+v", req.Result, req.Issues)
	}
	lines := f.stepOutput(t, 1)
	if len(lines) != 1 {
		t.Fatalf("step 1 lines %q", lines)
	}
	pid, err := strconv.Atoi(lines[0])
	if err != nil {
		t.Fatal(err)
	}
	waitGone(t, pid, time.Second)
}
