// SPDX-License-Identifier: Apache-2.0

package demoseed

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/batikair/pipelines/internal/pipeline/plan"
	"github.com/batikair/pipelines/internal/protocol"
	"github.com/batikair/pipelines/internal/server/store"
)

// The step records and log lines of a demo dispatch have the shapes the agent writes (design 7.2):
// Initialize job with two groups, a section per step, command lines, statistics as `Label: value`,
// and Finalize job. One log is 600 lines for the scroll test and a failing step has an error line
// after a group of 40 lines.
//
// shortcut: the lines are written as the agent's helpers would write them but by hand, so they can
// drift from the agent's real output when stdlog.go changes; the seed test checks the structure
// (records, kinds, groups) only, regenerate by running seed-demo against a new database (TD-136).

// scrollLines is the length of the one long step log; failureLines the lines of the group before an error.
const (
	scrollLines  = 600
	failureLines = 40
)

var secretName = regexp.MustCompile(`(?i)token|secret|password|passwd|key`)

// agentInfo is the agent row a job preparation group prints.
type agentInfo struct {
	id                            int64
	name, hostname, os, arch, ver string
	caps                          []string
}

// jobCtx is everything the log of one dispatch needs.
type jobCtx struct {
	run     store.Run
	pj      *plan.Job
	steps   []*plan.Step
	agent   agentInfo
	pool    string
	outcome string // ok, fail, cancel or run
	start   time.Time
	dur     time.Duration
	attempt int
	scroll  bool  // this dispatch carries the 600-line step
	source  int64 // the run whose artifacts "Download artifacts" fetches
}

// stepOut is one step's record with its log lines.
type stepOut struct {
	rec   protocol.TimelineRecord
	lines []protocol.LogLine
}

// artifactFacts are the figures of an artifact, the same in the row the publishing step makes and
// in the statistics of the steps that download it.
type artifactFacts struct {
	sha          string
	files        int
	size, packed int64
}

func factsOf(run int64, name string, attempt int) artifactFacts {
	sum := sha256.Sum256([]byte(fmt.Sprint("demo artifact ", run, name, attempt)))
	n := int64(sum[0]) + int64(sum[1])<<8
	return artifactFacts{sha: hex.EncodeToString(sum[:]), files: 8 + int(sum[2]%24), size: 900<<10 + n*40, packed: 300<<10 + n*13}
}

func fmtDur(d time.Duration) string {
	switch {
	case d < time.Second:
		return fmt.Sprintf("%dms", d.Milliseconds())
	case d < time.Minute:
		return fmt.Sprintf("%ds", int(d.Seconds()))
	}
	return fmt.Sprintf("%dm %ds", int(d.Minutes()), int(d.Seconds())%60)
}

func weight(name string) int64 {
	switch {
	case strings.HasPrefix(name, "Deploy"):
		return 40
	case strings.HasPrefix(name, "Validate"):
		return 1
	case strings.HasPrefix(name, "Compute"):
		return 2
	case strings.HasPrefix(name, "Checkout"):
		return 8
	case strings.HasPrefix(name, "Download"):
		return 4
	case strings.HasPrefix(name, "Upload"):
		return 6
	}
	return 12
}

// spread stamps texts evenly over [a, b].
func spread(texts []string, a, b time.Time) []protocol.LogLine {
	out := make([]protocol.LogLine, len(texts))
	for i, t := range texts {
		out[i] = protocol.LogLine{TS: a.Add(b.Sub(a) * time.Duration(i) / time.Duration(max(len(texts), 1))), Text: t}
	}
	return out
}

// inputsOf are the resolved inputs the agent reports for a task step: the plan inputs and the step
// environment as env.NAME, with a secret-named value as ***.
func inputsOf(s *plan.Step) map[string]string {
	if s.Kind != plan.StepTask {
		return nil
	}
	in := map[string]string{}
	for k, v := range s.Inputs {
		in[k] = mask(k, v)
	}
	for k, v := range s.Env {
		in["env."+k] = mask(k, v)
	}
	return in
}

func mask(name, v string) string {
	if secretName.MatchString(name) {
		return "***"
	}
	return v
}

func (c *jobCtx) kindOf(s *plan.Step) string {
	if s.Kind == plan.StepCheckout {
		return protocol.KindCheckout
	}
	return protocol.KindTask
}

