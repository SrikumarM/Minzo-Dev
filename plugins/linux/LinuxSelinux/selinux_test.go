// SPDX-License-Identifier: Apache-2.0

package main

import (
	"bytes"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"minzo.dev/plugins/internal/task"
)

// fake is a machine with SELinux: mode is what getenforce says ("" when it is missing), bools what
// getsebool -a lists (nil when it is missing). It records setenforce and setsebool and applies them.
type fake struct {
	mode  string
	bools map[string]bool
	calls []string
}

func (f *fake) run(name string, args ...string) (string, error) {
	notFound := &exec.Error{Name: name, Err: exec.ErrNotFound}
	switch name {
	case "getenforce":
		if f.mode == "" {
			return "", notFound
		}
		return f.mode + "\n", nil
	case "getsebool":
		if f.bools == nil {
			return "", notFound
		}
		var b strings.Builder
		for k, v := range f.bools {
			b.WriteString(k + " --> " + map[bool]string{true: "on", false: "off"}[v] + "\n")
		}
		return b.String(), nil
	}
	f.calls = append(f.calls, name+" "+strings.Join(args, " "))
	switch name {
	case "setenforce":
		f.mode = map[string]string{"1": "Enforcing", "0": "Permissive"}[args[0]]
	case "setsebool":
		for _, a := range args {
			if k, v, ok := strings.Cut(a, "="); ok {
				f.bools[k] = v == "on"
			}
		}
	}
	return "", nil
}

const config = "# SELinux config\nSELINUX=enforcing\nSELINUXTYPE=targeted\n"

