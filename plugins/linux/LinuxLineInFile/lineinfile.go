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
	"strconv"
	"strings"

	"minzo.dev/plugins/internal/task"
	"minzo.dev/plugins/internal/textfile"
	"minzo.dev/plugins/linux/internal/fileattrs"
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
	search := textfile.Input("searchString")
	switch {
	case strings.ContainsAny(search, "\r\n"):
		return errors.New("the input searchString must be one line, without a line break")
	case search != "" && re != nil:
		return errors.New("set the input regexp or the input searchString, not both")
	}
	after, before := textfile.Input("insertAfter"), textfile.Input("insertBefore")
	if _, err := textfile.Position(nil, after, before); err != nil {
		return err
	}
	var flags [3]bool
	for i, name := range []string{"create", "backrefs", "firstmatch"} {
		if flags[i], _, err = task.Bool(name); err != nil {
			return err
		}
	}
	create, backrefs, first := flags[0], flags[1], flags[2]
	w, err := fileattrs.ReadSaver()
	if err != nil {
		return err
	}
	switch {
	case state == "present" && line == "":
		return errors.New("the input line is required when the state is present")
	case state == "absent" && line == "" && re == nil && search == "":
		return errors.New("the input line, regexp or searchString is required when the state is absent")
	case backrefs && search != "":
		return errors.New("the input backrefs works with regexp, not with searchString")
	case state == "present" && backrefs && re == nil:
		return errors.New("the input regexp is required when backrefs is true")
	}
	if search != "" {
		re = regexp.MustCompile(regexp.QuoteMeta(search)) // a plain substring: every path below works the same
	}

	old, err := os.ReadFile(path)
	exists := err == nil
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	if !exists && state == "present" && !create {
		return fmt.Errorf("the file %s does not exist; set create to true to make it", path)
	}
	d := textfile.Parse(old)
	at, err := insertAt(d.Lines, after, before, first)
	if err != nil {
		return err
	}
	save := func(what string) error { return w.Save(r, path, exists, old, d.Bytes(), what) }

	if state == "absent" {
		n := len(d.Lines)
		d.Lines = slices.DeleteFunc(d.Lines, func(l string) bool {
			if re != nil {
				return re.MatchString(l)
			}
			return l == line
		})
		task.SetOutput("found", strconv.Itoa(n-len(d.Lines)))
		return save(fmt.Sprintf("remove %d line(s)", n-len(d.Lines)))
	}

	if re != nil {
		if i := findLine(d.Lines, re, first); i >= 0 {
			want := line
			if backrefs {
				want = string(re.ExpandString(nil, line, d.Lines[i], re.FindStringSubmatchIndex(d.Lines[i])))
			}
			if d.Lines[i] == want {
				return save("") // the file is as wanted; its owner and mode may still change
			}
			d.Lines[i] = want
			return save(fmt.Sprintf("replace line %d", i+1))
		}
	}
	if slices.Contains(d.Lines, line) || backrefs {
		// With backrefs and no match there is nothing to expand the groups from, so nothing is added.
		return save("")
	}
	d.Lines = slices.Insert(d.Lines, at, line)
	return save(fmt.Sprintf("insert the line at line %d", at+1))
}

// findLine is the index of the last line re matches, or the first with first; -1 when none does.
func findLine(lines []string, re *regexp.Regexp, first bool) int {
	found := -1
	for i, l := range lines {
		if re.MatchString(l) {
			if found = i; first {
				break
			}
		}
	}
	return found
}

// insertAt is where a new line goes: textfile.Position, but at the first match of insertAfter or
// insertBefore when first is set.
func insertAt(lines []string, after, before string, first bool) (int, error) {
	at, err := textfile.Position(lines, after, before)
	expr, offset := after, 1
	if before != "" {
		expr, offset = before, 0
	}
	if err != nil || !first || expr == "" || expr == "EOF" || expr == "BOF" {
		return at, err
	}
	if i := findLine(lines, regexp.MustCompile(expr), true); i >= 0 {
		return i + offset, nil
	}
	return at, nil
}
