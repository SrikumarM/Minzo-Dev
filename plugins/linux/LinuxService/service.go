// SPDX-License-Identifier: Apache-2.0

package main

import (
	"fmt"
	"regexp"
	"strings"

	"minzo.dev/plugins/internal/task"
)

// runner runs systemctl with args and returns its stdout; tests pass a fake.
type runner func(args ...string) (string, error)

// validUnit is systemd's unit name alphabet, at most 255 bytes, not starting with - (an option).
var validUnit = regexp.MustCompile(`^[A-Za-z0-9:_.@\\][A-Za-z0-9:_.@\\-]{0,254}$`)

// onStates are the unit file states systemctl is-enabled answers with success.
var onStates = map[string]bool{"enabled": true, "enabled-runtime": true, "alias": true, "indirect": true,
	"static": true, "generated": true, "transient": true}

// fixedStates cannot be switched with enable or disable.
var fixedStates = map[string]bool{"static": true, "generated": true, "transient": true, "masked": true,
	"masked-runtime": true, "bad": true, "": true}

func run(r *task.Run, sc runner) error {
	name, err := task.Required("name")
	if err != nil {
		return err
	}
	if !validUnit.MatchString(name) {
		return fmt.Errorf("the unit name %q is not valid: use letters, digits and : _ . @ \\ -, not starting with -", name)
	}
	state, err := task.Choice("state", "started", "stopped", "restarted", "reloaded")
	if err != nil {
		return err
	}
	enabled, enabledSet, err := task.Bool("enabled")
	if err != nil {
		return err
	}
	daemonReload, _, err := task.Bool("daemonReload")
	if err != nil {
		return err
	}

	// A daemon reload changes no unit's state, so it does not count as a change.
	if daemonReload {
		if r.CheckOnly {
			task.Log("Would run systemctl daemon-reload (checkOnly)")
		} else if _, err := sc("daemon-reload"); err != nil {
			return err
		}
	}
	u, err := show(sc, name)
	if err != nil {
		return err
	}
	task.Log("Unit %s: %s, unit file %s", name, u["ActiveState"], u["UnitFileState"])

	if file := u["UnitFileState"]; enabledSet && enabled != onStates[file] {
		if fixedStates[file] {
			return fmt.Errorf("the unit %s is %q, which enable and disable cannot change", name, file)
		}
		verb := map[bool]string{true: "enable", false: "disable"}[enabled]
		if err := r.Change(verb+" "+name, func() error { _, err := sc(verb, "--", name); return err }); err != nil {
			return err
		}
	}

	running := u["ActiveState"] == "active" || u["ActiveState"] == "reloading" || u["ActiveState"] == "activating"
	verb := ""
	switch {
	case state == "started" && !running, state == "reloaded" && !running:
		verb = "start"
	case state == "stopped" && running:
		verb = "stop"
	case state == "restarted":
		verb = "restart"
	case state == "reloaded":
		verb = "reload"
	}
	if verb == "" {
		return nil
	}
	return r.Change(verb+" "+name, func() error { _, err := sc(verb, "--", name); return err })
}

// show reads the unit's load, active and unit file states, and fails when the unit does not exist.
func show(sc runner, name string) (map[string]string, error) {
	out, err := sc("show", "--property=LoadState,ActiveState,UnitFileState", "--", name)
	if err != nil {
		return nil, err
	}
	u := map[string]string{}
	for line := range strings.Lines(out) {
		if k, v, ok := strings.Cut(strings.TrimSpace(line), "="); ok {
			u[k] = v
		}
	}
	if u["LoadState"] == "not-found" || u["LoadState"] == "" {
		return nil, fmt.Errorf("the unit %s does not exist on this machine", name)
	}
	return u, nil
}
