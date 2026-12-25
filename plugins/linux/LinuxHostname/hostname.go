// SPDX-License-Identifier: Apache-2.0

package main

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"syscall"

	"minzo.dev/plugins/internal/task"
	"minzo.dev/plugins/internal/textfile"
)

// system is the machine the task reads and changes; tests pass a fake with a temporary root.
type system struct {
	root     string // prefix of /etc and /run: empty on the agent
	kernel   func() (string, error)
	lookPath func(file string) (string, error)
	run      func(name string, args ...string) error
	isRoot   func() bool
}

// label is one RFC 1123 label: letters, digits and hyphens, 1 to 63, no hyphen at either end.
var label = regexp.MustCompile(`^[A-Za-z0-9]([A-Za-z0-9-]{0,61}[A-Za-z0-9])?$`)

// maxName is the kernel's limit (HOST_NAME_MAX); RFC 1123 allows 253, which Linux cannot hold.
const maxName = 64

func validName(n string) bool {
	if len(n) > maxName {
		return false
	}
	for _, l := range strings.Split(n, ".") {
		if !label.MatchString(l) {
			return false
		}
	}
	return true
}

func run(r *task.Run, s system) error {
	name, err := task.Required("name")
	if err != nil {
		return err
	}
	if !validName(name) {
		return fmt.Errorf("the input name %q is not a valid host name: use letters, digits and hyphens in labels "+
			"separated by dots, each label 1 to 63 characters and not starting or ending with a hyphen, at most %d in all", name, maxName)
	}
	updateHosts, _, err := task.Bool("updateHosts")
	if err != nil {
		return err
	}
	use, err := task.Choice("use", "auto", "systemd", "debian", "alpine", "openrc", "redhat", "sles", "generic")
	if err != nil {
		return err
	}
	st := stores[use]
	st.path = filepath.Join(s.root, st.path)

	// Read everything first, so a read error cannot stop the task halfway through its changes.
	file := name // generic keeps no name across boots
	if use != "generic" {
		if file, err = st.read(); err != nil {
			return err
		}
	}
	kernel, err := s.kernel()
	if err != nil {
		return fmt.Errorf("read the kernel host name: %w", err)
	}
	task.Log("Host name: %q in /etc/hostname, %q in the kernel", file, kernel)
	hostsPath := filepath.Join(s.root, "/etc/hosts")
	var hosts *textfile.Doc
	if updateHosts {
		if hosts, err = textfile.Read(hostsPath); err != nil {
			return err
		}
		if !setHostsLine(hosts, name) {
			hosts = nil // already right
		}
	}

	change := func(what string, apply func() error) error {
		if !r.CheckOnly && !s.isRoot() {
			return fmt.Errorf("to %s the task needs root: run the agent as root", what)
		}
		return r.Change(what, apply)
	}

	if file != name || kernel != name {
		_, noCtl := s.lookPath("hostnamectl")
		if use == "systemd" && noCtl != nil {
			return errors.New("hostnamectl is not on PATH: use systemd needs it")
		}
		if use == "systemd" || (use == "" || use == "auto") && noCtl == nil && isDir(filepath.Join(s.root, "/run/systemd/system")) {
			err = change("set the host name to "+name+" with hostnamectl", func() error {
				return s.run("hostnamectl", "set-hostname", "--", name)
			})
			if err != nil {
				return err
			}
		} else {
			if kernel != name {
				if _, err := s.lookPath("hostname"); err != nil {
					return errors.New("hostname is not on PATH: LinuxHostname needs hostnamectl with systemd running, or the hostname tool")
				}
			}
			// The kernel first: in a container it is the part most likely to be refused, and then nothing changed.
			if kernel != name {
				err = change("set the kernel host name to "+name, func() error {
					if err := s.run("hostname", "--", name); err != nil {
						if m := err.Error(); strings.Contains(m, "not permitted") || strings.Contains(m, "must be root") {
							return fmt.Errorf("%w (in a container the kernel host name can only be set with the SYS_ADMIN "+
								"capability; give the container its name with its own hostname option instead)", err)
						}
						return err
					}
					return nil
				})
				if err != nil {
					return err
				}
			}
			if file != name {
				if err := change("write "+name+" to "+st.path, st.write(name)); err != nil {
					return err
				}
			}
		}
	}
	if hosts != nil {
		return change("set the 127.0.1.1 line of /etc/hosts to "+name, writeFile(hostsPath, hosts.Bytes()))
	}
	return nil
}

