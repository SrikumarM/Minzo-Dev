// SPDX-License-Identifier: Apache-2.0

package main

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"minzo.dev/plugins/internal/task"
	"minzo.dev/plugins/internal/textfile"
)

// runner runs modprobe with args; tests pass a fake.
type runner func(args ...string) error

var (
	// validName is a module name: the kernel keeps at most 55 bytes; it never starts with - (an option).
	validName  = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9_-]{0,54}$`)
	validKey   = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9_-]{0,63}$`)
	validValue = regexp.MustCompile(`^[A-Za-z0-9_.,:+/-]{1,255}$`)
)

// geteuid is the effective user id; tests replace it.
var geteuid = os.Geteuid

// run brings the module to the wanted state; root is the folder that holds proc, sys and etc ("/" for real).
func run(r *task.Run, root string, modprobe runner) error {
	name, err := task.Required("name")
	if err != nil {
		return err
	}
	if !validName.MatchString(name) {
		return fmt.Errorf("the input name %q is not a module name: use letters, digits, _ and -, at most 55, not starting with -", name)
	}
	mod := strings.ReplaceAll(name, "-", "_") // the kernel's spelling; modprobe takes either
	params, err := readParams()
	if err != nil {
		return err
	}
	state, err := task.Choice("state", "present", "absent")
	if err != nil {
		return err
	}
	persistent, err := task.Choice("persistent", "present", "absent", "disabled")
	if err != nil {
		return err
	}
	if state == "absent" && len(params) > 0 {
		return errors.New("the input params cannot be used with state absent: nothing is loaded")
	}
	if state == "absent" && persistent == "present" {
		return errors.New("the inputs state absent and persistent present conflict: the module would be unloaded now and loaded at boot")
	}

	loaded, builtin, err := status(root, mod)
	if err != nil {
		return err
	}
	switch {
	case state == "absent" && builtin:
		return fmt.Errorf("the module %s is built into the kernel and cannot be unloaded", mod)
	case state == "absent" && loaded:
		if err := withModprobe(r, "unload the module "+mod, func() error { return modprobe("-r", "--", mod) }); err != nil {
			return err
		}
	case state == "absent":
		task.Log("The module %s is not loaded", mod)
	case builtin:
		task.Log("The module %s is built into the kernel", mod)
	case loaded:
		task.Log("The module %s is loaded", mod)
		if len(params) > 0 {
			task.Log("It is not loaded again: its params apply at its next load")
		}
	default:
		args := append([]string{"--", mod}, params...)
		if err := withModprobe(r, "load the module "+strings.Join(args[1:], " "), func() error { return modprobe(args...) }); err != nil {
			return err
		}
	}

	load := filepath.Join(root, "etc", "modules-load.d", mod+".conf")
	opts := filepath.Join(root, "etc", "modprobe.d", mod+".conf")
	switch persistent {
	case "present":
		if err := ensure(r, load, mod+"\n"); err != nil {
			return err
		}
		if len(params) > 0 {
			return ensure(r, opts, "options "+mod+" "+strings.Join(params, " ")+"\n")
		}
	case "absent":
		if err := remove(r, load); err != nil {
			return err
		}
		return remove(r, opts)
	}
	return nil
}

// readParams splits the params input into key=value items, each checked; a key appears once.
func readParams() ([]string, error) {
	raw := task.Input("params")
	if strings.ContainsAny(raw, "\r\n") {
		return nil, errors.New("the input params must be one line")
	}
	seen := map[string]bool{}
	var out []string
	for _, p := range strings.Fields(raw) {
		k, v, ok := strings.Cut(p, "=")
		if !ok || !validKey.MatchString(k) || !validValue.MatchString(v) {
			return nil, fmt.Errorf("the input params has %q, which is not key=value: a key of letters, digits, _ and -, a value of letters, digits and _ . , : + / -", p)
		}
		if k = strings.ReplaceAll(k, "-", "_"); seen[k] {
			return nil, fmt.Errorf("the input params sets %s twice", k)
		}
		seen[k] = true
		out = append(out, p)
	}
	return out, nil
}

// status reads /proc/modules; a module missing there but present in /sys/module is built into the kernel.
func status(root, mod string) (loaded, builtin bool, err error) {
	data, err := os.ReadFile(filepath.Join(root, "proc", "modules"))
	if err != nil {
		return false, false, fmt.Errorf("cannot read the loaded modules (is /proc mounted?): %w", err)
	}
	for line := range strings.Lines(string(data)) {
		if f := strings.Fields(line); len(f) > 0 && f[0] == mod {
			return true, false, nil
		}
	}
	_, err = os.Stat(filepath.Join(root, "sys", "module", mod))
	return false, err == nil, nil
}

// change is r.Change that fails first when a real change lacks root.
func change(r *task.Run, what string, apply func() error) error {
	if !r.CheckOnly && geteuid() != 0 {
		return fmt.Errorf("%s needs root: run the agent as root", what)
	}
	return r.Change(what, apply)
}

// withModprobe is change for a modprobe call: a missing modprobe fails first, so no change is reported.
func withModprobe(r *task.Run, what string, apply func() error) error {
	if !r.CheckOnly && !hasModprobe() {
		return errNoModprobe
	}
	return change(r, what, apply)
}

// ensure makes path hold exactly content.
func ensure(r *task.Run, path, content string) error {
	have, err := os.ReadFile(path)
	if err == nil && bytes.Equal(have, []byte(content)) {
		return nil
	}
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return change(r, "write "+path, func() error {
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			return err
		}
		return textfile.Write(path, []byte(content))
	})
}

// remove deletes path when it exists.
func remove(r *task.Run, path string) error {
	if _, err := os.Lstat(path); errors.Is(err, fs.ErrNotExist) {
		return nil
	} else if err != nil {
		return err
	}
	return change(r, "remove "+path, func() error { return os.Remove(path) })
}
