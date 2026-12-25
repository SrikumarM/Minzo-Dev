// SPDX-License-Identifier: Apache-2.0

package main

import (
	"bytes"
	"crypto/sha1"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"

	"minzo.dev/plugins/internal/task"
	"minzo.dev/plugins/internal/template"
	"minzo.dev/plugins/internal/textdiff"
	"minzo.dev/plugins/internal/textfile"
	"minzo.dev/plugins/windows/internal/check"
)

// shortcut: no \\?\ long-path form, so dest and its backup must stay under the 260-character limit; copy
// WinCopy's long and short if users need deeper paths.
func run(r *task.Run) error {
	src, err := pathInput("src")
	if err != nil {
		return err
	}
	dest, err := pathInput("dest")
	if err != nil {
		return err
	}
	if raw := task.Input("dest"); strings.HasSuffix(raw, `\`) || strings.HasSuffix(raw, "/") {
		return fmt.Errorf("the input dest %q must name a file, not a folder", raw)
	}
	t, err := template.Read(src)
	if err != nil {
		return err
	}
	force, set, err := task.Bool("force")
	if err != nil {
		return err
	}
	force = force || !set
	backup, _, err := task.Bool("backup")
	if err != nil {
		return err
	}
	diff, _, err := task.Bool("diff")
	if err != nil {
		return err
	}

	fi, err := os.Stat(dest) // through a link: textfile.Write writes the link's target
	missing := errors.Is(err, fs.ErrNotExist)
	switch {
	case err != nil && !missing:
		return fmt.Errorf("read the input dest %s: %w", dest, err)
	case !missing && fi.IsDir():
		return fmt.Errorf("the input dest %s is a folder; give the path of the file to write", dest)
	case !missing && !fi.Mode().IsRegular():
		return fmt.Errorf("the input dest %s is not a regular file", dest)
	}
	if d := filepath.Dir(dest); missing {
		if dfi, err := os.Stat(d); err != nil || !dfi.IsDir() {
			return fmt.Errorf("the folder %s of the input dest does not exist; create it first", d)
		}
	}
	data, _, err := t.Render()
	if err != nil {
		return err
	}
	var old []byte
	if !missing {
		if old, err = os.ReadFile(dest); err != nil {
			return err
		}
	}
	backupFile := ""
	switch {
	case missing:
		err = r.Change("create "+dest+" from "+src, func() error { return write(dest, data, false) })
	case !force:
		task.Log("Kept %s: it exists and force is false", dest)
	case bytes.Equal(old, data):
	default:
		if diff {
			if isText(old) && isText(data) {
				textdiff.Log(dest, old, data)
			} else {
				task.Log("No diff for %s: it is not a text file", dest)
			}
		}
		err = r.Change("update "+dest+" from "+src, func() error {
			if backup {
				name, err := textfile.Backup(dest)
				if err != nil {
					return fmt.Errorf("back up %s: %w", dest, err)
				}
				backupFile = name
				task.Log("Backed up %s to %s", dest, name)
			}
			return write(dest, data, fi.Mode().Perm()&0o200 == 0)
		})
	}
	if errors.Is(err, fs.ErrPermission) {
		return fmt.Errorf("%w; writing %s needs an agent running as administrator", err, dest)
	}
	if err != nil {
		return err
	}
	h := sha1.Sum(data)
	task.SetOutput("dest", dest)
	task.SetOutput("checksum", hex.EncodeToString(h[:]))
	task.SetOutput("size", strconv.Itoa(len(data)))
	if backupFile != "" {
		task.SetOutput("backupFile", backupFile)
	}
	return nil
}

// pathInput reads a required path input: absolute, or relative to the working folder, checked by check.Path.
func pathInput(name string) (string, error) {
	p, err := task.Required(name)
	if err != nil {
		return "", err
	}
	if !filepath.IsAbs(p) {
		if err := check.Line(name, p); err != nil {
			return "", err
		}
		if strings.HasPrefix(p, "-") {
			return "", fmt.Errorf("the input %s %q must not start with -", name, p)
		}
		if filepath.VolumeName(p) != "" || p[0] == '\\' || p[0] == '/' {
			return "", fmt.Errorf("the input %s is %q; give a path inside the working folder or an absolute path", name, p)
		}
		wd, err := os.Getwd()
		if err != nil {
			return "", err
		}
		p = wd + string(filepath.Separator) + p // not Join: check.Path must still see a . or .. segment
	}
	if err := check.Path(name, p); err != nil {
		return "", err
	}
	return filepath.Clean(p), nil
}

// write replaces dst with data through textfile, which keeps the file's DACL. Windows refuses to rename over
// a read-only file, so the attribute is cleared first and set again after.
func write(dst string, data []byte, readonly bool) error {
	if readonly && runtime.GOOS == "windows" {
		if err := os.Chmod(dst, 0o666); err != nil {
			return err
		}
		defer os.Chmod(dst, 0o444)
	}
	return writeText(dst, data)
}

// writeText is textfile.Write; tests replace it to see a refused write.
var writeText = textfile.Write

// isText reports whether data looks like text worth a diff.
func isText(data []byte) bool { return !bytes.ContainsRune(data, 0) && len(data) < 1<<20 }
