// SPDX-License-Identifier: Apache-2.0

//go:build !windows

package executor

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/batikair/pipelines/internal/protocol"
)

// named sets the display name of a step built by taskStep, which fixes it to the task name.
func named(s map[string]any, name string) map[string]any {
	s["displayName"] = name
	return s
}

func TestStepFrame(t *testing.T) {
	f := &fakeReports{}
	script := "echo $(pw)\n"
	for i := range 24 {
		script += fmt.Sprintf("echo line%d\n", i)
	}
	script += "exit 3\n"
	runJob(t, f, stdMessage(1, named(taskStep("CommandLine", map[string]string{"script": script}), "Deploy")))
	log := f.stepLines(t, 1)
	if log[0] != "##[section]Starting: Deploy" || log[1] != "Task: CommandLine@1.0.0" || log[2] != "##[command]echo ***" ||
		log[2+maxScriptLines-1] != "##[command]echo line18" || log[2+maxScriptLines] != "##[command]... and 6 more lines" {
		t.Fatalf("start of the step log: %q", log[:4+maxScriptLines])
	}
	tail := log[len(log)-4:]
	if tail[0] != "##[section]Finishing: Deploy" || tail[1] != "Result: Failed" || tail[2] != "Exit code: 3" ||
		!strings.HasPrefix(tail[3], "Duration: ") {
		t.Fatalf("end of the step log: %q", tail)
	}
	if text := strings.Join(log, "\n"); strings.Contains(text, "hunter2") {
		t.Fatal("the script text leaks the secret")
	}
	if len(log) > 60 {
		t.Fatalf("%d baseline lines", len(log))
	}
}

// TestScriptDeclaringASecretIsNotEchoed: a script may hold the value of a task.setsecret that the
// masker learns only when it runs, so neither the log nor the record's inputs show such a script.
func TestScriptDeclaringASecretIsNotEchoed(t *testing.T) {
	f := &fakeReports{}
	script := "echo before\nsleep 0.3\necho \"##ci[task.setsecret]zz-literal-secret\"\necho after"
	runJob(t, f, stdMessage(1, named(taskStep("CommandLine", map[string]string{"script": script, "other": "keep"}), "Run")))
	log := f.stepLines(t, 1)
	if text := strings.Join(log, "\n"); strings.Contains(text, "zz-literal-secret") || !slices.Contains(log, "##[command]"+hiddenScript) ||
		slices.Contains(log, "##[command]echo before") {
		t.Fatalf("log %q", log)
	}
	seen := false
	for _, r := range f.history {
		for k, v := range r.Inputs {
			if strings.Contains(v, "zz-literal-secret") {
				t.Fatalf("record %d input %s shows the secret: %q", r.Seq, k, v)
			}
		}
		seen = seen || r.Inputs["script"] == hiddenScript
	}
	if !seen {
		t.Fatal("no running record with the script input")
	}
}

// TestDeployJobLog runs a Deploy-like job and prints its log: Validate, Download artifacts, a script
// with a group and a secret, and the two standard steps.
func TestDeployJobLog(t *testing.T) {
	f := newArtifactReports(t)
	f.published("drop", tarGz(t, file("app/site.txt", "site"), file("app/web.config", "<x/>")))
	msg := stdMessage(1,
		named(taskStep("CommandLine", map[string]string{"script": "test \"$(Color)\" = blue\necho parameters ok"}), "Validate Parameters"),
		downloadStep(map[string]string{"artifactName": "drop"}, "displayName", "Download artifacts"),
		named(taskStep("CommandLine", map[string]string{"script": "echo \"##[group]Copy files\"\necho copying to staging\necho \"##[endgroup]\"\necho \"key=$(pw)\""}), "Deploy"))
	msg["job"].(map[string]any)["displayName"] = "Deploy to staging"
	msg["variables"].(map[string]string)["Environment"] = "staging"
	req := runWithConfig(t, Config{Client: f, Work: t.TempDir(), Secret: "agent-secret", Capabilities: 14, Agent: map[string]string{
		"Agent.Name": "build-agent-1", "Agent.Id": "4", "Agent.Version": "1.5.0", "Agent.OS": "Linux", "Agent.OSArchitecture": "X64",
		"Agent.MachineName": "build-01"}}, msg)
	if req.Result != protocol.Succeeded {
		t.Fatalf("job %s: %v", req.Result, issueTexts(req.Issues))
	}
	var sample []string
	for seq, kind := range []string{protocol.KindInit, protocol.KindTask, protocol.KindTask, protocol.KindTask, protocol.KindFinalize} {
		if r := f.record(seq); r.Kind != kind || r.Status != protocol.StepCompleted {
			t.Errorf("record %d: %+v, want kind %s", seq, r, kind)
		}
		sample = append(sample, fmt.Sprintf("--- %d %s", seq, f.record(seq).Name))
		sample = append(sample, f.stepLines(t, seq)...)
	}
	deploy := f.stepLines(t, 3)
	if !slices.Contains(deploy, "##[group]Copy files") || !slices.Contains(deploy, "##[endgroup]") || !slices.Contains(deploy, "key=***") ||
		!slices.Contains(deploy, "##[command]echo \"##[group]Copy files\"") {
		t.Errorf("Deploy log %q", deploy)
	}
	if text := strings.Join(sample, "\n"); strings.Contains(text, "hunter2") {
		t.Fatal("the secret is in the log")
	} else {
		t.Log("\n" + text)
	}
}
