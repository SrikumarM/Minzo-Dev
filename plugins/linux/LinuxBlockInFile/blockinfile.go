// SPDX-License-Identifier: Apache-2.0

package main

import (
	"fmt"
	"path/filepath"
	"slices"
	"strings"

	"minzo.dev/plugins/internal/task"
	"minzo.dev/plugins/internal/textfile"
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
	begin, end := strings.ReplaceAll(marker, "{mark}", "BEGIN"), strings.ReplaceAll(marker, "{mark}", "END")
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
	create, _, err := task.Bool("create")
	if err != nil {
		return err
	}
	backup, _, err := task.Bool("backup")
	if err != nil {
		return err
	}

	d, err := textfile.Read(path)
	if err != nil {
		return err
	}
	if !d.Exists && state == "present" && !create {
		return fmt.Errorf("the file %s does not exist; set create to true to make it", path)
	}
	at, err := textfile.Position(d.Lines, textfile.Input("insertAfter"), textfile.Input("insertBefore"))
	if err != nil {
		return err
	}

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
	if state == "absent" {
		return textfile.Save(r, path, d, backup, fmt.Sprintf("remove %d block(s)", found))
	}
	if first >= 0 {
		at = first
	}
	lines := []string{begin}
	if block != "" {
		lines = append(lines, strings.Split(strings.ReplaceAll(block, "\r\n", "\n"), "\n")...)
	}
	d.Lines = slices.Insert(d.Lines, at, append(lines, end)...)
	if found > 1 {
		return textfile.Save(r, path, d, backup, fmt.Sprintf("merge %d blocks into one", found))
	}
	return textfile.Save(r, path, d, backup, "write the block")
}
