// SPDX-License-Identifier: Apache-2.0

package fileattrs

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"minzo.dev/plugins/internal/task"
	"minzo.dev/plugins/internal/textdiff"
	"minzo.dev/plugins/internal/textfile"
)

// Writer puts files in place with the inputs the tasks share.
type Writer struct {
	Attrs                               Attrs
	Force, Follow, Backup, Diff, Unsafe bool
	Validate                            []string
	BackupFile                          string
}

// File is one file to put at dest.
type File struct {
	Dest    string
	Data    []byte
	SrcMode fs.FileMode // for mode preserve
	Label   string      // where the data comes from, for the log; never the data itself
	Secret  bool        // the content input: no diff
}

// Put puts f.Data at f.Dest and sets its owner, mode, attributes and SELinux context.
func (c *Writer) Put(r *task.Run, f File) error {
	fi, err := os.Lstat(f.Dest)
	missing := errors.Is(err, fs.ErrNotExist)
	if err != nil && !missing {
		return err
	}
	link := !missing && fi.Mode()&fs.ModeSymlink != 0
	if link && c.Follow {
		if real, err := filepath.EvalSymlinks(f.Dest); err == nil {
			f.Dest, link = real, false
			if fi, err = os.Lstat(real); err != nil {
				return err
			}
		} // a link to nowhere is replaced, as with follow false
	}
	switch {
	case !missing && !c.Force:
		task.Log("Skipped %s: it exists and force is false", f.Dest)
		return nil
	case !missing && !link && fi.IsDir():
		return fmt.Errorf("%s is a folder; end dest with / to copy into it", f.Dest)
	case !missing && !link && !fi.Mode().IsRegular():
		return fmt.Errorf("%s is not a regular file", f.Dest)
	}
	same := false
	if !missing {
		if same, err = sameContent(f.Dest, f.Data); err != nil && !(link && errors.Is(err, fs.ErrNotExist)) {
			return err
		}
	}
	if link && same {
		task.Log("%s is a link to a file that holds the same content; it is left as it is (set follow to true to set the attributes of the file it points to)", f.Dest)
		return nil
	}
	created := missing || link // a link is replaced by the file
	cur := fs.FileMode(0o644)
	if !created {
		cur = fi.Mode() & ModeBits
	}
	want := cur
	if c.Attrs.Mode != nil {
		want = c.Attrs.Mode.Apply(cur, false, f.SrcMode)
	}

	// Before any change, so a refused check leaves dest exactly as it was.
	if !same && c.Validate != nil && !r.CheckOnly {
		if err := Validate(c.Validate, f.Data); err != nil {
			return err
		}
	}
	if !created {
		// Before the new content goes in, so it never shows with the old rights.
		if err := c.Attrs.SetOwnerMode(r, f.Dest, fi, want); err != nil {
			return err
		}
	}
	if !same {
		if err := c.content(r, f, created, want); err != nil {
			return err
		}
	}
	if r.CheckOnly && created {
		return nil // nothing to read the attributes from yet
	}
	return c.Attrs.SetFlagsLabel(r, f.Dest)
}

// content writes f.Data to f.Dest, after the diff and the backup.
func (c *Writer) content(r *task.Run, f File, created bool, mode fs.FileMode) error {
	if c.Diff {
		switch {
		case f.Secret:
			task.Log("No diff for %s: the content input may hold a secret", f.Dest)
		case !isText(f.Data):
			task.Log("No diff for %s: it is not a text file", f.Dest)
		default:
			old, _ := os.ReadFile(f.Dest)
			if isText(old) {
				textdiff.Log(f.Dest, old, f.Data)
			}
		}
	}
	verb := "update "
	if created {
		verb = "create "
	}
	return r.Change(verb+f.Dest+" from "+f.Label, func() error {
		if c.Backup && !created {
			name, err := textfile.Backup(f.Dest)
			if err != nil {
				return RootErr(err)
			}
			c.BackupFile = name
			task.Log("Backed up %s to %s", f.Dest, name)
		}
		if created {
			return RootErr(Create(f.Dest, f.Data, c.Attrs.UID, c.Attrs.GID, mode))
		}
		// An immutable or append-only file refuses the write: clear those when the attributes input sets flags.
		if c.Attrs.Flags != nil {
			if cur, err := GetFlags(f.Dest); err == nil && cur&(FlagBits['i']|FlagBits['a']) != 0 {
				if err := SetFlags(f.Dest, cur&^(FlagBits['i']|FlagBits['a'])); err != nil {
					return RootErr(err)
				}
			}
		}
		return RootErr(Replace(f.Dest, f.Data, c.Unsafe))
	})
}

// ParentExists fails when the folder a file dest goes into is missing.
func ParentExists(path string) error {
	dir := filepath.Dir(path)
	if fi, err := os.Stat(dir); err != nil || !fi.IsDir() {
		return fmt.Errorf("the folder %s of dest does not exist", dir)
	}
	return nil
}

// ReadDest reads the dest input: an absolute path, not the root folder.
func ReadDest() (string, error) {
	dest, err := task.Required("dest")
	if err != nil {
		return "", err
	}
	if err := CheckPath("dest", dest); err != nil {
		return "", err
	}
	if !filepath.IsAbs(dest) {
		return "", fmt.Errorf("the input dest %q must be an absolute path", dest)
	}
	if filepath.Clean(dest) == "/" {
		return "", errors.New("the input dest cannot be the root folder")
	}
	return dest, nil
}

// Within reports whether path is dir or inside it, after links are followed as far as they exist.
func Within(dir, path string) bool {
	real := func(p string) string {
		for q, rest := p, ""; ; {
			if r, err := filepath.EvalSymlinks(q); err == nil {
				return filepath.Join(r, rest)
			}
			if filepath.Dir(q) == q {
				return p
			}
			rest, q = filepath.Join(filepath.Base(q), rest), filepath.Dir(q)
		}
	}
	rel, err := filepath.Rel(real(dir), real(path))
	return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}
