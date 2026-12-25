// SPDX-License-Identifier: Apache-2.0

package main

import (
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"minzo.dev/plugins/internal/task"
)

// fake answers pip list from its packages and records every call that changes something.
type fake struct {
	installed, outdated map[string]string
	editables           map[string]string // project folder -> name, for pip list --editable
	calls, lists        []string
	masks               []int // the umask at each changing call
	venvCalls           int
	fail                error // returned by every changing call
	dry                 bool  // record the venv call but make no folder, for fuzzed paths
}

// isVenvCall tells a call that creates a virtualenv: it ends in -- and the virtualenv input.
func isVenvCall(args []string) bool {
	v := strings.TrimSpace(os.Getenv("INPUT_VIRTUALENV"))
	return v != "" && len(args) >= 2 && args[len(args)-2] == "--" && args[len(args)-1] == v
}

func (f *fake) run(dir, name string, args ...string) (string, error) {
	cmd := strings.Join(append([]string{name}, args...), " ")
	if dir != "/" {
		cmd = "cd " + dir + ": " + cmd
	}
	if slices.Contains(args, "list") {
		f.lists = append(f.lists, cmd)
		src := f.installed
		if strings.Contains(cmd, "--outdated") {
			src = f.outdated
		}
		var pkgs []map[string]string
		for n, v := range src {
			pkgs = append(pkgs, map[string]string{"name": n, "version": v})
		}
		if slices.Contains(args, "--editable") {
			pkgs = nil
			for p, n := range f.editables {
				pkgs = append(pkgs, map[string]string{"name": n, "version": "0.1", "editable_project_location": p})
			}
		}
		b, _ := json.Marshal(pkgs)
		return string(b), nil
	}
	f.calls = append(f.calls, cmd)
	m := setUmask(0)
	setUmask(m)
	f.masks = append(f.masks, m)
	if f.fail != nil {
		return "", f.fail
	}
	if isVenvCall(args) {
		f.venvCalls++
	}
	if isVenvCall(args) && !f.dry { // make the venv as python would
		v := args[len(args)-1]
		if err := os.MkdirAll(v, 0o755); err != nil {
			return "", err
		}
		return "", os.WriteFile(filepath.Join(v, "pyvenv.cfg"), nil, 0o644)
	}
	return "", nil
}

func yes(string) bool { return true }

func init() { isRoot = func() bool { return true } } // the container runs tests as root; say so for every test

// The calls are written with the venv path as V, the pip flags as F and python3 -I -m pip as pip.
func tidy(calls []string, venv string) string {
	s := strings.Join(calls, "|")
	if venv != "" {
		s = filepath.ToSlash(strings.ReplaceAll(s, venv, "V"))
	}
	s = strings.ReplaceAll(s, "python3 -I -m pip", "pip")
	return strings.ReplaceAll(s, strings.Join(pipFlags, " "), "F")
}

