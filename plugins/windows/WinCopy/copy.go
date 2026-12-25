// SPDX-License-Identifier: Apache-2.0

package main

import (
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

	"minzo.dev/plugins/internal/checksum"
	"minzo.dev/plugins/internal/task"
	"minzo.dev/plugins/internal/textfile"
	"minzo.dev/plugins/windows/internal/check"
)

type opts struct {
	src, dest, content    string
	srcInside, destDir    bool // src or dest ended with \ or /
	backup, force, follow bool
}

// copier makes the changes of one run.
type copier struct {
	r *task.Run
	opts
	backupFile string // the last backup made, for a single-file copy
}

func run(r *task.Run) error {
	o, err := parse()
	if err != nil {
		return err
	}
	c := &copier{r: r, opts: o}
	if o.content != "" {
		return c.content()
	}
	fi, err := os.Stat(o.src)
	if errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("the input src is %q, which does not exist", o.src)
	} else if err != nil {
		return fmt.Errorf("read the input src %s: %w", o.src, err)
	}
	if fi.IsDir() {
		return c.folder()
	}
	if o.srcInside {
		return fmt.Errorf("the input src %s ends with a separator but is a file, not a folder", o.src)
	}
	if !fi.Mode().IsRegular() {
		return fmt.Errorf("the input src %s is not a regular file or a folder", o.src)
	}
	// shortcut: the whole file is read into memory, as textfile.Write takes bytes; stream it if large binaries matter.
	data, err := os.ReadFile(o.src)
	if err != nil {
		return err
	}
	dst, err := c.fileDest(filepath.Base(o.src))
	if err != nil {
		return err
	}
	if err := c.file(dst, data, o.src); err != nil {
		return err
	}
	c.outputs(dst, "file_copy", filepath.Base(o.src), data, true)
	return nil
}

// parse reads and checks every input before anything is read from disk.
func parse() (o opts, err error) {
	o.content = os.Getenv("INPUT_CONTENT") // as given: task.Input would trim its spaces and final line break
	src := strings.TrimSpace(os.Getenv("INPUT_SRC"))
	switch {
	case o.content != "" && src != "":
		return o, errors.New("set the input src or the input content, not both")
	case o.content == "" && src == "":
		return o, errors.New("the input src or the input content is required")
	}
	dest, err := task.Required("dest")
	if err != nil {
		return o, err
	}
	dest = stripLong(dest)
	if err := check.Path("dest", dest); err != nil {
		return o, err
	}
	o.destDir = endsWithSep(dest)
	o.dest = filepath.Clean(dest)

	remote, _, err := task.Bool("remoteSrc")
	if err != nil {
		return o, err
	}
	if o.backup, _, err = task.Bool("backup"); err != nil {
		return o, err
	}
	force, set, err := task.Bool("force")
	if err != nil {
		return o, err
	}
	o.force = force || !set
	follow, set, err := task.Bool("localFollow")
	if err != nil {
		return o, err
	}
	o.follow = follow || !set
	if o.content != "" {
		if remote {
			return o, errors.New("the input remoteSrc applies to src, not to content")
		}
		if o.destDir {
			return o, fmt.Errorf("the input dest is %q; content is written to a file, so dest cannot end with a separator", dest)
		}
		return o, nil
	}

	src = stripLong(src)
	o.srcInside = endsWithSep(src)
	if !filepath.IsAbs(src) {
		if remote {
			return o, fmt.Errorf(`the input src is %q; with remoteSrc it must be an absolute path, such as C:\build\app.zip`, src)
		}
		if err := check.Line("src", src); err != nil {
			return o, err
		}
		if filepath.VolumeName(src) != "" || src[0] == '\\' || src[0] == '/' {
			return o, fmt.Errorf("the input src is %q; give a path inside the working folder or an absolute path", src)
		}
		wd, err := os.Getwd()
		if err != nil {
			return o, err
		}
		src = wd + string(filepath.Separator) + src // not Join: check.Path must still see a . or .. segment
	}
	if err := check.Path("src", src); err != nil {
		return o, err
	}
	o.src = filepath.Clean(src)
	if isRoot(o.src) {
		return o, fmt.Errorf("the input src is %q; WinCopy does not copy a whole drive or share", src)
	}
	return o, nil
}

func (c *copier) content() error {
	fi, err := os.Stat(c.dest)
	if err == nil && fi.IsDir() {
		return fmt.Errorf("the input dest %s is a folder; content is written to a file", c.dest)
	}
	if err := parentExists(c.dest); err != nil {
		return err
	}
	data := []byte(c.opts.content)
	if err := c.file(c.dest, data, "the content"); err != nil {
		return err
	}
	c.outputs(c.dest, "file_copy", "", data, false) // no checksum: an unsalted hash of a short secret can be cracked
	return nil
}

