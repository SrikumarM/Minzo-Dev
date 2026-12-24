// SPDX-License-Identifier: Apache-2.0

package main

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"

	"minzo.dev/plugins/internal/task"
)

// runner runs a program with args; tests pass a fake.
type runner func(name string, args ...string) error

// validName keeps names that the shadow tools accept and that cannot be read as an option.
var validName = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9_.-]{0,31}$`)

func run(r *task.Run, root string, cmd runner) error {
	name, err := task.Required("name")
	if err != nil {
		return err
	}
	if !validName.MatchString(name) {
		return fmt.Errorf("the group name %q is not valid: use letters, digits, _, . and -, at most 32, not starting with - or .", name)
	}
	state, err := task.Choice("state", "present", "absent")
	if err != nil {
		return err
	}
	gid, err := task.Int("gid", -1)
	if err != nil {
		return err
	}
	if task.Input("gid") != "" && gid < 0 {
		return fmt.Errorf("the input gid is %d, not 0 or more", gid)
	}
	system, _, err := task.Bool("system")
	if err != nil {
		return err
	}

	// shortcut: reads the local /etc/group only, so LDAP or NIS groups count as missing; use getent if those are needed.
	cur, found, err := lookup(root, name)
	if err != nil {
		return err
	}
	if state == "absent" {
		if !found {
			task.Log("Group %s does not exist", name)
			return nil
		}
		return r.Change("remove group "+name, func() error { return cmd("groupdel", "--", name) })
	}
	if !found {
		args := []string{}
		if gid >= 0 {
			args = append(args, "-g", strconv.Itoa(gid))
		}
		if system {
			args = append(args, "-r")
		}
		return r.Change("create group "+name, func() error { return cmd("groupadd", append(args, "--", name)...) })
	}
	task.Log("Group %s exists with id %d", name, cur)
	if gid >= 0 && gid != cur {
		return r.Change(fmt.Sprintf("change the id of group %s from %d to %d", name, cur, gid),
			func() error { return cmd("groupmod", "-g", strconv.Itoa(gid), "--", name) })
	}
	return nil
}

// lookup finds the group's id in root/etc/group.
func lookup(root, name string) (gid int, found bool, err error) {
	data, err := os.ReadFile(filepath.Join(root, "etc", "group"))
	if err != nil {
		return 0, false, fmt.Errorf("read the group file: %w", err)
	}
	for line := range strings.Lines(string(data)) {
		f := strings.Split(strings.TrimRight(line, "\r\n"), ":")
		if len(f) >= 3 && f[0] == name {
			gid, err := strconv.Atoi(f[2])
			if err != nil {
				return 0, false, fmt.Errorf("the group file has a bad id for %s: %q", name, f[2])
			}
			return gid, true, nil
		}
	}
	return 0, false, nil
}