// machine makes a temp folder with the config file, the policies targeted and mls, and sets configFile.
func machine(t *testing.T, content string) string {
	t.Helper()
	dir := t.TempDir()
	for _, p := range []string{"targeted", "mls"} {
		if err := os.Mkdir(filepath.Join(dir, p), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	path := filepath.Join(dir, "config")
	if content != "" {
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("INPUT_CONFIGFILE", path)
	return path
}

func read(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		t.Fatal(err)
	}
	return string(data)
}

func TestRun(t *testing.T) {
	tests := []struct {
		name, mode, config string
		bools              map[string]bool
		inputs             map[string]string
		checkOnly          bool
		calls, want        string // want is the config after the run
		changed, restart   bool
	}{
		{"enforcing is kept", "Enforcing", config, nil, map[string]string{"STATE": "enforcing"}, false,
			"", config, false, false},
		{"mode in other case is kept", "Enforcing", "SELINUX=Enforcing\n", nil, map[string]string{"STATE": "enforcing"}, false,
			"", "SELINUX=Enforcing\n", false, false},
		{"to permissive at once", "Enforcing", config, nil, map[string]string{"STATE": "permissive"}, false,
			"setenforce 0", "# SELinux config\nSELINUX=permissive\nSELINUXTYPE=targeted\n", true, false},
		{"to enforcing at once", "Permissive", "SELINUX=permissive\n", nil, map[string]string{"STATE": "enforcing"}, false,
			"setenforce 1", "SELINUX=enforcing\n", true, false},
		{"only the running mode differs", "Permissive", config, nil, map[string]string{"STATE": "enforcing"}, false,
			"setenforce 1", config, true, false},
		{"only the config differs", "Permissive", config, nil, map[string]string{"STATE": "permissive"}, false,
			"", "# SELinux config\nSELINUX=permissive\nSELINUXTYPE=targeted\n", true, false},
		{"to disabled needs a restart", "Enforcing", config, nil, map[string]string{"STATE": "disabled"}, false,
			"", "# SELinux config\nSELINUX=disabled\nSELINUXTYPE=targeted\n", true, true},
		{"disabled written, restart still needed", "Enforcing", "SELINUX=disabled\n", nil, map[string]string{"STATE": "disabled"}, false,
			"", "SELINUX=disabled\n", false, true},
		{"from disabled needs a restart", "Disabled", "SELINUX=disabled\n", nil, map[string]string{"STATE": "enforcing"}, false,
			"", "SELINUX=enforcing\n", true, true},
		{"disabled is kept", "Disabled", "SELINUX=disabled\n", nil, map[string]string{"STATE": "disabled"}, false,
			"", "SELINUX=disabled\n", false, false},
		{"missing SELINUX line is added", "Permissive", "# empty\n", nil, map[string]string{"STATE": "permissive"}, false,
			"", "# empty\nSELINUX=permissive\n", true, false},
		{"commented line is left", "Permissive", "#SELINUX=enforcing\nSELINUX=permissive\n", nil, map[string]string{"STATE": "permissive"}, false,
			"", "#SELINUX=enforcing\nSELINUX=permissive\n", false, false},
		{"CRLF kept", "Enforcing", "SELINUX=enforcing\r\n", nil, map[string]string{"STATE": "permissive"}, false,
			"setenforce 0", "SELINUX=permissive\r\n", true, false},
		{"policy changed", "", config, nil, map[string]string{"POLICY": "mls"}, false,
			"", "# SELinux config\nSELINUX=enforcing\nSELINUXTYPE=mls\n", true, true},
		{"policy kept", "", config, nil, map[string]string{"POLICY": "targeted"}, false,
			"", config, false, false},
		{"policy while disabled needs no restart", "Disabled", "SELINUX=disabled\nSELINUXTYPE=targeted\n", nil,
			map[string]string{"STATE": "disabled", "POLICY": "mls"}, false,
			"", "SELINUX=disabled\nSELINUXTYPE=mls\n", true, false},
		{"checkOnly changes nothing", "Enforcing", config, map[string]bool{"a": false},
			map[string]string{"STATE": "permissive", "POLICY": "mls", "BOOLEANS": "a=on"}, true,
			"", config, true, true},
		{"boolean set persistent", "Enforcing", "", map[string]bool{"a": false, "b": true}, map[string]string{"BOOLEANS": "a=on\nb=on"}, false,
			"setsebool -P -- a=on", "", true, false},
		{"booleans with commas and case", "Enforcing", "", map[string]bool{"a": false, "b": true}, map[string]string{"BOOLEANS": " a = ON , b=Off "}, false,
			"setsebool -P -- a=on b=off", "", true, false},
		{"boolean set until restart", "Permissive", "", map[string]bool{"a": true}, map[string]string{"BOOLEANS": "a=off", "PERSISTENT": "false"}, false,
			"setsebool -- a=off", "", true, false},
		{"booleans kept", "Enforcing", "", map[string]bool{"a": true, "b": false}, map[string]string{"BOOLEANS": "a=on\n\nb=off\n"}, false,
			"", "", false, false},
		{"all at once", "Enforcing", config, map[string]bool{"a": false},
			map[string]string{"STATE": "permissive", "POLICY": "mls", "BOOLEANS": "a=on"}, false,
			"setenforce 0|setsebool -P -- a=on", "# SELinux config\nSELINUX=permissive\nSELINUXTYPE=mls\n", true, true},
		{"no tools, disabled, no config", "", "", nil, map[string]string{"STATE": "disabled"}, false,
			"", "", false, false},
		{"no tools, disabled in config", "", "SELINUX=disabled\n", nil, map[string]string{"STATE": "disabled"}, false,
			"", "SELINUX=disabled\n", false, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var out bytes.Buffer
			task.Out = &out
			path := machine(t, tt.config)
			for k, v := range tt.inputs {
				t.Setenv("INPUT_"+k, v)
			}
			f := &fake{mode: tt.mode, bools: tt.bools}
			r := &task.Run{CheckOnly: tt.checkOnly}
			if err := run(r, f.run, true); err != nil {
				t.Fatal(err)
			}
			if got := strings.Join(f.calls, "|"); got != tt.calls || r.Changed != tt.changed {
				t.Errorf("calls %q changed %v, want %q %v", got, r.Changed, tt.calls, tt.changed)
			}
			if got := read(t, path); got != tt.want {
				t.Errorf("config %q, want %q", got, tt.want)
			}
			if want := "variable=restartNeeded;isOutput=true]" + map[bool]string{true: "true", false: "false"}[tt.restart]; !strings.Contains(out.String(), want) {
				t.Errorf("output %q, want %q", out.String(), want)
			}
			if tt.checkOnly && !strings.Contains(out.String(), "Would ") {
				t.Errorf("checkOnly logged no Would: %q", out.String())
			}
			// A second identical run on the changed machine changes nothing (checkOnly left it as it was).
			if !tt.checkOnly {
				f.calls = nil
				r2 := &task.Run{}
				if err := run(r2, f.run, true); err != nil || r2.Changed || len(f.calls) != 0 {
					t.Errorf("second run: err %v changed %v calls %q", err, r2.Changed, f.calls)
				}
			}
		})
	}
}

func TestRunErrors(t *testing.T) {
	task.Out = io.Discard
	tests := []struct {
		name, mode, config string
		bools              map[string]bool
		inputs             map[string]string
		root               bool
		want               string
	}{
		{"nothing asked", "Enforcing", config, nil, map[string]string{}, true, "nothing to do"},
		{"no tools, enforcing", "", config, nil, map[string]string{"STATE": "enforcing"}, true, "getenforce is not on PATH"},
		{"no tools, booleans", "", config, nil, map[string]string{"BOOLEANS": "a=on"}, true, "getenforce is not on PATH"},
		{"no tools, disabled but config says enforcing", "", config, nil, map[string]string{"STATE": "disabled"}, true, "getenforce is not on PATH"},
		{"no getsebool", "Enforcing", config, nil, map[string]string{"BOOLEANS": "a=on"}, true, "getsebool"},
		{"booleans while disabled", "Disabled", config, map[string]bool{"a": true}, map[string]string{"BOOLEANS": "a=on"}, true, "SELinux is disabled"},
		{"unknown boolean", "Enforcing", config, map[string]bool{"a": true}, map[string]string{"BOOLEANS": "a=on\nnope=on"}, true, "nope"},
		{"odd getenforce", "Maybe", config, nil, map[string]string{"STATE": "enforcing"}, true, "getenforce answered"},
		{"config missing", "Enforcing", "", nil, map[string]string{"STATE": "permissive"}, true, "does not exist"},
		{"config missing, policy", "", "", nil, map[string]string{"POLICY": "mls"}, true, "does not exist"},
		{"policy not installed", "Enforcing", config, nil, map[string]string{"POLICY": "strict"}, true, "not installed"},
		{"not root", "Enforcing", config, nil, map[string]string{"STATE": "permissive"}, false, "needs root"},
		{"not root, boolean", "Enforcing", "", map[string]bool{"a": false}, map[string]string{"BOOLEANS": "a=on"}, false, "needs root"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			path := machine(t, tt.config)
			for k, v := range tt.inputs {
				t.Setenv("INPUT_"+k, v)
			}
			f := &fake{mode: tt.mode, bools: tt.bools}
			r := &task.Run{}
			err := run(r, f.run, tt.root)
			if err == nil || !strings.Contains(err.Error(), tt.want) || len(f.calls) != 0 || r.Changed {
				t.Errorf("err %v, calls %q, changed %v; want an error with %q, no calls and no change", err, f.calls, r.Changed, tt.want)
			}
			if got := read(t, path); got != tt.config {
				t.Errorf("config changed to %q", got)
			}
		})
	}
}

