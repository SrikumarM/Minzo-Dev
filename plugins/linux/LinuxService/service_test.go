// SPDX-License-Identifier: Apache-2.0

package main

import (
	"errors"
	"io"
	"strings"
	"testing"

	"minzo.dev/plugins/internal/task"
)

// fake answers systemctl show with the given states and records every other call.
type fake struct {
	load, active, file string
	calls              []string
}

func (f *fake) run(args ...string) (string, error) {
	if args[0] == "show" {
		return "LoadState=" + f.load + "\nActiveState=" + f.active + "\nUnitFileState=" + f.file + "\n", nil
	}
	f.calls = append(f.calls, strings.Join(args, " "))
	return "", nil
}

func TestRun(t *testing.T) {
	task.Out = io.Discard
	tests := []struct {
		name, active, file string
		inputs             map[string]string
		checkOnly          bool
		calls              string
		changed            bool
	}{
		{"start a stopped unit", "inactive", "enabled", map[string]string{"STATE": "started"}, false, "start -- web", true},
		{"started is kept", "active", "enabled", map[string]string{"STATE": "started"}, false, "", false},
		{"checkOnly changes nothing", "inactive", "disabled", map[string]string{"STATE": "started", "ENABLED": "true"}, true, "", true},
		{"stop a running unit", "active", "enabled", map[string]string{"STATE": "stopped"}, false, "stop -- web", true},
		{"stopped is kept", "failed", "enabled", map[string]string{"STATE": "stopped"}, false, "", false},
		{"restart always", "active", "enabled", map[string]string{"STATE": "restarted"}, false, "restart -- web", true},
		{"reload a running unit", "active", "enabled", map[string]string{"STATE": "reloaded"}, false, "reload -- web", true},
		{"reload starts a stopped unit", "inactive", "enabled", map[string]string{"STATE": "reloaded"}, false, "start -- web", true},
		{"enable", "active", "disabled", map[string]string{"ENABLED": "true"}, false, "enable -- web", true},
		{"enabled is kept", "active", "enabled", map[string]string{"ENABLED": "true"}, false, "", false},
		{"static counts as enabled", "active", "static", map[string]string{"ENABLED": "true"}, false, "", false},
		{"disable", "active", "enabled", map[string]string{"ENABLED": "false"}, false, "disable -- web", true},
		{"daemon reload first, not a change", "active", "enabled", map[string]string{"DAEMONRELOAD": "true"}, false, "daemon-reload", false},
		{"enable then start", "inactive", "disabled", map[string]string{"STATE": "started", "ENABLED": "true"}, false, "enable -- web|start -- web", true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Setenv("INPUT_NAME", "web")
			for k, v := range tt.inputs {
				t.Setenv("INPUT_"+k, v)
			}
			f := &fake{load: "loaded", active: tt.active, file: tt.file}
			r := &task.Run{CheckOnly: tt.checkOnly}
			if err := run(r, f.run); err != nil {
				t.Fatal(err)
			}
			if got := strings.Join(f.calls, "|"); got != tt.calls || r.Changed != tt.changed {
				t.Errorf("calls %q changed %v, want %q %v", got, r.Changed, tt.calls, tt.changed)
			}
		})
	}
}

func TestRunErrors(t *testing.T) {
	task.Out = io.Discard
	tests := []struct {
		name, load, file string
		inputs           map[string]string
		want             string
	}{
		{"missing unit", "not-found", "", map[string]string{"NAME": "nope"}, "does not exist"},
		{"name required", "loaded", "enabled", map[string]string{}, "name is required"},
		{"bad state", "loaded", "enabled", map[string]string{"NAME": "web", "STATE": "paused"}, "not one of"},
		{"static cannot be disabled", "loaded", "static", map[string]string{"NAME": "web", "ENABLED": "false"}, "cannot change"},
		{"masked cannot be enabled", "loaded", "masked", map[string]string{"NAME": "web", "ENABLED": "true"}, "cannot change"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			for k, v := range tt.inputs {
				t.Setenv("INPUT_"+k, v)
			}
			f := &fake{load: tt.load, active: "inactive", file: tt.file}
			err := run(&task.Run{}, f.run)
			if err == nil || !strings.Contains(err.Error(), tt.want) || len(f.calls) != 0 {
				t.Errorf("err %v, calls %q; want an error with %q and no calls", err, f.calls, tt.want)
			}
		})
	}
}

func TestRunnerError(t *testing.T) {
	task.Out = io.Discard
	t.Setenv("INPUT_NAME", "web")
	boom := errors.New("systemctl is not on PATH")
	if err := run(&task.Run{}, func(...string) (string, error) { return "", boom }); !errors.Is(err, boom) {
		t.Errorf("err %v", err)
	}
}