// fileDest is where a single file goes: into dest when it ends with a separator or is a folder, else dest.
func (c *copier) fileDest(name string) (string, error) {
	fi, err := os.Stat(c.dest)
	if err == nil && fi.IsDir() {
		return filepath.Join(c.dest, name), nil
	}
	if c.destDir {
		if err == nil {
			return "", fmt.Errorf("the input dest %s ends with a separator but is a file", c.dest)
		}
		if err := c.mkdir(c.dest); err != nil {
			return "", err
		}
		return filepath.Join(c.dest, name), nil
	}
	return c.dest, parentExists(c.dest)
}

func parentExists(p string) error {
	dir := filepath.Dir(p)
	if fi, err := os.Stat(dir); err != nil || !fi.IsDir() {
		return fmt.Errorf("the folder %s of the input dest does not exist; create it first", dir)
	}
	return nil
}

func (c *copier) folder() error {
	root := c.dest
	if !c.srcInside {
		root = filepath.Join(c.dest, filepath.Base(c.src))
	}
	if inside(root, c.src) {
		return fmt.Errorf("the input dest %s would put the copy of the folder src %s on or inside itself", c.dest, c.src)
	}
	if fi, err := os.Stat(c.dest); err == nil && !fi.IsDir() {
		return fmt.Errorf("the input dest %s is a file, but src %s is a folder", c.dest, c.src)
	}
	if err := c.tree(c.src, root, nil); err != nil {
		return err
	}
	task.SetOutput("dest", root)
	task.SetOutput("operation", "folder_copy")
	task.SetOutput("originalBasename", filepath.Base(c.src))
	return nil
}

// inside reports whether p is dir or a path under it, without case on Windows.
func inside(p, dir string) bool {
	if runtime.GOOS == "windows" {
		p, dir = strings.ToLower(p), strings.ToLower(dir)
	}
	rel, err := filepath.Rel(dir, p)
	return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

// tree copies the folder src to dst; seen holds the folders above, so a link back to one stops the copy.
func (c *copier) tree(src, dst string, seen []fs.FileInfo) error {
	fi, err := os.Stat(src)
	if err != nil {
		return err
	}
	for _, s := range seen {
		if os.SameFile(s, fi) {
			return fmt.Errorf("%s links back to a folder above it", src)
		}
	}
	seen = append(seen, fi)
	switch d, err := os.Stat(dst); {
	case errors.Is(err, fs.ErrNotExist):
		if err := c.mkdir(dst); err != nil {
			return err
		}
	case err != nil:
		return err
	case !d.IsDir():
		return fmt.Errorf("%s is a file, but %s is a folder", dst, src)
	}
	entries, err := os.ReadDir(src)
	if err != nil {
		return err
	}
	for _, e := range entries {
		s, d := filepath.Join(src, e.Name()), filepath.Join(dst, e.Name())
		if !c.follow && isLink(s, e.Type()) {
			if err := c.link(s, d); err != nil {
				return err
			}
			continue
		}
		st, err := os.Stat(s)
		if err != nil {
			return fmt.Errorf("read %s: %w", s, err)
		}
		switch {
		case st.IsDir():
			err = c.tree(s, d, seen)
		case st.Mode().IsRegular():
			var data []byte
			if data, err = os.ReadFile(s); err == nil {
				err = c.file(d, data, s)
			}
		default:
			task.Warning(fmt.Sprintf("skipped %s: not a regular file, folder or link", s))
		}
		if err != nil {
			return err
		}
	}
	return nil
}

// isLink reports a symbolic link or a junction: Go marks a junction irregular, not as a link, and os.Readlink
// reads it. Other irregular entries, such as cloud files, are the file or folder they stand for.
func isLink(p string, t fs.FileMode) bool {
	if t&fs.ModeSymlink != 0 {
		return true
	}
	if t&fs.ModeIrregular == 0 {
		return false
	}
	_, err := os.Readlink(p)
	return err == nil
}

func (c *copier) mkdir(dir string) error {
	return c.r.Change("create the folder "+dir, func() error { return os.MkdirAll(dir, 0o755) })
}

// file makes dst hold data, which came from the file from or is "the content"; the log never shows data.
func (c *copier) file(dst string, data []byte, from string) error {
	fi, err := os.Stat(dst) // through a link: textfile.Write writes the link's target
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return c.r.Change("create "+dst+" from "+from, func() error { return write(dst, data, false) })
	case err != nil:
		return err
	case fi.IsDir():
		return fmt.Errorf("%s is a folder, so a file cannot be copied there", dst)
	case !c.force:
		task.Log("Kept %s: it exists and force is false", dst)
		return nil
	}
	same, err := sameContent(dst, fi, data)
	if err != nil || same {
		return err
	}
	return c.r.Change("replace "+dst+" with "+from, func() error {
		if c.backup {
			name, err := textfile.Backup(long(dst))
			if err != nil {
				return fmt.Errorf("back up %s: %w", dst, err)
			}
			c.backupFile = short(name)
			task.Log("Backed up %s to %s", dst, c.backupFile)
		}
		return write(dst, data, fi.Mode().Perm()&0o200 == 0)
	})
}

