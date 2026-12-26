// SPDX-License-Identifier: Apache-2.0

// Package executor runs a claimed job on the agent: each step in a killable process tree, its
// output through the logging command parser and the masker into a spool, and the reports that
// carry log lines, step records and secret variables to the server (ADR 0016).
package executor

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"minzo.dev/minzo/internal/mask"
	"minzo.dev/minzo/internal/pipeline/expr"
	"minzo.dev/minzo/internal/protocol"
)

// Config is what the executor needs from the agent besides the job message.
type Config struct {
	Client ReportClient
	Work   string // the agent's work folder
	Secret string // the agent's own secret, masked from the job's start
	// Agent holds the agent's own variables: Agent.Id, Agent.Name, Agent.MachineName, Agent.OS,
	// Agent.OSArchitecture, Agent.Version and Agent.HomeDirectory.
	Agent map[string]string
	// Capabilities is how many capabilities the agent reports, for the Initialize job log; 0 prints
	// nothing.
	Capabilities int
	// InstallID is the agent install's id, which labels and names the containers of its container
	// jobs; "" runs none.
	InstallID string
	// CanRestart says why the agent cannot restart its machine, for task.restart: nil when it
	// can. A nil CanRestart refuses every restart.
	CanRestart func() error
}

// errNoRestart is task.restart's error on an agent that has no CanRestart.
var errNoRestart = errors.New("restarting the machine needs the agent installed as a service running as root or administrator")

// restartMessage is task.restart's message when the step gives none.
const restartMessage = "Restart requested by the pipeline"

// agentStopped is the error of a job the agent stopped before it finished (R37).
const agentStopped = "the agent stopped before the job finished"

// taskRunner runs one attempt of a step. It returns the result its process gave (Succeeded,
// SucceededWithIssues or Failed, from the exit code and failOnStderr); err is a failure to run
// at all, which fails the attempt with err as its error. The executor does the rest: a
// task.complete result replaces the returned one, a step timeout or kill replaces both, then
// retries, continueOnError, the effects of logging commands and the step record. ctx ends when
// the attempt must end (step timeout, cancel, stop grace, kill); s.exec stops its process then.
//
// tasks.go and checkout.go add theirs to taskRunners from an init function, keyed
// "<task name>@<major version>" (CommandLine@1) or "checkout" (taskKey). A handler gets:
//   - s.step, the step as sent (s.step.Options holds checkout's options as strings); s.inputs,
//     its inputs with $(name) macros expanded; s.env, the process environment of R5 with the
//     step's expanded env: and the PATH prepends;
//   - s.workspace, s.sources, s.temp and s.workDir: Pipeline.Workspace, Build.SourcesDirectory,
//     Agent.TempDirectory and System.DefaultWorkingDirectory;
//   - s.exec(argv, dir, env) to run a process with its output going through the parser and the
//     masker to the log; for other start options, s.procs.start(argv, dir, env, s.onLine,
//     s.lineLimit) and then s.wait(p);
//   - s.log(text) for a line of the agent's own (masked, not parsed), s.logLine(text, cut) for a
//     process's output line that is not parsed; s.warn(msg) and
//     s.addIssue(is) for the step record; s.setVariable(name, value) for a variable later steps
//     see, free of the read-only rules (checkout's System.DefaultWorkingDirectory), and
//     s.setOutput(name, value) for an output of the step (ArtifactDownload's runId);
//   - s.m, the job's masker, and s.jobToken and s.repositories for checkout through the proxy.
type taskRunner func(ctx context.Context, s *stepRun) (result string, err error)

var taskRunners = map[string]taskRunner{}

func taskKey(s *messageStep) string {
	if s.Kind == stepCheckout {
		return stepCheckout
	}
	major, _, _ := strings.Cut(s.Task.Version, ".")
	return s.Task.Name + "@" + major
}

// cycleNames gives Strategy.CycleName by the hook that holds a step (R8).
var cycleNames = map[string]string{"preDeploy": "PreIteration", "deploy": "Iteration", "routeTraffic": "Iteration",
	"postRouteTraffic": "Iteration", "onFailure": "PostIteration", "onSuccess": "PostIteration"}

// resultRank orders step results from best to worst; the job result is the worst (R7).
var resultRank = map[string]int{protocol.Succeeded: 0, protocol.SucceededWithIssues: 1, protocol.Failed: 2, protocol.Canceled: 3}

var (
	errStepTimeout = errors.New("the step timed out")
	errStepStopped = errors.New("the step was stopped")
)

