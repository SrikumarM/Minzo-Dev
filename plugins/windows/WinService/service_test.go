// SPDX-License-Identifier: Apache-2.0

package main

import (
	"io"
	"strings"
	"testing"
	"time"

	"minzo.dev/plugins/internal/task"
)

type fake struct {
	state, mode string
	calls       []string
	timeout     time.Duration
}

func (f *fake) Status() (string, string, error) { return f.state, f.mode, nil }
func (f *fake) SetStartMode(m string) error     { f.calls = append(f.calls, "mode "+m); return nil }
func (f *fake) Start() error                    { f.calls = append(f.calls, "start"); return nil }
func (f *fake) Stop() error                     { f.calls = append(f.calls, "stop"); return nil }
func (f *fake) Continue() error                 { f.calls = append(f.calls, "continue"); return nil }
func (f *fake) Close()                          {}

func TestRun(t *testing.T) {
	task.Out = io.Discard
	tests := []struct {
		name, state, mode string
		inputs            map[string]string
		checkOnly         bool
		calls             string
		changed           bool
	}{
		{"start a stopped service", "stopped", "manual", map[string]string{"STATE": "started"}, false, "start", true},
		{"started is kept", "running", "auto", map[string]string{"STATE": "started", "STARTMODE": "auto"}, false, "", false},
		{"continue a paused service", "paused", "auto", map[string]string{"STATE": "started"}, false, "continue", true},
		{"stop", "running", "auto", map[string]string{"STATE": "stopped"}, false, "stop", true},
		{"stop a paused service", "paused", "auto", map[string]string{"STATE": "stopped"}, false, "stop", true},
		{"stopped is kept", "stopped", "auto", map[string]string{"STATE": "stopped"}, false, "", false},
		{"restart", "running", "auto", map[string]string{"STATE": "restarted"}, false, "stop|start", true},
		{"restart a stopped service starts it", "stopped", "auto", map[string]string{"STATE": "restarted"}, false, "start", true},
		{"start mode before state", "running", "auto", map[string]string{"STATE": "stopped", "STARTMODE": "disabled"}, false, "mode disabled|stop", true},
		{"auto to delayed", "running", "auto", map[string]string{"STARTMODE": "delayed"}, false, "mode delayed", true},
		{"checkOnly changes nothing", "stopped", "manual", map[string]string{"STATE": "started", "STARTMODE": "auto"}, true, "", true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Setenv("INPUT_NAME", "Spooler")
			for k, v := range tt.inputs {
				t.Setenv("INPUT_"+k, v)
			}
			f := &fake{state: tt.state, mode: tt.mode}
			r := &task.Run{CheckOnly: tt.checkOnly}
			err := run(r, func(name string, timeout time.Duration, readOnly bool) (service, error) {
				if readOnly != tt.checkOnly {
					t.Error("readOnly differs from checkOnly")
				}
				f.timeout = timeout
				return f, nil
			})
			if err != nil {
				t.Fatal(err)
			}
			if got := strings.Join(f.calls, "|"); got != tt.calls || r.Changed != tt.changed || f.timeout != time.Minute {
				t.Errorf("calls %q changed %v timeout %s, want %q %v 1m", got, r.Changed, f.timeout, tt.calls, tt.changed)
			}
		})
	}
}

func TestRunErrors(t *testing.T) {
	task.Out = io.Discard
	for in, want := range map[string]map[string]string{
		"name is required": {},
		"not one of":       {"NAME": "x", "STATE": "paused"},
		"1 second or more": {"NAME": "x", "TIMEOUT": "0"},
		"not an integer":   {"NAME": "x", "TIMEOUT": "soon"},
	} {
		t.Run(in, func(t *testing.T) {
			for k, v := range want {
				t.Setenv("INPUT_"+k, v)
			}
			err := run(&task.Run{}, func(string, time.Duration, bool) (service, error) { t.Fatal("opened"); return nil, nil })
			if err == nil || !strings.Contains(err.Error(), in) {
				t.Errorf("err %v, want %q", err, in)
			}
		})
	}
}
