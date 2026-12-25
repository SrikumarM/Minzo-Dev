// SPDX-License-Identifier: Apache-2.0

package main

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"minzo.dev/plugins/internal/task"
	"minzo.dev/plugins/windows/internal/check"
)

// files reads and sets NTFS compression. Supported fails when the volume holding path cannot compress
// files, such as FAT or ReFS.
type files interface {
	Supported(path string) error
	Compressed(path string) (bool, error)
	SetCompressed(path string, on bool) error
}

// describe names one path, or counts many and names the first few.
func describe(paths []string) string {
	if len(paths) == 1 {
		return paths[0]
	}
	s := fmt.Sprintf("%d items: %s", len(paths), strings.Join(paths[:min(len(paths), 5)], ", "))
	if len(paths) > 5 {
		s += fmt.Sprintf(" and %d more", len(paths)-5)
	}
	return s
}

func run(r *task.Run, o files) error {
	path, err := task.Required("path")
	if err != nil {
		return err
	}
	if err := check.Path("path", path); err != nil {
		return err
	}
	if c := filepath.Clean(path); filepath.Dir(c) == c {
		return fmt.Errorf("the input path is %q; a drive or share root is refused", path)
	}
	state, err := task.Choice("state", "present", "absent")
	if err != nil {
		return err
	}
	recurse, _, err := task.Bool("recurse")
	if err != nil {
		return err
	}
	force, set, err := task.Bool("force")
	if err != nil {
		return err
	}
	force = force || !set
	fi, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("the input path %q does not exist", path)
	}
	if err != nil {
		return err
	}
	if fi.Mode()&(os.ModeSymlink|os.ModeIrregular) != 0 {
		return fmt.Errorf("the input path %q is a link or junction; give the real file or folder", path)
	}
	if err := o.Supported(path); err != nil {
		return err
	}

	want := state != "absent"
	top, err := o.Compressed(path)
	if err != nil {
		return err
	}
	var todo []string
	if top != want {
		todo = append(todo, path)
	}
	if recurse && fi.IsDir() {
		if top == want && !force {
			task.Log("%s is already as wanted and force is false, so the items inside are not checked", path)
		} else if err := filepath.WalkDir(path, func(p string, d fs.DirEntry, err error) error {
			if err != nil {
				return fmt.Errorf("read %s: %w", p, err)
			}
			if p == path {
				return nil
			}
			// A change through a link or junction would land on its target, which may be outside the folder.
			if d.Type()&(fs.ModeSymlink|fs.ModeIrregular) != 0 {
				task.Log("Skipping %s, a link or junction", p)
				return nil
			}
			on, err := o.Compressed(p)
			if err == nil && on != want {
				todo = append(todo, p)
			}
			return err
		}); err != nil {
			return err
		}
	}
	verb := map[bool]string{true: "compress", false: "uncompress"}[want]
	if len(todo) == 0 {
		task.Log("%s is already %sed", path, verb)
		return nil
	}
	return r.Change(fmt.Sprintf("%s %s", verb, describe(todo)), func() error {
		for _, p := range todo {
			if err := o.SetCompressed(p, want); err != nil {
				return err
			}
		}
		return nil
	})
}
