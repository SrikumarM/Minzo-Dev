// SPDX-License-Identifier: Apache-2.0

package main

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"minzo.dev/plugins/internal/task"
)

// writable tells whether the agent may create entries in a folder; writable_unix.go sets it, tests replace it.
var writable = func(string) bool { return true }

type opts struct {
	dir            bool // a folder, not a file
	path           string
	prefix, suffix string
}

func run(r *task.Run) error {
	o, err := readInputs()
	if err != nil {
		return err
	}
	kind := "file"
	if o.dir {
		kind = "folder"
	}
	notWritable := fmt.Errorf("%s is not writable by the agent's user: needs root: run the agent as root, or pick another path", o.path)
	// Checked before r.Change, so a run that cannot write there does not report a change.
	if !r.CheckOnly && !writable(o.path) {
		return notWritable
	}
	var made string
	err = r.Change(fmt.Sprintf("create a temporary %s %s*%s in %s", kind, o.prefix, o.suffix, o.path), func() error {
		pattern := o.prefix + "*" + o.suffix
		if o.dir {
			made, err = os.MkdirTemp(o.path, pattern)
		} else {
			var f *os.File
			if f, err = os.CreateTemp(o.path, pattern); err == nil {
				made = f.Name()
				err = f.Close()
			}
		}
		if errors.Is(err, fs.ErrPermission) && os.Geteuid() != 0 {
			return notWritable
		}
		return err
	})
	if err != nil {
		return err
	}
	if made != "" {
		task.Log("Created %s", made)
		task.SetOutput("path", made)
	}
	return nil
}

// readInputs checks every input, and that the parent folder exists, before anything is created.
func readInputs() (opts, error) {
	var o opts
	state, err := task.Choice("state", "file", "directory")
	if err != nil {
		return o, err
	}
	o.dir = state == "directory"
	o.path = task.Input("path")
	if o.path == "" {
		o.path = os.TempDir()
	} else {
		if bad(o.path) {
			return o, fmt.Errorf("the input path %q must be one line without control characters", o.path)
		}
		if !filepath.IsAbs(o.path) || slices.Contains(strings.Split(filepath.ToSlash(o.path), "/"), "..") {
			return o, fmt.Errorf("the input path %q must be an absolute path without .. parts", o.path)
		}
	}
	if fi, err := os.Stat(o.path); err != nil || !fi.IsDir() {
		return o, fmt.Errorf("the input path %s must be an existing folder", o.path)
	}
	// Input trims spaces, so a prefix or suffix cannot start or end with one, which is fine for a file name.
	o.prefix = task.Input("prefix")
	if os.Getenv("INPUT_PREFIX") == "" {
		o.prefix = "mz."
	}
	o.suffix = task.Input("suffix")
	for name, v := range map[string]string{"prefix": o.prefix, "suffix": o.suffix} {
		if bad(v) || strings.ContainsAny(v, `/\`) || len(v) > 100 {
			return o, fmt.Errorf("the input %s %q must be at most 100 characters without a slash or control characters", name, v)
		}
	}
	if strings.HasPrefix(o.prefix, "-") {
		return o, fmt.Errorf("the input prefix %q may not start with a dash", o.prefix)
	}
	return o, nil
}

func bad(s string) bool {
	return strings.ContainsFunc(s, func(c rune) bool { return c < 0x20 || c == 0x7f })
}
