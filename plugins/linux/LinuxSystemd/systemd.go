// SPDX-License-Identifier: Apache-2.0

package main

import (
	"errors"
	"fmt"
	"os"
	"regexp"
	"strings"

	"minzo.dev/plugins/internal/infoout"
	"minzo.dev/plugins/internal/task"
)

// result is what one systemctl call printed and its exit code.
type result struct {
	Out, Err string
	Code     int
}

// runner runs systemctl with args; err is set only when systemctl could not run at all. Tests pass a fake.
type runner func(args ...string) (result, error)

// system is the machine the task works on.
type system struct {
	run    runner
	isRoot bool
}

// validUnit is systemd's unit name alphabet, at most 255 bytes, not starting with - (an option).
var validUnit = regexp.MustCompile(`^[A-Za-z0-9:_.@\\][A-Za-z0-9:_.@\\-]{0,254}$`)

// onStates are the unit file states that count as enabled.
var onStates = map[string]bool{"enabled": true, "enabled-runtime": true, "alias": true, "indirect": true,
	"static": true, "generated": true, "transient": true}

// fixedStates cannot be switched with enable or disable.
var fixedStates = map[string]bool{"static": true, "generated": true, "transient": true, "bad": true, "": true}

// opts are the validated inputs.
type opts struct {
	name, state, scope                string
	enabled, enabledSet               bool
	masked, maskedSet                 bool
	force, daemonReload, daemonReexec bool
	noBlock                           bool
}

func readOpts() (opts, error) {
	var o opts
	var err error
	o.name = task.Input("name")
	if o.name != "" && !validUnit.MatchString(o.name) {
		return o, fmt.Errorf("the input name %q is not a valid unit name: use letters, digits and : _ . @ \\ -, not starting with -, at most 255", o.name)
	}
	if o.state, err = task.Choice("state", "started", "stopped", "restarted", "reloaded"); err != nil {
		return o, err
	}
	if o.enabled, o.enabledSet, err = task.Bool("enabled"); err != nil {
		return o, err
	}
	if o.masked, o.maskedSet, err = task.Bool("masked"); err != nil {
		return o, err
	}
	for _, b := range []struct {
		name string
		v    *bool
	}{{"force", &o.force}, {"daemonReload", &o.daemonReload}, {"daemonReexec", &o.daemonReexec}, {"noBlock", &o.noBlock}} {
		if *b.v, _, err = task.Bool(b.name); err != nil {
			return o, err
		}
	}
	if o.scope, err = task.Choice("scope", "system", "user", "global"); err != nil {
		return o, err
	}
	if o.scope == "" {
		o.scope = "system"
	}

	unitWork := o.state != "" || o.enabledSet || o.maskedSet
	switch {
	case o.name == "" && unitWork:
		return o, errors.New("the input name is required with state, enabled or masked")
	case o.name == "" && !o.daemonReload && !o.daemonReexec:
		return o, errors.New("the input name is required (only daemonReload or daemonReexec can run without a unit)")
	case o.name != "" && !unitWork && !o.daemonReload && !o.daemonReexec:
		return o, errors.New("nothing to do: set at least one of the inputs state, enabled, masked, daemonReload or daemonReexec")
	case o.maskedSet && o.masked && o.enabledSet && o.enabled:
		return o, errors.New("the inputs masked and enabled are both true: a masked unit cannot be enabled")
	case o.maskedSet && o.masked && o.state != "" && o.state != "stopped":
		return o, fmt.Errorf("the input state is %s but masked is true: a masked unit cannot be started", o.state)
	case o.scope == "global" && o.state != "":
		return o, errors.New("the input state cannot be used with scope global: there is no global manager to run units; use scope user")
	case o.scope == "global" && (o.daemonReload || o.daemonReexec):
		return o, errors.New("the inputs daemonReload and daemonReexec cannot be used with scope global: use scope system or user")
	}
	return o, nil
}