// build returns the records and lines of the job: seq 0, the steps, and the finalize record when
// the job ended.
func (c *jobCtx) build() []stepOut {
	n := len(c.steps)
	weights := make([]int64, n)
	var total int64
	for i, s := range c.steps {
		weights[i] = weight(s.DisplayName)
		total += weights[i]
	}
	begin, finish := c.start.Add(3*time.Second), c.start.Add(c.dur-time.Second)
	span := finish.Sub(begin)

	initAt := c.start.Add(2 * time.Second)
	initEnd := initAt.Add(900 * time.Millisecond)
	out := []stepOut{{rec: protocol.TimelineRecord{Seq: 0, Name: "Initialize job", Kind: protocol.KindInit, Status: protocol.StepCompleted,
		Result: protocol.Succeeded, StartedAt: &initAt, FinishedAt: &initEnd}, lines: spread(c.initLines(), initAt, initEnd)}}

	at, nerr := begin, 0
	for i, s := range c.steps {
		d := span * time.Duration(weights[i]) / time.Duration(total)
		a, b := at, at.Add(d)
		at = b
		last := i == n-1
		result, running := protocol.Succeeded, false
		switch {
		case last && c.outcome == "fail":
			result, nerr = protocol.Failed, 1
		case last && c.outcome == "cancel":
			result = protocol.Canceled
		case last && c.outcome == "run":
			running = true
		}
		rec := protocol.TimelineRecord{Seq: i + 1, Name: s.DisplayName, Kind: c.kindOf(s), Inputs: inputsOf(s), Status: protocol.StepCompleted,
			Result: result, StartedAt: &a, FinishedAt: &b}
		if running {
			rec.Status, rec.Result, rec.FinishedAt = protocol.StepRunning, "", nil
		}
		if result == protocol.Failed {
			rec.Issues = []protocol.Issue{{Type: protocol.IssueError, Message: failureMessage}}
		}
		texts := c.stepLines(i+1, s, result, running, d)
		end := b
		if running {
			end = a.Add(d / 3)
		}
		out = append(out, stepOut{rec: rec, lines: spread(texts, a, end)})
	}
	if c.outcome == "run" {
		return out
	}
	result := protocol.Succeeded
	switch c.outcome {
	case "fail":
		result = protocol.Failed
	case "cancel":
		result = protocol.Canceled
	}
	fa, fb := finish, finish.Add(12*time.Millisecond)
	fin := []string{
		"Temp folder emptied: " + c.workFolder() + "/_temp",
		"Output variables set: 0",
		fmt.Sprintf("Issues: %d errors, 0 warnings", nerr),
		"Result: " + result,
		"Duration: " + fmtDur(fb.Sub(fa)),
	}
	return append(out, stepOut{rec: protocol.TimelineRecord{Seq: n + 1, Name: "Finalize job", Kind: protocol.KindFinalize, Status: protocol.StepCompleted,
		Result: result, StartedAt: &fa, FinishedAt: &fb}, lines: spread(fin, fa, fb)})
}

func (c *jobCtx) workFolder() string { return "/agent/_work" }

func (c *jobCtx) initLines() []string {
	var secrets []string
	for _, s := range c.steps {
		for k := range s.Env {
			if secretName.MatchString(k) && !slices.Contains(secrets, k) {
				secrets = append(secrets, k)
			}
		}
	}
	slices.Sort(secrets)
	strategy := "none"
	if c.pj.Deployment != nil {
		strategy = c.pj.Deployment.Strategy
	}
	l := []string{
		"##[group]Job preparation",
		"Agent: " + c.agent.name,
		fmt.Sprintf("Agent ID: %d", c.agent.id),
		"Agent version: " + c.agent.ver,
		"Operating system: " + c.agent.os + " " + c.agent.arch,
		"Host name: " + c.agent.hostname,
		"Work folder: " + c.workFolder(),
		fmt.Sprintf("Workspace folders created: %s/%d/s, %s/%d/a", c.workFolder(), c.run.ID, c.workFolder(), c.run.ID),
		"Pool: " + c.pool,
		"Job: " + c.pj.Name,
		"Strategy: " + strategy,
		"Job timeout: 60 minutes",
		"Cancel timeout: 5 minutes",
		fmt.Sprintf("Capabilities: %d (%s)", len(c.agent.caps), strings.Join(c.agent.caps, ", ")),
		"Demands matched: Agent.OS",
		"##[endgroup]",
		"##[group]Job preparation parameters",
		"Variables:",
		"  Build.BuildNumber: " + c.run.BuildNumber,
		"  Build.SourceBranch: " + c.run.SourceBranch,
		"  Build.SourceVersion: " + c.run.SourceSHA,
		fmt.Sprintf("  Build.RunAttempt: %d", c.attempt),
		"  System.JobName: " + c.pj.Name,
	}
	for _, k := range secrets {
		l = append(l, "  "+k+": ***")
	}
	l = append(l, "Repositories:", "  self: "+c.run.Pipeline+" "+c.run.SourceSHA[:12]+" "+c.run.SourceBranch, "Steps:")
	for i, s := range c.steps {
		l = append(l, fmt.Sprintf("  %d %s %s condition: %s", i+1, c.kindOf(s), s.DisplayName, s.Condition))
	}
	return append(l, "##[endgroup]")
}

