// SPDX-License-Identifier: Apache-2.0

package main

import (
	"crypto/sha1"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"minzo.dev/plugins/internal/task"
	"minzo.dev/plugins/internal/template"
	"minzo.dev/plugins/linux/internal/fileattrs"
)

func run(r *task.Run) error {
	src, err := pathInput("src")
	if err != nil {
		return err
	}
	dest, err := pathInput("dest")
	if err != nil {
		return err
	}
	if strings.HasSuffix(task.Input("dest"), "/") {
		return fmt.Errorf("the input dest %q must name a file, not a folder", task.Input("dest"))
	}
	t, err := template.Read(src)
	if err != nil {
		return err
	}
	w := &fileattrs.Writer{Force: true}
	for _, b := range []struct {
		name string
		v    *bool
	}{{"force", &w.Force}, {"follow", &w.Follow}, {"backup", &w.Backup}, {"diff", &w.Diff}, {"unsafeWrites", &w.Unsafe}} {
		v, set, err := task.Bool(b.name)
		if err != nil {
			return err
		}
		if set {
			*b.v = v
		}
	}
	if w.Attrs, err = fileattrs.Read(true); err != nil {
		return err
	}
	if w.Validate, err = fileattrs.ParseValidate(); err != nil {
		return err
	}

	if fi, err := os.Stat(dest); err == nil && fi.IsDir() {
		return fmt.Errorf("the input dest %s is a folder; give the path of the file to write", dest)
	}
	if err := fileattrs.ParentExists(dest); err != nil {
		return err
	}
	data, srcMode, err := t.Render()
	if err != nil {
		return err
	}
	if err := w.Put(r, fileattrs.File{Dest: dest, Data: data, SrcMode: srcMode, Label: src}); err != nil {
		return err
	}
	h := sha1.Sum(data)
	task.SetOutput("dest", dest)
	task.SetOutput("checksum", hex.EncodeToString(h[:]))
	task.SetOutput("size", strconv.Itoa(len(data)))
	if w.BackupFile != "" {
		task.SetOutput("backupFile", w.BackupFile)
	}
	return nil
}

// pathInput reads a required path input: absolute, or relative to the working folder, without .. parts.
func pathInput(name string) (string, error) {
	p, err := task.Required(name)
	if err != nil {
		return "", err
	}
	if err := fileattrs.CheckPath(name, p); err != nil {
		return "", err
	}
	return filepath.Abs(p)
}
