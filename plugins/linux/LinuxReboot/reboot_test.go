// SPDX-License-Identifier: Apache-2.0

package main

import (
	"bytes"
	"strings"
	"testing"

	"minzo.dev/plugins/internal/task"
)

// try runs the task with the inputs set and returns whether it changed, its output and its error.
func try(t *testing.T, checkOnly bool, in map[string]string) (bool, string, error) {
	t.Helper()
	for k, v := range in {
		t.Setenv("INPUT_"+task.EnvName(k), v)
	}
	var out bytes.Buffer
	task.Out = &out
	r := &task.Run{CheckOnly: checkOnly}
	err := run(r)
	return r.Changed, out.String(), err
}

// commands are the lines of out the agent reads as logging commands.
func commands(out string) []string {
	var ls []string
	for l := range strings.Lines(out) {
		if strings.HasPrefix(l, "##mz[") {
			ls = append(ls, strings.TrimRight(l, "\n"))
		}
	}
	return ls
}

// restartLines are the task.restart commands in out: the changing calls of this task.
func restartLines(out string) []string {
	var ls []string
	for _, l := range commands(out) {
		if strings.HasPrefix(l, "##mz[task.restart") {
			ls = append(ls, l)
		}
	}
	return ls
}

var unescape = strings.NewReplacer("%3B", ";", "%0D", "\r", "%0A", "\n", "%5D", "]", "%25", "%")

func TestDefaults(t *testing.T) {
	changed, out, err := try(t, false, nil)
	ls := restartLines(out)
	if err != nil || !changed || len(ls) != 1 || ls[0] != "##mz[task.restart delay=0;postDelay=0]Restart requested by the pipeline" {
		t.Fatalf("changed %v, err %v, lines %q", changed, err, ls)
	}
}

// The message reaches the agent as one escaped line and reads back as given, whatever it holds.
func TestMessage(t *testing.T) {
	for _, msg := range []string{"Patch night; reboot [now] at 100% %3B", "x;echo INJECTED", "$(echo INJECTED)", "`echo INJECTED`",
		`x"y'z`, "x|y&z", "##mz[task.complete result=Failed]x", "]##mz[task.setvariable variable=a]b", "-x", "Привет"} {
		changed, out, err := try(t, false, map[string]string{"preRebootDelay": "30", "postRebootDelay": "3600", "msg": msg})
		ls := restartLines(out)
		if err != nil || !changed || len(ls) != 1 || len(commands(out)) != 1 {
			t.Fatalf("%q: changed %v, err %v, out %q", msg, changed, err, out)
		}
		rest, ok := strings.CutPrefix(ls[0], "##mz[task.restart delay=30;postDelay=3600]")
		if !ok || strings.ContainsAny(rest, "];\r\n") || unescape.Replace(rest) != msg {
			t.Fatalf("%q: line %q", msg, ls[0])
		}
	}
}

func TestCheckOnly(t *testing.T) {
	changed, out, err := try(t, true, map[string]string{"preRebootDelay": "5"})
	if err != nil || !changed || len(restartLines(out)) != 0 || !strings.Contains(out, "Would restart the machine") {
		t.Fatalf("changed %v, err %v, out %q", changed, err, out)
	}
}