// stepLines is the log of step seq: its section, task line, commands, output and, for a step that
// ended, the closing section with result, exit code and duration.
func (c *jobCtx) stepLines(seq int, s *plan.Step, result string, running bool, d time.Duration) []string {
	head := []string{"##[section]Starting: " + s.DisplayName}
	if s.Kind == plan.StepTask {
		head = append(head, fmt.Sprintf("Task: %s@%s", s.Task, s.Version))
	}
	var body []string
	switch {
	case s.Kind == plan.StepCheckout:
		sha := c.run.SourceSHA
		body = []string{"Repository: " + s.Repository + " (" + c.run.Pipeline + ")", "Ref: " + c.run.SourceBranch, "Commit: " + sha, "Fetch depth: 1",
			"##[command]git init " + c.workFolder() + fmt.Sprintf("/%d/s", c.run.ID),
			"##[command]git fetch --depth=1 origin +" + sha + ":refs/remotes/origin/work",
			"##[command]git checkout --force " + sha,
			"HEAD is now at " + sha[:7] + " " + c.run.Name}
	case s.Task == "ArtifactPublish":
		f := factsOf(c.run.ID, s.Inputs["artifact"], c.attempt)
		body = []string{"Artifact: " + s.Inputs["artifact"], "Path: " + s.Inputs["targetPath"], fmt.Sprintf("Files processed: %d", f.files),
			fmt.Sprintf("Bytes before packing: %d", f.size), fmt.Sprintf("Bytes after packing: %d", f.packed),
			fmt.Sprintf("Compression saved: %d%%", 100-f.packed*100/f.size), "SHA-256: " + f.sha, "Upload attempts: 1",
			"Average rate: " + fmt.Sprintf("%d KiB/s", f.packed>>10*1000/max(d.Milliseconds(), 1))}
	case s.Task == "ArtifactDownload":
		f := factsOf(c.source, "drop", 1)
		body = []string{"Source run: " + c.run.Pipeline + " #" + c.run.BuildNumber, "Artifact: drop", fmt.Sprintf("Files extracted: %d", f.files),
			fmt.Sprintf("Bytes: %d", f.size), "SHA-256 verified: " + f.sha}
	default:
		for i, line := range strings.Split(s.Inputs["script"], "\n") {
			if i == 20 {
				break
			}
			body = append(body, "##[command]"+line)
		}
		body = append(body, c.output(s, result)...)
	}
	if c.scroll && seq == 2 {
		// The scroll test: this step's whole log is scrollLines lines, however long the head and the tail are.
		tail := 4
		if running {
			tail = 0
		}
		for i := 0; len(head)+len(body)+tail < scrollLines; i++ {
			body = append(body, fmt.Sprintf("[%3d/%d] compiling unit %04d", i%97+1, 97, i))
		}
	}
	if running {
		return append(head, body...)
	}
	tail := []string{"##[section]Finishing: " + s.DisplayName, "Result: " + result}
	if s.Task == "BashScript" {
		code := map[string]string{protocol.Succeeded: "0", protocol.Failed: "1", protocol.Canceled: "143"}[result]
		tail = append(tail, "Exit code: "+code)
	}
	return append(append(append(head, body...), tail...), "Duration: "+fmtDur(d))
}

// output is what the script of step s prints, by its name.
func (c *jobCtx) output(s *plan.Step, result string) []string {
	var out []string
	switch {
	case strings.HasPrefix(s.DisplayName, "Run unit tests"):
		out = []string{"##[group]Unit test output"}
		for i := 1; i <= failureLines; i++ {
			switch {
			case result == protocol.Failed && i%13 == 0:
				out = append(out, fmt.Sprintf("--- FAIL: TestCoupon%d (0.01s)", i))
			default:
				out = append(out, fmt.Sprintf("--- PASS: TestCart%d (0.00s)", i))
			}
		}
		out = append(out, "##[endgroup]")
		if result == protocol.Failed {
			out = append(out, "##[error]"+failureMessage)
		}
	case strings.HasPrefix(s.DisplayName, "Deploy"):
		out = []string{"##[group]Copy files", "Copying dist/app to /srv/shop/releases/" + c.run.BuildNumber, "dist/app", "dist/static/app.css",
			"dist/static/app.js", "3 files copied", "##[endgroup]",
			"##[group]Switch release", "Linking /srv/shop/current to releases/" + c.run.BuildNumber, "Reloading the service", "##[endgroup]",
			"##[group]Health check", "GET /healthz: 200", "GET /healthz: 200", "GET /healthz: 200", "Healthy after 3 checks", "##[endgroup]"}
	case strings.HasPrefix(s.DisplayName, "Compute"):
		out = []string{"release " + c.run.BuildNumber}
	case strings.HasPrefix(s.DisplayName, "Validate"):
	case strings.HasPrefix(s.DisplayName, "Compile") || strings.HasPrefix(s.DisplayName, "Package"):
		out = []string{"[1/3] compiling cart", "[2/3] compiling payment", "[3/3] linking app", "built dist/app"}
	default:
		out = []string{"ok: " + s.DisplayName}
	}
	if result == protocol.Canceled {
		out = append(out, "##[warning]the run was canceled")
	}
	return out
}
