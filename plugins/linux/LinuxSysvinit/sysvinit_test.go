// SPDX-License-Identifier: Apache-2.0

package main

import (
	"errors"
	"io"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"minzo.dev/plugins/internal/task"
)

// fake is a machine with an init script, rc links and a process list under root. Its runner plays
// service, the script, update-rc.d and chkconfig, and records every call but status.
type fake struct {
	root      string
	running   bool
	status    int // status exit code; -1 means 0 or 3 from running
	tools     []string
	calls     []string
	slept     time.Duration
	failVerb  string
	noop      bool // update-rc.d and chkconfig succeed but change nothing
	daemonize []bool
}

// header is the start of the fake init script, as update-rc.d reads it.
const header = "#!/bin/sh\n### BEGIN INIT INFO\n# Provides: web\n# Default-Start:     2 3 4 5\n# Default-Stop: 0 1 6\n### END INIT INFO\n"

// newFake makes a machine where the script web exists, with links when linked is true (start in 2-5).
func newFake(t *testing.T, linked bool, tools ...string) *fake {
	f := &fake{root: t.TempDir(), status: -1, tools: tools}
	write(t, filepath.Join(f.root, "etc/init.d/web"), header, 0o755)
	for _, l := range allLevels {
		if err := os.MkdirAll(filepath.Join(f.root, "etc/rc"+string(l)+".d"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if linked {
		f.defaults("web")
	}
	if err := os.MkdirAll(filepath.Join(f.root, "proc"), 0o755); err != nil {
		t.Fatal(err)
	}
	return f
}

func write(t *testing.T, p, data string, mode os.FileMode) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(data), mode); err != nil {
		t.Fatal(err)
	}
}

func (f *fake) link(l, kind, name string) string {
	return filepath.Join(f.root, "etc/rc"+l+".d", kind+"01"+name)
}

// defaults adds the links an LSB header with Default-Start 2 3 4 5 and Default-Stop 0 1 6 asks for.
func (f *fake) defaults(name string) {
	for _, l := range "0123456" {
		kind := "K"
		if strings.ContainsRune("2345", l) {
			kind = "S"
		}
		os.WriteFile(f.link(string(l), kind, name), nil, 0o644)
	}
}

// flip turns links of name in levels (all with any link when none) to kind; false when none was there.
func (f *fake) flip(name, kind string, levels []string) bool {
	other := map[string]string{"S": "K", "K": "S"}[kind]
	if len(levels) == 0 {
		levels = bootLevels
	}
	any := false
	for _, l := range levels {
		if _, err := os.Stat(f.link(l, other, name)); err == nil {
			os.Rename(f.link(l, other, name), f.link(l, kind, name))
			any = true
		} else if _, err := os.Stat(f.link(l, kind, name)); err == nil {
			any = true
		}
	}
	return any
}

func (f *fake) look(name string) (string, error) {
	if slices.Contains(f.tools, name) {
		return "/usr/sbin/" + name, nil
	}
	return "", errors.New("not found")
}

func (f *fake) run(argv []string, daemonize bool) (int, error) {
	tool := filepath.Base(argv[0])
	verb := ""
	switch tool {
	case "service":
		verb = argv[2]
	case "web":
		verb = argv[1]
	}
	if verb == "status" {
		if f.status >= 0 {
			return f.status, nil
		}
		if f.running {
			return 0, nil
		}
		return 3, nil
	}
	f.calls = append(f.calls, strings.TrimPrefix(strings.Join(argv, " "), f.root))
	f.daemonize = append(f.daemonize, daemonize)
	if verb != "" && verb == f.failVerb {
		return 1, nil
	}
	switch verb {
	case "start":
		f.running = true
	case "stop":
		f.running = false
	case "reload":
	}
	if f.noop {
		return 0, nil
	}
	switch tool {
	case "update-rc.d":
		switch argv[2] {
		case "defaults":
			f.defaults(argv[1])
		case "enable", "disable":
			if !f.flip(argv[1], map[string]string{"enable": "S", "disable": "K"}[argv[2]], argv[3:]) {
				return 1, nil
			}
		}
	case "chkconfig":
		switch {
		case argv[1] == "--add":
			f.defaults(argv[2])
		case argv[1] == "--level":
			f.flip(argv[3], map[string]string{"on": "S", "off": "K"}[argv[4]], strings.Split(argv[2], ""))
		default:
			f.flip(argv[1], map[string]string{"on": "S", "off": "K"}[argv[2]], nil)
		}
	}
	return 0, nil
}

func (f *fake) system(root bool) *system {
	return &system{root: f.root, isRoot: root, self: 1, look: f.look, run: f.run, sleep: func(d time.Duration) { f.slept += d }}
}

func setInputs(t *testing.T, in map[string]string) {
	t.Setenv("INPUT_NAME", "web")
	t.Setenv("INPUT_SLEEP", "1")
	for k, v := range in {
		t.Setenv("INPUT_"+k, v)
	}
}

func TestRun(t *testing.T) {
	task.Out = io.Discard
	all := []string{"service", "update-rc.d"}
	tests := []struct {
		name      string
		running   bool
		linked    bool
		tools     []string
		in        map[string]string
		checkOnly bool
		calls     string
		changed   bool
	}{
		{"start a stopped service", false, true, all, map[string]string{"STATE": "started"}, false, "/usr/sbin/service web start", true},
		{"started is kept", true, true, all, map[string]string{"STATE": "started"}, false, "", false},
		{"checkOnly changes nothing", false, false, all, map[string]string{"STATE": "started", "ENABLED": "true"}, true, "", true},
		{"checkOnly kept is no change", true, true, all, map[string]string{"STATE": "started", "ENABLED": "true"}, true, "", false},
		{"stop a running service", true, true, all, map[string]string{"STATE": "stopped"}, false, "/usr/sbin/service web stop", true},
		{"stopped is kept", false, true, all, map[string]string{"STATE": "stopped"}, false, "", false},
		{"restart is stop, sleep, start", true, true, all, map[string]string{"STATE": "restarted"}, false, "/usr/sbin/service web stop|/usr/sbin/service web start", true},
		{"restart a stopped service starts it", false, true, all, map[string]string{"STATE": "restarted"}, false, "/usr/sbin/service web start", true},
		{"reload a running service", true, true, all, map[string]string{"STATE": "reloaded"}, false, "/usr/sbin/service web reload", true},
		{"reload starts a stopped service", false, true, all, map[string]string{"STATE": "reloaded"}, false, "/usr/sbin/service web start", true},
		{"arguments after the action", false, true, all, map[string]string{"STATE": "started", "ARGUMENTS": "--debug  x=1"}, false, "/usr/sbin/service web start --debug x=1", true},
		{"script without service", false, true, []string{"update-rc.d"}, map[string]string{"STATE": "started", "ARGUMENTS": "fast"}, false, "/etc/init.d/web start fast", true},
		{"enable a new script", false, false, all, map[string]string{"ENABLED": "true"}, false, "/usr/sbin/update-rc.d web defaults", true},
		{"enable some runlevels of a new script", false, false, all, map[string]string{"ENABLED": "true", "RUNLEVELS": "2,3"}, false, "/usr/sbin/update-rc.d web defaults|/usr/sbin/update-rc.d web enable 2 3", true},
		{"enabled is kept", false, true, all, map[string]string{"ENABLED": "true"}, false, "", false},
		{"enabled in given runlevels is kept", false, true, all, map[string]string{"ENABLED": "true", "RUNLEVELS": "35"}, false, "", false},
		{"disable", false, true, all, map[string]string{"ENABLED": "false"}, false, "/usr/sbin/update-rc.d web disable", true},
		{"disable one runlevel", false, true, all, map[string]string{"ENABLED": "false", "RUNLEVELS": "3"}, false, "/usr/sbin/update-rc.d web disable 3", true},
		{"disabled with no links is kept", false, false, all, map[string]string{"ENABLED": "false"}, false, "", false},
		{"disabled runlevel kept", false, true, all, map[string]string{"ENABLED": "false", "RUNLEVELS": "0,1,6"}, false, "", false},
		{"chkconfig enable a new script", false, false, []string{"chkconfig"}, map[string]string{"ENABLED": "true"}, false, "/usr/sbin/chkconfig --add web|/usr/sbin/chkconfig web on", true},
		{"chkconfig levels off", false, true, []string{"chkconfig"}, map[string]string{"ENABLED": "false", "RUNLEVELS": "3,5"}, false, "/usr/sbin/chkconfig --level 35 web off", true},
		{"chkconfig levels on", false, true, []string{"chkconfig"}, map[string]string{"ENABLED": "true", "RUNLEVELS": "1"}, false, "/usr/sbin/chkconfig --level 1 web on", true},
		{"enable then start", false, false, all, map[string]string{"ENABLED": "true", "STATE": "started"}, false, "/usr/sbin/update-rc.d web defaults|/usr/sbin/service web start", true},
		{"no tool needed when kept", false, true, nil, map[string]string{"ENABLED": "true"}, false, "", false},
		{"lower case s", false, true, all, map[string]string{"ENABLED": "false", "RUNLEVELS": "s"}, false, "", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			setInputs(t, tt.in)
			f := newFake(t, tt.linked, tt.tools...)
			f.running = tt.running
			r := &task.Run{CheckOnly: tt.checkOnly}
			if err := run(r, f.system(true)); err != nil {
				t.Fatal(err)
			}
			if got := strings.Join(f.calls, "|"); got != tt.calls || r.Changed != tt.changed {
				t.Errorf("calls %q changed %v, want %q %v", got, r.Changed, tt.calls, tt.changed)
			}
			if tt.in["STATE"] == "restarted" && tt.running && f.slept != time.Second {
				t.Errorf("slept %v", f.slept)
			}
			if tt.checkOnly || tt.in["STATE"] == "restarted" || tt.in["STATE"] == "reloaded" {
				return
			}
			f.calls = nil
			r = &task.Run{}
			if err := run(r, f.system(true)); err != nil || r.Changed || len(f.calls) != 0 {
				t.Errorf("second run: err %v changed %v calls %q", err, r.Changed, f.calls)
			}
		})
	}
}

