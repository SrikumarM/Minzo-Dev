// SPDX-License-Identifier: Apache-2.0

package main

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"minzo.dev/plugins/internal/task"
)

// fakeRoot writes a group file under a temp root.
func fakeRoot(t *testing.T) string {
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "etc"), 0o755); err != nil {
		t.Fatal(err)
	}
	group := "root:x:0:\nweb:x:1001:alice,bob\n"
	if err := os.WriteFile(filepath.Join(root, "etc", "group"), []byte(group), 0o644); err != nil {
		t.Fatal(err)
	}
	return root
}

// fake records every command.
type fake struct{ calls []string }

func (f *fake) run(name string, args ...string) error {
	f.calls = append(f.calls, name+" "+strings.Join(args, " "))
	return nil
}

func TestRun(t *testing.T) {
	task.Out = io.Discard
	tests := []struct {
		name      string
		inputs    map[string]string
		checkOnly bool
		calls     string
		changed   bool
	}{
		{"exists, nothing asked", map[string]string{"NAME": "web"}, false, "", false},
		{"exists with the same id", map[string]string{"NAME": "web", "GID": "1001"}, false, "", false},
		{"change the id", map[string]string{"NAME": "web", "GID": "2000"}, false, "groupmod -g 2000 -- web", true},
		{"create", map[string]string{"NAME": "app"}, false, "groupadd -- app", true},
		{"create a system group with an id", map[string]string{"NAME": "app", "GID": "900", "SYSTEM": "true"}, false, "groupadd -g 900 -r -- app", true},
		{"checkOnly changes nothing", map[string]string{"NAME": "app"}, true, "", true},
		{"remove", map[string]string{"NAME": "web", "STATE": "absent"}, false, "groupdel -- web", true},
		{"already absent", map[string]string{"NAME": "app", "STATE": "absent"}, false, "", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			for k, v := range tt.inputs {
				t.Setenv("INPUT_"+k, v)
			}
			f := &fake{}
			r := &task.Run{CheckOnly: tt.checkOnly}
			if err := run(r, fakeRoot(t), f.run); err != nil {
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
		name   string
		inputs map[string]string
		want   string
	}{
		{"name required", map[string]string{}, "name is required"},
		{"name like an option", map[string]string{"NAME": "-r"}, "not valid"},
		{"bad state", map[string]string{"NAME": "web", "STATE": "gone"}, "not one of"},
		{"bad gid", map[string]string{"NAME": "web", "GID": "abc"}, "not an integer"},
		{"negative gid", map[string]string{"NAME": "web", "GID": "-5"}, "0 or more"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			for k, v := range tt.inputs {
				t.Setenv("INPUT_"+k, v)
			}
			f := &fake{}
			err := run(&task.Run{}, fakeRoot(t), f.run)
			if err == nil || !strings.Contains(err.Error(), tt.want) || len(f.calls) != 0 {
				t.Errorf("err %v, calls %q; want an error with %q and no calls", err, f.calls, tt.want)
			}
		})
	}
}

func TestMissingTool(t *testing.T) {
	task.Out = io.Discard
	t.Setenv("INPUT_NAME", "app")
	boom := errors.New("groupadd is not on PATH")
	err := run(&task.Run{}, fakeRoot(t), func(string, ...string) error { return boom })
	if !errors.Is(err, boom) {
		t.Errorf("err %v", err)
	}
}

func TestMissingGroupFile(t *testing.T) {
	task.Out = io.Discard
	t.Setenv("INPUT_NAME", "app")
	if err := run(&task.Run{}, t.TempDir(), (&fake{}).run); err == nil || !strings.Contains(err.Error(), "group file") {
		t.Errorf("err %v", err)
	}
}
