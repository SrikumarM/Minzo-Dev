// SPDX-License-Identifier: Apache-2.0

package main

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"
	"testing"

	"minzo.dev/plugins/internal/task"
)

// fake is a machine's page file settings. Changes update st, so a second run sees the first run's
// result. afterOff is what Windows writes when automatic management goes off.
type fake struct {
	st       settings
	afterOff []pageFile
	fixed    map[string]bool
	readErr  error
	readyErr error
	calls    []string
	reads    int
}

func (f *fake) Ready() error { return f.readyErr }
func (f *fake) Read() (settings, error) {
	f.reads++
	return settings{Automatic: f.st.Automatic, Files: slices.Clone(f.st.Files)}, f.readErr
}

func (f *fake) FixedDrive(d string) (bool, error) { return f.fixed[d], nil }

func (f *fake) SetAutomatic(on bool) error {
	f.calls = append(f.calls, fmt.Sprintf("automatic %v", on))
	f.st.Automatic = on
	if on {
		f.st.Files = nil
	} else {
		f.st.Files = slices.Clone(f.afterOff)
	}
	return nil
}

func (f *fake) Create(name string, i, m int64) error {
	f.calls = append(f.calls, fmt.Sprintf("create %s %d %d", name, i, m))
	f.st.Files = append(f.st.Files, pageFile{name, i, m})
	return nil
}

func (f *fake) Update(name string, i, m int64) error {
	f.calls = append(f.calls, fmt.Sprintf("update %s %d %d", name, i, m))
	for k := range f.st.Files {
		if f.st.Files[k].Name == name {
			f.st.Files[k].InitialSize, f.st.Files[k].MaximumSize = i, m
		}
	}
	return nil
}

func (f *fake) Remove(name string) error {
	f.calls = append(f.calls, "remove "+name)
	f.st.Files = slices.DeleteFunc(f.st.Files, func(p pageFile) bool { return p.Name == name })
	return nil
}

var fixedCD = map[string]bool{"C:": true, "D:": true}

func setInputs(t *testing.T, in map[string]string) {
	t.Helper()
	for _, k := range []string{"automatic", "drive", "state", "initialSize", "maximumSize"} {
		t.Setenv("INPUT_"+task.EnvName(k), in[k])
	}
}

func TestRun(t *testing.T) {
	auto := settings{Automatic: true}
	manual := settings{Files: []pageFile{{`C:\pagefile.sys`, 0, 0}, {`D:\pagefile.sys`, 1024, 4096}}}
	tests := []struct {
		name     string
		st       settings
		afterOff []pageFile
		inputs   map[string]string
		calls    string // the calls of the first run; a second run must make none
		out      string
	}{
		{"automatic on already", auto, nil, map[string]string{"automatic": "true", "state": "present"}, "", "Automatic page file management: on"},
		{"turn automatic on", manual, nil, map[string]string{"automatic": "true"}, "automatic true", "Changing: turn on automatic"},
		{"sizes while automatic turn it off first", auto, nil, map[string]string{"drive": "d", "initialSize": "2048", "maximumSize": "8192"},
			`automatic false|create D:\pagefile.sys 2048 8192`, "needs automatic management turned off"},
		{"Windows writes the drive in use when automatic goes off", auto, []pageFile{{`C:\pagefile.sys`, 0, 0}},
			map[string]string{"drive": "C:", "initialSize": "4096", "maximumSize": "4096"}, `automatic false|update C:\pagefile.sys 4096 4096`, "now: a size Windows picks"},
		{"system-managed on a drive while automatic", auto, []pageFile{{`C:\pagefile.sys`, 0, 0}},
			map[string]string{"drive": "C"}, "automatic false", ""},
		{"automatic false alone with a drive", auto, nil, map[string]string{"automatic": "false", "drive": "D:"}, `automatic false|create D:\pagefile.sys 0 0`, ""},
		{"sizes already set", manual, nil, map[string]string{"drive": "d:", "initialSize": "1024", "maximumSize": "4096"}, "", "initial 1024 MiB, maximum 4096 MiB"},
		{"sizes differ", manual, nil, map[string]string{"drive": "D", "initialSize": "2048", "maximumSize": "4096"}, `update D:\pagefile.sys 2048 4096`,
			"from initial 1024 MiB, maximum 4096 MiB to initial 2048 MiB, maximum 4096 MiB"},
		{"to system-managed", manual, nil, map[string]string{"drive": "D", "initialSize": "0", "maximumSize": "0"}, `update D:\pagefile.sys 0 0`, ""},
		{"no sizes keeps the drive's", manual, nil, map[string]string{"drive": "D"}, "", ""},
		{"lower case name matches", settings{Files: []pageFile{{`c:\pagefile.sys`, 16, 16}}}, nil, map[string]string{"drive": "C", "initialSize": "16", "maximumSize": "16"}, "", ""},
		{"create on a new drive", settings{Files: manual.Files[:1]}, nil, map[string]string{"drive": "D", "initialSize": "16", "maximumSize": "32"}, `create D:\pagefile.sys 16 32`, ""},
		{"remove", manual, nil, map[string]string{"drive": "D", "state": "absent"}, `remove D:\pagefile.sys`, "Changing: remove the page file setting"},
		{"remove the last one warns", settings{Files: manual.Files[:1]}, nil, map[string]string{"drive": "C", "state": "absent"}, `remove C:\pagefile.sys`, "runs without one"},
		{"absent already", settings{Files: manual.Files[:1]}, nil, map[string]string{"drive": "D", "state": "absent"}, "", "Drive D: has no page file setting"},
		{"absent while automatic leaves it on", auto, nil, map[string]string{"drive": "C", "state": "absent"}, "", "Set automatic to false"},
		{"absent with automatic false turns it off", auto, []pageFile{{`C:\pagefile.sys`, 0, 0}}, map[string]string{"automatic": "false", "drive": "C", "state": "absent"},
			`automatic false|remove C:\pagefile.sys`, ""},
		{"absent on a drive that is gone", settings{Files: []pageFile{{`C:\pagefile.sys`, 0, 0}, {`E:\pagefile.sys`, 0, 0}}}, nil, map[string]string{"drive": "E", "state": "absent"}, `remove E:\pagefile.sys`, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			setInputs(t, tt.inputs)
			f := &fake{st: tt.st, afterOff: tt.afterOff, fixed: fixedCD}
			f.st.Files = slices.Clone(f.st.Files)
			before := f.st

			// checkOnly first: no call, changed as a real run, restartNeeded false.
			var out bytes.Buffer
			task.Out = &out
			r := &task.Run{CheckOnly: true}
			if err := run(r, f); err != nil {
				t.Fatal(err)
			}
			if len(f.calls) > 0 || r.Changed != (tt.calls != "") {
				t.Errorf("checkOnly: calls %q changed %v", f.calls, r.Changed)
			}
			if !strings.Contains(out.String(), "restartNeeded;isOutput=true]false") {
				t.Errorf("checkOnly output %q: restartNeeded not false", out.String())
			}
			if r.Changed && !strings.Contains(out.String(), "Would ") {
				t.Errorf("checkOnly output %q lacks Would", out.String())
			}

			out.Reset()
			r = &task.Run{}
			if err := run(r, f); err != nil {
				t.Fatal(err)
			}
			if got := strings.Join(f.calls, "|"); got != tt.calls || r.Changed != (tt.calls != "") {
				t.Errorf("calls %q changed %v, want %q", got, r.Changed, tt.calls)
			}
			if !strings.Contains(out.String(), tt.out) {
				t.Errorf("output %q lacks %q", out.String(), tt.out)
			}
			if want := fmt.Sprintf("restartNeeded;isOutput=true]%v", tt.calls != ""); !strings.Contains(out.String(), want) {
				t.Errorf("output %q lacks %q", out.String(), want)
			}
			if tt.calls == "" && !slices.Equal(f.st.Files, before.Files) {
				t.Error("state changed without a call")
			}

			f.calls = nil
			r = &task.Run{}
			if err := run(r, f); err != nil {
				t.Fatal(err)
			}
			if r.Changed || len(f.calls) > 0 {
				t.Errorf("second run: changed %v calls %q", r.Changed, f.calls)
			}
		})
	}
}

