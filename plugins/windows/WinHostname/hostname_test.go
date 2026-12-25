// SPDX-License-Identifier: Apache-2.0

package main

import (
	"bytes"
	"errors"
	"io"
	"strings"
	"testing"

	"minzo.dev/plugins/internal/task"
)

// fake is a machine whose name changes only in memory; SetName moves the pending name, as Windows does.
type fake struct {
	active, pending string
	joined          bool
	activeErr       error
	pendingErr      error
	joinErr         error
	setErr          error
	readyErr        error
	calls           []string
}

func (f *fake) Active() (string, error)  { return f.active, f.activeErr }
func (f *fake) Pending() (string, error) { return f.pending, f.pendingErr }
func (f *fake) DomainJoined() (bool, string, error) {
	return f.joined, "CORP", f.joinErr
}
func (f *fake) SetName(name string) error {
	f.calls = append(f.calls, "set "+name)
	if f.setErr != nil {
		return f.setErr
	}
	f.pending = name
	return nil
}

func (f *fake) Ready() error        { return f.readyErr }
func (f *fake) open() (host, error) { return f, nil }

func TestRename(t *testing.T) {
	tests := []struct {
		name            string
		active, pending string
		joined          bool
		input           string
		checkOnly       bool
		calls           string
		changed         bool
		restart         string
	}{
		{"already named", "MZ-BUILD", "MZ-BUILD", false, "MZ-BUILD", false, "", false, "false"},
		{"no pending value", "MZ-BUILD", "", false, "MZ-BUILD", false, "", false, "false"},
		{"rename", "DESKTOP-1", "DESKTOP-1", false, "MZ-BUILD", false, "set MZ-BUILD", true, "true"},
		{"rename with no pending value", "DESKTOP-1", "", false, "MZ-BUILD", false, "set MZ-BUILD", true, "true"},
		{"already pending, before the restart", "DESKTOP-1", "MZ-BUILD", false, "MZ-BUILD", false, "", false, "true"},
		{"another name pending", "DESKTOP-1", "MZ-OTHER", false, "MZ-BUILD", false, "set MZ-BUILD", true, "true"},
		{"back to the active name cancels a pending rename", "MZ-BUILD", "MZ-OTHER", false, "MZ-BUILD", false, "set MZ-BUILD", true, "false"},
		{"a change of case is a change", "mz-build", "mz-build", false, "MZ-BUILD", false, "set MZ-BUILD", true, "true"},
		{"checkOnly changes nothing", "DESKTOP-1", "DESKTOP-1", false, "MZ-BUILD", true, "", true, "true"},
		{"checkOnly already named", "MZ-BUILD", "MZ-BUILD", false, "MZ-BUILD", true, "", false, "false"},
		{"checkOnly already pending", "DESKTOP-1", "MZ-BUILD", false, "MZ-BUILD", true, "", false, "true"},
		{"checkOnly back to the active name", "MZ-BUILD", "MZ-OTHER", false, "MZ-BUILD", true, "", true, "false"},
		{"domain machine already named", "MZ-BUILD", "MZ-BUILD", true, "MZ-BUILD", false, "", false, "false"},
		{"domain machine already pending", "DESKTOP-1", "MZ-BUILD", true, "MZ-BUILD", false, "", false, "true"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var out bytes.Buffer
			task.Out = &out
			f := &fake{active: tt.active, pending: tt.pending, joined: tt.joined}
			t.Setenv("INPUT_NAME", tt.input)
			r := &task.Run{CheckOnly: tt.checkOnly}
			if err := run(r, f.open); err != nil {
				t.Fatal(err)
			}
			if got := strings.Join(f.calls, "|"); got != tt.calls {
				t.Errorf("calls %q, want %q", got, tt.calls)
			}
			if r.Changed != tt.changed {
				t.Errorf("changed %v, want %v", r.Changed, tt.changed)
			}
			if want := "restartNeeded;isOutput=true]" + tt.restart; !strings.Contains(out.String(), want) {
				t.Errorf("output lacks %q:\n%s", want, out.String())
			}
			// Check only warns of a restart only for a rename already pending; one it would make is a plain log line.
			wouldRename := tt.checkOnly && tt.changed
			if warned := strings.Contains(out.String(), "A restart is needed for the new computer name MZ-BUILD to take effect%3B this task does not restart the machine"); warned != (tt.restart == "true" && !wouldRename) {
				t.Errorf("restart warning %v:\n%s", warned, out.String())
			}
			if logged := strings.Contains(out.String(), "A real run would need a restart afterwards"); logged != (tt.restart == "true" && wouldRename) {
				t.Errorf("would-restart line %v:\n%s", logged, out.String())
			}
			if tt.checkOnly && tt.changed && !strings.Contains(out.String(), "Would rename the computer to MZ-BUILD") {
				t.Errorf("checkOnly does not say what it would do:\n%s", out.String())
			}
			// A second run, as after the first one, before any restart, changes nothing.
			if !tt.checkOnly {
				r2, before := &task.Run{}, len(f.calls)
				if err := run(r2, f.open); err != nil || r2.Changed || len(f.calls) != before {
					t.Errorf("second run: err %v, changed %v, calls %q", err, r2.Changed, f.calls)
				}
			}
		})
	}
}

