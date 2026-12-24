// SPDX-License-Identifier: Apache-2.0

package main

import (
	"fmt"
	"strings"

	"minzo.dev/plugins/internal/task"
)

// member is an account by its security id, with its DOMAIN\name for the log.
type member struct{ SID, Name string }

// groups is the machine's local groups. Get reports found=false for a group that does not exist;
// Resolve looks an account name up.
type groups interface {
	Get(name string) (description string, found bool, err error)
	Create(name, description string) error
	SetDescription(name, description string) error
	Delete(name string) error
	Members(name string) ([]member, error)
	Resolve(account string) (member, error)
	AddMember(group, sid string) error
	RemoveMember(group, sid string) error
}

func run(r *task.Run, open func() (groups, error)) error {
	name, err := task.Required("name")
	if err != nil {
		return err
	}
	if strings.ContainsAny(name, `\/[]:|<>+=;?*,"@`) || len(name) > 256 {
		return fmt.Errorf("the group name %q is not valid: it holds one of \\ / [ ] : | < > + = ; ? * , \" @ or is too long", name)
	}
	state, err := task.Choice("state", "present", "absent")
	if err != nil {
		return err
	}
	action, err := task.Choice("membersAction", "add", "remove", "replace")
	if err != nil {
		return err
	}
	description := task.Input("description")
	accounts := task.List("members")

	g, err := open()
	if err != nil {
		return err
	}
	curDesc, found, err := g.Get(name)
	if err != nil {
		return err
	}
	if state == "absent" {
		if !found {
			task.Log("The group %s does not exist", name)
			return nil
		}
		return r.Change("delete the group "+name, func() error { return g.Delete(name) })
	}

	// Members are resolved before any change, so a misspelt name fails the step before the group is created.
	var want []member
	for _, a := range accounts {
		m, err := g.Resolve(a)
		if err != nil {
			return err
		}
		want = append(want, m)
	}
	var cur []member
	if !found {
		if err := r.Change("create the group "+name, func() error { return g.Create(name, description) }); err != nil {
			return err
		}
	} else {
		task.Log("The group %s exists", name)
		if description != "" && description != curDesc {
			if err := r.Change(fmt.Sprintf("set the description of %s to %q", name, description), func() error { return g.SetDescription(name, description) }); err != nil {
				return err
			}
		}
		if cur, err = g.Members(name); err != nil {
			return err
		}
	}
	if len(want) == 0 {
		return nil
	}
	add, remove := diff(cur, want, action)
	for _, m := range add {
		if err := r.Change(fmt.Sprintf("add %s to %s", m.Name, name), func() error { return g.AddMember(name, m.SID) }); err != nil {
			return err
		}
	}
	for _, m := range remove {
		if err := r.Change(fmt.Sprintf("remove %s from %s", m.Name, name), func() error { return g.RemoveMember(name, m.SID) }); err != nil {
			return err
		}
	}
	return nil
}

// diff lists the members to add and to remove so that cur meets want under action add, remove or replace.
func diff(cur, want []member, action string) (add, remove []member) {
	in := func(list []member, m member) bool {
		for _, x := range list {
			if x.SID == m.SID {
				return true
			}
		}
		return false
	}
	for _, m := range want {
		if action != "remove" && !in(cur, m) && !in(add, m) {
			add = append(add, m)
		}
		if action == "remove" && in(cur, m) && !in(remove, m) {
			remove = append(remove, m)
		}
	}
	if action == "replace" {
		for _, m := range cur {
			if !in(want, m) {
				remove = append(remove, m)
			}
		}
	}
	return add, remove
}
