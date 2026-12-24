// SPDX-License-Identifier: Apache-2.0

package main

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"regexp"
	"slices"
	"strings"

	"minzo.dev/plugins/internal/task"
	"minzo.dev/plugins/internal/textfile"
	"minzo.dev/plugins/windows/internal/check"
)

// The Windows attribute bits this task reads.
const (
	readOnly = 0x1
	hidden   = 0x2
	system   = 0x4
)

// attrs reads a file's Windows attributes and adds bits to them; tests replace it.
type attrs interface {
	Get(path string) (uint32, error)
	Add(path string, bits uint32) error
}

func run(r *task.Run, a attrs) error {
	path, err := task.Required("path")
	if err != nil {
		return err
	}
	if err := check.Path("path", path); err != nil {
		return err
	}
	line := textfile.Input("line")
	// A line holding a line break would never match itself, so every run would insert it again.
	if strings.ContainsAny(line, "\r\n") {
		return fmt.Errorf("the input line holds a line break; give one line, or use one step per line")
	}
	state, err := task.Choice("state", "present", "absent")
	if err != nil {
		return err
	}
	if state == "" {
		state = "present"
	}
	newline, err := task.Choice("newline", "auto", "windows", "unix")
	if err != nil {
		return err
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

	raw, err := os.ReadFile(path)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	if bytes.HasPrefix(raw, []byte{0xFF, 0xFE}) || bytes.HasPrefix(raw, []byte{0xFE, 0xFF}) || bytes.IndexByte(raw, 0) >= 0 {
		return fmt.Errorf("the file %s looks like UTF-16 or binary; WinLineInFile edits UTF-8 text only and leaves it as it is", path)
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
	switch {
	case newline == "windows", newline != "unix" && !bytes.Contains(raw, []byte("\n")): // a new or one-line file has no line ending to keep
		d.EOL, d.Mixed = "\r\n", false // not Mixed: every line ending is written, also in a file that mixes them
	case newline == "unix":
		d.EOL, d.Mixed = "\n", false
	}

	if state == "absent" {
		n := len(d.Lines)
		d.Lines = slices.DeleteFunc(d.Lines, func(l string) bool {
			if re != nil {
				return re.MatchString(l)
			}
			return l == line
		})
		return save(r, a, path, d, raw, backup, fmt.Sprintf("remove %d line(s)", n-len(d.Lines)))
	}
	if re != nil {
		for i := len(d.Lines) - 1; i >= 0; i-- {
			if re.MatchString(d.Lines[i]) {
				d.Lines[i] = line
				return save(r, a, path, d, raw, backup, fmt.Sprintf("replace line %d", i+1))
			}
		}
	}
	what := "write the line endings"
	if !slices.Contains(d.Lines, line) {
		d.Lines = slices.Insert(d.Lines, at, line)
		what = fmt.Sprintf("insert the line at line %d", at+1)
	}
	return save(r, a, path, d, raw, backup, what)
}

// save is textfile.Save for Windows: a read-only file fails clearly, and the new file it writes gets the
// hidden and system attributes of the old one back.
func save(r *task.Run, a attrs, path string, d *textfile.Doc, raw []byte, backup bool, what string) error {
	// The test textfile.Save makes before it writes.
	if d.Exists && bytes.Equal(d.Bytes(), raw) || !d.Exists && len(d.Lines) == 0 {
		return nil
	}
	var keep uint32
	if d.Exists {
		cur, err := a.Get(path)
		if err != nil {
			return fmt.Errorf("read the attributes of %s: %w", path, err)
		}
		if msg := fmt.Sprintf("the file %s is read-only; clear the attribute first, for example with WinFile and readonly false", path); cur&readOnly != 0 && !r.CheckOnly {
			return errors.New(msg)
		} else if cur&readOnly != 0 {
			task.Warning(msg)
		}
		keep = cur & (hidden | system)
	}
	if err := textfile.Save(r, path, d, backup, what); err != nil || keep == 0 || r.CheckOnly {
		return err
	}
	return a.Add(path, keep)
}
