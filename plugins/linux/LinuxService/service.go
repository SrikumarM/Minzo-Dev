// SPDX-License-Identifier: Apache-2.0

package main

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"minzo.dev/plugins/internal/task"
)

// runner runs systemctl with args and returns its stdout; tests pass a fake.
type runner func(args ...string) (string, error)

// processes lists the command lines of the running processes, and wait pauses; tests replace both.
var (
	processes = procCmdlines
	wait      = time.Sleep
)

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
	sleep, err := task.Int("sleep", 0)
	if err != nil {
		return err
	}
	if sleep < 0 || sleep > 86400 {
		return fmt.Errorf("the input sleep is %d, not 0 to 86400 seconds", sleep)
	}
	pattern := task.Input("pattern")
	if strings.ContainsAny(pattern, "\x00\r\n") {
		return fmt.Errorf("the input pattern must be one line")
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
	if pattern != "" {
		if running, err = matches(pattern); err != nil {
			return err
		}
		task.Log("A process matching %q is running: %v", pattern, running)
	}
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
	if verb == "restart" && sleep > 0 {
		return r.Change(fmt.Sprintf("stop %s, wait %d seconds, start it", name, sleep), func() error {
			if _, err := sc("stop", "--", name); err != nil {
				return err
			}
			wait(time.Duration(sleep) * time.Second)
			_, err := sc("start", "--", name)
			return err
		})
	}
	return r.Change(verb+" "+name, func() error { _, err := sc(verb, "--", name); return err })
}

// matches tells whether a process other than this one has pattern in its command line.
func matches(pattern string) (bool, error) {
	cmds, err := processes()
	if err != nil {
		return false, fmt.Errorf("list the running processes for the input pattern: %w", err)
	}
	for _, c := range cmds {
		if strings.Contains(c, pattern) {
			return true, nil
		}
	}
	return false, nil
}

// procCmdlines reads /proc/<pid>/cmdline of every process but this one, arguments joined by spaces.
func procCmdlines() ([]string, error) {
	dirs, err := filepath.Glob("/proc/[0-9]*")
	if err != nil || len(dirs) == 0 {
		return nil, fmt.Errorf("no processes under /proc")
	}
	self := strconv.Itoa(os.Getpid())
	var out []string
	for _, d := range dirs {
		if filepath.Base(d) == self {
			continue
		}
		b, err := os.ReadFile(filepath.Join(d, "cmdline"))
		if err != nil || len(b) == 0 {
			continue // ended meanwhile, or a kernel thread
		}
		out = append(out, strings.TrimSpace(strings.ReplaceAll(string(b), "\x00", " ")))
	}
	return out, nil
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
