// SPDX-License-Identifier: Apache-2.0

package main

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"time"

	"minzo.dev/plugins/internal/task"
	"minzo.dev/plugins/windows/internal/check"
)

// attrs reads and sets the read-only and hidden attributes of a path, leaving its other attributes as they are.
type attrs interface {
	Get(path string) (readonly, hidden bool, err error)
	Set(path string, readonly, hidden bool) error
}

func run(r *task.Run, a attrs) error {
	path, err := task.Required("path")
	if err != nil {
		return err
	}
	if err := check.Path("path", path); err != nil {
		return err
	}
	if isRoot(path) {
		return fmt.Errorf("the input path is %q; WinFile does not work on a drive or share root", path)
	}
	state, err := task.Choice("state", "file", "directory", "absent", "touch")
	if err != nil {
		return err
	}
	if state == "" {
		state = "file"
	}
	readonly, setRO, err := task.Bool("readonly")
	if err != nil {
		return err
	}
	hidden, setHidden, err := task.Bool("hidden")
	if err != nil {
		return err
	}
	if state == "absent" && (setRO || setHidden) {
		return errors.New("readonly and hidden do not apply to the state absent")
	}

	fi, err := os.Lstat(path)
	missing := errors.Is(err, fs.ErrNotExist)
	if err != nil && !missing {
		return err
	}
	switch state {
	case "absent":
		if missing {
			return nil
		}
		// os.RemoveAll clears the read-only attribute of the files and folders it removes.
		return r.Change("remove "+path, func() error { return os.RemoveAll(path) })

	case "file":
		if fi, err = os.Stat(path); errors.Is(err, fs.ErrNotExist) {
			return fmt.Errorf("the file %s does not exist; use the state touch to create it", path)
		} else if err != nil {
			return err
		}
		if fi.IsDir() {
			return fmt.Errorf("%s is a folder, not a file", path)
		}

	case "directory":
		if missing {
			if err := r.Change("create the folder "+path, func() error { return os.MkdirAll(path, 0o755) }); err != nil {
				return err
			}
			break
		}
		if fi, err = os.Stat(path); err != nil {
			return err
		}
		if !fi.IsDir() {
			return fmt.Errorf("%s exists and is not a folder", path)
		}

	case "touch":
		if err := r.Change("touch "+path, func() error { return touch(path, missing) }); err != nil {
			return err
		}
	}

	// A check-only run that would create the path has no attributes to read.
	if !setRO && !setHidden || missing && r.CheckOnly {
		return nil
	}
	ro, hid, err := a.Get(path)
	if err != nil {
		return fmt.Errorf("read the attributes of %s: %w", path, err)
	}
	if !setRO {
		readonly = ro
	}
	if !setHidden {
		hidden = hid
	}
	if readonly == ro && hidden == hid {
		return nil
	}
	return r.Change(fmt.Sprintf("set %s to read-only %v, hidden %v (was %v, %v)", path, readonly, hidden, ro, hid),
		func() error { return a.Set(path, readonly, hidden) })
}

// isRoot reports a path that names a drive or share root.
func isRoot(path string) bool {
	c := filepath.Clean(path)
	return filepath.Dir(c) == c
}

// touch creates path when missing and sets its times to now; an existing file is not opened, so a read-only one works too.
func touch(path string, missing bool) error {
	if missing {
		f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY, 0o644)
		if err != nil {
			return err
		}
		if err := f.Close(); err != nil {
			return err
		}
	}
	now := time.Now()
	return os.Chtimes(path, now, now)
}
