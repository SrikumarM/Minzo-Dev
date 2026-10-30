// SPDX-License-Identifier: Apache-2.0

package executor

import (
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/batikair/pipelines/internal/mask"
	"github.com/batikair/pipelines/internal/protocol"
)

// The standard records and lines of the detailed job log (ADR 0026): seq 0 Initialize job, a
// Starting and a Finishing block around every step, and seq steps+1 Finalize job.

// maxPreparedEntries is how many entries the "Job preparation parameters" group lists; the rest
// is "and N more".
const (
	maxPreparedEntries = 500
	maxScriptLines     = 20
	maxListedValue     = 1 << 10
)

// stepKind is the kind of the record of step s.
func stepKind(s *messageStep) string {
	switch {
	case s.InitContainers:
		return protocol.KindInit
	case s.PostCache > 0 || strings.HasPrefix(s.DisplayName, "Post-job: "):
		return protocol.KindPost
	case s.Kind == stepCheckout:
		return protocol.KindCheckout
	}
	return protocol.KindTask
}

// auxStep is the stepRun of a standard record, whose lines go to seq.
func (j *job) auxStep(seq int) *stepRun {
	return &stepRun{j: j, step: &messageStep{Seq: seq}, m: j.m, once: map[string]bool{}}
}

// checkoutOptions are the checkout options the record's inputs show.
var checkoutOptions = []string{"path", "clean", "fetchDepth", "submodules", "persistCredentials",
	"sparseCheckoutDirectories", "sparseCheckoutPatterns", "workspaceRepo"}

// secretInputs names, per task, the inputs that hold a password typed in as plain text. Their
// values join the masker when the step starts, before its record shows its inputs.
var secretInputs = map[string][]string{
	"ApkSign":                   {"apksignerKeystorePassword", "apksignerKeyPassword"},
	"CurlUpload":                {"password"},
	"FileDecrypt":               {"passphrase"},
	"FtpTransfer":               {"password"},
	"IISRemoteDeploy":           {"AdminPassword", "WebSiteAuthUserPassword", "AppPoolPassword"},
	"IISSiteManage":             {"WebsiteAuthUserPassword", "AppPoolPasswordForWebsite", "VDAuthUserPassword", "ApplicationAuthUserPassword", "AppPoolPasswordForApplication", "AppPoolPassword"},
	"InstallSigningCertificate": {"certPwd", "keychainPassword"},
	"InstallTestPlatform":       {"password"},
	"MySqlScriptRun":            {"SqlPassword"},
	"RemotePowerShell":          {"UserPassword"},
	"RemoteWindowsFileCopy":     {"AdminPassword"},
	"SqlDacpacDeploy":           {"SqlPassword", "ConnectionString"},
	"SqlRemoteDacpacDeploy":     {"AdminPassword", "SqlPassword", "ConnectionString"},
	"SshKeySetup":               {"sshPassphrase"},
}

// maskSecretInputs adds the values of the step's secretInputs to the masker.
func (s *stepRun) maskSecretInputs() {
	if s.step.Kind != stepCheckout {
		for _, n := range secretInputs[s.step.Task.Name] {
			s.m.Add(s.inputs[n])
		}
	}
}

// recordInputs are the resolved inputs the running record of the step shows; the reporter masks
// and cuts them.
func (s *stepRun) recordInputs() map[string]string {
	if s.step.Kind != stepCheckout {
		in := make(map[string]string, len(s.inputs))
		for k, v := range s.inputs {
			in[k] = hideSecretScript(v)
		}
		return in
	}
	in := map[string]string{"repository": s.step.Alias}
	for _, n := range checkoutOptions {
		if v := option(s.step, n); v != "" {
			in[n] = v
		}
	}
	return in
}

// hiddenScript replaces a script that declares a secret.
const hiddenScript = "(the script declares a secret, so it is not shown)"

// hideSecretScript returns text, or hiddenScript when text holds a logging command that declares a
// secret (task.setsecret, or issecret=true on task.setvariable): the script may spell out the value,
// which the masker learns only when the script runs.
func hideSecretScript(text string) string {
	l := strings.ToLower(text)
	if strings.Contains(l, "##ci[") && (strings.Contains(l, "setsecret") || strings.Contains(l, "issecret")) {
		return hiddenScript
	}
	return text
}

// scriptText is the script a script task runs inline, if the step is one.
func (s *stepRun) scriptText() string {
	in := s.inputs
	switch s.step.Task.Name {
	case "CommandLine":
	case "BashScript", "PowerShellScript":
		if !strings.EqualFold(in["targetType"], "inline") {
			return ""
		}
	case "PythonRun":
		if !strings.EqualFold(in["scriptSource"], "inline") {
			return ""
		}
	default:
		return ""
	}
	return in["script"]
}