// Without root a needed change fails before it is recorded, so the step does not report changed=true.
func TestNotRootIsNoChange(t *testing.T) {
	task.Out = io.Discard
	for _, in := range []map[string]string{{"ENABLED": "true"}, {"STATE": "started"}} {
		t.Run(strings.Join(slices.Collect(maps.Keys(in)), ","), func(t *testing.T) {
			setInputs(t, in)
			f := newFake(t, false, "service", "update-rc.d")
			r := &task.Run{}
			if err := run(r, f.system(false)); err == nil || !strings.Contains(err.Error(), "needs root") || r.Changed || len(f.calls) != 0 {
				t.Errorf("err %v changed %v calls %q", err, r.Changed, f.calls)
			}
		})
	}
}

func TestPattern(t *testing.T) {
	task.Out = io.Discard
	setInputs(t, map[string]string{"STATE": "started", "PATTERN": "webd --port 80"})
	f := newFake(t, true, "service")
	// status does not work; the pattern must be used.
	f.status = 4
	write(t, filepath.Join(f.root, "proc/1/cmdline"), "/task\x00webd --port 80", 0o644) // the task itself
	write(t, filepath.Join(f.root, "proc/self/cmdline"), "webd --port 80", 0o644)       // not a number
	write(t, filepath.Join(f.root, "proc/77/cmdline"), "/usr/bin/other", 0o644)
	r := &task.Run{}
	if err := run(r, f.system(true)); err != nil || !r.Changed || strings.Join(f.calls, "|") != "/usr/sbin/service web start" {
		t.Fatalf("err %v changed %v calls %q", err, r.Changed, f.calls)
	}
	write(t, filepath.Join(f.root, "proc/78/cmdline"), "/usr/sbin/webd\x00--port\x0080\x00", 0o644)
	f.calls = nil
	r = &task.Run{}
	var out strings.Builder
	task.Out = &out
	defer func() { task.Out = io.Discard }()
	if err := run(r, f.system(true)); err != nil || r.Changed || len(f.calls) != 0 {
		t.Errorf("second run: err %v changed %v calls %q", err, r.Changed, f.calls)
	}
	// The arguments of a process may hold a secret, so only its program is logged.
	if !strings.Contains(out.String(), "Process 78 matches the pattern: /usr/sbin/webd\n") || strings.Contains(out.String(), "--port") {
		t.Errorf("log:\n%s", out.String())
	}
}

