// SPDX-License-Identifier: Apache-2.0

package main

import (
	"bytes"
	"runtime"
	"strings"
	"testing"

	"minzo.dev/plugins/internal/cmdrun"
	"minzo.dev/plugins/internal/task"
)

// fake records each command it is given, and runs nothing.
type fake struct{ calls []string }

func (f *fake) run(r *task.Run, c cmdrun.Cmd) (cmdrun.Result, error) {
	return cmdrun.Result{}, r.Change("run", func() error {
		f.calls = append(f.calls, strings.Join(c.Argv, " "))
		return nil
	})
}

// try sets the inputs and runs the task with the real runner, returning the log, the outputs,
// whether it changed anything and its error.
func try(t *testing.T, checkOnly bool, kv ...string) (string, map[string]string, bool, error) {
	t.Helper()
	if runtime.GOOS != "linux" {
		t.Skip("runs real programs; Linux only")
	}
	for i := 0; i+1 < len(kv); i += 2 {
		t.Setenv("INPUT_"+kv[i], kv[i+1])
	}
	var b bytes.Buffer
	old := task.Out
	task.Out = &b
	t.Cleanup(func() { task.Out = old })
	r := &task.Run{CheckOnly: checkOnly}
	err := run(r, cmdrun.Run)
	return b.String(), outputs(b.String()), r.Changed, err
}

// outputs collects the output variables a log sets.
func outputs(log string) map[string]string {
	out := map[string]string{}
	unescape := strings.NewReplacer("%0D", "\r", "%0A", "\n", "%5D", "]", "%3B", ";", "%25", "%")
	for _, l := range strings.Split(log, "\n") {
		rest, ok := strings.CutPrefix(l, "##mz[task.setvariable variable=")
		if !ok {
			continue
		}
		name, value, _ := strings.Cut(rest, ";isOutput=true]")
		out[name] = unescape.Replace(value)
	}
	return out
}
