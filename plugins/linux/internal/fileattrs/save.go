// SPDX-License-Identifier: Apache-2.0

package fileattrs

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"

	"minzo.dev/plugins/internal/task"
	"minzo.dev/plugins/internal/textdiff"
	"minzo.dev/plugins/internal/textfile"
)

// Saver holds the checked inputs that say how the file is written.
type Saver struct {
	attrs                Attrs
	validate             []string
	backup, diff, unsafe bool
	Encode               func([]byte) ([]byte, error) // text to file bytes; nil keeps the text as it is
}

// ReadSaver reads and checks the inputs backup, diff, unsafeWrites, validate and the file attribute inputs.
func ReadSaver() (*Saver, error) {
	w := &Saver{}
	for _, b := range []struct {
		name string
		v    *bool
	}{{"backup", &w.backup}, {"diff", &w.diff}, {"unsafeWrites", &w.unsafe}} {
		v, _, err := task.Bool(b.name)
		if err != nil {
			return nil, err
		}
		*b.v = v
	}
	var err error
	if w.attrs, err = Read(false); err != nil {
		return nil, err
	}
	if w.validate, err = ParseValidate(); err != nil {
		return nil, err
	}
	return w, nil
}

// Save writes text to path when it differs from old, the text the file held (exists false: there is no file,
// and one is made only when text is not empty), then sets the owner, group, mode, attributes and SELinux context.
// The diff, the encoding and the validate command come first, so a refused text changes nothing at all.
func (w *Saver) Save(r *task.Run, path string, exists bool, old, text []byte, what string) error {
	changed := !bytes.Equal(old, text)
	if !exists && len(text) == 0 {
		return nil
	}
	data := text
	if changed {
		if w.diff {
			textdiff.Log(path, old, text)
		}
		if w.Encode != nil {
			var err error
			if data, err = w.Encode(text); err != nil {
				return err
			}
		}
		if w.validate != nil && !r.CheckOnly {
			if err := Validate(w.validate, data); err != nil {
				return err
			}
		}
	}
	var fi fs.FileInfo
	cur := fs.FileMode(0o644)
	if exists {
		var err error
		if fi, err = os.Stat(path); err != nil {
			return err
		}
		cur = fi.Mode() & ModeBits
	}
	want := cur
	if w.attrs.Mode != nil {
		want = w.attrs.Mode.Apply(cur, false, 0)
	}
	if exists {
		// Before the new content goes in, so it never shows with the old rights.
		if err := w.attrs.SetOwnerMode(r, path, fi, want); err != nil {
			return err
		}
	}
	if changed {
		if err := w.write(r, path, exists, data, want, what); err != nil {
			return err
		}
	}
	if r.CheckOnly && !exists {
		return nil // nothing to read the attributes from yet
	}
	// The flags and the label are read and set without following links, so give them the file itself.
	if real, err := filepath.EvalSymlinks(path); err == nil {
		path = real
	}
	return w.attrs.SetFlagsLabel(r, path)
}

// write puts data at path, after the backup; a missing file gets mode.
func (w *Saver) write(r *task.Run, path string, exists bool, data []byte, mode fs.FileMode, what string) error {
	verb := "update "
	if !exists {
		verb = "create "
	}
	return r.Change(verb+path+": "+what, func() error {
		if !exists {
			return RootErr(w.create(path, data, mode))
		}
		if w.backup {
			name, err := textfile.Backup(path)
			if err != nil {
				return RootErr(err)
			}
			task.SetOutput("backupFile", name)
			task.Log("Backed up %s to %s", path, name)
		}
		// An immutable or append-only file refuses the write: clear those when the attributes input sets flags.
		if w.attrs.Flags != nil {
			if cur, err := GetFlags(path); err == nil && cur&(FlagBits['i']|FlagBits['a']) != 0 {
				if err := SetFlags(path, cur&^(FlagBits['i']|FlagBits['a'])); err != nil {
					return RootErr(err)
				}
			}
		}
		return RootErr(Replace(path, data, w.unsafe))
	})
}

// create makes the missing file path, and the folders it needs, with the wanted owner and mode.
func (w *Saver) create(path string, data []byte, mode fs.FileMode) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	fi, err := os.Lstat(path)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	if err != nil || fi.Mode()&fs.ModeSymlink == 0 {
		return Create(path, data, w.attrs.UID, w.attrs.GID, mode)
	}
	// shortcut: a link to a missing file is written through textfile.Write, which keeps the link, and gets its
	// owner and mode just after, so it shows for a moment as 0644; resolve the link here if that matters.
	if err := textfile.Write(path, data); err != nil {
		return err
	}
	if w.attrs.UID >= 0 || w.attrs.GID >= 0 {
		if err := os.Chown(path, w.attrs.UID, w.attrs.GID); err != nil {
			return err
		}
	}
	if err := os.Chmod(path, mode); err != nil {
		return fmt.Errorf("set the mode of %s: %w", path, err)
	}
	return nil
}
