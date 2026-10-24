// SPDX-License-Identifier: Apache-2.0

//go:build !windows

package executor

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/batikair/pipelines/internal/protocol"
)

// taskStep is a step of task name@1 with inputs and the extra fields kv (name, value pairs).
func taskStep(name string, inputs map[string]string, kv ...any) map[string]any {
	s := fakeStep(inputs, kv...)
	s["task"] = map[string]string{"name": name, "version": "1.0.0"}
	s["displayName"] = name
	return s
}

func wantStep(t *testing.T, f *fakeReports, seq int, result string, lines, issues []string) {
	t.Helper()
	rec := f.record(seq)
	if got, gotIssues := f.stepOutput(t, seq), issueTexts(rec.Issues); rec.Result != result ||
		!slices.Equal(got, lines) || !slices.Equal(gotIssues, issues) {
		t.Fatalf("step %d: %s, lines %q, issues %q; want %s, %q, %q", seq, rec.Result, got, gotIssues, result, lines, issues)
	}
}

func TestCommandLineStopsAtFirstFailure(t *testing.T) {
	f := &fakeReports{}
	runJob(t, f, fakeMessage(taskStep("CommandLine", map[string]string{"script": "echo one\n(exit 3)\necho two"})))
	wantStep(t, f, 1, protocol.Failed, []string{"one"}, []string{"error: the process exited with code 3"})
}

func TestBashScriptInline(t *testing.T) {
	f := &fakeReports{}
	runJob(t, f, fakeMessage(
		taskStep("BashScript", map[string]string{"targetType": "inline", "script": "false | true\necho after"}),
		taskStep("BashScript", map[string]string{"targetType": "inline", "script": "echo \"$BASH_ENV|$-\"", "bashEnvValue": "/dev/null"},
			"condition", "always()"),
	))
	wantStep(t, f, 1, protocol.Failed, nil, []string{"error: the process exited with code 1"})
	if got := f.stepOutput(t, 2); len(got) != 1 || !strings.HasPrefix(got[0], "/dev/null|") || !strings.Contains(got[0], "e") {
		t.Fatalf("step 2 lines %q", got)
	}
}

