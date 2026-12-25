// SPDX-License-Identifier: Apache-2.0

package main

import (
	"fmt"
	"regexp"
	"slices"
	"strings"

	"minzo.dev/plugins/internal/task"
	"minzo.dev/plugins/windows/internal/check"
)

// member is an account by its security id, with its DOMAIN\name for the log.
type member struct{ SID, Name string }

// policy is the local security policy. Holders fails, naming the input, for a right Windows does not
// know; Self is the agent's account and the groups in its token.
type policy interface {
	Holders(right string) ([]member, error)
	Resolve(account string) (member, error)
	Self() (user string, groups []string, err error)
	Add(right, sid string) error
	Remove(right, sid string) error
}

var rightName = regexp.MustCompile(`^Se[A-Za-z]{1,60}(Right|Privilege)$`)

// guardedLogon are the logon rights an agent running as an ordinary account may need to start or run jobs.
var guardedLogon = []string{"SeServiceLogonRight", "SeBatchLogonRight"}

// serviceAccounts are Local System, Local Service and Network Service, which log on without those rights.
var serviceAccounts = []string{"S-1-5-18", "S-1-5-19", "S-1-5-20"}

func run(r *task.Run, open func() (policy, error)) error {
	name, err := task.Required("name")
	if err != nil {
		return err
	}
	if !rightName.MatchString(name) {
		return fmt.Errorf("the input name is %q; give a right or privilege constant such as SeServiceLogonRight or SeBackupPrivilege", name)
	}
	accounts := task.List("users")
	if len(accounts) == 0 {
		return fmt.Errorf("the input users is required: list at least one user or group")
	}
	for _, a := range accounts {
		if err := check.Line("users", a); err != nil {
			return err
		}
	}
	action, err := task.Choice("action", "add", "remove", "set")
	if err != nil {
		return err
	}
	if action == "" {
		action = "set"
	}

	p, err := open()
	if err != nil {
		return err
	}
	var want []member
	for _, a := range accounts {
		m, err := p.Resolve(a)
		if err != nil {
			return fmt.Errorf("the input users: %w", err)
		}
		if !has(want, m.SID) {
			want = append(want, m)
		}
	}
	cur, err := p.Holders(name)
	if err != nil {
		return err
	}
	var add, remove []member
	for _, m := range want {
		if action != "remove" && !has(cur, m.SID) {
			add = append(add, m)
		}
		if action == "remove" && has(cur, m.SID) {
			remove = append(remove, m)
		}
	}
	if action == "set" {
		for _, m := range cur {
			if !has(want, m.SID) {
				remove = append(remove, m)
			}
		}
	}
	if err := guard(p, name, cur, add, remove); err != nil {
		return err
	}

	var added, removed []string
	defer func() {
		task.SetOutput("added", strings.Join(added, ","))
		task.SetOutput("removed", strings.Join(removed, ","))
	}()
	for _, m := range add {
		if err := r.Change(fmt.Sprintf("give %s to %s", name, m.Name), func() error { return p.Add(name, m.SID) }); err != nil {
			return err
		}
		added = append(added, m.Name)
	}
	for _, m := range remove {
		if err := r.Change(fmt.Sprintf("take %s from %s", name, m.Name), func() error { return p.Remove(name, m.SID) }); err != nil {
			return err
		}
		removed = append(removed, m.Name)
	}
	return nil
}

// guard refuses a change that could lock the agent out: a deny logon right given to its account or one of
// its groups, or a logon right it needs taken from every one of them. It runs before any change, also in checkOnly.
func guard(p policy, name string, cur, add, remove []member) error {
	deny := len(name) > 6 && strings.EqualFold(name[:6], "SeDeny")
	guarded := slices.ContainsFunc(guardedLogon, func(g string) bool { return strings.EqualFold(g, name) })
	if !(deny && len(add) > 0) && !(guarded && len(remove) > 0) {
		return nil
	}
	user, groups, err := p.Self()
	if err != nil {
		return err
	}
	mine := func(sid string) bool {
		return strings.EqualFold(sid, user) || slices.ContainsFunc(groups, func(g string) bool { return strings.EqualFold(g, sid) })
	}
	if deny {
		for _, m := range add {
			if mine(m.SID) {
				return fmt.Errorf("refused: giving %s to %s could lock the agent out, as the agent runs as that account or is a member of it", name, m.Name)
			}
		}
		return nil
	}
	if slices.ContainsFunc(serviceAccounts, func(s string) bool { return strings.EqualFold(s, user) }) {
		return nil
	}
	held, left := false, false
	for _, m := range cur {
		if mine(m.SID) {
			held = true
			left = left || !has(remove, m.SID)
		}
	}
	if held && !left {
		return fmt.Errorf("refused: this would take %s from every account and group the agent runs with, so the agent could not log on again", name)
	}
	return nil
}

func has(list []member, sid string) bool {
	return slices.ContainsFunc(list, func(x member) bool { return strings.EqualFold(x.SID, sid) })
}
