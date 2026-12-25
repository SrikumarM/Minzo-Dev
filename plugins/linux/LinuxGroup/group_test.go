// SPDX-License-Identifier: Apache-2.0

package main

import (
	"errors"
	"io"
	"os"
	"os/exec"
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
		{"force remove", map[string]string{"NAME": "web", "STATE": "absent", "FORCE": "true"}, false, "groupdel -f -- web", true},
		{"create with a shared id", map[string]string{"NAME": "app", "GID": "1001", "NONUNIQUE": "true"}, false, "groupadd -g 1001 -o -- app", true},
		{"change to a shared id", map[string]string{"NAME": "web", "GID": "0", "NONUNIQUE": "true"}, false, "groupmod -g 0 -o -- web", true},
		{"same id with nonUnique", map[string]string{"NAME": "web", "GID": "1001", "NONUNIQUE": "true"}, false, "", false},
		{"create in a range", map[string]string{"NAME": "app", "GIDMIN": "5000", "GIDMAX": "5999"}, false, "groupadd -K GID_MIN=5000 -K GID_MAX=5999 -- app", true},
		{"system group in a range", map[string]string{"NAME": "app", "SYSTEM": "true", "GIDMAX": "499"}, false, "groupadd -r -K SYS_GID_MAX=499 -- app", true},
		{"range ignored for an existing group", map[string]string{"NAME": "web", "GIDMIN": "5000"}, false, "", false},
		{"local create", map[string]string{"NAME": "app", "GID": "900", "LOCAL": "true"}, false, "lgroupadd -g 900 -- app", true},
		{"local change id", map[string]string{"NAME": "web", "GID": "2000", "LOCAL": "true"}, false, "lgroupmod -g 2000 -- web", true},
		{"local remove", map[string]string{"NAME": "web", "STATE": "absent", "LOCAL": "true"}, false, "lgroupdel -- web", true},
		{"local checkOnly", map[string]string{"NAME": "web", "STATE": "absent", "LOCAL": "true"}, true, "", true},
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
		{"nonUnique without gid", map[string]string{"NAME": "web", "NONUNIQUE": "true"}, "needs the input gid"},
		{"min above max", map[string]string{"NAME": "app", "GIDMIN": "6000", "GIDMAX": "5000"}, "more than gidMax"},
		{"local with force", map[string]string{"NAME": "web", "STATE": "absent", "LOCAL": "true", "FORCE": "true"}, "input local"},
		{"local with a range", map[string]string{"NAME": "app", "LOCAL": "true", "GIDMIN": "5000"}, "input local"},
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

// The tests run on fakes, so every tool is found unless a test says otherwise.
func init() { lookPath = func(name string) (string, error) { return "/usr/sbin/" + name, nil } }

func TestCommandFails(t *testing.T) {
	task.Out = io.Discard
	t.Setenv("INPUT_NAME", "app")
	boom := errors.New("groupadd: cannot lock /etc/group")
	err := run(&task.Run{}, fakeRoot(t), func(string, ...string) error { return boom })
	if !errors.Is(err, boom) {
		t.Errorf("err %v", err)
	}
}

// A missing tool (here the libuser tools of local) fails before the change is recorded: changed stays false.
func TestMissingTool(t *testing.T) {
	task.Out = io.Discard
	t.Setenv("INPUT_NAME", "app")
	t.Setenv("INPUT_LOCAL", "true")
	defer func(old func(string) (string, error)) { lookPath = old }(lookPath)
	lookPath = func(name string) (string, error) { return "", exec.ErrNotFound }
	f := &fake{}
	r := &task.Run{}
	err := run(r, fakeRoot(t), f.run)
	if err == nil || !strings.Contains(err.Error(), "lgroupadd is not on PATH") || r.Changed || len(f.calls) != 0 {
		t.Errorf("err %v, changed %v, calls %q", err, r.Changed, f.calls)
	}
	// checkOnly runs no tool, so it needs none.
	r = &task.Run{CheckOnly: true}
	if err := run(r, fakeRoot(t), f.run); err != nil || !r.Changed {
		t.Errorf("checkOnly: err %v, changed %v", err, r.Changed)
	}
}

func TestMissingGroupFile(t *testing.T) {
	task.Out = io.Discard
	t.Setenv("INPUT_NAME", "app")
	if err := run(&task.Run{}, t.TempDir(), (&fake{}).run); err == nil || !strings.Contains(err.Error(), "group file") {
		t.Errorf("err %v", err)
	}
}
