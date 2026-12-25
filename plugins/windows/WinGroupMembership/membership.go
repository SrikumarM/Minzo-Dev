// SPDX-License-Identifier: Apache-2.0

package main

import (
	"fmt"
	"slices"
	"strings"

	"minzo.dev/plugins/internal/task"
	"minzo.dev/plugins/windows/internal/check"
)

// sidAdministrators is the built-in Administrators group, whatever its name in the machine's language.
const sidAdministrators = "S-1-5-32-544"

// member is an account by its security id, with its DOMAIN\name for the log.
type member struct{ SID, Name string }

// groups is the machine's local groups. Get reports found=false for a group that does not exist and
// the group's security id when it does; Self is the security id of the account the agent runs as and of
// every group in its token.
type groups interface {
	Get(name string) (sid string, found bool, err error)
	Members(name string) ([]member, error)
	Resolve(account string) (member, error)
	Self() (user string, groups []string, err error)
	AddMember(group, sid string) error
	RemoveMember(group, sid string) error
}

func run(r *task.Run, open func() (groups, error)) error {
	name, err := task.Required("name")
	if err != nil {
		return err
	}
	if err := check.Account("name", name, 256); err != nil {
		return err
	}
	accounts := task.List("members")
	if len(accounts) == 0 {
		return fmt.Errorf("the input members is required: list at least one user or group")
	}
	for _, a := range accounts {
		if err := check.Line("members", a); err != nil {
			return err
		}
	}
	state, err := task.Choice("state", "present", "absent", "pure")
	if err != nil {
		return err
	}
	if state == "" {
		state = "present"
	}

	g, err := open()
	if err != nil {
		return err
	}
	groupSID, found, err := g.Get(name)
	if err != nil {
		return err
	}
	if !found {
		return fmt.Errorf("the input name: the local group %s does not exist", name)
	}
	var want []member
	for _, a := range accounts {
		m, err := g.Resolve(a)
		if err != nil {
			return fmt.Errorf("the input members: %w", err)
		}
		if !has(want, m.SID) {
			want = append(want, m)
		}
	}
	cur, err := g.Members(name)
	if err != nil {
		return err
	}
	add, remove := diff(cur, want, state)

	// The refusals come before any change, so checkOnly reports them too.
	isAdmins := strings.EqualFold(groupSID, sidAdministrators)
	if len(remove) > 0 {
		self, tokenGroups, err := g.Self()
		if err != nil {
			return err
		}
		for _, m := range remove {
			if strings.EqualFold(m.SID, self) {
				return fmt.Errorf("refused: this would remove %s, the account the agent runs as, from %s", m.Name, name)
			}
		}
		// The agent may be an administrator only through a group in its token, such as CONTOSO\Domain Admins.
		mine := func(sid string) bool {
			return strings.EqualFold(sid, self) || slices.ContainsFunc(tokenGroups, func(t string) bool { return strings.EqualFold(t, sid) })
		}
		held, left := false, false
		for _, m := range cur {
			if mine(m.SID) {
				held = true
				left = left || !has(remove, m.SID)
			}
		}
		if isAdmins && held && !left {
			return fmt.Errorf("refused: this would remove from %s every group through which the agent's account is an administrator", name)
		}
	}
	after := len(cur) + len(add) - len(remove)
	if isAdmins && after == 0 {
		return fmt.Errorf("refused: this would remove the last member of %s", name)
	}

	var added, removed []string
	defer func() {
		task.SetOutput("added", strings.Join(added, ","))
		task.SetOutput("removed", strings.Join(removed, ","))
		task.SetOutput("members", strings.Join(names(cur, add, remove), ","))
	}()
	for _, m := range add {
		if err := r.Change(fmt.Sprintf("add %s to %s", m.Name, name), func() error { return g.AddMember(name, m.SID) }); err != nil {
			return err
		}
		added = append(added, m.Name)
	}
	for _, m := range remove {
		if err := r.Change(fmt.Sprintf("remove %s from %s", m.Name, name), func() error { return g.RemoveMember(name, m.SID) }); err != nil {
			return err
		}
		removed = append(removed, m.Name)
	}
	return nil
}

func has(list []member, sid string) bool {
	for _, x := range list {
		if strings.EqualFold(x.SID, sid) {
			return true
		}
	}
	return false
}

// diff lists the members to add and to remove so that cur meets want under state present, absent or pure.
func diff(cur, want []member, state string) (add, remove []member) {
	for _, m := range want {
		if state != "absent" && !has(cur, m.SID) {
			add = append(add, m)
		}
		if state == "absent" && has(cur, m.SID) {
			remove = append(remove, m)
		}
	}
	if state == "pure" {
		for _, m := range cur {
			if !has(want, m.SID) {
				remove = append(remove, m)
			}
		}
	}
	return add, remove
}

// names lists the members a real run leaves: cur plus add minus remove.
func names(cur, add, remove []member) []string {
	var out []string
	for _, m := range append(append([]member(nil), cur...), add...) {
		if !has(remove, m.SID) {
			out = append(out, m.Name)
		}
	}
	return out
}