func TestDaemonize(t *testing.T) {
	task.Out = io.Discard
	setInputs(t, map[string]string{"STATE": "restarted", "DAEMONIZE": "true", "SLEEP": "0"})
	f := newFake(t, true, "service")
	f.running = true
	if err := run(&task.Run{}, f.system(true)); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(f.daemonize, []bool{true, true}) || f.slept != 0 {
		t.Errorf("daemonize %v slept %v", f.daemonize, f.slept)
	}
}

func TestOutputs(t *testing.T) {
	var out strings.Builder
	task.Out = &out
	defer func() { task.Out = io.Discard }()
	setInputs(t, map[string]string{"STATE": "started", "ENABLED": "true"})
	f := newFake(t, false, "service", "update-rc.d")
	if err := run(&task.Run{}, f.system(true)); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"variable=running;isOutput=true]true\n", "variable=enabled;isOutput=true]true\n", "variable=runlevels;isOutput=true]2,3,4,5\n"} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("no %q in\n%s", want, out.String())
		}
	}
	// checkOnly reports the state as it is.
	out.Reset()
	g := newFake(t, false, "service", "update-rc.d")
	if err := run(&task.Run{CheckOnly: true}, g.system(false)); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"variable=running;isOutput=true]false\n", "variable=enabled;isOutput=true]false\n", "variable=runlevels;isOutput=true]\n"} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("checkOnly: no %q in\n%s", want, out.String())
		}
	}
}

