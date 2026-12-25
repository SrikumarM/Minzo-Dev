// SPDX-License-Identifier: Apache-2.0

package main

import (
	"io"
	"os"
	"runtime"
	"strings"
	"testing"

	"minzo.dev/plugins/internal/task"
	"minzo.dev/plugins/windows/internal/checktest"
)

// TestInvalidInputs: Get, SourceOwner and Entries are the reads allowed. MinzoTestLog has the source
// MinzoTestSrc, Application has AppSrc.
func TestInvalidInputs(t *testing.T) {
	log := func(extra map[string]string) map[string]string {
		in := map[string]string{"name": "MinzoTestLog"}
		for k, v := range extra {
			in[k] = v
		}
		return in
	}
	cases := []checktest.Case{
		{"name missing", map[string]string{}, "name is required"},
		{"name empty", map[string]string{"name": ""}, "name is required"},
		{"name spaces", map[string]string{"name": "   "}, "name is required"},
		{"name newline only", map[string]string{"name": "\n"}, "name is required"},
		{"name only dots", map[string]string{"name": ".."}, "the input name"},
		{"name 256 characters", map[string]string{"name": strings.Repeat("l", 256)}, "the input name"},
		{"name with a new line", map[string]string{"name": "MinzoTestLog\nSystem"}, "the input name"},
		{"name a registry path", map[string]string{"name": `..\..\Tcpip`}, "the input name"},
		{"name a channel path", map[string]string{"name": "Microsoft-Windows-PowerShell/Operational"}, "the input name"},
		{"state unknown", log(map[string]string{"state": "cleared"}), "the input state"},
		{"source with a backslash", log(map[string]string{"sources": `a\b`}), "the input sources"},
		{"source dash", log(map[string]string{"sources": "-x"}), "the input sources"},
		{"source of another log", log(map[string]string{"sources": "AppSrc"}), "the input sources"},
		{"new log named as another log's source", map[string]string{"name": "AppSrc", "sources": "MinzoTestA"}, "the input sources"},
		{"new log without sources", map[string]string{"name": "MinzoTestNew", "maximumSize": "1MB"}, "the input sources"},
		{"source with the log's name removed alone", log(map[string]string{"state": "absent", "sources": "minzotestlog"}), "the input sources"},
		{"categoryFile relative", log(map[string]string{"sources": "MinzoTestSrc", "categoryFile": `msg.dll`}), "the input categoryFile"},
		{"messageFile dot dot", log(map[string]string{"sources": "MinzoTestSrc", "messageFile": abs("a") + string(os.PathSeparator) + ".." + string(os.PathSeparator) + "msg.dll"}), "the input messageFile"},
		{"messageFile device path", log(map[string]string{"sources": "MinzoTestSrc", "messageFile": `\\?\C:\msg.dll`}), "the input messageFile"},
		{"messageFile with an env var", log(map[string]string{"sources": "MinzoTestSrc", "messageFile": `%SystemRoot%\msg.dll`}), "the input messageFile"},
		{"parameterFile device name", log(map[string]string{"sources": "MinzoTestSrc", "parameterFile": abs("NUL.dll")}), "the input parameterFile"},
		{"maximumSize no unit", log(map[string]string{"maximumSize": "1048576"}), "the input maximumSize"},
		{"maximumSize abc", log(map[string]string{"maximumSize": "abc"}), "the input maximumSize"},
		{"maximumSize negative", log(map[string]string{"maximumSize": "-64KB"}), "the input maximumSize"},
		{"maximumSize too small", log(map[string]string{"maximumSize": "32KB"}), "the input maximumSize"},
		{"maximumSize not a multiple", log(map[string]string{"maximumSize": "100KB"}), "the input maximumSize"},
		{"maximumSize huge", log(map[string]string{"maximumSize": "99999999999GB"}), "the input maximumSize"},
		{"overflowAction unknown", log(map[string]string{"overflowAction": "Overwrite"}), "the input overflowAction"},
		{"retentionDays abc", log(map[string]string{"overflowAction": "OverwriteOlder", "retentionDays": "abc"}), "the input retentionDays"},
		{"retentionDays zero", log(map[string]string{"overflowAction": "OverwriteOlder", "retentionDays": "0"}), "the input retentionDays"},
		{"retentionDays negative", log(map[string]string{"overflowAction": "OverwriteOlder", "retentionDays": "-1"}), "the input retentionDays"},
		{"retentionDays 366", log(map[string]string{"overflowAction": "OverwriteOlder", "retentionDays": "366"}), "the input retentionDays"},
		{"retentionDays huge", log(map[string]string{"overflowAction": "OverwriteOlder", "retentionDays": "99999999999999999999"}), "the input retentionDays"},
		{"retentionDays without OverwriteOlder", log(map[string]string{"retentionDays": "7"}), "the input retentionDays"},
		{"retentionDays with DoNotOverwrite", log(map[string]string{"overflowAction": "DoNotOverwrite", "retentionDays": "7"}), "the input retentionDays"},
		{"maximumSize with absent", log(map[string]string{"state": "absent", "maximumSize": "1MB"}), "the input maximumSize"},
		{"messageFile with clear", log(map[string]string{"state": "clear", "messageFile": abs("m.dll")}), "the input messageFile"},
		{"sources with clear", log(map[string]string{"state": "clear", "sources": "MinzoTestSrc"}), "the input sources"},
		{"clear a missing log", map[string]string{"name": "MinzoTestNope", "state": "clear"}, "the input name"},
	}
	for _, b := range builtin {
		for _, state := range []string{"absent", "clear"} {
			cases = append(cases, checktest.Case{Name: state + " " + b, Inputs: map[string]string{"name": strings.ToLower(b), "state": state}, Want: "the input name"})
		}
	}
	cases = append(cases, checktest.Case{Name: "absent source of Application", Inputs: map[string]string{"name": "Application", "state": "absent", "sources": "AppSrc"}, Want: "the input name"})
	for _, p := range checktest.Injections {
		if strings.ContainsAny(p, `\/*?"<>|`) || strings.HasPrefix(p, "-") {
			cases = append(cases, checktest.Case{Name: "name " + p, Inputs: map[string]string{"name": p, "sources": "MinzoTestX"}, Want: "the input name"})
		}
		if p != "/x" || runtime.GOOS == "windows" { // /x is an absolute path on Linux, where these tests also run
			cases = append(cases, checktest.Case{Name: "messageFile " + p, Inputs: log(map[string]string{"sources": "MinzoTestSrc", "messageFile": p}), Want: "the input messageFile"})
		}
		cases = append(cases,
			checktest.Case{Name: "maximumSize " + p, Inputs: log(map[string]string{"maximumSize": p}), Want: "the input maximumSize"},
			checktest.Case{Name: "state " + p, Inputs: log(map[string]string{"state": p}), Want: "the input state"})
	}
	checktest.Run(t, cases, func(r *task.Run) ([]string, error) {
		f := newFake()
		err := run(r, func() (eventlogs, error) { return f, nil })
		return f.calls, err
	})
}