func TestRun(t *testing.T) {
	task.Out = io.Discard
	tests := []struct {
		name      string
		inputs    map[string]string
		installed map[string]string
		outdated  map[string]string
		newVenv   bool // the virtualenv does not exist yet
		checkOnly bool
		calls     string
		changed   bool
	}{
		{"install a missing package", map[string]string{"NAMES": "requests"}, nil, nil, false, false, "pip install F -- requests", true},
		{"installed is kept", map[string]string{"NAMES": "requests"}, map[string]string{"requests": "2.32.3"}, nil, false, false, "", false},
		{"names compare per PEP 503", map[string]string{"NAMES": "Zope_Interface\nruamel.yaml"}, map[string]string{"zope.interface": "6.0", "ruamel-yaml": "0.18"}, nil, false, false, "", false},
		{"pin matches", map[string]string{"NAMES": "six==1.16"}, map[string]string{"six": "1.16.0"}, nil, false, false, "", false},
		{"pin differs", map[string]string{"NAMES": "six == 1.16.0"}, map[string]string{"six": "1.17.0"}, nil, false, false, "pip install F -- six==1.16.0", true},
		{"minimum met", map[string]string{"NAMES": "six>=1.10"}, map[string]string{"six": "1.16.0"}, nil, false, false, "", false},
		{"minimum not met", map[string]string{"NAMES": "six>=1.17"}, map[string]string{"six": "1.16.0"}, nil, false, false, "pip install F -- six>=1.17", true},
		{"maximum met", map[string]string{"NAMES": "six<=1.16"}, map[string]string{"six": "1.16.0"}, nil, false, false, "", false},
		{"maximum not met", map[string]string{"NAMES": "six<=1.15"}, map[string]string{"six": "1.16.0"}, nil, false, false, "pip install F -- six<=1.15", true},
		{"compatible met", map[string]string{"NAMES": "six~=1.15"}, map[string]string{"six": "1.16.0"}, nil, false, false, "", false},
		{"compatible not met", map[string]string{"NAMES": "six~=1.15.0"}, map[string]string{"six": "1.16.0"}, nil, false, false, "pip install F -- six~=1.15.0", true},
		{"remove", map[string]string{"NAMES": "six\nidna", "STATE": "absent"}, map[string]string{"six": "1.16.0"}, nil, false, false, "pip uninstall -y F -- six", true},
		{"absent is kept", map[string]string{"NAMES": "six", "STATE": "absent"}, nil, nil, false, false, "", false},
		{"latest upgrades only what is asked", map[string]string{"NAMES": "six\nidna", "STATE": "latest"}, map[string]string{"six": "1.15.0", "idna": "3.7", "pip": "23"}, map[string]string{"six": "1.17.0", "pip": "24"}, false, false, "pip install --upgrade F -- six", true},
		{"latest installs missing", map[string]string{"NAMES": "six", "STATE": "latest"}, nil, nil, false, false, "pip install F -- six", true},
		{"latest kept", map[string]string{"NAMES": "six", "STATE": "latest"}, map[string]string{"six": "1.17.0"}, map[string]string{}, false, false, "", false},
		{"checkOnly changes nothing", map[string]string{"NAMES": "six\nidna", "STATE": "latest"}, map[string]string{"six": "1.15.0"}, map[string]string{"six": "1.17.0"}, false, true, "", true},
		{"python is set", map[string]string{"NAMES": "six", "PYTHON": "python3.12"}, nil, nil, false, false, "python3.12 -I -m pip install F -- six", true},
		{"venv used", map[string]string{"NAMES": "six", "VIRTUALENV": "{venv}"}, nil, nil, false, false, "V/bin/pip install F -- six", true},
		{"venv created then installed", map[string]string{"NAMES": "six", "VIRTUALENV": "{venv}"}, nil, nil, true, false, "python3 -I -m venv -- V|V/bin/pip install F -- six", true},
		{"venv missing, checkOnly", map[string]string{"NAMES": "six", "VIRTUALENV": "{venv}"}, nil, nil, true, true, "", true},
		{"venv missing, absent", map[string]string{"NAMES": "six", "VIRTUALENV": "{venv}", "STATE": "absent"}, nil, nil, true, false, "", false},
		{"version pins the one name", map[string]string{"NAMES": "six", "VERSION": "1.16.0"}, map[string]string{"six": "1.17.0"}, nil, false, false, "pip install F -- six==1.16.0", true},
		{"version minimum met", map[string]string{"NAMES": "six", "VERSION": ">=1.0"}, map[string]string{"six": "1.17.0"}, nil, false, false, "", false},
		{"forcereinstall reinstalls what is there", map[string]string{"NAMES": "six\nidna==3.7", "STATE": "forcereinstall"}, map[string]string{"six": "1.17.0", "idna": "3.7"}, nil, false, false, "pip install --upgrade --force-reinstall F -- six idna==3.7", true},
		{"forcereinstall checkOnly", map[string]string{"NAMES": "six", "STATE": "forcereinstall"}, map[string]string{"six": "1.17.0"}, nil, false, true, "", true},
		{"extraArgs go before the flags", map[string]string{"NAMES": "six", "EXTRAARGS": "--index-url https://pypi.example.com/simple  --no-deps"}, nil, nil, false, false, "pip install --index-url https://pypi.example.com/simple --no-deps F -- six", true},
		{"extraArgs on uninstall", map[string]string{"NAMES": "six", "STATE": "absent", "EXTRAARGS": "-v"}, map[string]string{"six": "1"}, nil, false, false, "pip uninstall -y -v F -- six", true},
		{"breakSystemPackages", map[string]string{"NAMES": "six", "BREAKSYSTEMPACKAGES": "true"}, nil, nil, false, false, "pip install F --break-system-packages -- six", true},
		{"executable", map[string]string{"NAMES": "six", "EXECUTABLE": "pip3.12"}, nil, nil, false, false, "pip3.12 install F -- six", true},
		{"chdir", map[string]string{"NAMES": "six", "CHDIR": "{venv}"}, nil, nil, false, false, "cd V: pip install F -- six", true},
		{"virtualenvPython runs venv", map[string]string{"NAMES": "six", "VIRTUALENV": "{venv}", "VIRTUALENVPYTHON": "python3.12"}, nil, nil, true, false, "python3.12 -I -m venv -- V|V/bin/pip install F -- six", true},
		{"virtualenvCommand with python and site packages", map[string]string{"NAMES": "six", "VIRTUALENV": "{venv}", "VIRTUALENVCOMMAND": "virtualenv  --always-copy", "VIRTUALENVPYTHON": "/usr/bin/python3.11", "VIRTUALENVSITEPACKAGES": "true"}, nil, nil, true, false, "virtualenv --always-copy -p /usr/bin/python3.11 --system-site-packages -- V|V/bin/pip install F -- six", true},
		{"virtualenvCommand runs venv", map[string]string{"NAMES": "six", "VIRTUALENV": "{venv}", "VIRTUALENVCOMMAND": "python3.13 -m venv"}, nil, nil, true, false, "python3.13 -m venv -- V|V/bin/pip install F -- six", true},
		{"virtualenv inputs leave an existing venv", map[string]string{"NAMES": "six", "VIRTUALENV": "{venv}", "VIRTUALENVCOMMAND": "virtualenv", "VIRTUALENVSITEPACKAGES": "true"}, map[string]string{"six": "1"}, nil, false, false, "", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			venv := filepath.Join(t.TempDir(), "venv")
			if !tt.newVenv {
				if err := os.MkdirAll(venv, 0o755); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(filepath.Join(venv, "pyvenv.cfg"), nil, 0o644); err != nil {
					t.Fatal(err)
				}
			}
			for k, v := range tt.inputs {
				t.Setenv("INPUT_"+k, strings.ReplaceAll(v, "{venv}", venv))
			}
			f := &fake{installed: tt.installed, outdated: tt.outdated}
			r := &task.Run{CheckOnly: tt.checkOnly}
			if err := run(r, f.run, yes); err != nil {
				t.Fatal(err)
			}
			if got := tidy(f.calls, venv); got != tt.calls || r.Changed != tt.changed {
				t.Errorf("calls %q changed %v, want %q %v", got, r.Changed, tt.calls, tt.changed)
			}
			if tt.newVenv && tt.checkOnly {
				if _, err := os.Stat(venv); err == nil {
					t.Error("checkOnly created the virtualenv")
				}
			}
		})
	}
}

