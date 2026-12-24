// SPDX-License-Identifier: Apache-2.0

package main

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strings"

	"minzo.dev/plugins/internal/task"
	"minzo.dev/plugins/internal/textfile"
)

// machine is where the task acts: root "" is the real machine, a test folder in tests.
type machine struct {
	root   string
	isRoot func() bool
}

// real maps an absolute slash path such as /proc/sys/x onto the machine.
func (m machine) real(p string) string { return filepath.Join(m.root, filepath.FromSlash(p)) }

const defaultFile = "/etc/sysctl.d/99-minzo.conf"

var (
	validName = regexp.MustCompile(`^[a-z0-9_][a-z0-9_./-]{0,254}$`)
	// validBase is a file name systemd-sysctl and sysctl --system read: *.conf, not hidden.
	validBase = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9_.-]{0,250}\.conf$`)
)

// keyPath is name as a path under /proc/sys. As sysctl reads a name: when its first separator is a dot,
// dots and slashes swap, so the interface eth0.100 is written net.ipv4.conf.eth0/100.rp_filter.
func keyPath(name string) string {
	if i := strings.IndexAny(name, "./"); i < 0 || name[i] == '/' {
		return name
	}
	return strings.Map(func(c rune) rune {
		switch c {
		case '.':
			return '/'
		case '/':
			return '.'
		}
		return c
	}, name)
}

// norm is a value with its runs of spaces and tabs as one space: the kernel prints several values with tabs.
func norm(v string) string { return strings.Join(strings.Fields(v), " ") }

// lineKey is the parameter path and value a sysctl file line sets; key "" for a blank line or a comment.
func lineKey(l string) (key, value string) {
	l = strings.TrimSpace(l)
	if l == "" || l[0] == '#' || l[0] == ';' {
		return "", ""
	}
	k, v, ok := strings.Cut(strings.TrimPrefix(l, "-"), "=") // a leading - tells systemd-sysctl to ignore errors
	if !ok {
		return "", ""
	}
	return keyPath(strings.TrimSpace(k)), norm(v)
}

func run(r *task.Run, m machine) error {
	name, err := task.Required("name")
	if err != nil {
		return err
	}
	if !validName.MatchString(name) {
		return fmt.Errorf("the input name %q is not a kernel parameter name: use lower-case letters, digits and _ . - /, not starting with - . or /", name)
	}
	key := keyPath(name)
	for _, s := range strings.Split(key, "/") {
		if s == "" || s == "." || s == ".." {
			return fmt.Errorf("the input name %q has an empty, . or .. part", name)
		}
	}
	value := task.Input("value")
	if strings.ContainsFunc(value, func(c rune) bool { return c < ' ' && c != '\t' || c == 0x7f }) {
		return errors.New("the input value must be one line, without a line break or control character")
	}
	if len(value) > 4096 {
		return errors.New("the input value is longer than 4096 bytes")
	}
	value = norm(value)
	state, err := task.Choice("state", "present", "absent")
	if err != nil {
		return err
	}
	if state == "" {
		state = "present"
	}
	file := task.Input("sysctlFile")
	if file == "" {
		file = defaultFile
	}
	if _, base := path.Split(file); file != "/etc/sysctl.conf" && (file != "/etc/sysctl.d/"+base || !validBase.MatchString(base)) {
		return fmt.Errorf("the input sysctlFile %q must be a .conf file directly in /etc/sysctl.d, or /etc/sysctl.conf", file)
	}
	apply, applySet, err := task.Bool("apply")
	if err != nil {
		return err
	}
	if !applySet {
		apply = true
	}
	if state == "present" && value == "" {
		return errors.New("the input value is required when the state is present")
	}
	if state == "absent" && value != "" {
		return errors.New("the input value is not used when the state is absent: leave it empty")
	}

	var live, cur string
	if state == "present" {
		if _, err := os.Stat(m.real("/proc/sys")); err != nil {
			return errors.New("there is no /proc/sys on this machine: LinuxSysctl needs Linux with /proc mounted")
		}
		live = m.real("/proc/sys/" + key)
		fi, err := os.Stat(live)
		switch {
		case errors.Is(err, fs.ErrNotExist):
			return fmt.Errorf("the kernel parameter %s does not exist on this machine (no /proc/sys/%s)", name, key)
		case err != nil:
			return err
		case fi.IsDir():
			return fmt.Errorf("the input name %s is a group of kernel parameters, not one parameter", name)
		}
		data, err := os.ReadFile(live)
		if err != nil {
			return fmt.Errorf("read the kernel parameter %s: %w", name, err)
		}
		cur = norm(string(data))
		task.Log("%s is %s now", name, cur)
	}
	needLive := state == "present" && cur != value
	if needLive && !apply {
		task.Log("apply is false: %s keeps %s until the machine restarts", name, cur)
		needLive = false
	}

	d, err := textfile.Read(m.real(file))
	if err != nil {
		return err
	}
	var lines []string
	found, edited := false, false
	for _, l := range d.Lines {
		k, v := lineKey(l)
		switch {
		case k != key:
		case state == "present" && !found:
			found = true
			if v != value {
				l, edited = name+" = "+value, true
			}
		default: // absent, or a later line for the same parameter, which would win at start
			edited = true
			continue
		}
		lines = append(lines, l)
	}
	if state == "present" && !found {
		lines, edited = append(lines, name+" = "+value), true
	}
	d.Lines = lines

	if !r.CheckOnly && (needLive || edited) && !m.isRoot() {
		return fmt.Errorf("changing the kernel parameter %s needs root: run the agent as root", name)
	}
	if needLive {
		err := r.Change(fmt.Sprintf("set %s to %s (was %s)", name, value, cur), func() error {
			f, err := os.OpenFile(live, os.O_WRONLY|os.O_TRUNC, 0)
			if err != nil {
				return err
			}
			if _, err := f.WriteString(value); err != nil {
				f.Close()
				return err
			}
			if err := f.Close(); err != nil {
				return err
			}
			if data, err := os.ReadFile(live); err == nil && norm(string(data)) != value {
				task.Warning(fmt.Sprintf("the kernel took %s for %s as %s", value, name, norm(string(data))))
			}
			return nil
		})
		if err != nil {
			return err
		}
	}
	what := "set " + name + " = " + value
	if state == "absent" {
		what = "remove " + name
		if edited {
			task.Log("%s keeps its running value until the machine restarts", name)
		}
	}
	return textfile.Save(r, m.real(file), d, false, what)
}
