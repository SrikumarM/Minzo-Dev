// SPDX-License-Identifier: Apache-2.0

package main

import (
	"fmt"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"minzo.dev/plugins/internal/task"
)

// runner runs a program with args and stdin; tests pass a fake.
type runner func(stdin, name string, args ...string) error

// validName keeps names that the shadow tools accept and that cannot be read as an option.
var validName = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9_.-]{0,31}$`)

// account is a user's line in /etc/passwd.
type account struct {
	uid, gid             int
	comment, home, shell string
}

// groupDB is /etc/group: each group's id and members.
type groupDB struct {
	gid     map[string]int
	members map[string][]string
}

func run(r *task.Run, root string, cmd runner) error {
	name, err := task.Required("name")
	if err != nil {
		return err
	}
	if !validName.MatchString(name) {
		return fmt.Errorf("the user name %q is not valid: use letters, digits, _, . and -, at most 32, not starting with - or .", name)
	}
	hash := task.Input("passwordHash")
	if hash != "" {
		fmt.Fprintf(task.Out, "##mz[task.setsecret]%s\n", task.Escape(hash))
	}
	state, err := task.Choice("state", "present", "absent")
	if err != nil {
		return err
	}
	uid, err := task.Int("uid", -1)
	if err != nil {
		return err
	}
	if task.Input("uid") != "" && uid < 0 {
		return fmt.Errorf("the input uid is %d, not 0 or more", uid)
	}
	bools := map[string]bool{}
	for _, b := range []struct {
		name string
		def  bool
	}{{"appendGroups", true}, {"createHome", true}, {"system", false}, {"removeHome", false}} {
		v, set, err := task.Bool(b.name)
		if err != nil {
			return err
		}
		bools[b.name] = v || !set && b.def
	}
	group, shell, home, comment := task.Input("group"), task.Input("shell"), task.Input("home"), task.Input("comment")
	groups := task.List("groups")
	for in, v := range map[string]string{"group": group, "shell": shell, "home": home, "comment": comment, "passwordHash": hash} {
		if strings.ContainsAny(v, ":\n\r") {
			return fmt.Errorf("the input %s may not hold a colon or a line break", in)
		}
	}
	for in, v := range map[string]string{"shell": shell, "home": home} {
		if v != "" && (!path.IsAbs(v) || slices.Contains(strings.Split(v, "/"), "..")) {
			return fmt.Errorf("the input %s %q must be an absolute path without .. parts", in, v)
		}
	}

	// shortcut: reads the local /etc files only, so LDAP or NIS accounts count as missing; use getent if those are needed.
	cur, found, err := readAccount(root, name)
	if err != nil {
		return err
	}
	if state == "absent" {
		if !found {
			task.Log("User %s does not exist", name)
			return nil
		}
		args := []string{}
		if bools["removeHome"] {
			args = append(args, "-r")
		}
		return r.Change("remove user "+name, func() error { return cmd("", "userdel", append(args, "--", name)...) })
	}

	db, err := readGroups(root)
	if err != nil {
		return err
	}
	gid := -1
	if group != "" {
		if gid, err = db.resolve(group); err != nil {
			return err
		}
	}
	for _, g := range groups {
		if _, ok := db.gid[g]; !ok {
			return fmt.Errorf("the group %s does not exist", g)
		}
	}
	setPassword := func() error { return cmd(name+":"+hash+"\n", "chpasswd", "-e") }

	if !found {
		args := []string{}
		if uid >= 0 {
			args = append(args, "-u", strconv.Itoa(uid))
		}
		if gid >= 0 {
			args = append(args, "-g", strconv.Itoa(gid))
		}
		if len(groups) > 0 {
			args = append(args, "-G", strings.Join(groups, ","))
		}
		for _, o := range [][2]string{{"-s", shell}, {"-d", home}, {"-c", comment}} {
			if o[1] != "" {
				args = append(args, o[0], o[1])
			}
		}
		// Debian's useradd creates no home unless told, so say it either way.
		args = append(args, map[bool]string{true: "-m", false: "-M"}[bools["createHome"]])
		if bools["system"] {
			args = append(args, "-r")
		}
		return r.Change("create user "+name, func() error {
			if err := cmd("", "useradd", append(args, "--", name)...); err != nil || hash == "" {
				return err
			}
			return setPassword()
		})
	}

	task.Log("User %s exists: uid %d, gid %d, home %s, shell %s", name, cur.uid, cur.gid, cur.home, cur.shell)
	usermod := func(what string, args ...string) error {
		return r.Change("user "+name+": "+what, func() error { return cmd("", "usermod", append(args, "--", name)...) })
	}
	if uid >= 0 && uid != cur.uid {
		if err := usermod(fmt.Sprintf("change the id from %d to %d", cur.uid, uid), "-u", strconv.Itoa(uid)); err != nil {
			return err
		}
	}
	if gid >= 0 && gid != cur.gid {
		if err := usermod(fmt.Sprintf("change the primary group from %d to %d", cur.gid, gid), "-g", strconv.Itoa(gid)); err != nil {
			return err
		}
	}
	for _, c := range []struct{ what, flag, want, have string }{
		{"change the shell", "-s", shell, cur.shell},
		{"change the home folder", "-d", home, cur.home},
		{"change the comment", "-c", comment, cur.comment},
	} {
		if c.want != "" && c.want != c.have {
			if err := usermod(fmt.Sprintf("%s from %q to %q", c.what, c.have, c.want), c.flag, c.want); err != nil {
				return err
			}
		}
	}
	if len(groups) > 0 {
		have := db.memberOf(name)
		if bools["appendGroups"] {
			var missing []string
			for _, g := range groups {
				if !slices.Contains(have, g) {
					missing = append(missing, g)
				}
			}
			if len(missing) > 0 {
				if err := usermod("add the groups "+strings.Join(missing, ", "), "-a", "-G", strings.Join(missing, ",")); err != nil {
					return err
				}
			}
		} else if want := slices.Compact(slices.Sorted(slices.Values(groups))); !slices.Equal(want, have) {
			if err := usermod(fmt.Sprintf("set the groups to %s (were %s)", strings.Join(want, ", "), strings.Join(have, ", ")), "-G", strings.Join(want, ",")); err != nil {
				return err
			}
		}
	}
	if hash != "" {
		have, err := readShadow(root, name)
		if err != nil {
			return err
		}
		if have != hash {
			return r.Change("user "+name+": set the password", setPassword)
		}
	}
	return nil
}

// readDB reads root/etc/<file> as lines of colon-separated fields.
func readDB(root, file string) ([][]string, error) {
	data, err := os.ReadFile(filepath.Join(root, "etc", file))
	if err != nil {
		return nil, fmt.Errorf("read /etc/%s: %w", file, err)
	}
	var rows [][]string
	for line := range strings.Lines(string(data)) {
		if line = strings.TrimRight(line, "\r\n"); line != "" {
			rows = append(rows, strings.Split(line, ":"))
		}
	}
	return rows, nil
}

func readAccount(root, name string) (account, bool, error) {
	rows, err := readDB(root, "passwd")
	if err != nil {
		return account{}, false, err
	}
	for _, f := range rows {
		if len(f) < 7 || f[0] != name {
			continue
		}
		uid, err1 := strconv.Atoi(f[2])
		gid, err2 := strconv.Atoi(f[3])
		if err1 != nil || err2 != nil {
			return account{}, false, fmt.Errorf("/etc/passwd has a bad uid or gid for %s", name)
		}
		return account{uid: uid, gid: gid, comment: f[4], home: f[5], shell: f[6]}, true, nil
	}
	return account{}, false, nil
}

func readGroups(root string) (*groupDB, error) {
	rows, err := readDB(root, "group")
	if err != nil {
		return nil, err
	}
	db := &groupDB{gid: map[string]int{}, members: map[string][]string{}}
	for _, f := range rows {
		if len(f) < 4 {
			continue
		}
		gid, err := strconv.Atoi(f[2])
		if err != nil {
			return nil, fmt.Errorf("/etc/group has a bad gid for %s", f[0])
		}
		db.gid[f[0]] = gid
		if f[3] != "" {
			db.members[f[0]] = strings.Split(f[3], ",")
		}
	}
	return db, nil
}

// resolve turns a group name or id into an id that exists.
func (db *groupDB) resolve(group string) (int, error) {
	if gid, ok := db.gid[group]; ok {
		return gid, nil
	}
	if gid, err := strconv.Atoi(group); err == nil {
		for _, g := range db.gid {
			if g == gid {
				return gid, nil
			}
		}
	}
	return 0, fmt.Errorf("the group %s does not exist", group)
}

// memberOf lists the groups that name the user as a member, sorted.
func (db *groupDB) memberOf(user string) []string {
	var out []string
	for g, m := range db.members {
		if slices.Contains(m, user) {
			out = append(out, g)
		}
	}
	slices.Sort(out)
	return out
}

// readShadow returns the user's password field; reading /etc/shadow needs root.
func readShadow(root, name string) (string, error) {
	rows, err := readDB(root, "shadow")
	if err != nil {
		return "", fmt.Errorf("%w (comparing passwordHash needs root rights)", err)
	}
	for _, f := range rows {
		if len(f) >= 2 && f[0] == name {
			return f[1], nil
		}
	}
	return "", nil
}
