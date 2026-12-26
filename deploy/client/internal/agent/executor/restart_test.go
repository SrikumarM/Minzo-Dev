// SPDX-License-Identifier: Apache-2.0

package executor

import (
	"context"
	"encoding/json"
	"errors"
	"runtime"
	"strings"
	"testing"
	"time"

	"minzo.dev/minzo/internal/protocol"
)

func TestParseRestart(t *testing.T) {
	for line, want := range map[string][2]int{
		"##mz[task.restart]":                          {0, 0},
		"##mz[task.restart delay=0]":                  {0, 0},
		"##mz[task.restart delay=30]bye":              {30, 0},
		"##mz[Task.Restart Delay= 5 ;PostDelay=3600]": {5, 3600},
		"##mz[task.restart postDelay=60]":             {0, 60},
	} {
		c := parseLogCmd(line)
		if c.Kind != logCmdOK || c.Delay != want[0] || c.PostDelay != want[1] {
			t.Errorf("%s: kind %d, delay %d, postDelay %d; want %v", line, c.Kind, c.Delay, c.PostDelay, want)
		}
	}
	for _, line := range []string{
		"##mz[task.restart delay=-1]", "##mz[task.restart delay=3601]", "##mz[task.restart delay=99999999999999999999]",
		"##mz[task.restart delay=abc]", "##mz[task.restart delay=]", "##mz[task.restart delay=1.5]",
		"##mz[task.restart delay=0x10]", "##mz[task.restart postDelay=-5]", "##mz[task.restart postDelay=4000]",
		"##mz[task.restart delay]", "##mz[task.restart delay=1;postDelay=x]", "##mz[task.restart delay=1%3B2]",
	} {
		if c := parseLogCmd(line); c.Kind != logCmdMalformed || c.Name != "task.restart" {
			t.Errorf("%s: kind %d, name %q; want a malformed task.restart", line, c.Kind, c.Name)
		}
	}
}

// runRestartJob runs msg with canRestart as the agent's check and returns the job's request and
// its control.
func runRestartJob(t *testing.T, c ReportClient, canRestart func() error, msg map[string]any) (protocol.CompleteRequest, *Control) {
	t.Helper()
	saved := reportTimes
	reportTimes = reportTiming{batchWait: 10 * time.Millisecond, backoffMin: time.Millisecond, backoffMax: 10 * time.Millisecond}
	t.Cleanup(func() { reportTimes = saved })
	raw, err := json.Marshal(msg)
	if err != nil {
		t.Fatal(err)
	}
	cfg := Config{Client: c, Work: t.TempDir(), Secret: "agent-secret", CanRestart: canRestart}
	ctl := NewControl(time.Hour, 5*time.Minute)
	req, ok := Run(context.Background(), cfg, ctl, raw)
	if !ok {
		t.Fatal("the job is not to be completed")
	}
	return req, ctl
}

// echoPlugin is a client with the bundle of a plugin task that prints its input out, and a
// step of that task printing out.
func echoPlugin(t *testing.T, out string) (*bundleReports, map[string]any) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("a shell script target")
	}
	data := pluginZip(t, zipEntry{name: "run.sh", body: "#!/bin/sh\nprintf '%s\\n' \"$INPUT_OUT\"\n"})
	return &bundleReports{fakeReports: &fakeReports{}, zip: data}, pluginStep(data, process("run.sh"), map[string]string{"out": out})
}

// A task.restart is recorded on the control for after the job, its message masked, and the job
// goes on; the step that asked passes.
func TestJobRestartRecorded(t *testing.T) {
	newFakeTask(t)
	c, step := echoPlugin(t, "##mz[task.restart delay=3;postDelay=7]bye hunter2")
	f := c.fakeReports
	msg := fakeMessage(step, fakeStep(nil))
	msg["secrets"] = map[string]string{"pw": "hunter2"}
	req, ctl := runRestartJob(t, c, func() error { return nil }, msg)
	wantResults(t, f, protocol.Succeeded, protocol.Succeeded)
	r, ok := ctl.Restart()
	if !ok || r.Delay != 3*time.Second || r.PostDelay != 7*time.Second || r.Message != "bye ***" {
		t.Fatalf("restart %+v, %v", r, ok)
	}
	if req.Result != protocol.Succeeded {
		t.Fatalf("job %s", req.Result)
	}
	if got := strings.Join(f.stepOutput(t, 1), "\n"); !strings.Contains(got, "restarts the machine 3 s after this job ends") {
		t.Fatalf("step 1 lines %q", got)
	}
}

// A restart the agent cannot make, or a bad one, fails its step, even after task.complete
// Succeeded, and records nothing.
func TestJobRestartRefused(t *testing.T) {
	for _, tc := range []struct {
		name, out  string
		canRestart func() error
		want       string
	}{
		{"no check", "##mz[task.restart]", nil, "needs the agent installed as a service"},
		{"not a service", "##mz[task.restart]", func() error { return errors.New("not a systemd service") }, "not a systemd service"},
		{"negative", "##mz[task.restart delay=-1]", func() error { return nil }, "delay must be a number of seconds from 0 to 3600"},
		{"huge", "##mz[task.restart postDelay=99999]", func() error { return nil }, "postDelay must be"},
		{"not a number", "##mz[task.restart delay=soon]", func() error { return nil }, "delay must be"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c, step := echoPlugin(t, tc.out+"\n##mz[task.complete result=Succeeded]")
			f := c.fakeReports
			_, ctl := runRestartJob(t, c, tc.canRestart, fakeMessage(step))
			wantResults(t, f, protocol.Failed)
			if got := issueTexts(f.record(1).Issues); len(got) != 1 || !strings.HasPrefix(got[0], "error: task.restart") || !strings.Contains(got[0], tc.want) {
				t.Fatalf("issues %q, want one holding %q", got, tc.want)
			}
			if r, ok := ctl.Restart(); ok {
				t.Fatalf("restart %+v recorded", r)
			}
		})
	}
}

// A step that is not a plugin task, such as a script that prints a file from a pull request,
// cannot restart the machine, even on an agent that can: the step fails and nothing is recorded.
func TestJobRestartOnlyFromPlugin(t *testing.T) {
	newFakeTask(t)
	f := &fakeReports{}
	out := "##mz[task.restart delay=3]from a file\n##mz[task.complete result=Succeeded]"
	_, ctl := runRestartJob(t, f, func() error { return nil }, fakeMessage(fakeStep(map[string]string{"out": out})))
	wantResults(t, f, protocol.Failed)
	if got := issueTexts(f.record(1).Issues); len(got) != 1 || !strings.Contains(got[0], "only a plugin task step can restart the machine") {
		t.Fatalf("issues %q", got)
	}
	if r, ok := ctl.Restart(); ok {
		t.Fatalf("restart %+v recorded", r)
	}
}