// job is one running job.
type job struct {
	cfg      Config
	ctl      *Control
	msg      *jobMessage
	m        *mask.Masker
	rep      *jobReporter
	procs    jobProcs
	vars     variables
	readOnly map[string]bool   // lower-cased names task.setvariable refuses
	stepOut  map[string]bool   // lower-cased <step>.<name> of the outputs steps set, not predefined even as build.x
	paths    []string          // task.prependpath folders in the order set
	env      map[string]string // environment variables a task set for later steps, names as written (feedauth.go)
	endsMu   sync.Mutex
	ends     []func() error    // what tasks undo when the job ends (sshkey.go atJobEnd)
	sshAgent []string          // NAME=value of the ssh-agent SshKeySetup@1 started (sshkey.go), under endsMu
	quality  *codeQualityState // the last CodeQualityPrepare@1's settings (codequality.go), under endsMu
	outputs  map[string]output // non-secret outputs by lower-cased <name>.<variable>
	caches   sync.Map          // *cacheState by the seq of its PipelineCache@1 restore step (cache.go)
	ctrs     *jobContainers    // a container job's network and containers, once Initialize containers ran (containers.go)

	worst      string
	failed     bool // a step ended Failed after continueOnError
	cut        bool // the agent stopped: a step was killed or not run
	cancelSeen bool
	issues     []protocol.Issue

	workspace, sources, temp string

	// For the Initialize job and Finalize job lines: when Run began, the folders prepare made, the
	// names of the secret outputs and the issues the steps raised.
	started             time.Time
	created             []string
	secretOut           []string
	errCount, warnCount int
}

type output struct{ key, value string }

// Run runs the job message raw under ctl and returns the request to complete it with. It
// returns false when the server answered a report with 401: the dispatch is no longer this
// agent's, and nothing more may be sent, complete included. Run sends its reports through a
// context ctl's stop does not cancel; ctx ending kills the job.
func Run(ctx context.Context, cfg Config, ctl *Control, raw json.RawMessage) (protocol.CompleteRequest, bool) {
	defer ctl.end()
	msg, err := decodeMessage(raw)
	if err != nil {
		return protocol.CompleteRequest{Result: protocol.Failed,
			Issues: []protocol.Issue{{Type: protocol.IssueError, Message: "the job message could not be read: " + err.Error()}}}, true
	}
	defer context.AfterFunc(ctx, ctl.Kill)()
	j := &job{cfg: cfg, ctl: ctl, msg: msg, vars: variables{}, readOnly: map[string]bool{}, stepOut: map[string]bool{},
		outputs: map[string]output{}, worst: protocol.Succeeded, started: time.Now()}
	j.m = mask.New(append(slices.Collect(maps.Values(msg.Secrets)), msg.JobToken, cfg.Secret)...)
	for _, c := range msg.Connections {
		j.m.Add(c.Auth.Secrets()...) // with their base64 forms, so Basic auth of username:password too (R26)
	}
	rctx, cancel := ctl.reportContext(ctx, controlTimes.drainMargin, 0)
	defer cancel()
	if j.rep, err = newJobReporter(rctx, cfg.Client, msg.DispatchID, msg.JobToken, cfg.Work, j.m, ctl.Kill); err != nil {
		return protocol.CompleteRequest{Result: protocol.Failed,
			Issues: []protocol.Issue{{Type: protocol.IssueError, Message: j.m.Mask("the log spool could not be created: " + err.Error())}}}, true
	}
	j.rep.setFinalSeq(j.finalSeq())
	// What an earlier container job left, because its removal failed, goes before this job runs.
	if err := RemoveStaleContainers(cfg.InstallID); err != nil {
		j.warn("the containers an earlier container job left could not be removed: " + err.Error())
	}
	initStep, initStart := j.beginInit()
	err = j.prepare()
	j.endInit(initStep, initStart, err)
	if err != nil {
		j.worst = protocol.Failed
		j.issues = append(j.issues, protocol.Issue{Type: protocol.IssueError, Message: "the workspace could not be prepared: " + err.Error()})
	} else {
		j.runSteps()
	}
	canceled := ctl.canceled()
	j.procs.killAll()
	if j.ctrs != nil {
		if err := j.ctrs.remove(); err != nil {
			j.warn("the job's containers could not be removed: " + err.Error())
		}
	}
	j.endsMu.Lock()
	for _, undo := range slices.Backward(j.ends) {
		if err := undo(); err != nil {
			j.warn(err.Error())
		}
	}
	j.endsMu.Unlock()
	finStep, finStart := j.beginFinalize()
	var tempErr error
	if j.temp != "" {
		if tempErr = emptyDir(j.temp); tempErr != nil {
			j.warn("the temp folder could not be emptied: " + tempErr.Error())
		}
	}
	j.endFinalize(finStep, finStart, canceled, tempErr)
	ferr := j.rep.flush(rctx)
	if errors.Is(ferr, errJobGone) {
		return protocol.CompleteRequest{}, false
	}
	return j.complete(canceled, ferr), true
}

