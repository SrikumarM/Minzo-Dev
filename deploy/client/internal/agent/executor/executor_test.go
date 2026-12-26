// SPDX-License-Identifier: Apache-2.0

package executor

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"minzo.dev/minzo/internal/protocol"
)

// fakeTask is the Fake@1 step handler. Its inputs say what an attempt does, in this order:
//   - env: names of environment variables to print as NAME=value, or NAME unset;
//   - out: lines to print through the parser and the masker, {n} being the attempt number;
//   - tempfile: a file to write in Agent.TempDirectory;
//   - sh: a script to run with sh, failing the attempt on a non-zero exit;
//   - block: "true" waits until the executor ends the attempt;
//   - sleep: a duration to wait, cut short when the attempt ends;
//   - fails: how many first attempts fail; result: the result after that.
type fakeTask struct {
	mu       sync.Mutex
	attempts map[int]int
	started  chan int
}

func newFakeTask(t *testing.T) *fakeTask {
	t.Helper()
	f := &fakeTask{attempts: map[int]int{}, started: make(chan int, 100)}
	taskRunners["Fake@1"] = f.run
	t.Cleanup(func() { delete(taskRunners, "Fake@1") })
	return f
}

func (f *fakeTask) run(ctx context.Context, s *stepRun) (string, error) {
	f.mu.Lock()
	f.attempts[s.step.Seq]++
	n := f.attempts[s.step.Seq]
	f.mu.Unlock()
	f.started <- s.step.Seq
	in := s.inputs
	for _, name := range strings.Fields(in["env"]) {
		line := name + " unset"
		for _, kv := range s.env {
			if k, v, _ := strings.Cut(kv, "="); foldEnv(k) == foldEnv(name) {
				line = name + "=" + v
			}
		}
		s.onLine(line, false)
	}
	if out := in["out"]; out != "" {
		for _, l := range strings.Split(out, "\n") {
			s.onLine(strings.ReplaceAll(l, "{n}", strconv.Itoa(n)), false)
		}
	}
	if name := in["tempfile"]; name != "" {
		if err := os.WriteFile(filepath.Join(s.temp, name), []byte("echo hi"), 0o600); err != nil {
			return "", err
		}
	}
	if sh := in["sh"]; sh != "" {
		r, err := s.exec([]string{"sh", "-c", sh}, s.workDir, s.env)
		if err != nil {
			return "", err
		}
		if r.exitCode != 0 {
			return protocol.Failed, nil
		}
	}
	if in["block"] == "true" {
		<-ctx.Done()
		return protocol.Failed, nil
	}
	if d, err := time.ParseDuration(in["sleep"]); err == nil {
		select {
		case <-ctx.Done():
		case <-time.After(d):
		}
	}
	if fails, _ := strconv.Atoi(in["fails"]); n <= fails {
		return protocol.Failed, nil
	}
	if r := in["result"]; r != "" {
		return r, nil
	}
	return protocol.Succeeded, nil
}

func (f *fakeTask) attemptsOf(seq int) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.attempts[seq]
}

// waitStarted waits until an attempt of step seq has started.
func (f *fakeTask) waitStarted(t *testing.T, seq int) {
	t.Helper()
	for {
		select {
		case s := <-f.started:
			if s == seq {
				return
			}
		case <-time.After(10 * time.Second):
			t.Fatalf("step %d did not start", seq)
		}
	}
}

// fakeStep is a Fake@1 step with inputs and the extra fields kv (name, value pairs).
func fakeStep(inputs map[string]string, kv ...any) map[string]any {
	s := map[string]any{"kind": "task", "task": map[string]string{"name": "Fake", "version": "1.0.0", "handler": "native"},
		"inputs": inputs, "env": map[string]string{}, "condition": "succeeded()", "displayName": "fake"}
	for i := 0; i+1 < len(kv); i += 2 {
		s[kv[i].(string)] = kv[i+1]
	}
	return s
}

// fakeMessage is a job message of dispatch 7 with steps numbered from 1.
func fakeMessage(steps ...map[string]any) map[string]any {
	for i, s := range steps {
		s["seq"] = i + 1
	}
	return map[string]any{"protocol": "v1", "dispatchId": 7, "jobToken": "mzj_token", "timeoutInMinutes": 60,
		"cancelTimeoutInMinutes": 5, "job": map[string]any{"name": "Build", "kind": "job"},
		"variables": map[string]string{"System.DefinitionId": "12"}, "secrets": map[string]string{},
		"repositories": []any{}, "steps": steps}
}

type jobRun struct {
	work string
	req  protocol.CompleteRequest
	ok   bool
	done chan struct{}
}