func run(r *task.Run, s *system) error {
	o, err := readOpts()
	if err != nil {
		return err
	}
	var scope []string
	if o.scope != "system" {
		scope = []string{"--" + o.scope}
	}
	sc := func(args ...string) []string { return append(append([]string{}, scope...), args...) }

	// The daemon calls change no unit, so they are not counted as a change.
	for _, d := range []struct {
		on   bool
		verb string
	}{{o.daemonReload, "daemon-reload"}, {o.daemonReexec, "daemon-reexec"}} {
		if !d.on {
			continue
		}
		if r.CheckOnly {
			task.Log("Would run systemctl %s (checkOnly)", strings.Join(sc(d.verb), " "))
			continue
		}
		if err := s.needRoot(o.scope, d.verb); err != nil {
			return err
		}
		task.Log("Running systemctl %s", strings.Join(sc(d.verb), " "))
		if _, err := s.must(sc(d.verb)...); err != nil {
			return err
		}
	}
	if o.name == "" {
		return nil
	}

	u, err := s.status(o, sc)
	if err != nil {
		return err
	}
	file := u["UnitFileState"]
	loaded := u["LoadState"]
	notFound := loaded == "not-found" || loaded == ""
	isMasked := strings.HasPrefix(file, "masked") || loaded == "masked"
	if o.scope == "global" {
		task.Log("Unit %s (global): unit file %s", o.name, orNone(file))
	} else {
		task.Log("Unit %s: %s (%s), unit file %s", o.name, orNone(u["ActiveState"]), orNone(u["SubState"]), orNone(file))
	}

	// Find what cannot work before changing anything.
	unmask := o.maskedSet && !o.masked && isMasked
	willBeMasked := (o.maskedSet && o.masked) || (isMasked && !unmask)
	switch {
	case notFound && !isMasked && (o.state != "" || o.enabledSet):
		return fmt.Errorf("the unit %s does not exist on this machine", o.name)
	case willBeMasked && o.enabledSet && o.enabled:
		return fmt.Errorf("the unit %s is masked, so it cannot be enabled: set masked to false", o.name)
	case willBeMasked && o.state != "" && o.state != "stopped":
		return fmt.Errorf("the unit %s is masked, so it cannot be started: set masked to false", o.name)
	case !unmask && !willBeMasked && o.enabledSet && o.enabled != onStates[file] && fixedStates[file]:
		return fmt.Errorf("the unit %s is %q, which enable and disable cannot change", o.name, orNone(file))
	}
	force := func(args ...string) []string {
		if o.force {
			return append([]string{"--force"}, args...)
		}
		return args
	}
	change := func(verb string, args ...string) error {
		// Checked before r.Change, so a run without root does not report a change it never made.
		if !r.CheckOnly {
			if err := s.needRoot(o.scope, verb); err != nil {
				return err
			}
		}
		return r.Change(verb+" "+o.name, func() error {
			_, err := s.must(args...)
			return err
		})
	}

	// Masking: disable first when asked, as a masked unit can no longer be disabled cleanly.
	if o.maskedSet && o.masked && !isMasked {
		if o.enabledSet && !o.enabled && onStates[file] && !fixedStates[file] {
			if err := change("disable", sc(disableArgs(file, o.name)...)...); err != nil {
				return err
			}
		}
		if err := change("mask", sc(force("mask", "--", o.name)...)...); err != nil {
			return err
		}
	}
	if unmask {
		args := []string{"unmask", "--", o.name}
		if file == "masked-runtime" {
			args = []string{"unmask", "--runtime", "--", o.name}
		}
		if err := change("unmask", sc(args...)...); err != nil {
			return err
		}
		// The unit's own unit file state shows only once the mask is gone.
		if r.CheckOnly {
			file = "disabled"
			task.Log("After unmasking, the unit file state is not known in checkOnly; it is taken as disabled")
		} else {
			if u, err = s.status(o, sc); err != nil {
				return err
			}
			file = u["UnitFileState"]
			if o.enabledSet && o.enabled != onStates[file] && fixedStates[file] {
				return fmt.Errorf("the unit %s is %q after unmasking, which enable and disable cannot change", o.name, orNone(file))
			}
		}
	}
	if o.enabledSet && !willBeMasked && o.enabled != onStates[file] {
		if o.enabled {
			err = change("enable", sc(force("enable", "--", o.name)...)...)
		} else {
			err = change("disable", sc(disableArgs(file, o.name)...)...)
		}
		if err != nil {
			return err
		}
	}

	if o.state != "" {
		a := u["ActiveState"]
		running := a == "active" || a == "reloading" || a == "activating" || a == "refreshing"
		verb := ""
		switch {
		case (o.state == "started" || o.state == "reloaded") && !running:
			verb = "start"
		case o.state == "stopped" && running:
			verb = "stop"
		case o.state == "restarted":
			verb = "restart"
		case o.state == "reloaded":
			verb = "reload"
		}
		if verb != "" {
			args := []string{verb, "--", o.name}
			if o.noBlock {
				args = append([]string{"--no-block"}, args...)
			}
			if err := change(verb, sc(args...)...); err != nil {
				return err
			}
		}
	}

	// Outputs show the end state: read again after a real change.
	if r.Changed && !r.CheckOnly {
		if u, err = s.status(o, sc); err != nil {
			return err
		}
	}
	return report(o, u)
}