func TestRunErrors(t *testing.T) {
	task.Out = io.Discard
	all := []string{"service", "update-rc.d"}
	tests := []struct {
		name   string
		tools  []string
		in     map[string]string
		root   bool
		setup  func(*fake)
		want   string
		called bool // the failing call is recorded
	}{
		{"no script", all, map[string]string{"NAME": "nope", "STATE": "started"}, true, nil, "no script in /etc/init.d", false},
		{"script not executable", all, map[string]string{"STATE": "started"}, true, func(f *fake) {
			os.Chmod(filepath.Join(f.root, "etc/init.d/web"), 0o644)
		}, "not executable", false},
		{"script is a folder", all, map[string]string{"STATE": "started"}, true, func(f *fake) {
			os.Remove(filepath.Join(f.root, "etc/init.d/web"))
			os.Mkdir(filepath.Join(f.root, "etc/init.d/web"), 0o755)
		}, "not a file", false},
		{"no boot tool", []string{"service"}, map[string]string{"ENABLED": "false", "STATE": "stopped"}, true, func(f *fake) { f.defaults("web"); f.running = true }, "update-rc.d or chkconfig", false},
		{"update-rc.d runlevel 1", all, map[string]string{"ENABLED": "true", "RUNLEVELS": "1"}, true, nil, "update-rc.d can only switch", false},
		{"chkconfig runlevel S", []string{"chkconfig"}, map[string]string{"ENABLED": "true", "RUNLEVELS": "S"}, true, nil, "chkconfig can only switch", false},
		{"status unknown", all, map[string]string{"STATE": "started"}, true, func(f *fake) { f.status = 4 }, "set the input pattern", false},
		{"not root", all, map[string]string{"STATE": "started"}, false, nil, "needs root: run the agent as root", false},
		{"not root enable", all, map[string]string{"ENABLED": "true"}, false, nil, "needs root", false},
		{"start fails", all, map[string]string{"STATE": "started"}, true, func(f *fake) { f.failVerb = "start" }, "web start exited with 1", true},
		{"links not made", all, map[string]string{"ENABLED": "false"}, true, func(f *fake) { f.defaults("web"); f.noop = true }, "still starts at boot in runlevels 2,3,4,5", true},
		{"runlevel not in the header", all, map[string]string{"ENABLED": "true", "RUNLEVELS": "S"}, true, nil, "does not list in Default-Start (2,3,4,5)", false},
		{"no header: update-rc.d decides", all, map[string]string{"ENABLED": "true", "RUNLEVELS": "S"}, true, func(f *fake) {
			write(t, filepath.Join(f.root, "etc/init.d/web"), "#!/bin/sh\n", 0o755)
		}, "update-rc.d web enable S exited with 1", true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			setInputs(t, tt.in)
			f := newFake(t, false, tt.tools...)
			if tt.setup != nil {
				tt.setup(f)
			}
			err := run(&task.Run{}, f.system(tt.root))
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("err %v, want %q", err, tt.want)
			}
			if (len(f.calls) != 0) != tt.called {
				t.Errorf("calls %q", f.calls)
			}
		})
	}
}

func TestRunnerError(t *testing.T) {
	task.Out = io.Discard
	setInputs(t, map[string]string{"STATE": "started"})
	f := newFake(t, true, "service")
	s := f.system(true)
	boom := errors.New("service is not on PATH")
	s.run = func([]string, bool) (int, error) { return 0, boom }
	if err := run(&task.Run{}, s); !errors.Is(err, boom) {
		t.Errorf("err %v", err)
	}
}

// The script found under /etc/rc.d/init.d (Red Hat) and links under /etc/rc.d/rcN.d count too.
func TestRedHatLayout(t *testing.T) {
	task.Out = io.Discard
	setInputs(t, map[string]string{"ENABLED": "true", "STATE": "started"})
	root := t.TempDir()
	write(t, filepath.Join(root, "etc/rc.d/init.d/web"), "#!/bin/sh\n", 0o755)
	write(t, filepath.Join(root, "etc/rc.d/rc3.d/S85web"), "", 0o644)
	f := &fake{root: root, status: -1}
	r := &task.Run{}
	if err := run(r, f.system(true)); err != nil || strings.Join(f.calls, "|") != "/etc/rc.d/init.d/web start" {
		t.Errorf("err %v calls %q", err, f.calls)
	}
}
