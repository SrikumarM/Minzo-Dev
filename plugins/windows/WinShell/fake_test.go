// SPDX-License-Identifier: Apache-2.0

package main

import (
	"bytes"
	"errors"
	"fmt"
	"strings"
	"testing"

	"minzo.dev/plugins/internal/cmdrun"
	"minzo.dev/plugins/internal/task"
)

// fake is the machine for the tests. Run only records the command; it never starts one.
type fake struct {
	dirs   map[string]bool   // folders that exist
	exists map[string]bool   // creates and removes paths that match something
	files  map[string]string // LookPath results by program name; a missing name is not found
	res    cmdrun.Result     // what the command returns
	err    error             // and its error
	calls  []string          // command lines run: the changing calls
	cmds   []cmdrun.Cmd
}

func newFake() *fake {
	files := map[string]string{}
	files["powershell.exe"] = psFile
	files["pwsh"] = `C:\Program Files\PowerShell\7\pwsh.exe`
	files["cmd"] = `C:\Windows\system32\cmd.exe`
	files["CMD.EXE"] = `C:\Windows\system32\cmd.exe`
	files[`C:\pwsh.exe`] = `C:\pwsh.exe`
	files[`C:\Tools\sh.exe`] = `C:\Tools\sh.exe`
	return &fake{
		dirs:   map[string]bool{`C:\work`: true, `C:\`: true},
		exists: map[string]bool{`C:\done.txt`: true},
		files:  files,
	}
}

func (f *fake) Run(r *task.Run, c cmdrun.Cmd) (cmdrun.Result, error) {
	if c.Creates != "" && f.exists[c.Creates] || c.Removes != "" && !f.exists[c.Removes] {
		task.Log("Skipped")
		return cmdrun.Result{Skipped: true}, nil
	}
	res := cmdrun.Result{RC: -1}
	err := r.Change("run "+c.Line, func() error {
		f.calls = append(f.calls, c.Line)
		f.cmds = append(f.cmds, c)
		res = f.res
		return f.err
	})
	if r.CheckOnly {
		res.RC = 0
	}
	return res, err
}

func (f *fake) IsDir(p string) (bool, error) { return f.dirs[p], nil }

func (f *fake) LookPath(name string) (string, error) {
	if p, ok := f.files[name]; ok {
		return p, nil
	}
	return "", errors.New("executable file not found in %PATH%")
}

// Decode stands for code page 1252 with its euro sign, and fails for 9999 as for a code page not installed.
func (f *fake) Decode(cp uint32, b []byte) (string, error) {
	if cp == 9999 {
		return "", errors.New("The parameter is incorrect.")
	}
	return fmt.Sprintf("cp%d:", cp) + strings.ReplaceAll(string(b), "\x80", "€"), nil
}

// setInputs sets the INPUT_ variables for one test.
func setInputs(t testing.TB, in map[string]string) {
	t.Helper()
	for k, v := range in {
		t.Setenv("INPUT_"+task.EnvName(k), v)
	}
}

// capture sends the logging commands to a buffer for one test.
func capture(t *testing.T) *bytes.Buffer {
	t.Helper()
	var b bytes.Buffer
	old := task.Out
	task.Out = &b
	t.Cleanup(func() { task.Out = old })
	return &b
}

// output is the value the log set for one output, and whether it was set.
func output(log, name string) (string, bool) {
	prefix := "##mz[task.setvariable variable=" + name + ";isOutput=true]"
	for _, l := range strings.Split(log, "\n") {
		if v, ok := strings.CutPrefix(l, prefix); ok {
			return v, true
		}
	}
	return "", false
}