// store is the file that keeps the name across boots: a file holding only the name, or one key=value line in it.
type store struct {
	path   string // under the root
	key    string // empty: the whole file is the name
	quoted bool   // the value is written in double quotes
}

// stores are the files of each use value; auto and systemd keep /etc/hostname, which hostnamectl writes too.
var stores = map[string]store{
	"": {path: "/etc/hostname"}, "auto": {path: "/etc/hostname"}, "systemd": {path: "/etc/hostname"},
	"debian": {path: "/etc/hostname"}, "alpine": {path: "/etc/hostname"}, "generic": {},
	"openrc": {path: "/etc/conf.d/hostname", key: "hostname", quoted: true},
	"redhat": {path: "/etc/sysconfig/network", key: "HOSTNAME"},
	"sles":   {path: "/etc/HOSTNAME"},
}

func (st store) read() (string, error) {
	if st.key == "" {
		return readHostname(st.path)
	}
	d, err := textfile.Read(st.path)
	if err != nil {
		return "", err
	}
	if i := st.line(d); i >= 0 {
		_, v, _ := strings.Cut(d.Lines[i], "=")
		return strings.Trim(strings.TrimSpace(v), `"'`), nil
	}
	return "", nil
}

// line is the index of the last key= line, as a shell that reads the file keeps the last; -1 when there is none.
func (st store) line(d *textfile.Doc) int {
	for i := len(d.Lines) - 1; i >= 0; i-- {
		if k, _, ok := strings.Cut(d.Lines[i], "="); ok && strings.TrimSpace(k) == st.key {
			return i
		}
	}
	return -1
}

// write replaces the file with the name, or sets the key= line and keeps the others.
func (st store) write(name string) func() error {
	if st.key == "" {
		return writeFile(st.path, []byte(name+"\n"))
	}
	return func() error {
		d, err := textfile.Read(st.path)
		if err != nil {
			return err
		}
		line := st.key + "=" + name
		if st.quoted {
			line = st.key + `="` + name + `"`
		}
		if i := st.line(d); i >= 0 {
			d.Lines[i] = line
		} else {
			d.Lines = append(d.Lines, line)
		}
		if err := os.MkdirAll(filepath.Dir(st.path), 0o755); err != nil {
			return err
		}
		return writeFile(st.path, d.Bytes())()
	}
}

// readHostname is the first line of /etc/hostname that is not empty or a comment; "" when there is none.
func readHostname(path string) (string, error) {
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	for line := range strings.Lines(string(data)) {
		if line = strings.TrimSpace(line); line != "" && !strings.HasPrefix(line, "#") {
			return line, nil
		}
	}
	return "", nil
}

// setHostsLine makes d hold name on a 127.0.1.1 line and reports whether d changed. A line that lists
// name already is kept with its aliases; otherwise the first 127.0.1.1 line is replaced, or one added.
func setHostsLine(d *textfile.Doc, name string) bool {
	first := -1
	for i, l := range d.Lines {
		l, _, _ = strings.Cut(l, "#")
		f := strings.Fields(l)
		if len(f) == 0 || f[0] != "127.0.1.1" {
			continue
		}
		if slices.Contains(f[1:], name) {
			return false
		}
		if first < 0 {
			first = i
		}
	}
	line := "127.0.1.1 " + name
	if first < 0 {
		d.Lines = append(d.Lines, line)
	} else {
		d.Lines[first] = line
	}
	return true
}

// writeFile replaces path with data, keeping its mode and owner.
func writeFile(path string, data []byte) func() error {
	return func() error {
		err := textfile.Write(path, data)
		if errors.Is(err, syscall.EBUSY) {
			// Docker bind-mounts /etc/hostname and /etc/hosts, which a rename cannot replace: write in place.
			err = os.WriteFile(path, data, 0o644)
		}
		return err
	}
}

func isDir(path string) bool {
	fi, err := os.Stat(path)
	return err == nil && fi.IsDir()
}