// logStart writes the Starting block of the step.
func (s *stepRun) logStart() {
	s.section("Starting: " + stepName(s.step))
	if s.step.Kind == stepTask {
		s.stat("Task", s.step.Task.Name+"@"+s.step.Task.Version)
	}
	if text := s.scriptText(); text != "" {
		ls := strings.Split(hideSecretScript(strings.ReplaceAll(strings.TrimRight(text, "\r\n"), "\r\n", "\n")), "\n")
		for _, l := range ls[:min(len(ls), maxScriptLines)] {
			s.log("##[command]" + oneLine(l))
		}
		if len(ls) > maxScriptLines {
			s.log(fmt.Sprintf("##[command]... and %d more lines", len(ls)-maxScriptLines))
		}
	}
}

// logFinish writes the Finishing block of the step: its result, the exit code of its script
// process when one ran, and the time it took.
func (s *stepRun) logFinish(result string, start time.Time) {
	s.section("Finishing: " + stepName(s.step))
	s.stat("Result", result)
	s.mu.Lock()
	code, ran := s.exitCode, s.hasExit
	s.mu.Unlock()
	if ran {
		s.stat("Exit code", strconv.Itoa(code))
	}
	s.stat("Duration", durationText(time.Since(start)))
}

// beginInit queues the running record of Initialize job and returns its step.
func (j *job) beginInit() (*stepRun, time.Time) {
	start := time.Now().UTC()
	j.rep.stepRecord(protocol.TimelineRecord{Seq: 0, Name: "Initialize job", Kind: protocol.KindInit,
		Status: protocol.StepRunning, StartedAt: &start})
	return j.auxStep(0), start
}

// endInit logs the preparation and completes the Initialize job record; err is why the job could
// not be prepared, if it could not.
func (j *job) endInit(s *stepRun, start time.Time, err error) {
	j.logInit(s)
	rec := protocol.TimelineRecord{Seq: 0, Name: "Initialize job", Kind: protocol.KindInit, Status: protocol.StepCompleted,
		Result: protocol.Succeeded, StartedAt: &start}
	if err != nil {
		msg := "the workspace could not be prepared: " + err.Error()
		s.log("##[error]" + oneLine(msg))
		rec.Result = protocol.Failed
		rec.Issues = []protocol.Issue{{Type: protocol.IssueError, Message: msg}}
	}
	end := time.Now().UTC()
	rec.FinishedAt = &end
	j.rep.endStep(0)
	j.rep.stepRecord(rec)
}

// logInit writes the two groups of the Initialize job step.
func (j *job) logInit(s *stepRun) {
	a, msg := j.cfg.Agent, j.msg
	opt := func(label, value string) {
		if value != "" {
			s.stat(label, value)
		}
	}
	s.group("Job preparation")
	agentName := a["Agent.Name"]
	if id := a["Agent.Id"]; id != "" {
		agentName += " (id " + id + ")"
	}
	opt("Agent", agentName)
	opt("Agent version", a["Agent.Version"])
	opt("Operating system", strings.TrimSpace(a["Agent.OS"]+" "+a["Agent.OSArchitecture"]))
	opt("Host name", a["Agent.MachineName"])
	opt("Work folder", j.cfg.Work)
	if len(j.created) > 0 {
		s.stat("Workspace folders created", strings.Join(j.created, ", "))
	}
	opt("Pool", msg.Job.Pool)
	name := msg.Job.Name
	if d := msg.Job.DisplayName; d != "" && d != name {
		name += " (" + d + ")"
	}
	opt("Job", name)
	opt("Job kind", msg.Job.Kind)
	if pos, ok := j.vars.get("System.JobPositionInPhase"); ok {
		total, _ := j.vars.get("System.TotalJobsInPhase")
		s.stat("Job instance", pos+" of "+total)
	}
	opt("Strategy", msg.Job.Strategy)
	if e := msg.Job.Environment; e != nil {
		opt("Environment", e.Name)
	}
	s.stat("Job timeout", fmt.Sprintf("%d minutes", msg.TimeoutInMinutes))
	s.stat("Cancel timeout", fmt.Sprintf("%d minutes", msg.CancelTimeoutInMinutes))
	if j.cfg.Capabilities > 0 {
		s.stat("Agent capabilities", strconv.Itoa(j.cfg.Capabilities))
	}
	if len(msg.Job.Demands) > 0 {
		s.stat("Demands matched", strings.Join(msg.Job.Demands, ", "))
	}
	if n := msg.Run.Attempt; n > 1 {
		s.stat("Run attempt", strconv.Itoa(n))
	}
	s.endgroup()

	s.group("Job preparation parameters")
	budget := maxPreparedEntries
	list := func(title string, items []string) {
		if len(items) == 0 {
			return
		}
		s.log(title + ":")
		n := min(len(items), budget)
		for _, it := range items[:n] {
			s.log("  " + oneLine(it))
		}
		budget -= n
		if len(items) > n {
			s.log(fmt.Sprintf("  and %d more", len(items)-n))
		}
	}
	var vars []string
	for _, k := range slices.Sorted(maps.Keys(msg.Variables)) {
		vars = append(vars, k+": "+mask.Cut(msg.Variables[k], maxListedValue))
	}
	for _, k := range slices.Sorted(maps.Keys(msg.Secrets)) {
		vars = append(vars, k+": ***")
	}
	list("Variables", vars)
	if len(msg.ReadOnly) > 0 {
		s.stat("Read-only variables", strings.Join(slices.Sorted(slices.Values(msg.ReadOnly)), ", "))
	}
	var repos []string
	for _, r := range msg.Repositories {
		repos = append(repos, fmt.Sprintf("%s: %s sha %s ref %s", r.Alias, r.URL, r.SHA, r.Ref))
	}
	list("Repositories", repos)
	var conns []string
	for _, k := range slices.Sorted(maps.Keys(msg.Connections)) {
		conns = append(conns, k+" ("+msg.Connections[k].Kind+")")
	}
	list("Connections", conns)
	var steps []string
	tasks := map[string]bool{}
	for _, st := range msg.Steps {
		cond := st.Condition
		if strings.TrimSpace(cond) == "" {
			cond = "succeeded()"
		}
		steps = append(steps, fmt.Sprintf("%d %s %s: %s", st.Seq, stepKind(st), stepName(st), cond))
		if st.Kind == stepTask {
			tasks[st.Task.Name+"@"+st.Task.Version] = true
		}
	}
	list("Steps", steps)
	list("Tasks", slices.Sorted(maps.Keys(tasks)))
	s.endgroup()
}

