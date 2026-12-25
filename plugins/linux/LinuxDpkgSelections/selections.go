// SPDX-License-Identifier: Apache-2.0

package main

import (
	"errors"
	"fmt"
	"regexp"
	"strings"

	"minzo.dev/plugins/internal/task"
	"minzo.dev/plugins/internal/textdiff"
)

// result is what a program wrote and its exit code.
type result struct {
	out, errOut string
	code        int
}

// runner runs a program with stdin; the error is only for a program that could not start. Tests pass a fake.
type runner func(stdin, name string, args ...string) (result, error)

// system is the machine the task acts on.
type system struct {
	isRoot bool
	has    func(name string) bool // whether a program is on PATH
	run    runner
}

// validName is a Debian package name with an optional :arch. It has no glob characters, which dpkg
// --get-selections would expand, and cannot be read as an option.
var validName = regexp.MustCompile(`^[a-z0-9][a-z0-9+.-]{1,127}(:[a-z0-9][a-z0-9-]{0,31})?$`)

// notPresent is the before and after output for a package dpkg does not know.
const notPresent = "not present"

// errIgnored is dpkg taking no selection for a package it does not know: nothing changed.
var errIgnored = errors.New("dpkg ignored the selection")

func run(r *task.Run, s *system) error {
	name, err := task.Required("name")
	if err != nil {
		return err
	}
	if !validName.MatchString(name) {
		return fmt.Errorf("the input name %q is not a package name: use a-z, 0-9 and + . -, starting with a letter or digit, optionally with :arch", name)
	}
	if _, err := task.Required("selection"); err != nil {
		return err
	}
	selection, err := task.Choice("selection", "install", "hold", "deinstall", "purge")
	if err != nil {
		return err
	}
	diff, _, err := task.Bool("diff")
	if err != nil {
		return err
	}
	if !s.has("dpkg") {
		return errors.New("dpkg is not on PATH: LinuxDpkgSelections needs dpkg, found on Debian and Ubuntu")
	}

	before, err := s.get(name)
	if err != nil {
		return err
	}
	after := selection
	switch {
	case before == selection:
		task.Log("The selection of %s is already %s", name, selection)
	case before == "" && (selection == "deinstall" || selection == "purge"):
		task.Log("dpkg does not know the package %s, so there is nothing to %s", name, selection)
		after = notPresent
	default:
		// dpkg would ignore install or hold for a package it knows neither as installed nor as available,
		// so say so before any change, the same way in a checkOnly run.
		if before == "" {
			ok, err := s.available(name)
			if err != nil {
				return err
			}
			if !ok {
				return ignored(name)
			}
		}
		if diff {
			textdiff.Log("dpkg selection of "+name, []byte(orNotPresent(before)+"\n"), []byte(selection+"\n"))
		}
		what := fmt.Sprintf("set the selection of %s from %s to %s", name, orNotPresent(before), selection)
		// Checked before r.Change, so a run without root does not report a change it never made.
		if !r.CheckOnly && !s.isRoot {
			return errors.New("setting a dpkg selection needs root: run the agent as root")
		}
		if err := r.Change(what, func() error { return s.set(name, selection) }); err != nil {
			if errors.Is(err, errIgnored) {
				r.Changed = false
			}
			return err
		}
	}
	task.SetOutput("before", orNotPresent(before))
	task.SetOutput("after", after)
	return nil
}

func orNotPresent(s string) string {
	if s == "" {
		return notPresent
	}
	return s
}

// base is a package name without its :arch.
func base(name string) string {
	b, _, _ := strings.Cut(name, ":")
	return b
}

// get reads the package's selection with dpkg --get-selections; empty when dpkg does not know the package.
// It prints "name[:arch]<tabs>selection" lines, and for an unknown package only a note on stderr.
func (s *system) get(name string) (string, error) {
	res, err := s.run("", "dpkg", "--get-selections", "--", name)
	if err != nil {
		return "", err
	}
	if res.code != 0 {
		return "", fmt.Errorf("dpkg --get-selections %s exited with code %d: %s", name, res.code, strings.TrimSpace(res.errOut))
	}
	var found, sel []string
	for line := range strings.Lines(res.out) {
		f := strings.Fields(line)
		// dpkg matched the name, arch included; a package of one arch is listed without it.
		if len(f) == 2 && base(f[0]) == base(name) {
			found, sel = append(found, f[0]), append(sel, f[1])
		}
	}
	switch len(found) {
	case 0:
		return "", nil
	case 1:
		return sel[0], nil
	}
	return "", fmt.Errorf("the package %s is installed for more than one architecture (%s): give the input name as package:arch", name, strings.Join(found, ", "))
}

// set writes the selection through dpkg --set-selections, which needs root. dpkg only warns, and exits 0,
// for a package it does not know, so that warning is an error here.
func (s *system) set(name, selection string) error {
	res, err := s.run(name+" "+selection+"\n", "dpkg", "--set-selections")
	if err != nil {
		return err
	}
	msg := strings.TrimSpace(res.errOut)
	if res.code != 0 {
		return fmt.Errorf("dpkg --set-selections exited with code %d: %s", res.code, msg)
	}
	if strings.Contains(msg, "not in status nor available database") {
		return ignored(name)
	}
	for l := range strings.Lines(msg) {
		task.Log("%s", strings.TrimRight(l, "\r\n"))
	}
	return nil
}

func ignored(name string) error {
	return fmt.Errorf("%w: %s is in neither its status nor its available database. Install the package first, or load the list of available packages (for example apt-cache dumpavail | dpkg --merge-avail)", errIgnored, name)
}

// available tells whether dpkg's available database lists the package: dpkg --print-avail exits 0 when it
// does and 1 when it does not.
func (s *system) available(name string) (bool, error) {
	res, err := s.run("", "dpkg", "--print-avail", "--", name)
	if err != nil {
		return false, err
	}
	switch res.code {
	case 0:
		return true, nil
	case 1:
		return false, nil
	}
	return false, fmt.Errorf("dpkg --print-avail %s exited with code %d: %s", name, res.code, strings.TrimSpace(res.errOut))
}