func TestBashScriptFile(t *testing.T) {
	dir := t.TempDir()
	plain, exe := filepath.Join(dir, "plain.sh"), filepath.Join(dir, "exe.sh")
	if err := os.WriteFile(plain, []byte(`echo "$1|$2"`+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(exe, []byte("#!/bin/sh\necho \"x$1|$2\"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	f := &fakeReports{}
	runJob(t, f, fakeMessage(
		taskStep("BashScript", map[string]string{"filePath": plain, "arguments": `a "b c"`}),
		taskStep("BashScript", map[string]string{"targetType": "filePath", "filePath": exe, "arguments": "'d e' f"}),
	))
	wantStep(t, f, 1, protocol.Succeeded, []string{"a|b c"}, []string{"warning: the script " + plain + " is not executable, so it runs with bash"})
	wantStep(t, f, 2, protocol.Succeeded, []string{"xd e|f"}, nil)
}

func TestFailOnStderr(t *testing.T) {
	f := &fakeReports{}
	runJob(t, f, fakeMessage(
		taskStep("CommandLine", map[string]string{"script": "echo oops >&2", "failOnStderr": "true"}),
		taskStep("CommandLine", map[string]string{"script": "echo oops >&2"}, "condition", "always()"),
	))
	wantStep(t, f, 1, protocol.Failed, []string{"oops"}, []string{"error: the process wrote to stderr and failOnStderr is set"})
	wantStep(t, f, 2, protocol.Succeeded, []string{"oops"}, nil)
}

func TestPythonRunNoInterpreter(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	f := &fakeReports{}
	runJob(t, f, fakeMessage(
		taskStep("PythonRun", map[string]string{"scriptSource": "inline", "script": "print(1)"}),
		taskStep("PythonRun", map[string]string{"scriptSource": "inline", "script": "print(1)", "pythonInterpreter": "/no/such/python"},
			"condition", "always()"),
	))
	for seq := 1; seq <= 2; seq++ {
		if is := issueTexts(f.record(seq).Issues); f.record(seq).Result != protocol.Failed || len(is) != 1 || !strings.HasPrefix(is[0], "error: No interpreter found: ") {
			t.Fatalf("step %d: %s %q", seq, f.record(seq).Result, is)
		}
	}
}

func TestPythonRun(t *testing.T) {
	if _, err := exec.LookPath("python"); err != nil {
		t.Skip("no python on PATH")
	}
	f := &fakeReports{}
	run := startJob(t, f, NewControl(time.Hour, 5*time.Minute), fakeMessage(taskStep("PythonRun", map[string]string{
		"scriptSource": "inline", "arguments": "a 'b c'", "script": "import os, sys\nprint(os.getcwd() + '|' + '|'.join(sys.argv[1:]))"})))
	run.wait(t)
	wantStep(t, f, 1, protocol.Succeeded, []string{filepath.Join(run.work, "12", "s") + "|a|b c"}, nil)
}

func TestScriptWorkingDirectory(t *testing.T) {
	taskRunners["SetDir@1"] = func(_ context.Context, s *stepRun) (string, error) {
		s.setVariable("System.DefaultWorkingDirectory", s.inputs["dir"])
		return protocol.Succeeded, nil
	}
	t.Cleanup(func() { delete(taskRunners, "SetDir@1") })
	def, other := t.TempDir(), t.TempDir()
	py := filepath.Join(t.TempDir(), "python")
	if err := os.WriteFile(py, []byte("#!/bin/sh\necho \"$PWD\"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	f := &fakeReports{}
	run := startJob(t, f, NewControl(time.Hour, 5*time.Minute), fakeMessage(
		taskStep("SetDir", map[string]string{"dir": def}),
		taskStep("CommandLine", map[string]string{"script": "pwd"}),
		taskStep("PythonRun", map[string]string{"scriptSource": "inline", "pythonInterpreter": py}),
		taskStep("BashScript", map[string]string{"targetType": "inline", "script": "pwd", "workingDirectory": other}),
	))
	run.wait(t)
	sources := filepath.Join(run.work, "12", "s")
	for seq, want := range map[int]string{2: sources, 3: def, 4: other} {
		wantStep(t, f, seq, protocol.Succeeded, []string{want}, nil)
	}
}

func TestPowerShellScript(t *testing.T) {
	if got, want := powerShellCommand("/w/_temp/it's.ps1", false, false),
		`$ErrorActionPreference='Stop'; . '/w/_temp/it''s.ps1'; if (Test-Path -LiteralPath variable:\LASTEXITCODE) { exit $LASTEXITCODE }`; got != want {
		t.Fatalf("command %q", got)
	}
	if got, want := powerShellCommand("/x.ps1", true, true), `$ErrorActionPreference='Stop'; & '/x.ps1'`; got != want {
		t.Fatalf("command %q", got)
	}
	got, err := powerShellWrapper(map[string]string{"warningPreference": "continue", "script": "Write-Host hi"}, true, "")
	if want := "$ErrorActionPreference='Stop'\n$WarningPreference='Continue'\n$ProgressPreference='SilentlyContinue'\nWrite-Host hi\n"; err != nil || got != want {
		t.Fatalf("inline wrapper %q, %v", got, err)
	}
	got, err = powerShellWrapper(map[string]string{"errorActionPreference": "default", "progressPreference": "default",
		"arguments": "-Name web"}, false, "/s/d.ps1")
	if err != nil || got != ". '/s/d.ps1' -Name web\n" {
		t.Fatalf("file wrapper %q, %v", got, err)
	}
	if _, err := powerShellWrapper(map[string]string{"debugPreference": "inquire"}, true, ""); err == nil {
		t.Fatal("a preference outside the list was accepted")
	}
	if _, err := exec.LookPath("pwsh"); err != nil {
		t.Skip("no pwsh on PATH")
	}
	f := &fakeReports{}
	runJob(t, f, fakeMessage(taskStep("PowerShellScript", map[string]string{"targetType": "inline", "showWarnings": "true",
		"script": "Write-Warning careful\nWrite-Host hi\nsh -c 'exit 4'"})))
	wantStep(t, f, 1, protocol.Failed, []string{"WARNING: careful", "hi"},
		[]string{"error: the process exited with code 4", "warning: careful"})
}

func TestCmdExeLine(t *testing.T) {
	if got, want := cmdExeLine(`C:\w\_temp\a b.cmd`), `cmd.exe /D /E:ON /V:OFF /S /C "CALL "C:\w\_temp\a b.cmd""`; got != want {
		t.Fatalf("got %s, want %s", got, want)
	}
}

func TestSplitArgs(t *testing.T) {
	got, err := splitArgs(` a  "b c" '' x'y z' C:\dir\f "it's" `)
	if want := []string{"a", "b c", "", "xy z", `C:\dir\f`, "it's"}; err != nil || !slices.Equal(got, want) {
		t.Fatalf("got %q, %v", got, err)
	}
	if got, err := splitArgs(""); err != nil || got != nil {
		t.Fatalf("empty: %q, %v", got, err)
	}
	if _, err := splitArgs(`a "b`); err == nil {
		t.Fatal("an unclosed quote was accepted")
	}
}