// disableArgs disables the unit; a unit enabled only until reboot needs --runtime.
func disableArgs(file, name string) []string {
	if file == "enabled-runtime" {
		return []string{"disable", "--runtime", "--", name}
	}
	return []string{"disable", "--", name}
}

// needRoot fails when a change to the system or global unit files runs without root; the user manager needs none.
func (s *system) needRoot(scope, verb string) error {
	if scope != "user" && !s.isRoot {
		return fmt.Errorf("systemctl %s needs root: run the agent as root, or use scope user", verb)
	}
	return nil
}

// must runs systemctl and fails when it exits with an error, with its message.
func (s *system) must(args ...string) (string, error) {
	res, err := s.run(args...)
	if err != nil {
		return "", err
	}
	if res.Code != 0 {
		msg := strings.TrimSpace(res.Err)
		if msg == "" {
			msg = strings.TrimSpace(res.Out)
		}
		return "", fmt.Errorf("systemctl %s failed (exit %d): %s", strings.Join(args, " "), res.Code, msg)
	}
	return res.Out, nil
}

// status reads every property of the unit. The global scope has no manager, so only its unit file state is read.
func (s *system) status(o opts, sc func(...string) []string) (map[string]string, error) {
	if o.scope == "global" {
		res, err := s.run(sc("is-enabled", "--", o.name)...)
		if err != nil {
			return nil, err
		}
		state := strings.TrimSpace(res.Out)
		if i := strings.IndexByte(state, '\n'); i >= 0 {
			state = state[:i]
		}
		switch {
		case state == "masked" || state == "masked-runtime":
			return map[string]string{"UnitFileState": state, "LoadState": "masked"}, nil
		case state != "" && state != "not-found":
			return map[string]string{"UnitFileState": state, "LoadState": "loaded"}, nil
		case res.Code != 0 && state == "" && !strings.Contains(res.Err, "No such file") && !strings.Contains(res.Err, "not found"):
			return nil, fmt.Errorf("systemctl %s failed (exit %d): %s", strings.Join(sc("is-enabled", "--", o.name), " "), res.Code, strings.TrimSpace(res.Err))
		}
		u := map[string]string{"UnitFileState": "", "LoadState": "not-found"}
		return u, nil
	}
	out, err := s.must(sc("show", "--", o.name)...)
	if err != nil {
		return nil, err
	}
	u := map[string]string{}
	for line := range strings.Lines(out) {
		if k, v, ok := strings.Cut(strings.TrimRight(line, "\r\n"), "="); ok {
			u[k] = v
		}
	}
	return u, nil
}

// report sets the state outputs, and the whole property list as resultFile and json.
func report(o opts, u map[string]string) error {
	// A unit's Environment= often holds passwords or tokens; outputs reach the server and later jobs.
	delete(u, "Environment")
	// So do the arguments of ExecStart, ExecStop and the other command properties: keep the programs only.
	for k, v := range u {
		if strings.HasPrefix(k, "Exec") && strings.Contains(v, "argv[]=") {
			u[k] = programsOnly(v)
		}
	}
	if o.scope == "global" {
		task.SetOutput("unitFileState", u["UnitFileState"])
		return nil
	}
	scalars := map[string]string{
		"activeState": u["ActiveState"], "subState": u["SubState"], "loadState": u["LoadState"],
		"unitFileState": u["UnitFileState"], "mainPID": u["MainPID"],
	}
	if os.Getenv("MZ_TEMP") != "" {
		err := infoout.Write("systemd-"+o.name, u, scalars)
		if err == nil {
			return nil
		}
		// The change is made; a missing result file must not fail it.
		task.Warning(fmt.Sprintf("The unit's properties were not saved: %v", err))
	} else {
		task.Log("MZ_TEMP is not set, so the unit's properties are not saved to resultFile")
	}
	for _, k := range []string{"activeState", "subState", "loadState", "unitFileState", "mainPID"} {
		task.SetOutput(k, scalars[k])
	}
	return nil
}

// execPath finds the program of each command in a systemctl show value such as
// "{ path=/bin/x ; argv[]=/bin/x --token t ; ... } { path=/bin/y ; argv[]=... }".
var execPath = regexp.MustCompile(`\{ path=(.*?) ; argv\[\]=`)

// programsOnly turns a command property into its program paths, one per command, joined by " ; ".
func programsOnly(v string) string {
	var paths []string
	for _, m := range execPath.FindAllStringSubmatch(v, -1) {
		paths = append(paths, m[1])
	}
	return strings.Join(paths, " ; ")
}

func orNone(s string) string {
	if s == "" {
		return "unknown"
	}
	return s
}
