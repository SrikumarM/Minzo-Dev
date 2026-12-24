// SPDX-License-Identifier: Apache-2.0

package main

import (
	"fmt"
	"strings"
	"time"

	"minzo.dev/plugins/internal/task"
	"minzo.dev/plugins/windows/internal/check"
)

// service is one Windows service. Status reports running, stopped or paused once a pending change
// settles, and a start mode of auto, delayed, manual, disabled, boot or system. Start, Stop and
// Continue wait for the change to finish.
type service interface {
	Status() (state, startMode string, err error)
	SetStartMode(mode string) error
	Start() error
	Stop() error
	Continue() error
	Close()
}

// opener opens a service by name, with the timeout every wait uses; readOnly asks for query rights only.
type opener func(name string, timeout time.Duration, readOnly bool) (service, error)

func run(r *task.Run, open opener) error {
	name, err := task.Required("name")
	if err != nil {
		return err
	}
	if err := check.Line("name", name); err != nil {
		return err
	}
	if strings.ContainsAny(name, `\/`) || len(name) > 256 {
		return fmt.Errorf("the input name is %q; a service name has no \\ or / and at most 256 characters", name)
	}
	state, err := task.Choice("state", "started", "stopped", "restarted")
	if err != nil {
		return err
	}
	startMode, err := task.Choice("startMode", "auto", "delayed", "manual", "disabled")
	if err != nil {
		return err
	}
	secs, err := task.Int("timeout", 60)
	if err != nil {
		return err
	}
	if secs < 1 || secs > 86400 {
		return fmt.Errorf("the input timeout is %d; it must be 1 second or more, and at most 86400 (a day)", secs)
	}
	s, err := open(name, time.Duration(secs)*time.Second, r.CheckOnly)
	if err != nil {
		return err
	}
	defer s.Close()
	cur, mode, err := s.Status()
	if err != nil {
		return err
	}
	task.Log("Service %s: %s, start mode %s", name, cur, mode)

	// The start mode goes first, so a service set to disabled is not started afterwards by accident.
	if startMode != "" && startMode != mode {
		if err := r.Change(fmt.Sprintf("set the start mode of %s to %s", name, startMode), func() error { return s.SetStartMode(startMode) }); err != nil {
			return err
		}
	}
	do := map[string]func() error{"start": s.Start, "stop": s.Stop, "continue": s.Continue}
	for _, a := range actions(cur, state) {
		if err := r.Change(a+" "+name, do[a]); err != nil {
			return err
		}
	}
	return nil
}

// actions lists what brings a service from cur (running, stopped or paused) to want.
func actions(cur, want string) []string {
	switch {
	case want == "started" && cur == "paused":
		return []string{"continue"}
	case want == "started" && cur == "stopped", want == "restarted" && cur == "stopped":
		return []string{"start"}
	case want == "stopped" && cur != "stopped":
		return []string{"stop"}
	case want == "restarted":
		return []string{"stop", "start"}
	}
	return nil
}
