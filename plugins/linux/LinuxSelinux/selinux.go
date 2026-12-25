// SPDX-License-Identifier: Apache-2.0

package main

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"minzo.dev/plugins/internal/task"
	"minzo.dev/plugins/internal/textfile"
)

// runner runs a program with args and returns its stdout; tests pass a fake.
type runner func(name string, args ...string) (string, error)

var (
	validPolicy  = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9_-]{0,63}$`)
	validBoolean = regexp.MustCompile(`^[A-Za-z0-9_]{1,128}$`)
	modeLine     = regexp.MustCompile(`^\s*SELINUX\s*=`)
	policyLine   = regexp.MustCompile(`^\s*SELINUXTYPE\s*=`)
)

const toolHint = "LinuxSelinux needs the SELinux tools (policycoreutils and selinux-utils on Debian, policycoreutils and libselinux-utils on Red Hat)"

type boolean struct {
	name string
	on   bool
}

type change struct {
	what  string
	apply func() error
	tool  string // the program apply runs, if any
}

// onPath tells whether a program is on PATH; tests replace it.
var onPath = func(name string) bool { _, err := exec.LookPath(name); return err == nil }

func run(r *task.Run, cmd runner, root bool) error {
	state, err := task.Choice("state", "enforcing", "permissive", "disabled")
	if err != nil {
		return err
	}
	policy := task.Input("policy")
	if policy != "" && !validPolicy.MatchString(policy) {
		return fmt.Errorf("the input policy %q is not valid: use up to 64 letters, digits, _ and -, not starting with -", policy)
	}
	bools, err := parseBooleans()
	if err != nil {
		return err
	}
	persistent, set, err := task.Bool("persistent")
	if err != nil {
		return err
	}
	if !set {
		persistent = true
	}
	path := task.Input("configFile")
	if path == "" {
		path = "/etc/selinux/config"
	}
	if strings.ContainsFunc(path, func(c rune) bool { return c < ' ' || c == 0x7f }) ||
		!filepath.IsAbs(path) || slices.Contains(strings.Split(filepath.ToSlash(path), "/"), "..") {
		return fmt.Errorf("the input configFile %q must be an absolute path without .. parts or control characters", path)
	}
	if state == "" && policy == "" && len(bools) == 0 {
		return errors.New("set the input state, policy or booleans: with none of them there is nothing to do")
	}

	// Read everything first, so a bad value found on the machine fails before any change.
	live, noTools := "", false // live is the running mode; noTools: getenforce is missing
	if state != "" || len(bools) > 0 {
		out, err := cmd("getenforce")
		switch {
		case errors.Is(err, exec.ErrNotFound):
			noTools = true
		case err != nil:
			return err
		default:
			live = strings.ToLower(strings.TrimSpace(out))
			if live != "enforcing" && live != "permissive" && live != "disabled" {
				return fmt.Errorf("getenforce answered %q, not Enforcing, Permissive or Disabled", strings.TrimSpace(out))
			}
			task.Log("SELinux runs in %s mode", live)
		}
	}
	missing := func(what string) error {
		return fmt.Errorf("getenforce is not on PATH, so %s cannot be set: %s", what, toolHint)
	}
	if noTools && len(bools) > 0 {
		return missing("the input booleans")
	}
	if noTools && state != "disabled" {
		return missing("the input state " + state)
	}

	var changes []change
	restart := false
	if state != "" || policy != "" {
		d, err := textfile.Read(path)
		if err != nil {
			return err
		}
		if !d.Exists && !(noTools && policy == "") {
			return fmt.Errorf("the config file %s (input configFile) does not exist: is SELinux installed?", path)
		}
		var what []string
		if d.Exists && state != "" {
			if old, ok := setKey(d, modeLine, "SELINUX", state, true); ok {
				what = append(what, fmt.Sprintf("SELINUX %s to %s", old, state))
			}
		}
		if policy != "" {
			old, ok := setKey(d, policyLine, "SELINUXTYPE", policy, false)
			if ok {
				dir := filepath.Join(filepath.Dir(path), policy)
				if fi, err := os.Stat(dir); err != nil || !fi.IsDir() {
					return fmt.Errorf("the input policy %s is not installed: there is no folder %s", policy, dir)
				}
				what = append(what, fmt.Sprintf("SELINUXTYPE %s to %s", old, policy))
				// shortcut: a policy change asks for a restart only in the run that writes it; read sestatus if a later run must know.
				restart = restart || live != "disabled"
			}
		}
		if len(what) > 0 {
			if noTools {
				return missing("the config file " + path)
			}
			data := d.Bytes()
			changes = append(changes, change{"set " + strings.Join(what, ", ") + " in " + path,
				func() error { return textfile.Write(path, data) }, ""})
		}
	}

	if state != "" && live != "" && live != state {
		if live == "disabled" || state == "disabled" {
			restart = true // the kernel cannot switch to or from disabled while it runs
			task.Log("The mode changes from %s to %s at the next restart", live, state)
		} else {
			arg := map[string]string{"enforcing": "1", "permissive": "0"}[state]
			changes = append(changes, change{"set the running mode to " + state,
				func() error { _, err := cmd("setenforce", arg); return err }, "setenforce"})
		}
	}

	if len(bools) > 0 {
		if live == "disabled" {
			return errors.New("SELinux is disabled on this machine, so the input booleans cannot be set until it runs")
		}
		out, err := cmd("getsebool", "-a")
		if err != nil {
			if errors.Is(err, exec.ErrNotFound) {
				return fmt.Errorf("%w: %s", err, toolHint)
			}
			return err
		}
		have := parseGetsebool(out)
		args := []string{}
		if persistent {
			args = append(args, "-P")
		}
		args = append(args, "--")
		var what []string
		for _, b := range bools {
			on, ok := have[b.name]
			if !ok {
				return fmt.Errorf("the boolean %s (input booleans) does not exist on this machine", b.name)
			}
			// shortcut: compares the running value only; a persistent value that differs from it is not seen.
			if on != b.on {
				v := map[bool]string{true: "on", false: "off"}[b.on]
				args = append(args, b.name+"="+v)
				what = append(what, b.name+"="+v)
			}
		}
		if len(what) > 0 {
			changes = append(changes, change{"set the booleans " + strings.Join(what, ", "),
				func() error { _, err := cmd("setsebool", args...); return err }, "setsebool"})
		}
	}

	if len(changes) > 0 && !r.CheckOnly && !root {
		return errors.New("changing SELinux needs root: run the agent as root")
	}
	// setsebool (policycoreutils) can be missing where getsebool (the selinux utils) is not: found before r.Change.
	for _, c := range changes {
		if c.tool != "" && !r.CheckOnly && !onPath(c.tool) {
			return fmt.Errorf("%s is not on PATH: %s", c.tool, toolHint)
		}
	}
	for _, c := range changes {
		if err := r.Change(c.what, c.apply); err != nil {
			return err
		}
	}
	task.SetOutput("restartNeeded", strconv.FormatBool(restart))
	if restart {
		task.Warning("Restart the machine for the SELinux mode or policy to take effect")
	}
	return nil
}

// parseBooleans reads the input booleans as name=on|off items.
func parseBooleans() ([]boolean, error) {
	var out []boolean
	seen := map[string]bool{}
	for _, item := range task.List("booleans") {
		name, v, ok := strings.Cut(item, "=")
		name, v = strings.TrimSpace(name), strings.ToLower(strings.TrimSpace(v))
		if !ok || !validBoolean.MatchString(name) || v != "on" && v != "off" {
			return nil, fmt.Errorf("the input booleans has %q: write name=on or name=off, a name of letters, digits and _", item)
		}
		if seen[name] {
			return nil, fmt.Errorf("the input booleans lists %s twice", name)
		}
		seen[name] = true
		out = append(out, boolean{name, v == "on"})
	}
	return out, nil
}

// parseGetsebool reads getsebool -a lines such as "httpd_can_network_connect --> off".
func parseGetsebool(out string) map[string]bool {
	m := map[string]bool{}
	for line := range strings.Lines(out) {
		name, rest, ok := strings.Cut(line, "-->")
		if f := strings.Fields(rest); ok && len(f) > 0 {
			m[strings.TrimSpace(name)] = f[0] == "on"
		}
	}
	return m
}

// setKey sets every active key= line of d to key=value, or adds one, and returns the old value and whether it changed.
// fold compares without case: the mode is read that way, a policy is a folder name.
func setKey(d *textfile.Doc, re *regexp.Regexp, key, value string, fold bool) (string, bool) {
	old, changed, found := "", false, false
	for i, l := range d.Lines {
		if !re.MatchString(l) {
			continue
		}
		_, v, _ := strings.Cut(l, "=")
		v = strings.Trim(strings.TrimSpace(v), `"'`)
		if !found {
			old, found = v, true
		}
		if v != value && !(fold && strings.EqualFold(v, value)) {
			d.Lines[i], changed = key+"="+value, true
		}
	}
	if !found {
		d.Lines = append(d.Lines, key+"="+value)
		return "(not set)", true
	}
	return old, changed
}
