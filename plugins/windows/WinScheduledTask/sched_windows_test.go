// SPDX-License-Identifier: Apache-2.0

//go:build windows

package main

import (
	"bytes"
	"strings"
	"testing"

	"minzo.dev/plugins/internal/task"
)

// These tests only read: they look up tasks Windows ships, and parse the change scripts without running them.

func TestGetReal(t *testing.T) {
	for _, c := range [][2]string{{`\`, "MzNoSuchTask"}, {`\MzNoSuchFolder`, "x"}, {`\Microsoft\Windows\MzNoSuchFolder`, "x"}} {
		if cur, err := open().Get(c[0], c[1]); err != nil || cur != nil {
			t.Errorf("Get(%q, %q) = %v, %v; want nil, nil", c[0], c[1], cur, err)
		}
	}
	cur, err := open().Get(`\Microsoft\Windows\Defrag`, "ScheduledDefrag")
	if err != nil {
		t.Fatal(err)
	}
	if cur == nil {
		t.Skip("this machine has no ScheduledDefrag task")
	}
	tidy(cur)
	// Every property this task compares must come back by the name it writes.
	for _, o := range settingOptions {
		if _, ok := cur.Settings[o.key]; !ok {
			t.Errorf("the setting %s was not read: %v", o.key, cur.Settings)
		}
	}
	if !sameAccount("SYSTEM", cur.User) || len(cur.Actions) == 0 || !strings.Contains(strings.ToLower(cur.Actions[0].Command), "defrag.exe") {
		t.Errorf("read %+v", cur)
	}
}

// readOnly fails the test on any change, so a run against the real scheduler can only read.
type readOnly struct {
	scheduler
	t *testing.T
}

func (r readOnly) Save(folder, name string, _ bool, _ change, _ string) error {
	r.t.Fatalf("Save %s %s on a read-only test", folder, name)
	return nil
}

func (r readOnly) Remove(folder, name string) error {
	r.t.Fatalf("Remove %s %s on a read-only test", folder, name)
	return nil
}

func TestCheckOnlyReal(t *testing.T) {
	var out bytes.Buffer
	task.Out = &out
	t.Setenv("INPUT_NAME", "ScheduledDefrag")
	t.Setenv("INPUT_FOLDER", `\Microsoft\Windows\Defrag\`)
	t.Setenv("INPUT_USER", "SYSTEM")
	t.Setenv("INPUT_COMMAND", `C:\Windows\System32\defrag.exe`)
	t.Setenv("INPUT_TRIGGER", "weekly")
	t.Setenv("INPUT_STARTTIME", "03:00")
	t.Setenv("INPUT_DAYSOFWEEK", "Sunday")
	r := &task.Run{CheckOnly: true}
	if err := run(r, readOnly{open(), t}); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(out.String(), "does not exist") {
		t.Skip("this machine has no ScheduledDefrag task")
	}
	// The task runs %windir%\system32\defrag.exe and has no trigger, so both would change.
	if !r.Changed || !strings.Contains(out.String(), "Would set the action") || !strings.Contains(out.String(), "the trigger to weekly on Sunday at 03:00") {
		t.Errorf("changed %v, log:\n%s", r.Changed, out.String())
	}
}

func TestScriptsParse(t *testing.T) {
	const parser = `foreach ($n in 'A', 'B', 'C') {
  $e = $null
  [System.Management.Automation.Language.Parser]::ParseInput((Get-Item "env:MZ_SCRIPT_$n").Value, [ref]$null, [ref]$e) | Out-Null
  if ($e) { throw "script $n" + ': ' + ($e -join '; ') }
}`
	if _, err := powershell(parser, "MZ_SCRIPT_A="+getScript, "MZ_SCRIPT_B="+saveScript, "MZ_SCRIPT_C="+removeScript); err != nil {
		t.Fatal(err)
	}
}