// The tests run on fakes, so every program is on PATH unless a test says otherwise.
func init() { onPath = func(string) bool { return true } }

// A missing setsebool is found before r.Change, also when the config file would change first: nothing
// changes, and changed stays false.
func TestMissingSetsebool(t *testing.T) {
	task.Out = io.Discard
	defer func() { onPath = func(string) bool { return true } }()
	onPath = func(name string) bool { return name != "setsebool" }
	path := machine(t, config)
	t.Setenv("INPUT_STATE", "permissive")
	t.Setenv("INPUT_BOOLEANS", "a=on")
	f := &fake{mode: "Enforcing", bools: map[string]bool{"a": false}}
	r := &task.Run{}
	if err := run(r, f.run, true); err == nil || !strings.Contains(err.Error(), "setsebool is not on PATH") || r.Changed || len(f.calls) != 0 {
		t.Errorf("err %v, changed %v, calls %q", err, r.Changed, f.calls)
	}
	if got := read(t, path); got != config {
		t.Errorf("config changed to %q", got)
	}
}

// Not root is fine for checkOnly, which only reads.
func TestCheckOnlyWithoutRoot(t *testing.T) {
	task.Out = io.Discard
	machine(t, config)
	t.Setenv("INPUT_STATE", "permissive")
	f := &fake{mode: "Enforcing"}
	r := &task.Run{CheckOnly: true}
	if err := run(r, f.run, false); err != nil || !r.Changed || len(f.calls) != 0 {
		t.Errorf("err %v changed %v calls %q", err, r.Changed, f.calls)
	}
}

func TestRunnerError(t *testing.T) {
	task.Out = io.Discard
	machine(t, config)
	t.Setenv("INPUT_STATE", "permissive")
	boom := errors.New("getenforce: boom")
	if err := run(&task.Run{}, func(string, ...string) (string, error) { return "", boom }, true); !errors.Is(err, boom) {
		t.Errorf("err %v", err)
	}
	// A failed setenforce fails the step after the config was written.
	f := &fake{mode: "Enforcing"}
	fail := func(name string, args ...string) (string, error) {
		if name == "setenforce" {
			return "", boom
		}
		return f.run(name, args...)
	}
	if err := run(&task.Run{}, fail, true); !errors.Is(err, boom) {
		t.Errorf("err %v", err)
	}
}

func TestParseGetsebool(t *testing.T) {
	got := parseGetsebool("a --> on\nb --> off pending: on\nnoise\n\nc -->\n")
	if len(got) != 2 || !got["a"] || got["b"] {
		t.Errorf("got %v", got)
	}
}