// startJob runs msg in the background with short report waits.
func startJob(t *testing.T, f *fakeReports, ctl *Control, msg map[string]any) *jobRun {
	t.Helper()
	saved := reportTimes
	reportTimes = reportTiming{batchWait: 10 * time.Millisecond, backoffMin: time.Millisecond, backoffMax: 10 * time.Millisecond}
	t.Cleanup(func() { reportTimes = saved })
	raw, err := json.Marshal(msg)
	if err != nil {
		t.Fatal(err)
	}
	r := &jobRun{work: t.TempDir(), done: make(chan struct{})}
	cfg := Config{Client: f, Work: r.work, Secret: "agent-secret", Agent: map[string]string{"Agent.Name": "a1"}}
	go func() {
		defer close(r.done)
		r.req, r.ok = Run(context.Background(), cfg, ctl, raw)
	}()
	t.Cleanup(func() {
		ctl.Kill()
		<-r.done
	})
	return r
}

func (r *jobRun) wait(t *testing.T) protocol.CompleteRequest {
	t.Helper()
	select {
	case <-r.done:
	case <-time.After(30 * time.Second):
		t.Fatal("the job did not end")
	}
	if !r.ok {
		t.Fatal("the job is not to be completed")
	}
	return r.req
}

func runJob(t *testing.T, f *fakeReports, msg map[string]any) protocol.CompleteRequest {
	t.Helper()
	return startJob(t, f, NewControl(time.Hour, 5*time.Minute), msg).wait(t)
}

// runInWork runs msg to its end in the work folder work.
func runInWork(t *testing.T, f *fakeReports, work string, msg map[string]any) protocol.CompleteRequest {
	t.Helper()
	saved := reportTimes
	reportTimes = reportTiming{batchWait: 10 * time.Millisecond, backoffMin: time.Millisecond, backoffMax: 10 * time.Millisecond}
	t.Cleanup(func() { reportTimes = saved })
	raw, err := json.Marshal(msg)
	if err != nil {
		t.Fatal(err)
	}
	cfg := Config{Client: f, Work: work, Secret: "agent-secret", Agent: map[string]string{"Agent.Name": "a1"}}
	req, ok := Run(context.Background(), cfg, NewControl(time.Hour, 5*time.Minute), raw)
	if !ok {
		t.Fatal("the job is not to be completed")
	}
	return req
}

// results returns the result of each stored step record by seq, "" for none.
func (f *fakeReports) results(n int) []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := make([]string, n)
	for i := range out {
		out[i] = f.records[i+1].Result
	}
	return out
}

func (f *fakeReports) record(seq int) protocol.TimelineRecord {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.records[seq]
}

func issueTexts(issues []protocol.Issue) []string {
	var out []string
	for _, is := range issues {
		out = append(out, is.Type+": "+is.Message)
	}
	return out
}

func wantResults(t *testing.T, f *fakeReports, want ...string) {
	t.Helper()
	if got := f.results(len(want)); !slices.Equal(got, want) {
		t.Fatalf("step results %q, want %q", got, want)
	}
}

func TestJobFailedStepConditions(t *testing.T) { // AE2
	newFakeTask(t)
	f := &fakeReports{}
	req := runJob(t, f, fakeMessage(fakeStep(nil), fakeStep(map[string]string{"result": "Failed"}),
		fakeStep(nil, "condition", ""), fakeStep(nil, "condition", "failed()")))
	wantResults(t, f, protocol.Succeeded, protocol.Failed, protocol.Skipped, protocol.Succeeded)
	if req.Result != protocol.Failed {
		t.Fatalf("job %s", req.Result)
	}
	if r := f.record(2); r.Status != protocol.StepCompleted || r.StartedAt == nil || r.FinishedAt == nil || r.Name != "fake" {
		t.Fatalf("record %+v", r)
	}
}

func TestJobContinueOnError(t *testing.T) { // AE3
	newFakeTask(t)
	f := &fakeReports{}
	req := runJob(t, f, fakeMessage(fakeStep(map[string]string{"result": "Failed"}, "continueOnError", true), fakeStep(nil)))
	wantResults(t, f, protocol.SucceededWithIssues, protocol.Succeeded)
	if req.Result != protocol.SucceededWithIssues {
		t.Fatalf("job %s", req.Result)
	}
}

