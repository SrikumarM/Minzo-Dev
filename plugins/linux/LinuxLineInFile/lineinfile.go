// SPDX-License-Identifier: Apache-2.0

package main

import (
	"errors"
	"fmt"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"minzo.dev/plugins/internal/task"
	"minzo.dev/plugins/internal/textfile"
)

func run(r *task.Run) error {
	path, err := task.Required("path")
	if err != nil {
		return err
	}
	if !filepath.IsAbs(path) || slices.Contains(strings.Split(filepath.ToSlash(path), "/"), "..") {
		return fmt.Errorf("the input path %q must be an absolute path without .. parts", path)
	}
	line := textfile.Input("line")
	if strings.ContainsAny(line, "\r\n") {
		return errors.New("the input line must be one line, without a line break")
	}
	state, err := task.Choice("state", "present", "absent")
	if err != nil {
		return err
	}
	if state == "" {
		state = "present"
	}
	var re *regexp.Regexp
	if expr := textfile.Input("regexp"); expr != "" {
		if re, err = regexp.Compile(expr); err != nil {
			return fmt.Errorf("the input regexp %q is not a valid regular expression: %w", expr, err)
		}
	}
	after, before := textfile.Input("insertAfter"), textfile.Input("insertBefore")
	create, _, err := task.Bool("create")
	if err != nil {
		return err
	}
	backup, _, err := task.Bool("backup")
	if err != nil {
		return err
	}
	if state == "present" && line == "" {
		return errors.New("the input line is required when the state is present")
	}
	if state == "absent" && line == "" && re == nil {
		return errors.New("the input line or regexp is required when the state is absent")
	}

	d, err := textfile.Read(path)
	if err != nil {
		return err
	}
	if !d.Exists && state == "present" && !create {
		return fmt.Errorf("the file %s does not exist; set create to true to make it", path)
	}
	at, err := textfile.Position(d.Lines, after, before)
	if err != nil {
		return err
	}

	if state == "absent" {
		n := len(d.Lines)
		d.Lines = slices.DeleteFunc(d.Lines, func(l string) bool {
			if re != nil {
				return re.MatchString(l)
			}
			return l == line
		})
		return textfile.Save(r, path, d, backup, fmt.Sprintf("remove %d line(s)", n-len(d.Lines)))
	}

	if re != nil {
		for i := len(d.Lines) - 1; i >= 0; i-- {
			if re.MatchString(d.Lines[i]) {
				d.Lines[i] = line
				return textfile.Save(r, path, d, backup, fmt.Sprintf("replace line %d", i+1))
			}
		}
	}
	if slices.Contains(d.Lines, line) {
		return nil
	}
	d.Lines = slices.Insert(d.Lines, at, line)
	return textfile.Save(r, path, d, backup, fmt.Sprintf("insert the line at line %d", at+1))
}