func TestDomainJoinedFails(t *testing.T) {
	task.Out = io.Discard
	t.Setenv("INPUT_NAME", "MZ-BUILD")
	for _, checkOnly := range []bool{false, true} {
		f := &fake{active: "DESKTOP-1", joined: true}
		r := &task.Run{CheckOnly: checkOnly}
		err := run(r, f.open)
		if err == nil || !strings.Contains(err.Error(), "joined to the domain CORP") || !strings.Contains(err.Error(), "domain credentials") {
			t.Errorf("checkOnly %v: err %v", checkOnly, err)
		}
		if len(f.calls) > 0 || r.Changed {
			t.Errorf("checkOnly %v: calls %q, changed %v", checkOnly, f.calls, r.Changed)
		}
	}
}

func TestReadAndSetErrors(t *testing.T) {
	task.Out = io.Discard
	t.Setenv("INPUT_NAME", "MZ-BUILD")
	boom := errors.New("boom")
	for name, f := range map[string]*fake{
		"active":  {active: "DESKTOP-1", activeErr: boom},
		"pending": {active: "DESKTOP-1", pendingErr: boom},
		"join":    {active: "DESKTOP-1", joinErr: boom},
	} {
		if err := run(&task.Run{}, f.open); !errors.Is(err, boom) || len(f.calls) > 0 {
			t.Errorf("%s: err %v, calls %q", name, err, f.calls)
		}
	}
	f := &fake{active: "DESKTOP-1", setErr: errors.New("renaming the computer needs an agent running as administrator")}
	err := run(&task.Run{}, f.open)
	if err == nil || !strings.Contains(err.Error(), "needs an agent running as administrator") || !strings.Contains(err.Error(), "rename the computer to MZ-BUILD") {
		t.Errorf("set error: %v", err)
	}
	if err := run(&task.Run{}, func() (host, error) { return nil, boom }); !errors.Is(err, boom) {
		t.Errorf("open error: %v", err)
	}
}

func TestValidNames(t *testing.T) {
	for _, n := range []string{"A", "a", "1a", "a1", "1-2", "MZ-BUILD-01", "mz-build-01", "MZ-BUILD-012345", "12345678901234a"} {
		if err := validName(n); err != nil {
			t.Errorf("validName(%q): %v", n, err)
		}
	}
}

// TestNotReady: an agent that cannot make the change, such as one that is not an administrator, fails before
// it, so the step reports no change; checkOnly still reports it.
func TestNotReady(t *testing.T) {
	task.Out = io.Discard
	t.Setenv("INPUT_NAME", "MZ-BUILD")
	notReady := errors.New("this change needs an agent running as administrator")
	f := &fake{active: "DESKTOP-1"}
	f.readyErr = notReady
	r := &task.Run{}
	if err := run(r, f.open); !errors.Is(err, notReady) || r.Changed || len(f.calls) > 0 {
		t.Errorf("err %v, changed %v, calls %q", err, r.Changed, f.calls)
	}
	r = &task.Run{CheckOnly: true}
	if err := run(r, f.open); err != nil || !r.Changed {
		t.Errorf("checkOnly: err %v, changed %v", err, r.Changed)
	}
}
