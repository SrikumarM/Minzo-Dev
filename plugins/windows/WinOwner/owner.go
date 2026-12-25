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

// objects reads and sets owners. Resolve turns an account name or a SID string into a SID string and a
// name for the log. Prepare readies the agent to give paths to sid: it fails when that needs
// SeRestorePrivilege and the agent does not hold it.
type objects interface {
	Resolve(account string) (sid, name string, err error)
	Owner(path string) (string, error)
	Prepare(sid string) error
	SetOwner(path, sid string) error
}

// checkAccount allows name, .\name, DOMAIN\name, name@domain and SID strings such as S-1-5-32-544.
func checkAccount(input, v string) error {
	if err := check.Line(input, v); err != nil {
		return err
	}
	bad := fmt.Errorf(`the input %s is %q, not an account such as builder, .\builder, CONTOSO\builder or BUILTIN\Administrators, nor a SID such as S-1-5-32-544`, input, v)
	parts := strings.Split(v, `\`)
	if len(v) > 256 || len(parts) > 2 || strings.HasPrefix(v, "-") || strings.ContainsAny(v, `/[]:|<>+=;?*,"`) {
		return bad
	}
	for _, p := range parts {
		if p == "" || p != strings.TrimSpace(p) {
			return bad
		}
	}
	if strings.Trim(parts[len(parts)-1], ". ") == "" {
		return bad
	}
	return nil
}

// checkTop checks the path input and that it names an existing file or folder that is not a link.
func checkTop(path string) (fs.FileInfo, error) {
	if err := check.Path("path", path); err != nil {
		return nil, err
	}
	if c := filepath.Clean(path); filepath.Dir(c) == c {
		return nil, fmt.Errorf("the input path is %q; a drive or share root is refused", path)
	}
	fi, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, fmt.Errorf("the input path %q does not exist", path)
	}
	if err != nil {
		return nil, err
	}
	if fi.Mode()&(os.ModeSymlink|os.ModeIrregular) != 0 {
		return nil, fmt.Errorf("the input path %q is a link or junction; give the real file or folder", path)
	}
	return fi, nil
}

// items is path and, with recurse, everything below it. Links and junctions below are skipped: a change
// through one would land on its target, which may be outside the folder.
func items(path string, recurse bool) ([]string, error) {
	if !recurse {
		return []string{path}, nil
	}
	var out []string
	err := filepath.WalkDir(path, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return fmt.Errorf("read %s: %w", p, err)
		}
		if d.Type()&(fs.ModeSymlink|fs.ModeIrregular) != 0 {
			task.Log("Skipping %s, a link or junction", p)
			return nil
		}
		out = append(out, p)
		return nil
	})
	return out, err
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

func run(r *task.Run, o objects) error {
	path, err := task.Required("path")
	if err != nil {
		return err
	}
	user, err := task.Required("user")
	if err != nil {
		return err
	}
	if err := checkAccount("user", user); err != nil {
		return err
	}
	recurse, _, err := task.Bool("recurse")
	if err != nil {
		return err
	}
	fi, err := checkTop(path)
	if err != nil {
		return err
	}
	sid, name, err := o.Resolve(user)
	if err != nil {
		return fmt.Errorf("the input user %q: %w", user, err)
	}
	all, err := items(path, recurse && fi.IsDir())
	if err != nil {
		return err
	}
	var todo []string
	for _, p := range all {
		cur, err := o.Owner(p)
		if err != nil {
			return err
		}
		if cur != sid {
			todo = append(todo, p)
		}
	}
	if len(todo) == 0 {
		task.Log("The owner of %s is already %s", describe(all), name)
		return nil
	}
	// Checked before the first write, so a recursive run cannot stop half done for want of the privilege.
	if err := o.Prepare(sid); err != nil {
		if !r.CheckOnly {
			return err
		}
		task.Warning("A real run would fail: " + err.Error())
	}
	return r.Change(fmt.Sprintf("set the owner of %s to %s", describe(todo), name), func() error {
		for _, p := range todo {
			if err := o.SetOwner(p, sid); err != nil {
				return err
			}
		}
		return nil
	})
}