// sameContent compares the size, then the SHA-1 of the file at p with data.
func sameContent(p string, fi fs.FileInfo, data []byte) (bool, error) {
	if fi.Size() != int64(len(data)) {
		return false, nil
	}
	f, err := os.Open(p)
	if err != nil {
		return false, err
	}
	defer f.Close()
	got, err := checksum.Sum("sha1", f)
	return got == sha1Hex(data), err
}

func sha1Hex(data []byte) string {
	h := sha1.Sum(data)
	return hex.EncodeToString(h[:])
}

// write replaces dst with data through textfile, which keeps the file's DACL. Windows refuses to rename over
// a read-only file, so the attribute is cleared first and set again after.
func write(dst string, data []byte, readonly bool) error {
	readonly = readonly && runtime.GOOS == "windows"
	if readonly {
		if err := os.Chmod(dst, 0o666); err != nil {
			return err
		}
		defer os.Chmod(dst, 0o444)
	}
	return textfile.Write(long(dst), data)
}

// link makes dst a link to what the link src points to, for localFollow false.
func (c *copier) link(src, dst string) error {
	to, err := os.Readlink(src)
	if err != nil {
		return err
	}
	fi, err := os.Lstat(dst)
	exists := err == nil
	switch {
	case err != nil && !errors.Is(err, fs.ErrNotExist):
		return err
	case exists && fi.Mode()&fs.ModeSymlink != 0:
		if cur, err := os.Readlink(dst); err == nil && cur == to {
			return nil
		}
	case exists && fi.IsDir():
		return fmt.Errorf("%s is a folder, so the link %s cannot be made there", dst, src)
	}
	if exists && !c.force {
		task.Log("Kept %s: it exists and force is false", dst)
		return nil
	}
	return c.r.Change("link "+dst+" to "+to, func() error {
		if exists && c.backup && fi.Mode().IsRegular() {
			name, err := textfile.Backup(long(dst))
			if err != nil {
				return fmt.Errorf("back up %s: %w", dst, err)
			}
			task.Log("Backed up %s to %s", dst, short(name))
		}
		// Made beside dst first, so a failing link (no right to make one) leaves the old file in place.
		tmp := dst + ".mz-link.tmp"
		os.Remove(tmp)
		if err := os.Symlink(to, tmp); err != nil {
			return err
		}
		if exists {
			if err := os.Remove(dst); err != nil {
				os.Remove(tmp)
				return err
			}
		}
		return os.Rename(tmp, dst)
	})
}

func (c *copier) outputs(dst, operation, base string, data []byte, withSum bool) {
	task.SetOutput("dest", dst)
	sum := ""
	if withSum {
		sum = sha1Hex(data)
	}
	task.SetOutput("checksum", sum)
	task.SetOutput("size", strconv.Itoa(len(data)))
	task.SetOutput("operation", operation)
	task.SetOutput("originalBasename", base)
	task.SetOutput("backupFile", c.backupFile)
}

func endsWithSep(p string) bool { return strings.HasSuffix(p, `\`) || strings.HasSuffix(p, "/") }

// isRoot reports a path that names a drive or share root.
func isRoot(p string) bool { return filepath.Dir(p) == p }

// stripLong drops a \\?\ before a drive letter, so a long path given that way passes check.Path; the
// copy adds it back where it is needed.
func stripLong(p string) string {
	s, ok := strings.CutPrefix(p, `\\?\`)
	if ok && len(s) >= 3 && 'a' <= s[0]|0x20 && s[0]|0x20 <= 'z' && s[1] == ':' && (s[2] == '\\' || s[2] == '/') {
		return s
	}
	return p
}
