// SPDX-License-Identifier: Apache-2.0

package main

import (
	"fmt"
	"os"
	"strings"

	"minzo.dev/plugins/internal/task"
	"minzo.dev/plugins/windows/internal/check"
)

// account is what this task sets on a local user.
type account struct {
	FullName, Description                string
	NeverExpires, CannotChange, Disabled bool
}

// users is the machine's local accounts. Get reports found=false for a user that does not exist;
// Update changes only the fields that differ; Groups lists the user's local groups.
type users interface {
	Get(name string) (a account, found bool, err error)
	Create(name, password string, a account) error
	Update(name string, a account) error
	SetPassword(name, password string) error
	PasswordMatches(name, password string) (bool, error)
	Delete(name string) error
	Groups(name string) ([]string, error)
	AddToGroup(group, name string) error
	RemoveFromGroup(group, name string) error
}

func run(r *task.Run, open func() (users, error)) error {
	name, err := task.Required("name")
	if err != nil {
		return err
	}
	if err := check.Account("name", name, 20); err != nil {
		return err
	}
	// The password is read exactly as given and masked before anything else is written.
	password := os.Getenv("INPUT_PASSWORD")
	if password != "" {
		fmt.Fprintf(task.Out, "##mz[task.setsecret]%s\n", task.Escape(password))
	}
	state, err := task.Choice("state", "present", "absent")
	if err != nil {
		return err
	}
	update, err := task.Choice("updatePassword", "on_create", "always")
	if err != nil {
		return err
	}
	action, err := task.Choice("groupsAction", "add", "remove", "replace")
	if err != nil {
		return err
	}
	fullName, description := task.Input("fullName"), task.Input("description")
	type flag struct {
		input string
		field *bool
	}
	var want account
	flags := []flag{{"passwordNeverExpires", &want.NeverExpires}, {"userCannotChangePassword", &want.CannotChange}, {"accountDisabled", &want.Disabled}}
	set := map[string]bool{}
	for _, f := range flags {
		v, ok, err := task.Bool(f.input)
		if err != nil {
			return err
		}
		*f.field, set[f.input] = v, ok
	}
	groups := task.List("groups")
	for _, g := range groups {
		if err := check.Account("groups", g, 256); err != nil {
			return err
		}
	}

	u, err := open()
	if err != nil {
		return err
	}
	cur, found, err := u.Get(name)
	if err != nil {
		return err
	}
	if state == "absent" {
		if !found {
			task.Log("The user %s does not exist", name)
			return nil
		}
		return r.Change("delete the user "+name, func() error { return u.Delete(name) })
	}

	var curGroups []string
	if !found {
		if password == "" {
			return fmt.Errorf("the user %s does not exist and creating it needs a password", name)
		}
		want.FullName, want.Description = fullName, description
		if err := r.Change("create the user "+name, func() error { return u.Create(name, password, want) }); err != nil {
			return err
		}
		// Windows puts a new account in Users itself, so the groups are read back before comparing.
		if !r.CheckOnly && len(groups) > 0 {
			if curGroups, err = u.Groups(name); err != nil {
				return err
			}
		}
	} else {
		task.Log("The user %s exists", name)
		// Inputs left empty keep what the account has.
		next := cur
		var what []string
		if fullName != "" && fullName != cur.FullName {
			next.FullName, what = fullName, append(what, fmt.Sprintf("full name %q", fullName))
		}
		if description != "" && description != cur.Description {
			next.Description, what = description, append(what, fmt.Sprintf("description %q", description))
		}
		curFlags := []bool{cur.NeverExpires, cur.CannotChange, cur.Disabled}
		nextFlags := []*bool{&next.NeverExpires, &next.CannotChange, &next.Disabled}
		for i, f := range flags {
			if set[f.input] && *f.field != curFlags[i] {
				*nextFlags[i], what = *f.field, append(what, fmt.Sprintf("%s %v", f.input, *f.field))
			}
		}
		if len(what) > 0 {
			if err := r.Change("set "+strings.Join(what, ", ")+" on "+name, func() error { return u.Update(name, next) }); err != nil {
				return err
			}
		}
		if password != "" && update == "always" && r.CheckOnly {
			// The test is a real logon, and a failed one counts toward the lockout, so check only never makes it.
			task.Warning(fmt.Sprintf("Check only does not test the password of %s, as a failed test logon counts toward the account lockout; a real run tests it and sets it if it differs", name))
		} else if password != "" && update == "always" {
			same, err := u.PasswordMatches(name, password)
			if err != nil {
				return err
			}
			if !same {
				if err := r.Change("set the password of "+name, func() error { return u.SetPassword(name, password) }); err != nil {
					return err
				}
			}
		}
		if len(groups) > 0 {
			if curGroups, err = u.Groups(name); err != nil {
				return err
			}
		}
	}
	add, remove := diff(curGroups, groups, action)
	for _, g := range add {
		if err := r.Change(fmt.Sprintf("add %s to the group %s", name, g), func() error { return u.AddToGroup(g, name) }); err != nil {
			return err
		}
	}
	for _, g := range remove {
		if err := r.Change(fmt.Sprintf("remove %s from the group %s", name, g), func() error { return u.RemoveFromGroup(g, name) }); err != nil {
			return err
		}
	}
	return nil
}

// diff lists the groups to join and to leave so that cur meets want under action add, remove or
// replace, matching names without case. An empty want changes nothing.
func diff(cur, want []string, action string) (add, remove []string) {
	in := func(list []string, s string) bool {
		for _, x := range list {
			if strings.EqualFold(x, s) {
				return true
			}
		}
		return false
	}
	for _, g := range want {
		if action != "remove" && !in(cur, g) && !in(add, g) {
			add = append(add, g)
		}
		if action == "remove" && in(cur, g) && !in(remove, g) {
			remove = append(remove, g)
		}
	}
	if action == "replace" && len(want) > 0 {
		for _, g := range cur {
			if !in(want, g) {
				remove = append(remove, g)
			}
		}
	}
	return add, remove
}