func TestJobStepTimeout(t *testing.T) { // AE5
	if runtime.GOOS == "windows" {
		t.Skip("runs sh")
	}
	ct := controlTimes
	ct.minute = 200 * time.Millisecond
	shortControl(t, ct)
	ft := newFakeTask(t)
	f := &fakeReports{}
	begin := time.Now()
	req := runJob(t, f, fakeMessage(fakeStep(map[string]string{"sh": "sleep 300"}, "timeoutInMinutes", 1, "retryCountOnTaskFailure", 2)))
	if took := time.Since(begin); took > 10*time.Second {
		t.Fatalf("the job took %v", took)
	}
	wantResults(t, f, protocol.Failed)
	if req.Result != protocol.Failed || ft.attemptsOf(1) != 1 {
		t.Fatalf("job %s after %d attempts", req.Result, ft.attemptsOf(1))
	}
	if got := issueTexts(f.record(1).Issues); !slices.Contains(got, "error: the step timed out after 1 minutes") {
		t.Fatalf("issues %q", got)
	}
}

func TestJobRetries(t *testing.T) { // AE6
	ft := newFakeTask(t)
	f := &fakeReports{}
	req := runJob(t, f, fakeMessage(fakeStep(map[string]string{"fails": "2", "out": "try {n}"}, "retryCountOnTaskFailure", 2)))
	wantResults(t, f, protocol.Succeeded)
	if req.Result != protocol.Succeeded || ft.attemptsOf(1) != 3 {
		t.Fatalf("job %s after %d attempts", req.Result, ft.attemptsOf(1))
	}
	want := []string{"Attempt 1 of 3", "try 1", "Attempt 2 of 3", "try 2", "Attempt 3 of 3", "try 3"}
	if got := f.stepOutput(t, 1); !slices.Equal(got, want) {
		t.Fatalf("lines %q", got)
	}
	if got := issueTexts(f.record(1).Issues); len(got) != 2 {
		t.Fatalf("issues %q, want two warnings", got)
	}
}

func TestJobVariableNextStep(t *testing.T) {
	newFakeTask(t)
	f := &fakeReports{}
	runJob(t, f, fakeMessage(
		fakeStep(map[string]string{"env": "COLOR", "out": "##mz[task.setvariable variable=color]blue\n$(color)"}),
		fakeStep(map[string]string{"env": "COLOR", "out": "$(color)"})))
	if got, want := f.stepOutput(t, 1), []string{"COLOR unset", "##mz[task.setvariable variable=color]blue", "$(color)"}; !slices.Equal(got, want) {
		t.Fatalf("step 1 lines %q", got)
	}
	if got, want := f.stepOutput(t, 2), []string{"COLOR=blue", "blue"}; !slices.Equal(got, want) {
		t.Fatalf("step 2 lines %q", got)
	}
}

func TestJobRetryKeepsLastAttemptVariables(t *testing.T) {
	newFakeTask(t)
	f := &fakeReports{}
	runJob(t, f, fakeMessage(
		fakeStep(map[string]string{"fails": "1", "out": "##mz[task.setvariable variable=x]{n}\n##mz[task.setvariable variable=only{n}]yes"},
			"retryCountOnTaskFailure", 1),
		fakeStep(map[string]string{"out": "$(x) $(only1) $(only2)"})))
	if got := f.stepOutput(t, 2); !slices.Equal(got, []string{"2 $(only1) yes"}) {
		t.Fatalf("step 2 lines %q", got)
	}
}

