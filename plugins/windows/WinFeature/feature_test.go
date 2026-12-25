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

type fake struct {
	server   bool
	list     []feature
	restart  bool
	calls    []string
	opts     options
	readyErr error
}

func (f *fake) Ready() error             { return f.readyErr }
func (f *fake) Server() bool             { return f.server }
func (f *fake) Read() ([]feature, error) { return f.list, nil }
func (f *fake) Install(n []string, o options) (bool, error) {
	f.calls = append(f.calls, "install "+strings.Join(n, ","))
	f.opts = o
	return f.restart, nil
}
func (f *fake) Remove(n []string, o options) (bool, error) {
	f.calls = append(f.calls, "remove "+strings.Join(n, ","))
	f.opts = o
	return f.restart, nil
}

var serverList = []feature{
	{Name: "Web-Server", Installed: true, Sub: []string{"Web-WebServer"}},
	{Name: "Web-WebServer", Installed: true, Sub: []string{"Web-Http-Redirect"}},
	{Name: "Web-Http-Redirect", Installed: false},
	{Name: "Telnet-Client", Installed: false},
}

func TestRun(t *testing.T) {
	tests := []struct {
		name      string
		server    bool
		inputs    map[string]string
		checkOnly bool
		restart   bool
		calls     string
		changed   bool
		out       string
	}{
		{"install a missing feature", true, map[string]string{"NAMES": "telnet-client"}, false, false, "install Telnet-Client", true, "restartNeeded;isOutput=true]false"},
		{"installed is kept", true, map[string]string{"NAMES": "Web-Server", "STATE": "present"}, false, false, "", false, ""},
		{"a missing sub feature reinstalls the parent", true, map[string]string{"NAMES": "Web-Server", "INCLUDESUBFEATURES": "true"}, false, false, "install Web-Server", true, ""},
		{"only the missing ones", true, map[string]string{"NAMES": "Web-Server,Telnet-Client"}, false, false, "install Telnet-Client", true, ""},
		{"remove", true, map[string]string{"NAMES": "Web-Server", "STATE": "absent"}, false, true, "remove Web-Server", true, "restartNeeded;isOutput=true]true"},
		{"absent is kept", true, map[string]string{"NAMES": "Telnet-Client", "STATE": "absent"}, false, false, "", false, ""},
		{"checkOnly changes nothing", true, map[string]string{"NAMES": "Telnet-Client"}, true, false, "", true, "Would install Telnet-Client"},
		{"client enables", false, map[string]string{"NAMES": "Telnet-Client"}, false, false, "install Telnet-Client", true, "Changing: enable Telnet-Client"},
		{"client ignores sub features of the list", false, map[string]string{"NAMES": "Web-Server", "INCLUDESUBFEATURES": "true"}, false, false, "", false, ""},
		{"client ignores management tools", false, map[string]string{"NAMES": "Telnet-Client", "INCLUDEMANAGEMENTTOOLS": "true"}, false, false, "install Telnet-Client", true, "type=warning"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var out bytes.Buffer
			task.Out = &out
			for k, v := range tt.inputs {
				t.Setenv("INPUT_"+k, v)
			}
			f := &fake{server: tt.server, list: serverList, restart: tt.restart}
			r := &task.Run{CheckOnly: tt.checkOnly}
			if err := run(r, func() (features, error) { return f, nil }); err != nil {
				t.Fatal(err)
			}
			if got := strings.Join(f.calls, "|"); got != tt.calls || r.Changed != tt.changed {
				t.Errorf("calls %q changed %v, want %q %v", got, r.Changed, tt.calls, tt.changed)
			}
			if !strings.Contains(out.String(), tt.out) {
				t.Errorf("output %q lacks %q", out.String(), tt.out)
			}
			if !tt.server && f.opts.managementTools {
				t.Error("management tools passed on a client")
			}
		})
	}
}

func TestRunErrors(t *testing.T) {
	for want, in := range map[string]map[string]string{
		"names is required":    {},
		"not one of":           {"NAMES": "x", "STATE": "enabled"},
		"not true or false":    {"NAMES": "x", "INCLUDESUBFEATURES": "yes"},
		"does not exist on th": {"NAMES": "Nope"},
	} {
		t.Run(want, func(t *testing.T) {
			task.Out = &bytes.Buffer{}
			for k, v := range in {
				t.Setenv("INPUT_"+k, v)
			}
			err := run(&task.Run{}, func() (features, error) { return &fake{server: true, list: serverList}, nil })
			if err == nil || !strings.Contains(err.Error(), want) {
				t.Errorf("err %v, want %q", err, want)
			}
		})
	}
}

// TestNotReady: an agent that cannot make the change, such as one that is not an administrator, fails before
// it, so the step reports no change; checkOnly still reports it.
func TestNotReady(t *testing.T) {
	task.Out = io.Discard
	t.Setenv("INPUT_NAMES", "telnet-client")
	notReady := errors.New("this change needs an agent running as administrator")
	f := &fake{server: true, list: serverList}
	f.readyErr = notReady
	r := &task.Run{}
	if err := run(r, func() (features, error) { return f, nil }); !errors.Is(err, notReady) || r.Changed || len(f.calls) > 0 {
		t.Errorf("err %v, changed %v, calls %q", err, r.Changed, f.calls)
	}
	r = &task.Run{CheckOnly: true}
	if err := run(r, func() (features, error) { return f, nil }); err != nil || !r.Changed {
		t.Errorf("checkOnly: err %v, changed %v", err, r.Changed)
	}
}
