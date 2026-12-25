// SPDX-License-Identifier: Apache-2.0

package main

import (
	"errors"
	"fmt"
	"path"
	"regexp"
	"strconv"
	"strings"

	"minzo.dev/plugins/internal/task"
	"minzo.dev/plugins/windows/internal/check"
	"minzo.dev/plugins/windows/internal/dism"
)

// capabilityName is what capability names are made of, such as OpenSSH.Client~~~~0.0.1.0 or
// Language.Basic~~~en-US~0.0.1.0, plus the * and ? wildcards.
var capabilityName = regexp.MustCompile(`^[A-Za-z0-9*?][A-Za-z0-9._~*?-]{0,254}$`)

// installed tells the states that count as present; a pending one is the change made, waiting for a restart.
var installed = map[string]bool{"installed": true, "install pending": true}

func run(r *task.Run, open func() (dism.System, error)) error {
	names := task.List("name")
	if len(names) == 0 {
		return errors.New("the input name is required")
	}
	for _, n := range names {
		if !capabilityName.MatchString(n) {
			return fmt.Errorf("the input name holds %q, which is not a capability name: letters, digits, '.', '_', '~', '-' and the wildcards * and ?, starting with a letter, digit or wildcard", n)
		}
		if strings.Trim(n, "*?") == "" {
			return fmt.Errorf("the input name holds %q, which would match every capability; name the capabilities", n)
		}
	}
	state, err := task.Choice("state", "present", "absent")
	if err != nil {
		return err
	}
	if state == "" {
		state = "present"
	}
	sources := task.List("source")
	for _, s := range sources {
		if err := check.Line("source", s); err != nil {
			return err
		}
	}
	limit, _, err := task.Bool("disableWindowsUpdate")
	if err != nil {
		return err
	}
	var global []string
	level, err := task.Choice("logLevel", "0", "1", "2", "3")
	if err != nil {
		return err
	}
	if logPath := task.Input("logPath"); logPath != "" {
		if err := check.Path("logPath", logPath); err != nil {
			return err
		}
		global = append(global, "/LogPath:"+logPath)
	}
	if level != "" {
		// dism.exe counts its log levels from 1 (errors only); the input counts from 0.
		global = append(global, "/LogLevel:"+strconv.Itoa(int(level[0]-'0')+1))
	}
	s, err := open()
	if err != nil {
		return err
	}
	if !s.Elevated() {
		return dism.ErrNotElevated
	}
	read := append(global, "/Get-Capabilities", "/Format:Table")
	if limit {
		read = append(read, "/LimitAccess")
	}
	out, _, err := dism.Run(s, read...)
	if err != nil {
		return fmt.Errorf("read the capabilities: %w", err)
	}
	var all [][2]string
	for _, row := range dism.Table(out) {
		if len(row) >= 2 {
			all = append(all, [2]string{row[0], row[1]})
		}
	}
	if len(all) == 0 {
		return errors.New("read the capabilities: dism.exe listed none")
	}
	reboot := false
	var todo []string
	seen := map[string]bool{}
	for _, n := range names {
		found := match(n, all)
		switch {
		case len(found) == 0:
			return fmt.Errorf("the input name holds %s, which matches no capability of this machine (dism.exe /Online /Get-Capabilities lists them)", n)
		case len(found) > 1 && !strings.ContainsAny(n, "*?"):
			ids := make([]string, len(found))
			for i, c := range found {
				ids[i] = c[0]
			}
			return fmt.Errorf("the input name holds %s, which matches several capabilities: %s; give the full name", n, strings.Join(ids, ", "))
		}
		for _, c := range found {
			if seen[c[0]] {
				continue
			}
			seen[c[0]] = true
			st := strings.ToLower(c[1])
			task.Log("Capability %s: %s", c[0], c[1])
			if strings.HasSuffix(st, "pending") {
				reboot = true
			}
			// Superseded: a later version replaced it, so there is nothing to add or remove.
			if st != "superseded" && installed[st] != (state == "present") {
				todo = append(todo, c[0])
			}
		}
	}
	defer func() { task.SetOutput("rebootRequired", strconv.FormatBool(reboot)) }()
	listOutput("capabilities", todo)
	for _, id := range todo {
		args := append(append([]string{}, global...), "/Remove-Capability", "/CapabilityName:"+id)
		verb := "remove"
		if state == "present" {
			verb = "add"
			args[len(global)] = "/Add-Capability"
			for _, src := range sources {
				args = append(args, "/Source:"+src)
			}
			if limit {
				args = append(args, "/LimitAccess")
			}
		}
		err := r.Change(verb+" the capability "+id, func() error {
			_, restart, err := dism.Run(s, append(args, "/NoRestart")...)
			reboot = reboot || restart
			return err
		})
		if err != nil {
			return err
		}
	}
	if reboot {
		task.Warning("A restart is needed to finish the change; this task never restarts the machine")
	}
	return nil
}

// maxListOutput keeps the list output far below the agent's limits: 32 KiB a line once escaped, 64 KiB for
// all outputs of a job, over which every output is dropped. A wildcard such as *.* matches hundreds.
const maxListOutput = 8 << 10

// listOutput sets a list output joined by commas, cut after the last name that fits maxListOutput.
func listOutput(name string, list []string) {
	v := strings.Join(list, ",")
	if len(v) > maxListOutput {
		v = v[:max(strings.LastIndex(v[:maxListOutput+1], ","), 0)]
		task.Log("The output %s holds only the first %d of the %d names, to stay within the agent's limits on outputs", name, strings.Count(v, ",")+1, len(list))
	}
	task.SetOutput(name, v)
}

// match returns the capabilities whose full name, or name before the first ~, matches the pattern, without case.
func match(pattern string, all [][2]string) [][2]string {
	p := strings.ToLower(pattern)
	var out [][2]string
	for _, c := range all {
		id := strings.ToLower(c[0])
		short, _, _ := strings.Cut(id, "~")
		// The name check leaves no [ or \ in p, so path.Match cannot fail.
		if ok, _ := path.Match(p, id); ok {
			out = append(out, c)
		} else if ok, _ := path.Match(p, short); ok {
			out = append(out, c)
		}
	}
	return out
}
