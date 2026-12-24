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
	expr := textfile.Input("regexp")
	if expr == "" {
		return errors.New("the input regexp is required")
	}
	re, err := regexp.Compile("(?m)" + expr)
	if err != nil {
		return fmt.Errorf("the input regexp %q is not a valid regular expression: %w", expr, err)
	}
	replace := textfile.Input("replace")
	backup, _, err := task.Bool("backup")
	if err != nil {
		return err
	}

	d, err := textfile.Read(path)
	if err != nil {
		return err
	}
	if !d.Exists {
		return fmt.Errorf("the file %s does not exist", path)
	}
	// Match over "\n"-joined lines, so $ never sees the \r of a CRLF file.
	text := d.Text()
	n := len(re.FindAllStringIndex(text, -1))
	d.SetText(re.ReplaceAllString(text, replace))
	return textfile.Save(r, path, d, backup, fmt.Sprintf("replace %d match(es)", n))
}