// A second run on the state the first one left changes nothing.
func TestSecondRun(t *testing.T) {
	task.Out = io.Discard
	venv := filepath.Join(t.TempDir(), "venv")
	t.Setenv("INPUT_NAMES", "six")
	t.Setenv("INPUT_VIRTUALENV", venv)
	f := &fake{installed: map[string]string{}}
	r := &task.Run{}
	if err := run(r, f.run, yes); err != nil || !r.Changed {
		t.Fatalf("first run: changed %v, %v", r.Changed, err)
	}
	f.installed["six"], f.calls = "1.17.0", nil
	r = &task.Run{}
	if err := run(r, f.run, yes); err != nil || r.Changed || len(f.calls) != 0 {
		t.Fatalf("second run: changed %v, calls %q, %v", r.Changed, f.calls, err)
	}
}

func TestRequirements(t *testing.T) {
	task.Out = io.Discard
	req := filepath.Join(t.TempDir(), "requirements.txt")
	if err := os.WriteFile(req, []byte("# tools\r\nsix==1.16.0  # pinned\r\n\r\nidna\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("INPUT_REQUIREMENTS", req)
	f := &fake{installed: map[string]string{"idna": "3.7"}}
	r := &task.Run{}
	if err := run(r, f.run, yes); err != nil {
		t.Fatal(err)
	}
	if got := tidy(f.calls, ""); got != "pip install F -- six==1.16.0" || !r.Changed {
		t.Errorf("calls %q changed %v", got, r.Changed)
	}
}

func TestRunErrors(t *testing.T) {
	task.Out = io.Discard
	t.Run("python missing", func(t *testing.T) {
		t.Setenv("INPUT_NAMES", "six")
		err := run(&task.Run{}, (&fake{}).run, func(string) bool { return false })
		if err == nil || !strings.Contains(err.Error(), "python3 is not on PATH") {
			t.Errorf("error %v", err)
		}
	})
	t.Run("a venv needs no python on PATH", func(t *testing.T) {
		venv := t.TempDir()
		os.WriteFile(filepath.Join(venv, "pyvenv.cfg"), nil, 0o644)
		t.Setenv("INPUT_NAMES", "six")
		t.Setenv("INPUT_VIRTUALENV", venv)
		if err := run(&task.Run{}, (&fake{}).run, func(string) bool { return false }); err != nil {
			t.Error(err)
		}
	})
	t.Run("system-wide change needs root", func(t *testing.T) {
		isRoot = func() bool { return false }
		defer func() { isRoot = func() bool { return true } }()
		t.Setenv("INPUT_NAMES", "six")
		f := &fake{}
		err := run(&task.Run{}, f.run, yes)
		if err == nil || !strings.Contains(err.Error(), "needs root") || len(f.calls) != 0 {
			t.Errorf("error %v, calls %q", err, f.calls)
		}
		f.installed = map[string]string{"six": "1.0"} // nothing to change needs no root
		if err := run(&task.Run{}, f.run, yes); err != nil {
			t.Error(err)
		}
		if err := run(&task.Run{CheckOnly: true}, (&fake{}).run, yes); err != nil {
			t.Error("checkOnly needs no root:", err)
		}
	})
	t.Run("pip fails", func(t *testing.T) {
		t.Setenv("INPUT_NAMES", "six")
		err := run(&task.Run{}, (&fake{fail: errors.New("no network")}).run, yes)
		if err == nil || !strings.Contains(err.Error(), "install six: no network") {
			t.Errorf("error %v", err)
		}
	})
	t.Run("pip list not JSON", func(t *testing.T) {
		t.Setenv("INPUT_NAMES", "six")
		bad := func(string, string, ...string) (string, error) { return "Package Version", nil }
		if err := run(&task.Run{}, bad, yes); err == nil || !strings.Contains(err.Error(), "not JSON") {
			t.Errorf("error %v", err)
		}
	})
}

func TestSatisfies(t *testing.T) {
	for _, c := range []struct {
		have, op, want string
		ok             bool
	}{
		{"1.0", "==", "1", true}, {"1.0.1", "==", "1.0", false}, {"2.0rc1", ">=", "2.0", true},
		{"1.10", ">=", "1.9", true}, {"1.9", ">=", "1.10", false}, {"1.4.5", "~=", "1.4.2", true},
		{"1.5", "~=", "1.4.2", false}, {"1.9", "~=", "1.4", true}, {"2.0", "~=", "1.4", false},
		{"1", "~=", "1.0.0", true}, {"3", "<=", "2.9", false}, {"garbage", "==", "0", true},
	} {
		if got := satisfies(c.have, c.op, c.want); got != c.ok {
			t.Errorf("satisfies(%q %s %q) = %v", c.have, c.op, c.want, got)
		}
	}
}

func TestLatestIndexArgs(t *testing.T) {
	task.Out = io.Discard
	t.Setenv("INPUT_NAMES", "six")
	t.Setenv("INPUT_STATE", "latest")
	t.Setenv("INPUT_EXTRAARGS", "--no-deps -i https://a.example/simple --extra-index-url=https://b.example/simple --pre --user")
	f := &fake{installed: map[string]string{"six": "1.0"}, outdated: map[string]string{"six": "2.0"}}
	if err := run(&task.Run{}, f.run, yes); err != nil {
		t.Fatal(err)
	}
	if got := tidy(f.lists, ""); got != "pip list --format=json F|pip list --outdated --format=json -i https://a.example/simple --extra-index-url=https://b.example/simple --pre F" {
		t.Errorf("lists %q", got)
	}
	if got := tidy(f.calls, ""); got != "pip install --upgrade --no-deps -i https://a.example/simple --extra-index-url=https://b.example/simple --pre --user F -- six" {
		t.Errorf("calls %q", got)
	}
}

func TestEditable(t *testing.T) {
	task.Out = io.Discard
	proj := filepath.Join(t.TempDir(), "proj")
	os.MkdirAll(proj, 0o755)
	os.WriteFile(filepath.Join(proj, "pyproject.toml"), nil, 0o644)
	for _, c := range []struct {
		name, state string
		installed   bool
		calls       string
	}{
		{"install", "present", false, "pip install F --editable=P"},
		{"installed is kept", "present", true, ""},
		{"remove", "absent", true, "pip uninstall -y F -- proj-pkg"},
		{"absent is kept", "absent", false, ""},
		{"reinstall", "forcereinstall", true, "pip install --upgrade --force-reinstall F --editable=P"},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Setenv("INPUT_NAMES", proj)
			t.Setenv("INPUT_EDITABLE", "true")
			t.Setenv("INPUT_STATE", c.state)
			f := &fake{editables: map[string]string{}}
			if c.installed {
				f.editables[proj+"/"] = "proj-pkg" // pip may write the folder with a slash at the end
			}
			r := &task.Run{}
			if err := run(r, f.run, yes); err != nil {
				t.Fatal(err)
			}
			if got := strings.ReplaceAll(tidy(f.calls, ""), proj, "P"); got != c.calls || r.Changed != (c.calls != "") {
				t.Errorf("calls %q changed %v, want %q", got, r.Changed, c.calls)
			}
		})
	}
}

func TestUmask(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("umask is Linux only here")
	}
	task.Out = io.Discard
	t.Setenv("INPUT_NAMES", "six")
	t.Setenv("INPUT_UMASK", "0027")
	old := setUmask(0o022)
	defer setUmask(old)
	f := &fake{}
	if err := run(&task.Run{}, f.run, yes); err != nil {
		t.Fatal(err)
	}
	if len(f.masks) != 1 || f.masks[0] != 0o027 {
		t.Errorf("umask at the call %o", f.masks)
	}
	if m := setUmask(0o022); m != 0o022 {
		t.Errorf("umask left at %o", m)
	}
}
