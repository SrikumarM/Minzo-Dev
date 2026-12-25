// SPDX-License-Identifier: Apache-2.0

package main

import (
	"errors"
	"fmt"
	"strconv"
	"strings"

	"minzo.dev/plugins/internal/task"
	"minzo.dev/plugins/windows/internal/check"
	"minzo.dev/plugins/windows/internal/ready"
)

// host is the machine's name. Active is the name in use now; Pending is the name it will have after
// the next restart, "" when Windows keeps none. SetName is the only call that changes anything.
type host interface {
	Active() (string, error)
	Pending() (string, error)
	DomainJoined() (joined bool, domain string, err error)
	SetName(name string) error
	// Ready fails when the agent cannot make a change; it is checked before a change, so a refused step reports none.
	Ready() error
}

type opener func() (host, error)

// maxName is the longest NetBIOS name; a longer DNS host name would be cut to it for NetBIOS.
const maxName = 15

// validName checks the input name before anything is read: 1 to 15 of A-Z, a-z, 0-9 and -, not only
// digits, and no hyphen first or last.
func validName(name string) error {
	if name == "" {
		return errors.New("the input name is required")
	}
	if err := check.Line("name", name); err != nil {
		return err
	}
	bad := func(why string) error { return fmt.Errorf("the input name is %q; %s", name, why) }
	for _, c := range name {
		switch {
		case c == '.':
			return bad("give the short computer name, without dots, not a full DNS name such as build-01.example.com")
		case c == ' ':
			return bad("a computer name cannot hold a space")
		case strings.ContainsRune(`\/:*?"<>|`, c):
			return bad(`a computer name cannot hold any of \ / : * ? " < > |`)
		case !('a' <= c && c <= 'z' || 'A' <= c && c <= 'Z' || '0' <= c && c <= '9' || c == '-'):
			return bad(fmt.Sprintf("%q is not allowed: use only the letters A-Z, digits and hyphens", c))
		}
	}
	switch {
	case len(name) > maxName:
		return bad(fmt.Sprintf("it has %d characters; a computer name has at most %d", len(name), maxName))
	case strings.Trim(name, "0123456789") == "":
		return bad("a computer name cannot be only digits")
	case name[0] == '-' || name[len(name)-1] == '-':
		return bad("a computer name cannot start or end with a hyphen")
	}
	return nil
}

func run(r *task.Run, open opener) error { return rename(r, task.Input("name"), open) }

// rename brings the pending name to name. Names are compared exactly, case included, as Windows keeps
// the case it was given; a change of case alone counts as a change.
func rename(r *task.Run, name string, open opener) error {
	if err := validName(name); err != nil {
		return err
	}
	h, err := open()
	if err != nil {
		return err
	}
	active, err := h.Active()
	if err != nil {
		return err
	}
	pending, err := h.Pending()
	if err != nil {
		return err
	}
	if pending == "" {
		pending = active
	}
	task.Log("The computer name is %s", active)
	if pending != active {
		task.Log("After the next restart it will be %s", pending)
	}
	if pending != name {
		joined, domain, err := h.DomainJoined()
		if err != nil {
			return err
		}
		if joined {
			return fmt.Errorf("this machine is joined to the domain %s: renaming it needs domain credentials, which this task does not take; rename it with the domain tools instead", domain)
		}
		if err := ready.Change(r, fmt.Sprintf("rename the computer to %s at the next restart", name), h.Ready, func() error { return h.SetName(name) }); err != nil {
			return err
		}
	}
	restart := active != name
	// A rename that is already pending needs the restart now; one that check only would make needs it after a real run.
	if restart && (!r.CheckOnly || pending == name) {
		task.Warning(fmt.Sprintf("A restart is needed for the new computer name %s to take effect; this task does not restart the machine", name))
	} else if restart {
		task.Log("A real run would need a restart afterwards")
	}
	task.SetOutput("restartNeeded", strconv.FormatBool(restart))
	return nil
}
