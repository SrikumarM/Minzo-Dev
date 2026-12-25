// SPDX-License-Identifier: Apache-2.0

package main

import (
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"minzo.dev/plugins/internal/task"
	"minzo.dev/plugins/windows/internal/checktest"
)

// TestInvalidInputs: Search is the read allowed; Apply is the changing call, and none may happen.
// Injection markers are valid title patterns, so they only matter in the inputs that are not patterns.
func TestInvalidInputs(t *testing.T) {
	t.Setenv("MZ_TEMP", t.TempDir())
	dir := t.TempDir()
	sep := string(os.PathSeparator)
	cases := []checktest.Case{
		{"state unknown", map[string]string{"state": "present"}, "the input state"},
		{"state with injection", map[string]string{"state": "installed;echo INJECTED"}, "the input state"},
		{"server unknown", map[string]string{"serverSelection": "wsus"}, "the input serverSelection"},
		{"server dash", map[string]string{"serverSelection": "-default"}, "the input serverSelection"},
		{"skipOptional yes", map[string]string{"skipOptional": "yes"}, "the input skipOptional"},
		{"skipOptional 1", map[string]string{"skipOptional": "1"}, "the input skipOptional"},
		{"reboot yes", map[string]string{"reboot": "yes"}, "the input reboot"},
		{"reboot injection", map[string]string{"reboot": "true;echo INJECTED"}, "the input reboot"},
		{"bad accept pattern", map[string]string{"acceptList": "Cumulative ("}, "the input acceptList"},
		{"bad reject pattern", map[string]string{"rejectList": "[a-"}, "the input rejectList"},
		{"accept NUL", map[string]string{"acceptList": "a\x01b"}, "the input acceptList"},
		{"long reject entry", map[string]string{"rejectList": strings.Repeat("x", 1025)}, "the input rejectList"},
		{"category control character", map[string]string{"categoryNames": "Security\tUpdates"}, "the input categoryNames"},
		{"long category", map[string]string{"categoryNames": strings.Repeat("x", 257)}, "the input categoryNames"},
		{"logPath relative", map[string]string{"logPath": "updates.log"}, "the input logPath"},
		{"logPath dot dot", map[string]string{"logPath": dir + sep + ".." + sep + "updates.log"}, "the input logPath"},
		{"logPath folder missing", map[string]string{"logPath": filepath.Join(dir, "nope", "updates.log")}, "the input logPath"},
		{"logPath is a folder", map[string]string{"logPath": dir}, "the input logPath"},
		{"logPath newline", map[string]string{"logPath": filepath.Join(dir, "a\nb.log")}, "the input logPath"},
		{"logPath device", map[string]string{"logPath": filepath.Join(dir, "NUL")}, "the input logPath"},
		{"logPath root", map[string]string{"logPath": sep}, "the input logPath"},
	}
	for _, p := range checktest.Injections {
		cases = append(cases,
			checktest.Case{Name: "state " + p, Inputs: map[string]string{"state": p}, Want: "the input state"},
			checktest.Case{Name: "server " + p, Inputs: map[string]string{"serverSelection": p}, Want: "the input serverSelection"})
		// /x is an absolute path on Linux, where these tests also run.
		if !filepath.IsAbs(p) {
			cases = append(cases, checktest.Case{Name: "logPath " + p, Inputs: map[string]string{"logPath": p}, Want: "the input logPath"})
		}
	}
	checktest.Run(t, cases, func(r *task.Run) ([]string, error) {
		f := &fake{found: offer()}
		err := run(r, f)
		return f.calls, err
	})
}

func FuzzInputs(f *testing.F) {
	f.Add("", "", "", "installed", "default", "", "")
	f.Add("*", "KB5034441", "Preview", "downloaded", "windowsUpdate", "true", "updates.log")
	f.Add("Security Updates", "x;echo INJECTED", "$(echo INJECTED)", "searched", "microsoftUpdate", "false", "")
	f.Add("a\nb", "(", "[a-", "present", "wsus", "yes", "..")
	f.Add("`whoami`", "x|y", "x&y", "installed;x", "-default", "1", "nope/x.log")
	f.Fuzz(func(t *testing.T, cats, accept, reject, state, server, skip, logName string) {
		in := map[string]string{"categoryNames": cats, "acceptList": accept, "rejectList": reject, "state": state,
			"serverSelection": server, "skipOptional": skip}
		if logName != "" {
			in["logPath"] = t.TempDir() + string(os.PathSeparator) + logName
		}
		for _, v := range in {
			if strings.ContainsRune(v, 0) {
				t.Skip("the environment cannot hold a NUL byte")
			}
		}
		task.Out = io.Discard
		setInputs(t, in)
		fk := &fake{found: offer()}
		if err := run(&task.Run{CheckOnly: len(cats)%2 == 1}, fk); err != nil && len(fk.calls) > 0 {
			t.Fatalf("failed with %v after the changing calls %v", err, fk.calls)
		}
	})
}