func (j *job) warn(msg string) {
	j.issues = append(j.issues, protocol.Issue{Type: protocol.IssueWarning, Message: msg})
}

// result is the job's result: Canceled after a cancel, Failed when the agent stopped, else the
// worst result of the steps.
func (j *job) result(canceled bool) string {
	switch {
	case canceled:
		return protocol.Canceled
	case j.cut:
		return protocol.Failed
	}
	return j.worst
}

// complete builds the complete request: the result, the job's issues and the outputs (R7, R25).
func (j *job) complete(canceled bool, flushErr error) protocol.CompleteRequest {
	req := protocol.CompleteRequest{Result: j.result(canceled)}
	if j.cut && !canceled {
		j.issues = append([]protocol.Issue{{Type: protocol.IssueError, Message: agentStopped}}, j.issues...)
	}
	if n := j.rep.unsentLines(); flushErr != nil && n > 0 {
		j.warn(fmt.Sprintf("%d log lines were not uploaded", n))
	}
	j.issues = append(j.issues, j.rep.warnings()...)
	if len(j.outputs) > 0 {
		out := map[string]string{}
		for _, o := range j.outputs {
			out[o.key] = j.m.Mask(o.value)
		}
		b, _ := json.Marshal(out)
		if len(b) > protocol.MaxOutputsBytes {
			j.issues = append(j.issues, protocol.Issue{Type: protocol.IssueWarning, Code: protocol.IssueOutputsDropped,
				Message: fmt.Sprintf("the job's output variables were dropped: their JSON is %d bytes, over %d", len(b), protocol.MaxOutputsBytes)})
		} else {
			req.Outputs = b
		}
	}
	for _, is := range j.issues {
		is.Message, is.SourcePath, is.Code = j.m.Mask(is.Message), j.m.Mask(is.SourcePath), j.m.Mask(is.Code)
		req.Issues = append(req.Issues, is)
	}
	return req
}

// prepare loads the variables and prepares the folders (R4, KTD9).
func (j *job) prepare() error {
	for k, v := range j.msg.Variables {
		j.vars.set(k, v, false)
	}
	for k, v := range j.msg.Secrets {
		j.vars.set(k, v, true)
	}
	for _, n := range j.msg.ReadOnly {
		j.readOnly[strings.ToLower(n)] = true
	}
	work := j.cfg.Work
	j.temp = filepath.Join(work, "_temp")
	if err := emptyDir(j.temp); err != nil {
		j.warn("the temp folder could not be emptied: " + err.Error())
	}
	id, _ := j.vars.get("System.DefinitionId")
	if id == "" || strings.Trim(id, "0123456789") != "" {
		return fmt.Errorf("System.DefinitionId %q is not a pipeline id", id)
	}
	j.workspace = filepath.Join(work, id)
	j.sources = filepath.Join(j.workspace, "s")
	stage, bin, results := filepath.Join(j.workspace, "a"), filepath.Join(j.workspace, "b"), filepath.Join(j.workspace, "TestResults")
	remove := []string{stage, results}
	if w := j.msg.Job.Workspace; w != nil {
		switch strings.ToLower(w.Clean) {
		case "outputs":
			remove = append(remove, bin)
		case "resources":
			remove = append(remove, j.sources)
		case "all":
			remove = append(remove, j.workspace)
		}
	}
	for _, d := range remove {
		if err := os.RemoveAll(d); err != nil {
			return err
		}
	}
	tools := filepath.Join(work, "_tool")
	for _, d := range []string{j.sources, stage, bin, results, tools} {
		if err := os.MkdirAll(d, 0o750); err != nil {
			return err
		}
		j.created = append(j.created, d)
	}
	for k, v := range j.cfg.Agent {
		j.vars.set(k, v, false)
	}
	for k, v := range map[string]string{
		"Agent.WorkFolder": work, "Agent.BuildDirectory": j.workspace, "Agent.TempDirectory": j.temp,
		"Agent.ToolsDirectory": tools, "Agent.JobName": j.msg.Job.Name, "Pipeline.Workspace": j.workspace,
		"Build.SourcesDirectory": j.sources, "Build.Repository.LocalPath": j.sources,
		"System.DefaultWorkingDirectory": j.sources, "Build.ArtifactStagingDirectory": stage,
		"Build.StagingDirectory": stage, "System.ArtifactsDirectory": stage, "Build.BinariesDirectory": bin,
		"Common.TestResultsDirectory": results,
	} {
		j.vars.set(k, v, false)
	}
	return nil
}

