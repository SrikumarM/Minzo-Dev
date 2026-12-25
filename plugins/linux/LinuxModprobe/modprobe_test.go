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

// fake records every modprobe call and answers with err.
type fake struct {
	calls []string
	err   error
}

func (f *fake) run(args ...string) error {
	f.calls = append(f.calls, strings.Join(args, " "))
	return f.err
}

// fakeRoot is a machine with br_netfilter loaded and the built-in module unix.
func fakeRoot(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	for _, d := range []string{"proc", "sys/module/br_netfilter", "sys/module/unix", "etc"} {
		if err := os.MkdirAll(filepath.Join(root, d), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	mods := "br_netfilter 32768 0 - Live 0x0000000000000000\nbridge 311296 1 br_netfilter, Live 0x0000000000000000\n"
	if err := os.WriteFile(filepath.Join(root, "proc", "modules"), []byte(mods), 0o644); err != nil {
		t.Fatal(err)
	}
	return root
}

// The tests run on fakes, so modprobe is on PATH unless a test says otherwise.
func init() { hasModprobe = func() bool { return true } }

func asRoot(t *testing.T, uid int) {
	old := geteuid
	geteuid = func() int { return uid }
	t.Cleanup(func() { geteuid = old })
}

func readFile(t *testing.T, root, rel string) string {
	data, err := os.ReadFile(filepath.Join(root, rel))
	if errors.Is(err, os.ErrNotExist) {
		return "<none>"
	} else if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func writeFile(t *testing.T, root, rel, content string) {
	p := filepath.Join(root, rel)
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

const (
	loadConf = "etc/modules-load.d/dummy.conf"
	optsConf = "etc/modprobe.d/dummy.conf"
)

func TestRun(t *testing.T) {
	task.Out = io.Discard
	tests := []struct {
		name       string
		inputs     map[string]string
		files      map[string]string // before the run
		checkOnly  bool
		calls      string
		changed    bool
		load, opts string // after the run
	}{
		{"load a module", map[string]string{"NAME": "dummy"}, nil, false, "-- dummy", true, "<none>", "<none>"},
		{"load with params", map[string]string{"NAME": "dummy", "PARAMS": "numdummies=2  a-b=-1"}, nil, false, "-- dummy numdummies=2 a-b=-1", true, "<none>", "<none>"},
		{"dash name loads the underscore name", map[string]string{"NAME": "du-mmy"}, nil, false, "-- du_mmy", true, "<none>", "<none>"},
		{"loaded is kept", map[string]string{"NAME": "br_netfilter", "STATE": "present"}, nil, false, "", false, "<none>", "<none>"},
		{"loaded, dash spelling", map[string]string{"NAME": "br-netfilter"}, nil, false, "", false, "<none>", "<none>"},
		{"loaded with params is not reloaded", map[string]string{"NAME": "br_netfilter", "PARAMS": "x=1"}, nil, false, "", false, "<none>", "<none>"},
		{"built-in counts as loaded", map[string]string{"NAME": "unix"}, nil, false, "", false, "<none>", "<none>"},
		{"unload", map[string]string{"NAME": "br_netfilter", "STATE": "absent"}, nil, false, "-r -- br_netfilter", true, "<none>", "<none>"},
		{"not loaded is kept", map[string]string{"NAME": "dummy", "STATE": "absent"}, nil, false, "", false, "<none>", "<none>"},
		{"checkOnly load", map[string]string{"NAME": "dummy", "PERSISTENT": "present", "PARAMS": "n=1"}, nil, true, "", true, "<none>", "<none>"},
		{"checkOnly unload", map[string]string{"NAME": "br_netfilter", "STATE": "absent", "PERSISTENT": "absent"}, nil, true, "", true, "<none>", "<none>"},
		{"persist with params", map[string]string{"NAME": "dummy", "PERSISTENT": "present", "PARAMS": "n=1 m=x,y"}, nil, false, "-- dummy n=1 m=x,y", true, "dummy\n", "options dummy n=1 m=x,y\n"},
		{"persist without params keeps the options file", map[string]string{"NAME": "dummy", "PERSISTENT": "present"},
			map[string]string{optsConf: "options dummy old=1\n"}, false, "-- dummy", true, "dummy\n", "options dummy old=1\n"},
		{"persist fixes a changed file", map[string]string{"NAME": "dummy", "PERSISTENT": "present", "PARAMS": "n=2"},
			map[string]string{loadConf: "# mine\ndummy\n", optsConf: "options dummy n=1\n"}, false, "-- dummy n=2", true, "dummy\n", "options dummy n=2\n"},
		{"persist already right", map[string]string{"NAME": "unix", "PERSISTENT": "present", "PARAMS": "n=1"},
			map[string]string{"etc/modules-load.d/unix.conf": "unix\n", "etc/modprobe.d/unix.conf": "options unix n=1\n"}, false, "", false, "<none>", "<none>"},
		{"disabled touches no file", map[string]string{"NAME": "dummy", "PERSISTENT": "disabled", "PARAMS": "n=1"},
			map[string]string{loadConf: "other\n"}, false, "-- dummy n=1", true, "other\n", "<none>"},
		{"persistent absent removes both", map[string]string{"NAME": "dummy", "STATE": "absent", "PERSISTENT": "absent"},
			map[string]string{loadConf: "dummy\n", optsConf: "options dummy n=1\n"}, false, "", true, "<none>", "<none>"},
		{"persistent absent, files gone", map[string]string{"NAME": "dummy", "STATE": "absent", "PERSISTENT": "absent"}, nil, false, "", false, "<none>", "<none>"},
		{"loaded now, not at boot", map[string]string{"NAME": "dummy", "PERSISTENT": "absent"},
			map[string]string{loadConf: "dummy\n"}, false, "-- dummy", true, "<none>", "<none>"},
		{"checkOnly leaves files", map[string]string{"NAME": "dummy", "STATE": "absent", "PERSISTENT": "absent"},
			map[string]string{loadConf: "dummy\n"}, true, "", true, "dummy\n", "<none>"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			asRoot(t, 0)
			root := fakeRoot(t)
			for k, v := range tt.files {
				writeFile(t, root, k, v)
			}
			for k, v := range tt.inputs {
				t.Setenv("INPUT_"+k, v)
			}
			f := &fake{}
			r := &task.Run{CheckOnly: tt.checkOnly}
			if err := run(r, root, f.run); err != nil {
				t.Fatal(err)
			}
			if got := strings.Join(f.calls, "|"); got != tt.calls || r.Changed != tt.changed {
				t.Errorf("calls %q changed %v, want %q %v", got, r.Changed, tt.calls, tt.changed)
			}
			if got := readFile(t, root, loadConf); got != tt.load {
				t.Errorf("modules-load.d file %q, want %q", got, tt.load)
			}
			if got := readFile(t, root, optsConf); got != tt.opts {
				t.Errorf("modprobe.d file %q, want %q", got, tt.opts)
			}
		})
	}
}

// A second identical run changes nothing.
func TestSecondRun(t *testing.T) {
	task.Out = io.Discard
	asRoot(t, 0)
	root := fakeRoot(t)
	t.Setenv("INPUT_NAME", "unix")
	t.Setenv("INPUT_PERSISTENT", "present")
	t.Setenv("INPUT_PARAMS", "a=1")
	for i, want := range []bool{true, false} {
		r := &task.Run{}
		if err := run(r, root, (&fake{}).run); err != nil || r.Changed != want {
			t.Errorf("run %d: changed %v err %v, want %v", i+1, r.Changed, err, want)
		}
	}
}

func TestRunErrors(t *testing.T) {
	task.Out = io.Discard
	asRoot(t, 0)
	tests := []struct {
		name   string
		inputs map[string]string
		want   string
	}{
		{"built-in cannot be unloaded", map[string]string{"NAME": "unix", "STATE": "absent"}, "built into the kernel"},
		{"absent with params", map[string]string{"NAME": "dummy", "STATE": "absent", "PARAMS": "a=1"}, "input params"},
		{"absent and persistent present", map[string]string{"NAME": "dummy", "STATE": "absent", "PERSISTENT": "present"}, "conflict"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			for k, v := range tt.inputs {
				t.Setenv("INPUT_"+k, v)
			}
			f := &fake{}
			r := &task.Run{}
			err := run(r, fakeRoot(t), f.run)
			if err == nil || !strings.Contains(err.Error(), tt.want) || len(f.calls) != 0 || r.Changed {
				t.Errorf("err %v, calls %q; want an error with %q and no calls", err, f.calls, tt.want)
			}
		})
	}
}

func TestNoProcModules(t *testing.T) {
	task.Out = io.Discard
	root := fakeRoot(t)
	os.Remove(filepath.Join(root, "proc", "modules"))
	t.Setenv("INPUT_NAME", "dummy")
	if err := run(&task.Run{}, root, (&fake{}).run); err == nil || !strings.Contains(err.Error(), "/proc") {
		t.Errorf("err %v", err)
	}
}

// Without root a real change fails before it starts; checkOnly needs no root.
func TestNeedsRoot(t *testing.T) {
	task.Out = io.Discard
	asRoot(t, 1000)
	for _, in := range []map[string]string{
		{"NAME": "dummy"},
		{"NAME": "br_netfilter", "STATE": "absent"},
		{"NAME": "unix", "PERSISTENT": "present"},
	} {
		root := fakeRoot(t)
		for k, v := range in {
			t.Setenv("INPUT_"+k, v)
		}
		f := &fake{}
		r := &task.Run{}
		if err := run(r, root, f.run); err == nil || !strings.Contains(err.Error(), "needs root") || len(f.calls) != 0 {
			t.Errorf("%v: err %v calls %q", in, err, f.calls)
		}
		if got := readFile(t, root, "etc/modules-load.d/unix.conf"); got != "<none>" {
			t.Errorf("%v: wrote %q", in, got)
		}
		r = &task.Run{CheckOnly: true}
		if err := run(r, root, f.run); err != nil || !r.Changed {
			t.Errorf("%v checkOnly: err %v changed %v", in, err, r.Changed)
		}
		for k := range in {
			os.Unsetenv("INPUT_" + k)
		}
	}
}

// Without root or without modprobe the load fails before r.Change: nothing ran, and changed stays false.
func TestNotReadyIsNoChange(t *testing.T) {
	task.Out = io.Discard
	defer func() { hasModprobe = func() bool { return true } }()
	for _, tt := range []struct {
		name string
		uid  int
		has  bool
		want string
	}{{"not root", 1000, true, "needs root"}, {"no modprobe", 0, false, "modprobe is not on PATH"}} {
		t.Run(tt.name, func(t *testing.T) {
			asRoot(t, tt.uid)
			hasModprobe = func() bool { return tt.has }
			t.Setenv("INPUT_NAME", "dummy")
			f := &fake{}
			r := &task.Run{}
			if err := run(r, fakeRoot(t), f.run); err == nil || !strings.Contains(err.Error(), tt.want) || r.Changed || len(f.calls) != 0 {
				t.Errorf("err %v, changed %v, calls %q", err, r.Changed, f.calls)
			}
		})
	}
}

func TestModprobeFails(t *testing.T) {
	task.Out = io.Discard
	asRoot(t, 0)
	root := fakeRoot(t)
	t.Setenv("INPUT_NAME", "dummy")
	t.Setenv("INPUT_PERSISTENT", "present")
	boom := errors.New("modprobe is not on PATH")
	if err := run(&task.Run{}, root, (&fake{err: boom}).run); !errors.Is(err, boom) {
		t.Errorf("err %v", err)
	}
	if got := readFile(t, root, loadConf); got != "<none>" {
		t.Errorf("boot file written after a failed load: %q", got)
	}
}
