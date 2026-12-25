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
	gid, err := idInput("gid")
	if err != nil {
		return err
	}
	system, _, err := task.Bool("system")
	if err != nil {
		return err
	}
	local, _, err := task.Bool("local")
	if err != nil {
		return err
	}
	nonUnique, _, err := task.Bool("nonUnique")
	if err != nil {
		return err
	}
	force, _, err := task.Bool("force")
	if err != nil {
		return err
	}
	gidMin, err := idInput("gidMin")
	if err != nil {
		return err
	}
	gidMax, err := idInput("gidMax")
	if err != nil {
		return err
	}
	switch {
	case gidMin >= 0 && gidMax >= 0 && gidMin > gidMax:
		return fmt.Errorf("the input gidMin (%d) is more than gidMax (%d)", gidMin, gidMax)
	case nonUnique && gid < 0:
		return fmt.Errorf("the input nonUnique needs the input gid")
	case local && (nonUnique || force || gidMin >= 0 || gidMax >= 0):
		return fmt.Errorf("the input local uses the libuser tools, which have no nonUnique, force, gidMin or gidMax")
	}
	add, mod, del := "groupadd", "groupmod", "groupdel"
	if local {
		add, mod, del = "lgroupadd", "lgroupmod", "lgroupdel"
	}
	// change runs tool with args; a missing tool fails before r.Change, so nothing is reported as changed.
	change := func(what, tool string, args ...string) error {
		if !r.CheckOnly {
			if _, err := lookPath(tool); err != nil {
				return missingTool(tool)
			}
		}
		return r.Change(what, func() error { return cmd(tool, args...) })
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
		args := []string{}
		if force {
			args = append(args, "-f") // also when it is a user's primary group
		}
		return change("remove group "+name, del, append(args, "--", name)...)
	}
	unique := []string{}
	if nonUnique {
		unique = append(unique, "-o")
	}
	if !found {
		args := []string{}
		if gid >= 0 {
			args = append(append(args, "-g", strconv.Itoa(gid)), unique...)
		}
		if system {
			args = append(args, "-r")
		}
		// The range overrides login.defs for this run; a system group draws from the SYS_ range.
		prefix := ""
		if system {
			prefix = "SYS_"
		}
		if gidMin >= 0 {
			args = append(args, "-K", prefix+"GID_MIN="+strconv.Itoa(gidMin))
		}
		if gidMax >= 0 {
			args = append(args, "-K", prefix+"GID_MAX="+strconv.Itoa(gidMax))
		}
		return change("create group "+name, add, append(args, "--", name)...)
	}
	task.Log("Group %s exists with id %d", name, cur)
	if gid >= 0 && gid != cur {
		args := append(append([]string{"-g", strconv.Itoa(gid)}, unique...), "--", name)
		return change(fmt.Sprintf("change the id of group %s from %d to %d", name, cur, gid), mod, args...)
	}
	return nil
}

// idInput reads an optional id input: -1 when empty, else 0 or more.
func idInput(name string) (int, error) {
	n, err := task.Int(name, -1)
	if err == nil && task.Input(name) != "" && n < 0 {
		err = fmt.Errorf("the input %s is %d, not 0 or more", name, n)
	}
	return n, err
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