func TestJobSecrets(t *testing.T) {
	newFakeTask(t)
	f := &fakeReports{}
	req := runJob(t, f, fakeMessage(
		fakeStep(map[string]string{"out": "##mz[task.setvariable variable=pw;isSecret=true]hunter2\n" +
			"##mz[task.setvariable variable=k;isOutput=true]plain\n##mz[task.setvariable variable=k;isOutput=true;isSecret=true]sv"},
			"name", "meta"),
		fakeStep(map[string]string{"out": "##mz[task.setvariable variable=pw]later"}),
		fakeStep(map[string]string{"env": "PW", "out": "$(pw) $(meta.k)"})))
	if got := f.stepOutput(t, 3); !slices.Equal(got, []string{"PW unset", "*** ***"}) {
		t.Fatalf("step 3 lines %q", got)
	}
	if req.Outputs != nil {
		t.Fatalf("outputs %s", req.Outputs)
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	// A script step cannot change a secret an earlier step set.
	want := []protocol.Variable{
		{Name: "pw", Value: "hunter2", IsSecret: true, StepName: "meta"},
		{Name: "k", Value: "sv", IsSecret: true, IsOutput: true, StepName: "meta"},
	}
	if !slices.Equal(f.vars, want) {
		t.Fatalf("variables %+v", f.vars)
	}
	if got := issueTexts(f.records[2].Issues); len(got) != 1 || !strings.Contains(got[0], "the variable pw is secret") {
		t.Fatalf("step 2 issues %q", got)
	}
}

// A step that is not a plugin task cannot change a secret of the pipeline, stand in for a
// predefined variable in the environment, or set an MZ_ name; it may still set a plain variable,
// and its own secret again.
func TestJobScriptSetVariableRules(t *testing.T) {
	newFakeTask(t)
	f := &fakeReports{}
	msg := fakeMessage(
		fakeStep(map[string]string{"out": "##mz[task.setvariable variable=token]evil-token\n" +
			"##mz[task.setvariable variable=BUILD_BUILDNUMBER]evil-number\n" +
			"##mz[task.setvariable variable=mz.agent.config.dir]/evil-dir\n" +
			"##mz[task.setvariable variable=fresh;isSecret=true]first-value\n" +
			"##mz[task.setvariable variable=fresh;isSecret=true]second-value\n" +
			"##mz[task.setvariable variable=color]blue"}),
		fakeStep(map[string]string{"env": "BUILD_BUILDNUMBER MZ_AGENT_CONFIG_DIR", "out": "$(color)"}))
	msg["variables"] = map[string]string{"System.DefinitionId": "12", "Build.BuildNumber": "1.0"}
	msg["secrets"] = map[string]string{"token": "orig-token"}
	runJob(t, f, msg)
	if got := f.stepOutput(t, 2); !slices.Equal(got, []string{"BUILD_BUILDNUMBER=1.0", "MZ_AGENT_CONFIG_DIR unset", "blue"}) {
		t.Fatalf("step 2 lines %q", got)
	}
	got := issueTexts(f.record(1).Issues)
	for _, w := range []string{"token is secret", "BUILD_BUILDNUMBER would replace the read-only variable Build.BuildNumber", "mz.agent.config.dir maps to an MZ_"} {
		if !slices.ContainsFunc(got, func(s string) bool { return strings.Contains(s, w) }) {
			t.Errorf("no issue holding %q in %q", w, got)
		}
	}
	if len(got) != 3 {
		t.Errorf("issues %q, want three warnings", got)
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	want := []protocol.Variable{{Name: "fresh", Value: "first-value", IsSecret: true}, {Name: "fresh", Value: "second-value", IsSecret: true}}
	if !slices.Equal(f.vars, want) {
		t.Fatalf("variables %+v", f.vars)
	}
}

// An output of a step named build is not a predefined variable: the step may set it again and a
// later step may set the variable that maps to the same environment name. An output that would
// replace a predefined variable is still refused.
func TestJobStepNamedBuildOutputs(t *testing.T) {
	newFakeTask(t)
	f := &fakeReports{}
	msg := fakeMessage(
		fakeStep(map[string]string{"out": "##mz[task.setvariable variable=version;isOutput=true]1\n" +
			"##mz[task.setvariable variable=version;isOutput=true]2\n##mz[task.setvariable variable=BuildNumber;isOutput=true]evil"}, "name", "build"),
		fakeStep(map[string]string{"out": "##mz[task.setvariable variable=BUILD_VERSION]3"}),
		fakeStep(map[string]string{"env": "BUILD_VERSION", "out": "$(build.version) $(Build.BuildNumber)"}))
	msg["variables"] = map[string]string{"System.DefinitionId": "12", "Build.BuildNumber": "1.0"}
	runJob(t, f, msg)
	if got := f.stepOutput(t, 3); !slices.Equal(got, []string{"BUILD_VERSION=3", "2 1.0"}) {
		t.Fatalf("step 3 lines %q", got)
	}
	if got := issueTexts(f.record(1).Issues); len(got) != 1 || !strings.Contains(got[0], "build.BuildNumber would replace the read-only variable Build.BuildNumber") {
		t.Errorf("step 1 issues %q", got)
	}
	if got := issueTexts(f.record(2).Issues); len(got) != 0 {
		t.Errorf("step 2 issues %q", got)
	}
}

// A plugin task may change a secret of the pipeline, as a task that renews a token does.
func TestJobPluginChangesSecret(t *testing.T) {
	c, step := echoPlugin(t, "##mz[task.setvariable variable=token]renewed-token")
	msg := fakeMessage(step)
	msg["secrets"] = map[string]string{"token": "orig-token"}
	runRestartJob(t, c, nil, msg)
	f := c.fakeReports
	f.mu.Lock()
	defer f.mu.Unlock()
	if want := []protocol.Variable{{Name: "token", Value: "renewed-token", IsSecret: true}}; !slices.Equal(f.vars, want) {
		t.Fatalf("variables %+v, issues %q", f.vars, issueTexts(f.records[1].Issues))
	}
}

func TestJobReadOnlyVariables(t *testing.T) {
	newFakeTask(t)
	f := &fakeReports{}
	msg := fakeMessage(
		fakeStep(map[string]string{"out": "##mz[task.setvariable variable=Pinned]new\n" +
			"##mz[task.setvariable variable=Build.BuildNumber]x\n##mz[task.setvariable variable=System.Debug]true"}),
		fakeStep(map[string]string{"out": "$(pinned) $(Build.BuildNumber) $(System.Debug)"}))
	msg["variables"] = map[string]string{"System.DefinitionId": "12", "pinned": "orig", "Build.BuildNumber": "1.0"}
	msg["readOnlyVariables"] = []string{"pinned"}
	runJob(t, f, msg)
	if got := f.stepOutput(t, 2); !slices.Equal(got, []string{"orig 1.0 true"}) {
		t.Fatalf("step 2 lines %q", got)
	}
	if got := issueTexts(f.record(1).Issues); len(got) != 2 {
		t.Fatalf("issues %q, want two warnings", got)
	}
}

func TestJobOutputs(t *testing.T) {
	newFakeTask(t)
	f := &fakeReports{}
	req := runJob(t, f, fakeMessage(
		fakeStep(map[string]string{"out": "##mz[task.setvariable variable=x;isOutput=true]1"}),
		fakeStep(map[string]string{"out": "##mz[task.setsecret]s3cr3t\n##mz[task.setvariable variable=url;isOutput=true]https://u:s3cr3t@h"},
			"name", "meta"),
		fakeStep(map[string]string{"out": "$(x) $(meta.url)", "env": "META_URL"})))
	if got := issueTexts(f.record(1).Issues); len(got) != 1 || !strings.Contains(got[0], "no name") {
		t.Fatalf("step 1 issues %q", got)
	}
	if got := f.stepOutput(t, 3); !slices.Equal(got, []string{"META_URL=https://u:***@h", "1 https://u:***@h"}) {
		t.Fatalf("step 3 lines %q", got)
	}
	if string(req.Outputs) != `{"meta.url":"https://u:***@h"}` {
		t.Fatalf("outputs %s", req.Outputs)
	}
}

func TestJobOutputsDropped(t *testing.T) { // AE13
	newFakeTask(t)
	f := &fakeReports{}
	big := strings.Repeat("v", 35<<10)
	req := runJob(t, f, fakeMessage(fakeStep(map[string]string{"out": "##mz[task.setvariable variable=a;isOutput=true]" + big +
		"\n##mz[task.setvariable variable=b;isOutput=true]" + big}, "name", "meta")))
	if req.Outputs != nil || req.Result != protocol.Succeeded {
		t.Fatalf("job %s with %d bytes of outputs", req.Result, len(req.Outputs))
	}
	if len(req.Issues) != 1 || req.Issues[0].Code != protocol.IssueOutputsDropped || req.Issues[0].Type != "warning" {
		t.Fatalf("issues %+v", req.Issues)
	}
}

func TestJobDeniedEnvironment(t *testing.T) {
	newFakeTask(t)
	f := &fakeReports{}
	names := "BASH_ENV HTTPS_PROXY PYTHONWARNINGS"
	msg := fakeMessage(fakeStep(map[string]string{"env": names}),
		fakeStep(map[string]string{"env": names}, "env", map[string]string{"BASH_ENV": "b", "HTTPS_PROXY": "h", "PYTHONWARNINGS": "p"}))
	msg["variables"] = map[string]string{"System.DefinitionId": "12", "BASH_ENV": "/evil", "https_proxy": "http://evil", "PythonWarnings": "evil"}
	runJob(t, f, msg)
	for _, l := range f.stepOutput(t, 1) {
		if strings.Contains(l, "evil") {
			t.Fatalf("step 1 has %s", l)
		}
	}
	if got := issueTexts(f.record(1).Issues); len(got) != 3 {
		t.Fatalf("step 1 issues %q, want three warnings", got)
	}
	if got := f.stepOutput(t, 2); !slices.Equal(got, []string{"BASH_ENV=b", "HTTPS_PROXY=h", "PYTHONWARNINGS=p"}) {
		t.Fatalf("step 2 lines %q", got)
	}
}

func TestJobFolders(t *testing.T) {
	newFakeTask(t)
	f := &fakeReports{}
	msg := fakeMessage(fakeStep(map[string]string{"tempfile": "script.sh",
		"out": "$(Agent.TempDirectory)|$(Pipeline.Workspace)|$(Build.SourcesDirectory)|$(Agent.Name)|$(Strategy.CycleName)"},
		"hook", "deploy"))
	run := startJob(t, f, NewControl(time.Hour, 5*time.Minute), msg)
	run.wait(t)
	ws := filepath.Join(run.work, "12")
	want := strings.Join([]string{filepath.Join(run.work, "_temp"), ws, filepath.Join(ws, "s"), "a1", "Iteration"}, "|")
	if got := f.stepOutput(t, 1); !slices.Equal(got, []string{want}) {
		t.Fatalf("lines %q, want %q", got, want)
	}
	if left, err := os.ReadDir(filepath.Join(run.work, "_temp")); err != nil || len(left) != 0 {
		t.Fatalf("temp folder holds %v (%v)", left, err)
	}
	for _, d := range []string{"s", "a", "b", "TestResults"} {
		if _, err := os.Stat(filepath.Join(ws, d)); err != nil {
			t.Fatal(err)
		}
	}
}

func TestJobUnknownTask(t *testing.T) {
	f := &fakeReports{}
	s := fakeStep(nil)
	s["task"] = map[string]string{"name": "Unknown", "version": "1.2.0"}
	req := runJob(t, f, fakeMessage(s))
	if got := issueTexts(f.record(1).Issues); req.Result != protocol.Failed || !slices.Equal(got, []string{"error: the task Unknown@1.2.0 is not available on this agent"}) {
		t.Fatalf("job %s, issues %q", req.Result, got)
	}
}

func TestJobUnreadableMessage(t *testing.T) {
	req, ok := Run(context.Background(), Config{Client: &fakeReports{}, Work: t.TempDir()}, NewControl(0, 0), json.RawMessage(`{"steps":`))
	if !ok || req.Result != protocol.Failed || len(req.Issues) != 1 || !strings.HasPrefix(req.Issues[0].Message, "the job message could not be read") {
		t.Fatalf("%v %+v", ok, req)
	}
}

func TestJobCancel(t *testing.T) {
	ft := newFakeTask(t)
	f := &fakeReports{}
	ctl := NewControl(time.Hour, 5*time.Minute)
	run := startJob(t, f, ctl, fakeMessage(fakeStep(nil), fakeStep(map[string]string{"block": "true"}),
		fakeStep(nil, "condition", "always()"), fakeStep(nil)))
	ft.waitStarted(t, 2)
	ctl.Cancel()
	req := run.wait(t)
	wantResults(t, f, protocol.Succeeded, protocol.Canceled, protocol.Succeeded, protocol.Skipped)
	if req.Result != protocol.Canceled {
		t.Fatalf("job %s", req.Result)
	}
}

func TestJobCancelRecordGone(t *testing.T) { // AE19
	ft := newFakeTask(t)
	var gone atomic.Bool
	f := &fakeReports{answer: func(kind string, _ int) (error, bool) {
		if gone.Load() {
			return statusErr(401), false
		}
		return nil, true
	}}
	ctl := NewControl(time.Hour, 5*time.Minute)
	run := startJob(t, f, ctl, fakeMessage(fakeStep(map[string]string{"block": "true"}), fakeStep(nil, "condition", "always()")))
	ft.waitStarted(t, 1)
	eventually(t, "the running record", func() bool { return f.record(1).Status == protocol.StepRunning })
	gone.Store(true)
	ctl.Cancel()
	select {
	case <-run.done:
	case <-time.After(30 * time.Second):
		t.Fatal("the job did not end")
	}
	if run.ok || ft.attemptsOf(2) != 0 {
		t.Fatalf("complete %v, step 2 ran %d times", run.ok, ft.attemptsOf(2))
	}
}

func TestJobStop(t *testing.T) {
	ft := newFakeTask(t)
	f := &fakeReports{}
	ctl := NewControl(time.Hour, 5*time.Minute)
	run := startJob(t, f, ctl, fakeMessage(fakeStep(nil), fakeStep(map[string]string{"sleep": "200ms"}), fakeStep(nil, "condition", "always()")))
	ft.waitStarted(t, 2)
	ctl.Stop()
	req := run.wait(t)
	wantResults(t, f, protocol.Succeeded, protocol.Succeeded, "")
	if req.Result != protocol.Failed || len(req.Issues) == 0 || req.Issues[0].Message != agentStopped {
		t.Fatalf("job %s, issues %+v", req.Result, req.Issues)
	}
}

func TestJobStopGrace(t *testing.T) {
	ct := controlTimes
	ct.stopGrace = 100 * time.Millisecond
	shortControl(t, ct)
	ft := newFakeTask(t)
	f := &fakeReports{}
	ctl := NewControl(time.Hour, 5*time.Minute)
	run := startJob(t, f, ctl, fakeMessage(fakeStep(map[string]string{"block": "true"})))
	ft.waitStarted(t, 1)
	ctl.Stop()
	req := run.wait(t)
	wantResults(t, f, protocol.Canceled)
	if req.Result != protocol.Failed || req.Issues[0].Message != agentStopped {
		t.Fatalf("job %s, issues %+v", req.Result, req.Issues)
	}
}

func TestJobCancelBudget(t *testing.T) {
	ct := controlTimes
	ct.cancelMargin = 0
	shortControl(t, ct)
	ft := newFakeTask(t)
	f := &fakeReports{}
	ctl := NewControl(time.Hour, 300*time.Millisecond)
	run := startJob(t, f, ctl, fakeMessage(fakeStep(map[string]string{"block": "true"}),
		fakeStep(map[string]string{"block": "true"}, "condition", "always()"), fakeStep(nil, "condition", "always()")))
	ft.waitStarted(t, 1)
	ctl.Cancel()
	req := run.wait(t)
	wantResults(t, f, protocol.Canceled, protocol.Canceled, "")
	if req.Result != protocol.Canceled || ft.attemptsOf(2) != 1 {
		t.Fatalf("job %s, step 2 ran %d times", req.Result, ft.attemptsOf(2))
	}
}

func TestJobStatusAfterCancel(t *testing.T) {
	ft := newFakeTask(t)
	f := &fakeReports{}
	ctl := NewControl(time.Hour, 5*time.Minute)
	run := startJob(t, f, ctl, fakeMessage(fakeStep(map[string]string{"result": "Failed"}),
		fakeStep(map[string]string{"block": "true"}, "condition", "always()"),
		fakeStep(map[string]string{"out": "$(Agent.JobStatus)", "env": "AGENT_JOBSTATUS"}, "condition", "failed()")))
	ft.waitStarted(t, 2)
	ctl.Cancel()
	run.wait(t)
	if got := f.stepOutput(t, 3); !slices.Equal(got, []string{"AGENT_JOBSTATUS=Canceled", "Canceled"}) {
		t.Fatalf("step 3 lines %q", got)
	}
}

func TestJobLoggingCommandEffects(t *testing.T) { // AE14
	newFakeTask(t)
	f := &fakeReports{}
	dir := filepath.Join(string(os.PathSeparator)+"opt", "tool")
	req := runJob(t, f, fakeMessage(
		fakeStep(map[string]string{"out": "##mz[build.addbuildtag]x\n##mz[build.addbuildtag]y\n##mz[nope.nope]y\n##mz[nope.nope]z"}),
		fakeStep(map[string]string{"fails": "1", "out": "##mz[task.logissue type=error;sourcepath=a.sh;linenumber=3]bad\n" +
			"##mz[task.complete result=SucceededWithIssues]\n##mz[task.prependpath]" + dir}),
		fakeStep(map[string]string{"env": "PATH"})))
	if got := f.stepOutput(t, 1); len(got) != 4 {
		t.Fatalf("step 1 lines %q", got)
	}
	if got := issueTexts(f.record(1).Issues); len(got) != 2 {
		t.Fatalf("step 1 issues %q, want two warnings", got)
	}
	wantResults(t, f, protocol.Succeeded, protocol.SucceededWithIssues, protocol.Succeeded)
	if is := f.record(2).Issues; len(is) != 1 || is[0].SourcePath != "a.sh" || is[0].LineNumber != 3 || is[0].Message != "bad" {
		t.Fatalf("step 2 issues %+v", is)
	}
	if got := f.stepOutput(t, 3); len(got) != 1 || !strings.HasPrefix(got[0], "PATH="+dir+string(os.PathListSeparator)) {
		t.Fatalf("step 3 lines %q", got)
	}
	if req.Result != protocol.SucceededWithIssues {
		t.Fatalf("job %s", req.Result)
	}
}

// A System.DefinitionId other than digits fails the job before any step, and no clean mode
// removes anything outside the work folder.
func TestJobDefinitionIdGuard(t *testing.T) {
	ft := newFakeTask(t)
	for _, id := range []string{"", "..", "1/../2", "12a"} {
		t.Run(id, func(t *testing.T) {
			parent := t.TempDir()
			work, sentinel := filepath.Join(parent, "work"), filepath.Join(parent, "sentinel")
			if err := os.WriteFile(sentinel, nil, 0o600); err != nil {
				t.Fatal(err)
			}
			msg := fakeMessage(fakeStep(nil))
			msg["variables"] = map[string]string{"System.DefinitionId": id}
			msg["job"].(map[string]any)["workspace"] = map[string]string{"clean": "all"}
			f := &fakeReports{}
			req := runInWork(t, f, work, msg)
			if req.Result != protocol.Failed || len(req.Issues) == 0 ||
				!strings.HasPrefix(req.Issues[0].Message, "the workspace could not be prepared") {
				t.Fatalf("job %s, issues %+v", req.Result, req.Issues)
			}
			if ft.attemptsOf(1) != 0 || f.record(1).Seq != 0 {
				t.Fatalf("step 1 ran: %d attempts, record %+v", ft.attemptsOf(1), f.record(1))
			}
			if _, err := os.Stat(sentinel); err != nil {
				t.Fatalf("the file next to the work folder is gone: %v", err)
			}
		})
	}
}

// job.workspace.clean removes the folders it names before the first step; a and TestResults are
// always emptied.
func TestJobWorkspaceClean(t *testing.T) {
	newFakeTask(t)
	dirs := []string{"s", "a", "b", "TestResults"}
	for _, tc := range []struct {
		clean string // "" sends no workspace
		kept  []string
	}{
		{"", []string{"s", "b"}},
		{"outputs", []string{"s"}},
		{"Resources", []string{"b"}},
		{"all", nil},
		{"none", []string{"s", "b"}},
		{"bogus", []string{"s", "b"}},
	} {
		t.Run(tc.clean, func(t *testing.T) {
			work := t.TempDir()
			for _, d := range dirs {
				if err := os.MkdirAll(filepath.Join(work, "12", d), 0o700); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(filepath.Join(work, "12", d, "marker"), nil, 0o600); err != nil {
					t.Fatal(err)
				}
			}
			msg := fakeMessage(fakeStep(nil))
			if tc.clean != "" {
				msg["job"].(map[string]any)["workspace"] = map[string]string{"clean": tc.clean}
			}
			f := &fakeReports{}
			if req := runInWork(t, f, work, msg); req.Result != protocol.Succeeded {
				t.Fatalf("job %s, issues %+v", req.Result, req.Issues)
			}
			var kept []string
			for _, d := range dirs {
				if _, err := os.Stat(filepath.Join(work, "12", d, "marker")); err == nil {
					kept = append(kept, d)
				}
			}
			if !slices.Equal(kept, tc.kept) {
				t.Fatalf("kept %q, want %q", kept, tc.kept)
			}
		})
	}
}

// A task.setvariable or task.setsecret line the splitter cut is not applied: the step gets an
// error, and the value is masked up to the cut.
func TestJobCutSetVariable(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("runs sh")
	}
	newFakeTask(t)
	f := &fakeReports{}
	// The first value makes the masker's longest value about 43 KiB, so the second is longer.
	sh := `printf '##mz[task.setvariable variable=big;issecret=true]'; head -c 40000 /dev/zero | tr '\0' v; echo
printf '##mz[task.setsecret]'; head -c 100000 /dev/zero | tr '\0' w; echo`
	runJob(t, f, fakeMessage(fakeStep(map[string]string{"sh": sh}), fakeStep(map[string]string{"out": "[$(big)]"})))
	want := []string{
		"error: the logging command task.setvariable was longer than 32 KiB and was not applied",
		"error: the logging command task.setsecret was longer than 32 KiB and was not applied",
	}
	if got := issueTexts(f.record(1).Issues); !slices.Equal(got, want) {
		t.Fatalf("step 1 issues %q", got)
	}
	for _, l := range f.stepOutput(t, 1) {
		if strings.Contains(l, "vvv") || strings.Contains(l, "www") {
			t.Fatalf("a value was logged: %.80q", l)
		}
	}
	if got := f.stepOutput(t, 2); !slices.Equal(got, []string{"[$(big)]"}) {
		t.Fatalf("step 2 lines %q", got)
	}
}

// A cancel while the server cannot be reached waits at most cancelRecords for the step records,
// so the always() step still runs.
func TestJobCancelServerUnreachable(t *testing.T) {
	ct := controlTimes
	ct.cancelRecords = 100 * time.Millisecond
	shortControl(t, ct)
	ft := newFakeTask(t)
	var down atomic.Bool
	f := &fakeReports{answer: func(kind string, _ int) (error, bool) {
		if down.Load() && kind == "timeline" {
			return errors.New("dial tcp: connection refused"), false
		}
		return nil, true
	}}
	ctl := NewControl(time.Hour, 5*time.Minute)
	run := startJob(t, f, ctl, fakeMessage(fakeStep(map[string]string{"block": "true"}), fakeStep(nil, "condition", "always()")))
	ft.waitStarted(t, 1)
	eventually(t, "the running record", func() bool { return f.record(1).Status == protocol.StepRunning })
	down.Store(true)
	ctl.Cancel()
	ft.waitStarted(t, 2)
	down.Store(false)
	req := run.wait(t)
	wantResults(t, f, protocol.Canceled, protocol.Succeeded)
	if req.Result != protocol.Canceled {
		t.Fatalf("job %s", req.Result)
	}
}
