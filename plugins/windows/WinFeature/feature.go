// SPDX-License-Identifier: Apache-2.0

package main

import (
	"fmt"
	"strconv"
	"strings"

	"minzo.dev/plugins/internal/task"
	"minzo.dev/plugins/windows/internal/check"
	"minzo.dev/plugins/windows/internal/ready"
)

// feature is one Windows feature as the machine reports it; Sub names its sub features, on Windows Server only.
type feature struct {
	Name      string
	Installed bool
	Sub       []string
}

type options struct {
	subFeatures, managementTools bool
	source                       string
}

// features is the machine's feature store: Server roles and features, or a client's optional features.
// Install and Remove report whether the change asks for a restart.
type features interface {
	Server() bool
	Read() ([]feature, error)
	Install(names []string, o options) (restart bool, err error)
	Remove(names []string, o options) (restart bool, err error)
	// Ready fails when the agent cannot make a change; it is checked before a change, so a refused step reports none.
	Ready() error
}

func run(r *task.Run, open func() (features, error)) error {
	names := task.List("names")
	if len(names) == 0 {
		return fmt.Errorf("the input names is required")
	}
	state, err := task.Choice("state", "present", "absent")
	if err != nil {
		return err
	}
	if state == "" {
		state = "present"
	}
	var o options
	if o.subFeatures, _, err = task.Bool("includeSubFeatures"); err != nil {
		return err
	}
	if o.managementTools, _, err = task.Bool("includeManagementTools"); err != nil {
		return err
	}
	o.source = task.Input("source")
	if err := check.Line("source", o.source); err != nil {
		return err
	}
	f, err := open()
	if err != nil {
		return err
	}
	if o.managementTools && !f.Server() {
		task.Warning("includeManagementTools applies to Windows Server only; it is ignored on this machine")
		o.managementTools = false
	}
	list, err := f.Read()
	if err != nil {
		return err
	}
	all := map[string]feature{}
	for _, ft := range list {
		all[strings.ToLower(ft.Name)] = ft
	}
	var todo []string
	for _, n := range names {
		ft, ok := all[strings.ToLower(n)]
		if !ok {
			return fmt.Errorf("the feature %s does not exist on this machine", n)
		}
		present := installed(ft, all, o.subFeatures && f.Server(), map[string]bool{})
		task.Log("Feature %s: %s", ft.Name, map[bool]string{true: "present", false: "absent"}[present])
		if state == "present" && !present || state == "absent" && ft.Installed {
			todo = append(todo, ft.Name)
		}
	}
	restart := false
	if len(todo) > 0 {
		verb := map[bool]map[string]string{true: {"present": "install", "absent": "remove"}, false: {"present": "enable", "absent": "disable"}}[f.Server()][state]
		err = ready.Change(r, verb+" "+strings.Join(todo, ", "), f.Ready, func() (err error) {
			if state == "present" {
				restart, err = f.Install(todo, o)
			} else {
				restart, err = f.Remove(todo, o)
			}
			return err
		})
		if err != nil {
			return err
		}
	}
	if restart {
		task.Warning("A restart is needed to finish the change; this task does not restart the machine")
	}
	task.SetOutput("restartNeeded", strconv.FormatBool(restart))
	return nil
}

// installed reports whether ft is installed and, with sub, every sub feature below it as well.
func installed(ft feature, all map[string]feature, sub bool, seen map[string]bool) bool {
	if !ft.Installed || !sub {
		return ft.Installed
	}
	seen[strings.ToLower(ft.Name)] = true
	for _, s := range ft.Sub {
		c, ok := all[strings.ToLower(s)]
		if ok && !seen[strings.ToLower(s)] && !installed(c, all, sub, seen) {
			return false
		}
	}
	return true
}