// emptyDir removes dir with its contents and creates it again.
func emptyDir(dir string) error {
	if err := os.RemoveAll(dir); err != nil {
		return err
	}
	return os.MkdirAll(dir, 0o700)
}

// runSteps runs the steps in order under the job's control (KTD3).
func (j *job) runSteps() {
	for _, s := range j.msg.Steps {
		if j.ctl.canceled() && !j.cancelSeen {
			j.cancelSeen = true
			j.procs.killAll()
			deadline := j.ctl.budgetEnd()
			if d := time.Now().Add(controlTimes.cancelRecords); d.Before(deadline) {
				deadline = d
			}
			j.recordsPosted(deadline)
		}
		switch {
		case j.ctl.stopped() || j.ctl.killed():
			j.cut = true
			return
		case j.ctl.canceled() && !time.Now().Before(j.ctl.budgetEnd()):
			return
		}
		j.step(s)
	}
}

// recordsPosted waits until every queued step record was posted, so a 401 on the canceled step's
// record kills the job before a step runs under canceled() (AE19), or the job is killed, or until
// deadline. runSteps gives it at most controlTimes.cancelRecords, so a server out of reach does not
// use up the cancel budget of the canceled() and always() steps.
func (j *job) recordsPosted(deadline time.Time) {
	for time.Now().Before(deadline) && !j.ctl.killed() {
		if j.rep.pendingRecords() == 0 {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// status is Agent.JobStatus: Canceled once the job is canceled, else the worst result so far.
func (j *job) status() string {
	if j.ctl.canceled() {
		return protocol.Canceled
	}
	return j.worst
}

// step runs step s, from its condition to its completed record (R2, R7).
func (j *job) step(s *messageStep) {
	if c := cycleNames[s.Hook]; c != "" {
		j.vars.set("Strategy.CycleName", c, false)
	}
	j.vars.set("Agent.JobStatus", j.status(), false)
	canceled := j.ctl.canceled()
	cond := s.Condition
	if strings.TrimSpace(cond) == "" {
		cond = "succeeded()"
	}
	run, err := expr.StepCondition(cond, j.status(), j.failed, canceled, j.vars.values())
	rec := protocol.TimelineRecord{Seq: s.Seq, Name: stepName(s), Kind: stepKind(s), Status: protocol.StepCompleted}
	if err == nil && !run {
		rec.Result = protocol.Skipped
		j.rep.stepRecord(rec)
		return
	}
	sr := j.newStepRun(s, canceled)
	start := time.Now().UTC()
	rec.StartedAt = &start
	result := protocol.Failed
	if err != nil {
		sr.addIssue(protocol.Issue{Type: protocol.IssueError, Message: "the step condition could not be evaluated: " + err.Error()})
	} else {
		j.rep.stepRecord(protocol.TimelineRecord{Seq: s.Seq, Name: rec.Name, Kind: rec.Kind, Inputs: sr.recordInputs(),
			Status: protocol.StepRunning, StartedAt: &start})
		sr.logStart()
		result = continued(j.runStep(sr), s)
		sr.logFinish(result, start)
		j.rep.endStep(s.Seq)
	}
	result = continued(result, s)
	j.apply(sr)
	end := time.Now().UTC()
	sr.mu.Lock()
	rec.Result, rec.FinishedAt, rec.Issues = result, &end, slices.Clone(sr.issues)
	sr.mu.Unlock()
	j.countIssues(rec.Issues)
	j.rep.stepRecord(rec)
	if result == protocol.Failed {
		j.failed = true
	}
	if resultRank[result] > resultRank[j.worst] {
		j.worst = result
	}
}

// continued turns a Failed result into SucceededWithIssues for a step that continues on error.
func continued(result string, s *messageStep) string {
	if result == protocol.Failed && s.ContinueOnError {
		return protocol.SucceededWithIssues
	}
	return result
}

func stepName(s *messageStep) string {
	switch {
	case s.DisplayName != "":
		return s.DisplayName
	case s.Kind == stepCheckout:
		return "Checkout " + s.Alias
	}
	return s.Task.Name
}

// runStep runs the attempts of a step and returns its result before continueOnError (KTD7).
func (j *job) runStep(s *stepRun) string {
	if s.ctrErr != nil {
		s.addIssue(protocol.Issue{Type: protocol.IssueError, Message: s.ctrErr.Error()})
		return protocol.Failed
	}
	run := taskRunners[taskKey(s.step)]
	switch {
	case s.step.InitContainers:
		run = runInitContainers
	case s.step.Kind == stepTask && s.step.Task.ID != "":
		run = runPlugin
	}
	if run == nil {
		what := stepCheckout
		if s.step.Kind == stepTask {
			what = "the task " + s.step.Task.Name + "@" + s.step.Task.Version
		}
		s.addIssue(protocol.Issue{Type: protocol.IssueError, Message: what + " is not available on this agent"})
		return protocol.Failed
	}
	retries := 0
	if s.step.Kind == stepTask {
		retries = min(max(s.step.RetryCountOnTaskFailure, 0), protocol.MaxRetryCount)
	}
	for n := 1; ; n++ {
		if retries > 0 {
			s.log(fmt.Sprintf("Attempt %d of %d", n, retries+1))
		}
		result, ended := j.attempt(s, run)
		switch {
		case errors.Is(ended, errStepTimeout):
			s.addIssue(protocol.Issue{Type: protocol.IssueError, Message: fmt.Sprintf("the step timed out after %d minutes", s.step.TimeoutInMinutes)})
			return protocol.Failed
		case ended != nil:
			return protocol.Canceled
		case result != protocol.Failed || n > retries || j.ctl.canceled() || j.ctl.stopped() || j.ctl.killed():
			return result
		}
		s.warn(fmt.Sprintf("attempt %d of %d failed, so the step runs again", n, retries+1))
	}
}

// attempt runs one attempt of s and returns its result, or why the executor ended it: a step
// timeout (R33), or a cancel, the cancel budget, the stop grace or a kill (the state table of
// KTD3).
func (j *job) attempt(s *stepRun, run taskRunner) (string, error) {
	s.mu.Lock()
	s.fx = effects{}
	s.hasExit = false
	s.mu.Unlock()
	ctx, end := context.WithCancelCause(context.Background())
	defer end(nil)
	s.ctx = ctx
	type answer struct {
		result string
		err    error
	}
	done := make(chan answer, 1)
	go func() {
		// A panic in a task would otherwise kill the whole agent process and every job sharing it,
		// skipping deferred secret cleanup; turn it into a failed step instead (F5).
		defer func() {
			if p := recover(); p != nil {
				done <- answer{protocol.Failed, fmt.Errorf("the task panicked: %v", p)}
			}
		}()
		r, err := run(ctx, s)
		done <- answer{r, err}
	}()
	timer := func(d time.Duration) <-chan time.Time {
		t := time.NewTimer(d)
		context.AfterFunc(ctx, func() { t.Stop() })
		return t.C
	}
	var timeout, budget, grace <-chan time.Time
	if m := s.step.TimeoutInMinutes; m > 0 {
		timeout = timer(time.Duration(m) * controlTimes.minute)
	}
	cancel, stop, kill := j.ctl.cancel, j.ctl.stop, j.ctl.kill
	if s.cancelTime {
		cancel, budget = nil, timer(time.Until(j.ctl.budgetEnd()))
	}
	for {
		select {
		case a := <-done:
			if why := context.Cause(ctx); why != nil {
				return protocol.Failed, why
			}
			if a.err != nil {
				s.addIssue(protocol.Issue{Type: protocol.IssueError, Message: a.err.Error()})
				a.result = protocol.Failed
			}
			s.mu.Lock()
			defer s.mu.Unlock()
			if s.fx.result != "" {
				a.result = s.fx.result
			}
			if s.fx.failed {
				a.result = protocol.Failed
			}
			return a.result, nil
		case <-timeout:
			end(errStepTimeout)
		case <-budget:
			end(errStepStopped)
		case <-cancel:
			cancel = nil
			end(errStepStopped)
			j.procs.killAll()
		case <-stop:
			stop, grace = nil, timer(time.Until(j.ctl.graceEnd()))
		case <-grace:
			j.cut = true
			end(errStepStopped)
		case <-kill:
			kill, j.cut = nil, true
			end(errStepStopped)
			j.procs.killAll()
		}
	}
}

// apply applies the effects of the last attempt of s for later steps (R6, R25, R44, KTD7, KTD9).
func (j *job) apply(s *stepRun) {
	s.mu.Lock()
	defer s.mu.Unlock()
	name := s.step.Name
	mine := map[string]bool{} // names this step set, so it may set its own secret again
	for _, v := range s.fx.vars {
		key := v.name
		if v.output && name == "" {
			s.warnLocked(fmt.Sprintf("the output variable %s was set as a plain variable, because its step has no name", v.name))
			v.output = false
		}
		if v.output {
			key = name + "." + v.name
		}
		lk := strings.ToLower(key)
		if !v.internal {
			if why := j.refuseSet(key, v.output, !s.isPlugin(), mine[lk]); why != "" {
				s.warnLocked(fmt.Sprintf("the variable %s %s and was not set", key, why))
				continue
			}
		}
		mine[lk] = true
		if v.output {
			j.stepOut[lk] = true
		}
		secret := j.vars.set(key, v.value, v.secret)
		if v.readOnly {
			j.readOnly[lk] = true
		}
		delete(j.outputs, lk)
		switch {
		case secret:
			if v.output {
				j.secretOut = append(j.secretOut, key)
			}
			j.m.Add(v.value)
			j.rep.secretVariables(protocol.Variable{Name: v.name, Value: v.value, IsSecret: true, IsOutput: v.output, StepName: name})
		case v.output:
			j.outputs[lk] = output{key, v.value}
		}
	}
	j.paths = append(j.paths, s.fx.paths...)
	if len(s.fx.env) > 0 && j.env == nil {
		j.env = map[string]string{}
	}
	maps.Copy(j.env, s.fx.env)
	s.issues = append(s.issues, s.fx.issues...)
	if s.fx.restart != nil {
		j.ctl.setRestart(*s.fx.restart)
	}
}

// refuseSet says why a step's task.setvariable may not set key, "" when it may. No step may set
// a read-only or predefined name, or a name that maps to the same environment variable as one,
// such as BUILD_SOURCESDIRECTORY. A step that is not a plugin task (script, or a tool that relays
// text it did not write) also may not change a secret that the pipeline or an earlier step set
// (again: this step set it already), nor set a name that maps to MZ_, which is the agent's.
func (j *job) refuseSet(key string, output, script, again bool) string {
	lk := strings.ToLower(key)
	if j.readOnly[lk] || !output && predefinedVariable(key) {
		return "is read-only"
	}
	n := envName(key)
	for k, v := range j.vars {
		if (j.readOnly[k] || predefinedVariable(v.name) && !j.stepOut[k]) && envName(v.name) == n {
			return "would replace the read-only variable " + v.name + " in the environment"
		}
	}
	switch {
	case !script:
	case !again && j.vars[lk] != nil && j.vars[lk].secret:
		return "is secret, and only a plugin task can change a secret"
	case strings.HasPrefix(n, "MZ_"):
		return "maps to an MZ_ environment variable, which is the agent's,"
	}
	return ""
}

// stepRun is one running step, as its handler sees it; see taskRunner.
type stepRun struct {
	j            *job
	ctx          context.Context // the current attempt
	step         *messageStep
	cancelTime   bool // the step runs under canceled(), within the cancel budget
	inputs       map[string]string
	env          []string
	debug        bool
	workspace    string
	sources      string
	temp         string
	workDir      string
	m            *mask.Masker
	procs        *jobProcs
	jobToken     string
	repositories []repository
	// ctr is the container the step's processes run in, nil for the host; ctrErr says why the
	// container it targets is not running (containers.go).
	ctr    *runningContainer
	ctrErr error

	mu     sync.Mutex
	issues []protocol.Issue // the step's own; the last attempt's logged issues join them
	once   map[string]bool
	fx     effects // the current attempt's

	// exitCode is the exit code of the last script process of the attempt, when one ran (hasExit).
	exitCode int
	hasExit  bool
}

// connection returns the connection of kind that input names, nil when the input is empty. A
// connection the job did not receive fails the step naming the input and the connection: a fork
// run's job receives none, and a name the claim did not resolve is not there (R25, R27).
func (s *stepRun) connection(input, kind string) (*protocol.Connection, error) {
	if s.inputs[input] == "" {
		return nil, nil
	}
	return s.connectionNamed(input, kind, s.inputs[input])
}

func (s *stepRun) connectionNamed(input, kind, name string) (*protocol.Connection, error) {
	c, ok := s.j.msg.Connections[name]
	if !ok || c.Kind != kind {
		return nil, fmt.Errorf("input '%s': this job did not receive %s connection '%s' (a run from a fork receives no connections)", input, kind, name)
	}
	return &c, nil
}

// connections is connection for an input that lists names separated by commas, such as
// NuGetCli@1's externalFeedCredentials, in the order listed; none when the input is empty.
func (s *stepRun) connections(input, kind string) ([]*protocol.Connection, error) {
	var out []*protocol.Connection
	for _, name := range connectionNames(s.inputs[input]) {
		c, err := s.connectionNamed(input, kind, name)
		if err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, nil
}

// connectionNames splits a list of connection names at commas, as the server does.
func connectionNames(v string) []string {
	var out []string
	for name := range strings.SplitSeq(v, ",") {
		if name = strings.TrimSpace(name); name != "" {
			out = append(out, name)
		}
	}
	return out
}

// effects are what the logging commands of one attempt change for later steps.
type effects struct {
	vars   []setVar
	paths  []string
	env    map[string]string // setJobEnv's
	issues []protocol.Issue
	result string // a task.complete result
	// failed fails the attempt whatever task.complete said: a task.restart was refused.
	failed  bool
	restart *Restart // the last task.restart
}

type setVar struct {
	name, value              string
	secret, output, readOnly bool
	internal                 bool // set by the agent, so the read-only rules do not apply
}

func (j *job) newStepRun(s *messageStep, cancelTime bool) *stepRun {
	expand := func(in map[string]string) map[string]string {
		out := make(map[string]string, len(in))
		for k, v := range in {
			out[k] = expr.ExpandMacros(v, j.vars.get)
		}
		return out
	}
	sr := &stepRun{j: j, step: s, cancelTime: cancelTime, inputs: expand(s.Inputs), workspace: j.workspace,
		sources: j.sources, temp: j.temp, m: j.m, procs: &j.procs, jobToken: j.msg.JobToken,
		repositories: j.msg.Repositories, once: map[string]bool{}}
	sr.maskSecretInputs()
	sr.workDir, _ = j.vars.get("System.DefaultWorkingDirectory")
	debug, _ := j.vars.get("System.Debug")
	sr.debug = strings.EqualFold(debug, "true")
	// The step's env: wins over what an earlier task set for the job.
	stepEnv := maps.Clone(j.env)
	if stepEnv == nil {
		stepEnv = map[string]string{}
	}
	maps.Copy(stepEnv, expand(s.Env))
	// In a container the agent's own environment stays out: PATH is the image's, and HOME a job
	// folder, because the agent's uid has none in the image.
	// shortcut: the uid has no passwd entry, so a tool that looks up its user name, such as ssh, fails; give the container a passwd line when teams need such tools there (TD-225)
	base := os.Environ()
	if sr.ctr, sr.ctrErr = j.container(s); sr.ctr != nil {
		base = []string{"PATH=" + sr.ctr.path, "HOME=" + j.containerHome()}
	}
	var skipped []string
	sr.env, skipped = environ(base, j.vars, stepEnv, j.paths)
	for _, n := range skipped {
		sr.warnOnce("env "+n, fmt.Sprintf("no variable was mapped to the environment variable %s: only a step's env: may set it", n))
	}
	return sr
}

// exec runs argv in dir with env until it exits, its output going to the step's log. The
// process tree is stopped when the attempt ends early.
func (s *stepRun) exec(argv []string, dir string, env []string) (procResult, error) {
	p, err := s.start(argv, dir, env, s.onLine, procOpts{})
	if err != nil {
		return procResult{}, err
	}
	return s.wait(p), nil
}

// wait waits for p, stopping its process tree when the attempt ends early (R33).
func (s *stepRun) wait(p *stepProc) procResult {
	defer context.AfterFunc(s.ctx, p.stop)()
	return p.wait()
}

// lineLimit is where an output line is cut before masking: room for a secret across the cut.
func (s *stepRun) lineLimit() int { return mask.LineMax + s.m.MaxLen() }

// onLine takes one output line: the parser and the masker, then the log, and the command's
// effect for the end of the step (R19-R23). A task.setvariable or task.setsecret line the
// splitter cut (cut) is not applied: its value would be cut too.
func (s *stepRun) onLine(line string, cut bool) {
	text, keep, c := processLogLine(line, cut, s.m, s.debug)
	s.mu.Lock()
	defer s.mu.Unlock()
	if keep {
		s.j.rep.line(s.step.Seq, text)
	}
	if cut && (c.Name == "task.setvariable" || c.Name == "task.setsecret") {
		s.fx.issues = append(s.fx.issues, protocol.Issue{Type: protocol.IssueError,
			Message: fmt.Sprintf("the logging command %s was longer than %d KiB and was not applied", c.Name, mask.LineMax>>10)})
		return
	}
	if c.Name == "task.restart" && !c.Format {
		s.restartLocked(c)
		return
	}
	switch c.Kind {
	case logCmdUnsupported:
		s.warnOnceLocked("unsupported "+c.Name, fmt.Sprintf("the logging command %s is not supported yet, so it was ignored", c.Name))
	case logCmdMalformed:
		s.warnOnceLocked("malformed", "a logging command could not be read and stays in the log as text: "+c.Reason)
	case logCmdOK:
		switch c.Name {
		case "task.setvariable":
			s.fx.vars = append(s.fx.vars, setVar{name: c.Variable, value: c.Message, secret: c.IsSecret,
				output: c.IsOutput, readOnly: c.IsReadOnly})
		case "task.logissue":
			s.fx.issues = append(s.fx.issues, protocol.Issue{Type: c.Issue.Type, Code: c.Issue.Code,
				Message: c.Issue.Message, SourcePath: c.Issue.SourcePath, LineNumber: c.Issue.LineNumber})
		case "task.complete":
			s.fx.result = c.Result
		case "task.prependpath":
			s.fx.paths = append(s.fx.paths, strings.TrimSpace(c.Message))
		}
	}
}

// restartLocked records a task.restart for after the job, or fails the step when the line is
// malformed or the agent cannot restart its machine; a bad restart never passes as a warning.
// Only a plugin task may restart: a script or a tool may print text it did not write, such as a
// file from a pull request, and that text must not restart the machine.
func (s *stepRun) restartLocked(c logCmd) {
	err := errNoRestart
	switch {
	case !s.isPlugin():
		err = errors.New("only a plugin task step can restart the machine, such as LinuxReboot or WinReboot; a script step cannot")
	case c.Kind == logCmdMalformed:
		err = errors.New(c.Reason)
	case s.ctr != nil:
		err = errors.New("a step that runs in a container cannot restart the machine")
	case s.j.cfg.CanRestart != nil:
		err = s.j.cfg.CanRestart()
	}
	if err != nil {
		msg := err.Error()
		if !strings.HasPrefix(msg, "task.restart") {
			msg = "task.restart: " + msg
		}
		s.fx.issues = append(s.fx.issues, protocol.Issue{Type: protocol.IssueError, Message: msg})
		s.fx.failed = true
		return
	}
	msg := s.m.Mask(strings.TrimSpace(c.Message))
	if msg == "" {
		msg = restartMessage
	}
	s.fx.restart = &Restart{Delay: time.Duration(c.Delay) * time.Second, PostDelay: time.Duration(c.PostDelay) * time.Second, Message: msg}
	s.j.rep.line(s.step.Seq, s.m.MaskLine(fmt.Sprintf("The agent restarts the machine %d s after this job ends, then waits %d s before it takes a job", c.Delay, c.PostDelay), false))
}

// log writes a line of the agent's own to the step's log, masked and not parsed.
func (s *stepRun) log(text string) { s.logLine(text, false) }

// logLine is log for a process's output line; cut says the line splitter cut it.
func (s *stepRun) logLine(text string, cut bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.j.rep.line(s.step.Seq, s.m.MaskLine(text, cut))
}

func (s *stepRun) addIssue(is protocol.Issue) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.issues = append(s.issues, is)
}

func (s *stepRun) warn(msg string) {
	s.addIssue(protocol.Issue{Type: protocol.IssueWarning, Message: msg})
}

func (s *stepRun) warnLocked(msg string) {
	s.issues = append(s.issues, protocol.Issue{Type: protocol.IssueWarning, Message: msg})
}

func (s *stepRun) warnOnce(key, msg string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.warnOnceLocked(key, msg)
}

// warnOnceLocked adds msg once per step and key.
func (s *stepRun) warnOnceLocked(key, msg string) {
	if !s.once[key] {
		s.once[key] = true
		s.warnLocked(msg)
	}
}

// setVariable sets a non-secret variable for later steps, as task.setvariable would, without
// the read-only rules.
func (s *stepRun) setVariable(name, value string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.fx.vars = append(s.fx.vars, setVar{name: name, value: value, internal: true})
}

// prependPath puts dir in front of PATH for later steps, as task.prependpath would.
func (s *stepRun) prependPath(dir string) {
	s.mu.Lock()
	s.fx.paths = append(s.fx.paths, dir)
	s.mu.Unlock()
	s.log("Prepended " + dir + " to PATH")
}

// setJobEnv sets an environment variable for the later steps of the job. Unlike a variable, its
// name keeps its letter case, which tools that read it on Linux need, and a secret value reaches
// the environment; the caller masks it.
func (s *stepRun) setJobEnv(name, value string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.fx.env == nil {
		s.fx.env = map[string]string{}
	}
	s.fx.env[name] = value
}

// setOutput sets the output variable name of the step, as task.setvariable with isOutput
// would; a step without a name has no outputs, so it sets nothing.
func (s *stepRun) setOutput(name, value string) {
	if s.step.Name == "" {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.fx.vars = append(s.fx.vars, setVar{name: name, value: value, output: true, internal: true})
}
