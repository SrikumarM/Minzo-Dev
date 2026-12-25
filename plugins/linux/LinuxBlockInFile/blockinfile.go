// SPDX-License-Identifier: Apache-2.0

package main

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"minzo.dev/plugins/internal/task"
	"minzo.dev/plugins/internal/textdiff"
	"minzo.dev/plugins/internal/textfile"
	"minzo.dev/plugins/linux/internal/fileattrs"
)

const defaultMarker = "# {mark} MANAGED BLOCK"

func run(r *task.Run) error {
	path, err := task.Required("path")
	if err != nil {
		return err
	}
	if !filepath.IsAbs(path) || slices.Contains(strings.Split(filepath.ToSlash(path), "/"), "..") {
		return fmt.Errorf("the input path %q must be an absolute path without .. parts", path)
	}
	block := textfile.Input("block")
	marker := task.Input("marker")
	if marker == "" {
		marker = defaultMarker
	}
	if strings.ContainsAny(marker, "\r\n") {
		return fmt.Errorf("the input marker %q must be one line", marker)
	}
	if !strings.Contains(marker, "{mark}") {
		return fmt.Errorf("the input marker %q must hold {mark}, which becomes BEGIN or END", marker)
	}
	words := map[string]string{"markerBegin": "BEGIN", "markerEnd": "END"}
	for name := range words {
		if v := task.Input(name); fileattrs.ControlChar(v) {
			return fmt.Errorf("the input %s %q must be one line without control characters", name, v)
		} else if v != "" {
			words[name] = v
		}
	}
	begin := strings.TrimSpace(strings.ReplaceAll(marker, "{mark}", words["markerBegin"]))
	end := strings.TrimSpace(strings.ReplaceAll(marker, "{mark}", words["markerEnd"]))
	if begin == end {
		return fmt.Errorf("the inputs markerBegin and markerEnd make the same marker line %q", begin)
	}
	// A marker line inside the block would end the block early on the next run.
	for l := range strings.Lines(block) {
		if l = strings.TrimSpace(l); l == begin || l == end {
			return fmt.Errorf("the input block holds the marker line %q", l)
		}
	}
	state, err := task.Choice("state", "present", "absent")
	if err != nil {
		return err
	}
	if state == "" {
		state = "present"
	}
	var mayCreate, backup, appendNL, prependNL, diff, unsafe bool
	for _, b := range []struct {
		name string
		v    *bool
	}{{"create", &mayCreate}, {"backup", &backup}, {"appendNewline", &appendNL}, {"prependNewline", &prependNL}, {"diff", &diff}, {"unsafeWrites", &unsafe}} {
		if *b.v, _, err = task.Bool(b.name); err != nil {
			return err
		}
	}
	attrs, err := fileattrs.Read(false)
	if err != nil {
		return err
	}
	check, err := fileattrs.ParseValidate()
	if err != nil {
		return err
	}
	after, before := textfile.Input("insertAfter"), textfile.Input("insertBefore")
	if _, err := textfile.Position(nil, after, before); err != nil {
		return err
	}

	old, err := os.ReadFile(path)
	missing := errors.Is(err, fs.ErrNotExist)
	if err != nil && !missing {
		return err
	}
	if missing && state == "absent" {
		return nil
	}
	if missing && !mayCreate {
		return fmt.Errorf("the file %s does not exist; set create to true to make it", path)
	}
	d := textfile.Parse(old)
	at, _ := textfile.Position(d.Lines, after, before)

	// Take out every block; the first one's place is where the new block goes.
	first, found := -1, 0
	for i := 0; i < len(d.Lines); {
		if strings.TrimSpace(d.Lines[i]) != begin {
			i++
			continue
		}
		j := slices.IndexFunc(d.Lines[i+1:], func(l string) bool { return strings.TrimSpace(l) == end })
		if j < 0 {
			return fmt.Errorf("%s has the line %q at line %d but no %q after it", path, begin, i+1, end)
		}
		if first < 0 {
			first = i
		}
		d.Lines = slices.Delete(d.Lines, i, i+j+2)
		found++
	}
	what := fmt.Sprintf("remove %d block(s)", found)
	if state == "present" {
		if first >= 0 {
			at = first
		}
		lines := []string{begin}
		if block != "" {
			for l := range strings.SplitSeq(block, "\n") {
				lines = append(lines, strings.TrimRight(l, "\r")) // a CR there would read back as a line ending
			}
		}
		lines = append(lines, end)
		// A blank line is added only where none is, so the next run finds the block the same.
		if appendNL && at < len(d.Lines) && strings.TrimSpace(d.Lines[at]) != "" {
			lines = append(lines, "")
		}
		if prependNL && at > 0 && strings.TrimSpace(d.Lines[at-1]) != "" {
			lines = append([]string{""}, lines...)
		}
		d.Lines = slices.Insert(d.Lines, at, lines...)
		what = "write the block"
		if found > 1 {
			what = fmt.Sprintf("merge %d blocks into one", found)
		}
	}
	data := d.Bytes()
	changes := missing || !bytes.Equal(data, old)
	// Before any change, so a refused content leaves the owner and mode as they were too.
	if changes && check != nil && !r.CheckOnly {
		if err := fileattrs.Validate(check, data); err != nil {
			return err
		}
	}
	_, linkErr := os.Lstat(path)
	dangling := missing && linkErr == nil // a link to a missing file: the write creates its target
	if missing && !dangling {
		if fi, err := os.Stat(filepath.Dir(path)); err != nil || !fi.IsDir() {
			return fmt.Errorf("the folder of %s does not exist; create it first", path)
		}
	}

	// The owner, mode, flags and label go on the file a link points to.
	real := path
	if p, err := filepath.EvalSymlinks(path); err == nil {
		real = p
	}
	cur := fs.FileMode(0o644)
	var fi fs.FileInfo
	if !missing {
		if fi, err = os.Stat(real); err != nil {
			return err
		}
		cur = fi.Mode() & fileattrs.ModeBits
	}
	want := cur
	if attrs.Mode != nil {
		want = attrs.Mode.Apply(cur, false, 0)
	}
	if !missing {
		// Before the new content goes in, so it never shows with the old rights.
		if err := attrs.SetOwnerMode(r, real, fi, want); err != nil {
			return err
		}
	}
	if changes {
		if diff {
			textdiff.Log(path, old, data)
		}
		verb := "update "
		if missing {
			verb = "create "
		}
		if err := r.Change(verb+path+": "+what, func() error {
			switch {
			case dangling:
				return fileattrs.RootErr(textfile.Write(path, data))
			case missing:
				return fileattrs.RootErr(fileattrs.Create(path, data, attrs.UID, attrs.GID, want))
			}
			if backup {
				name, err := textfile.Backup(path)
				if err != nil {
					return fileattrs.RootErr(err)
				}
				task.Log("Backed up %s to %s", path, name)
			}
			// An immutable or append-only file refuses the write: clear those when the attributes input sets flags.
			if attrs.Flags != nil {
				if cur, err := fileattrs.GetFlags(real); err == nil && cur&(fileattrs.FlagBits['i']|fileattrs.FlagBits['a']) != 0 {
					if err := fileattrs.SetFlags(real, cur&^(fileattrs.FlagBits['i']|fileattrs.FlagBits['a'])); err != nil {
						return fileattrs.RootErr(err)
					}
				}
			}
			return fileattrs.RootErr(fileattrs.Replace(path, data, unsafe))
		}); err != nil {
			return err
		}
	}
	if missing && r.CheckOnly {
		return nil // nothing to read the attributes from yet
	}
	if dangling {
		// shortcut: the new target shows with 0644 until this chmod; resolve the link first if that matters.
		if real, err = filepath.EvalSymlinks(path); err != nil {
			return err
		}
		if fi, err = os.Stat(real); err != nil {
			return err
		}
		if err := attrs.SetOwnerMode(r, real, fi, want); err != nil {
			return err
		}
	}
	return attrs.SetFlagsLabel(r, real)
}