// beginFinalize queues the running record of Finalize job and returns its step.
func (j *job) beginFinalize() (*stepRun, time.Time) {
	start := time.Now().UTC()
	j.rep.stepRecord(protocol.TimelineRecord{Seq: j.finalSeq(), Name: "Finalize job", Kind: protocol.KindFinalize,
		Status: protocol.StepRunning, StartedAt: &start})
	return j.auxStep(j.finalSeq()), start
}

func (j *job) finalSeq() int { return len(j.msg.Steps) + 1 }

// endFinalize logs the end of the job and completes the Finalize job record. tempErr is why the
// temp folder was not emptied, if it was not.
func (j *job) endFinalize(s *stepRun, start time.Time, canceled bool, tempErr error) {
	if tempErr != nil {
		s.stat("Temp folder", "could not be emptied: "+tempErr.Error())
	} else if j.temp != "" {
		s.stat("Temp folder emptied", j.temp)
	}
	var outs []string
	for _, k := range slices.Sorted(maps.Keys(j.outputs)) {
		outs = append(outs, j.outputs[k].key+": "+mask.Cut(j.outputs[k].value, maxListedValue))
	}
	for _, k := range j.secretOut {
		outs = append(outs, k+": ***")
	}
	errs, warns := j.errCount, j.warnCount
	for _, is := range j.issues {
		if is.Type == protocol.IssueError {
			errs++
		} else {
			warns++
		}
	}
	if len(outs) > 0 {
		s.stat("Output variables set", strconv.Itoa(len(outs)))
		for _, o := range outs[:min(len(outs), maxPreparedEntries)] {
			s.log("  " + oneLine(o))
		}
		if len(outs) > maxPreparedEntries {
			s.log(fmt.Sprintf("  and %d more", len(outs)-maxPreparedEntries))
		}
	}
	s.stat("Issues", fmt.Sprintf("%d errors, %d warnings", errs, warns))
	s.stat("Result", j.result(canceled))
	s.stat("Duration", durationText(time.Since(j.started)))
	end := time.Now().UTC()
	j.rep.endStep(j.finalSeq())
	j.rep.stepRecord(protocol.TimelineRecord{Seq: j.finalSeq(), Name: "Finalize job", Kind: protocol.KindFinalize,
		Status: protocol.StepCompleted, Result: protocol.Succeeded, StartedAt: &start, FinishedAt: &end})
}

// countIssues adds the issues of a finished step to the job's counts for Finalize job.
func (j *job) countIssues(issues []protocol.Issue) {
	for _, is := range issues {
		if is.Type == protocol.IssueError {
			j.errCount++
		} else {
			j.warnCount++
		}
	}
}
