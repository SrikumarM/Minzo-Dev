// SPDX-License-Identifier: Apache-2.0

package main

import (
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"

	"minzo.dev/plugins/internal/task"
	"minzo.dev/plugins/windows/internal/check"
	"minzo.dev/plugins/windows/internal/dism"
)

// featureName is what DISM feature names are made of, such as Microsoft-Windows-Subsystem-Linux or NetFx3.
var featureName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,254}$`)

func run(r *task.Run, open func() (dism.System, error)) error {
	names := task.List("name")
	if len(names) == 0 {
		return errors.New("the input name is required")
	}
	for _, n := range names {
		if !featureName.MatchString(n) {
			return fmt.Errorf("the input name holds %q, which is not a feature name: letters, digits, '.', '_' and '-', starting with a letter or digit", n)
		}
	}
	state, err := task.Choice("state", "present", "absent")
	if err != nil {
		return err
	}
	if state == "" {
		state = "present"
	}
	includeParent, _, err := task.Bool("includeParent")
	if err != nil {
		return err
	}
	source := task.Input("source")
	if err := check.Line("source", source); err != nil {
		return err
	}
	s, err := open()
	if err != nil {
		return err
	}
	if !s.Elevated() {
		return dism.ErrNotElevated
	}
	out, _, err := dism.Run(s, "/Get-Features", "/Format:Table")
	if err != nil {
		return fmt.Errorf("read the optional features: %w", err)
	}
	// DISM takes feature names as written, so the names to change are the machine's own spelling.
	have := map[string][2]string{}
	for _, row := range dism.Table(out) {
		if len(row) >= 2 {
			have[strings.ToLower(row[0])] = [2]string{row[0], row[1]}
		}
	}
	if len(have) == 0 {
		return errors.New("read the optional features: dism.exe listed none")
	}
	reboot := false
	var todo []string
	seen := map[string]bool{}
	for _, n := range names {
		f, ok := have[strings.ToLower(n)]
		if !ok {
			return fmt.Errorf("the input name holds %s, which is not an optional feature of this machine (dism.exe /Online /Get-Features lists them)", n)
		}
		if seen[f[0]] {
			continue
		}
		seen[f[0]] = true
		st := strings.ToLower(f[1])
		task.Log("Feature %s: %s", f[0], f[1])
		// A pending state is the change already made, waiting for a restart.
		if strings.HasSuffix(st, "pending") {
			reboot = true
		}
		enabled := st == "enabled" || st == "enable pending"
		if enabled != (state == "present") {
			todo = append(todo, f[0])
		}
	}
	for _, name := range todo {
		args := []string{"/Disable-Feature", "/FeatureName:" + name}
		verb := "disable"
		if state == "present" {
			verb = "enable"
			args[0] = "/Enable-Feature"
			if includeParent {
				args = append(args, "/All")
			}
			if source != "" {
				args = append(args, "/Source:"+source)
			}
		}
		err := r.Change(verb+" the optional feature "+name, func() error {
			_, restart, err := dism.Run(s, append(args, "/NoRestart")...)
			reboot = reboot || restart
			return err
		})
		if err != nil {
			task.SetOutput("rebootRequired", strconv.FormatBool(reboot))
			return err
		}
	}
	if reboot {
		task.Warning("A restart is needed to finish the change; this task never restarts the machine")
	}
	task.SetOutput("rebootRequired", strconv.FormatBool(reboot))
	return nil
}