// FuzzInputs: any inputs either fail before a change or succeed; a failed run makes no changing call,
// and a built-in log is never cleared or removed.
func FuzzInputs(f *testing.F) {
	f.Add("MinzoTestLog", "present", "MinzoTestSrc", abs("m.dll"), "16MB", "OverwriteOlder", "30", false)
	f.Add("MinzoTestNew", "present", "MinzoTestA,MinzoTestB", "", "64KB", "", "", true)
	f.Add("application", "clear", "", "", "", "", "", false)
	f.Add("System", "absent", "AppSrc", "", "", "", "", false)
	f.Add(`..\Tcpip`, "absent;echo INJECTED", "-x", "%COMSPEC%", "abc", "Overwrite", "-1", false)
	f.Fuzz(func(t *testing.T, name, state, sources, messageFile, size, action, days string, checkOnly bool) {
		task.Out = io.Discard
		in := map[string]string{"name": name, "state": state, "sources": sources, "messageFile": messageFile,
			"maximumSize": size, "overflowAction": action, "retentionDays": days}
		for _, v := range in {
			if strings.ContainsRune(v, 0) {
				t.Skip("the environment cannot hold a NUL byte")
			}
		}
		setInputs(t, in)
		fl := newFake()
		r := &task.Run{CheckOnly: checkOnly}
		err := run(r, func() (eventlogs, error) { return fl, nil })
		if err != nil && len(fl.calls) > 0 {
			t.Fatalf("failed with %v after the changing calls %v", err, fl.calls)
		}
		if checkOnly && len(fl.calls) > 0 {
			t.Fatalf("checkOnly made the changing calls %v", fl.calls)
		}
		for _, c := range fl.calls {
			if c == "clear Application" || c == "delete Application" || c == "unsource AppSrc" {
				t.Fatalf("changed the built-in log Application: %v", fl.calls)
			}
		}
	})
}