func TestRunErrors(t *testing.T) {
	task.Out = &bytes.Buffer{}
	for _, c := range []struct {
		name string
		f    *fake
		in   map[string]string
		want string
	}{
		{"not a fixed drive", &fake{fixed: fixedCD}, map[string]string{"drive": "Z"}, "not a fixed local disk"},
		{"read fails", &fake{fixed: fixedCD, readErr: errors.New("access denied")}, map[string]string{"drive": "C"}, "access denied"},
		{"two settings on one drive", &fake{fixed: fixedCD, st: settings{Files: []pageFile{{`C:\pagefile.sys`, 0, 0}, {`C:\pf\pagefile.sys`, 0, 0}}}},
			map[string]string{"drive": "C", "initialSize": "16", "maximumSize": "16"}, "has 2 page file settings"},
	} {
		t.Run(c.name, func(t *testing.T) {
			setInputs(t, c.in)
			for _, checkOnly := range []bool{false, true} {
				r := &task.Run{CheckOnly: checkOnly}
				if err := run(r, c.f); err == nil || !strings.Contains(err.Error(), c.want) {
					t.Errorf("err %v, want %q", err, c.want)
				}
				if len(c.f.calls) > 0 {
					t.Errorf("calls %q", c.f.calls)
				}
			}
		})
	}
}

// TestNoReadBeforeChecks: a bad input fails before the machine is read.
func TestNoReadBeforeChecks(t *testing.T) {
	task.Out = &bytes.Buffer{}
	setInputs(t, map[string]string{"drive": "C", "initialSize": "abc", "maximumSize": "16"})
	f := &fake{fixed: fixedCD}
	if err := run(&task.Run{}, f); err == nil || f.reads > 0 {
		t.Errorf("err %v, reads %d", err, f.reads)
	}
}

// TestNotReady: an agent that cannot make the change, such as one that is not an administrator, fails before
// it, so the step reports no change; checkOnly still reports it.
func TestNotReady(t *testing.T) {
	task.Out = io.Discard
	setInputs(t, map[string]string{"drive": "C", "initialSize": "1024", "maximumSize": "2048"})
	notReady := errors.New("this change needs an agent running as administrator")
	f := &fake{fixed: fixedCD}
	f.readyErr = notReady
	r := &task.Run{}
	if err := run(r, f); !errors.Is(err, notReady) || r.Changed || len(f.calls) > 0 {
		t.Errorf("err %v, changed %v, calls %q", err, r.Changed, f.calls)
	}
	r = &task.Run{CheckOnly: true}
	if err := run(r, f); err != nil || !r.Changed {
		t.Errorf("checkOnly: err %v, changed %v", err, r.Changed)
	}
}
