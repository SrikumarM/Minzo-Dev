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
	"slices"
	"strings"
	"unicode"

	"minzo.dev/plugins/internal/task"
)

// sys is the machine the rule lives on; tests pass a sandbox folder and fakes.
type sys struct {
	dir    string                  // /etc/sudoers.d
	root   bool                    // the agent runs as root
	mode   fs.FileMode             // 0440, which sudo wants
	visudo func(file string) error // checks a rule file alone
	find   func() error            // fails when visudo is missing
	chown  func(f *os.File) error  // gives a file to root:root
	owned  func(fs.FileInfo) bool  // whether a file belongs to root:root
}

// validName is a file name sudo reads from sudoers.d: no dot and no trailing ~, which sudo skips.
var validName = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9_-]{0,63}$`)

// validAccount starts lower case, so sudoers cannot read it as an alias, ALL, Defaults, #uid or an option.
var validAccount = regexp.MustCompile(`^[a-z_][A-Za-z0-9_.-]{0,31}$`)

// argEscaper escapes the characters sudoers reads as syntax inside a command and its arguments.
var argEscaper = strings.NewReplacer(":", `\:`, "=", `\=`)

const header = "# Kept by the Minzo Dev task LinuxSudoers; changes made by hand are replaced.\n"

func run(r *task.Run, s sys) error {
	name, err := task.Required("name")
	if err != nil {
		return err
	}
	if !validName.MatchString(name) {
		return fmt.Errorf("the input name %q is not valid: use letters, digits, _ and -, at most 64, no dot, not starting with -", name)
	}
	user, group, runAs := task.Input("user"), task.Input("group"), task.Input("runAs")
	for in, v := range map[string]string{"user": user, "group": group} {
		if v != "" && !validAccount.MatchString(v) {
			return fmt.Errorf("the input %s %q is not valid: use a lower-case letter or _ first, then letters, digits, _ . and -, at most 32", in, v)
		}
	}
	if runAs == "" {
		runAs = "root"
	}
	if runAs != "ALL" && !validAccount.MatchString(runAs) {
		return fmt.Errorf("the input runAs %q is not valid: use a user name or ALL", runAs)
	}
	cmds, err := commands()
	if err != nil {
		return err
	}
	noPassword, _, err := task.Bool("noPassword")
	if err != nil {
		return err
	}
	setenv, _, err := task.Bool("setenv")
	if err != nil {
		return err
	}
	state, err := task.Choice("state", "present", "absent")
	if err != nil {
		return err
	}
	if state == "" {
		state = "present"
	}
	if state == "present" {
		switch {
		case user != "" && group != "":
			return errors.New("set the input user or the input group, not both")
		case user == "" && group == "":
			return errors.New("the input user or group is required when the state is present")
		case len(cmds) == 0:
			return errors.New("the input commands is required when the state is present")
		}
	}

	path := filepath.Join(s.dir, name)
	if _, err := os.Stat(s.dir); err != nil {
		if errors.Is(err, fs.ErrNotExist) && state == "absent" {
			return nil
		}
		return fmt.Errorf("the folder %s is not there (%w): install sudo first", s.dir, err)
	}
	fi, err := os.Lstat(path)
	exists := err == nil
	if errors.Is(err, fs.ErrPermission) {
		return fmt.Errorf("reading %s needs root: %w", path, err)
	}
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	if exists && !fi.Mode().IsRegular() {
		return fmt.Errorf("%s is not a regular file; remove it by hand", path)
	}
	// needRoot runs before r.Change, so a run without root does not report a change it never made.
	needRoot := func() error {
		if !r.CheckOnly && !s.root {
			return fmt.Errorf("changing %s needs root", path)
		}
		return nil
	}

	if state == "absent" {
		if !exists {
			return nil
		}
		if err := needRoot(); err != nil {
			return err
		}
		return r.Change("remove "+path, func() error { return os.Remove(path) })
	}

	who := user
	if group != "" {
		who = "%" + group
	}
	tags := ""
	if noPassword {
		tags += "NOPASSWD: "
	}
	if setenv {
		tags += "SETENV: "
	}
	rule := fmt.Sprintf("%s ALL=(%s) %s%s", who, runAs, tags, strings.Join(cmds, ", "))
	want := []byte(header + rule + "\n")
	task.Log("Rule: %s", rule)
	verb := "create "
	if exists {
		have, err := os.ReadFile(path)
		if errors.Is(err, fs.ErrPermission) {
			return fmt.Errorf("reading %s needs root: %w", path, err)
		}
		if err != nil {
			return err
		}
		if bytes.Equal(have, want) && fi.Mode().Perm() == s.mode && s.owned(fi) {
			return nil
		}
		verb = "update "
	}
	if err := needRoot(); err != nil {
		return err
	}
	// visudo checks the new file inside the change; a missing one is found first, for the same reason.
	if !r.CheckOnly {
		if err := s.find(); err != nil {
			return err
		}
	}
	return r.Change(verb+path, func() error { return install(s, path, want) })
}

// commands reads the commands input: one per line, spaces folded, each ALL or an absolute path with arguments.
func commands() ([]string, error) {
	var out []string
	for line := range strings.Lines(task.Input("commands")) {
		line = strings.TrimRight(line, "\r\n")
		words := strings.Fields(line)
		if len(words) == 0 {
			continue
		}
		c := strings.Join(words, " ")
		if strings.ContainsFunc(line, func(r rune) bool { return r != '\t' && unicode.IsControl(r) }) || strings.ContainsAny(c, `,\#`) {
			return nil, fmt.Errorf("the input commands holds %q: commas, backslashes, # and control characters are not allowed", c)
		}
		if c == "ALL" {
			out = append(out, c)
			continue
		}
		if !strings.HasPrefix(words[0], "/") || slices.Contains(strings.Split(words[0], "/"), "..") {
			return nil, fmt.Errorf("the input commands holds %q: each line must be ALL or start with an absolute path without .. parts", c)
		}
		for i := range words {
			words[i] = argEscaper.Replace(words[i])
		}
		out = append(out, strings.Join(words, " "))
	}
	return out, nil
}

// install writes data to a hidden temporary file beside path (sudo skips names with a dot), as root:root with s.mode,
// has visudo check it, and only then renames it over path.
func install(s sys, path string, data []byte) (err error) {
	f, err := os.CreateTemp(filepath.Dir(path), "."+filepath.Base(path)+".*.tmp")
	if err != nil {
		return err
	}
	defer func() {
		if err != nil {
			f.Close()
			os.Remove(f.Name())
		}
	}()
	if _, err = f.Write(data); err != nil {
		return err
	}
	if err = f.Chmod(s.mode); err != nil {
		return err
	}
	if err = s.chown(f); err != nil {
		return err
	}
	if err = f.Sync(); err != nil {
		return err
	}
	if err = f.Close(); err != nil {
		return err
	}
	if err = s.visudo(f.Name()); err != nil {
		return err
	}
	return os.Rename(f.Name(), path)
}
