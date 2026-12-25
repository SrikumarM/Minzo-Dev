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
	"strconv"
	"strings"

	"minzo.dev/plugins/internal/checksum"
	"minzo.dev/plugins/internal/task"
	"minzo.dev/plugins/linux/internal/fileattrs"
)

// copier holds the checked inputs of one run.
type copier struct {
	fileattrs.Writer
	dirMode     *fileattrs.ModeSpec
	localFollow bool
	root        string // the folder a folder copy writes to
}

func run(r *task.Run) error {
	dest, err := fileattrs.ReadDest()
	if err != nil {
		return err
	}
	src := task.Input("src")
	content := os.Getenv("INPUT_CONTENT") // as given: every space and line break is part of the file
	if strings.TrimSpace(content) == "" {
		content = ""
	}
	remote, _, err := task.Bool("remoteSrc")
	if err != nil {
		return err
	}
	c := &copier{Writer: fileattrs.Writer{Force: true}, localFollow: true}
	for _, b := range []struct {
		name string
		v    *bool
	}{{"force", &c.Force}, {"follow", &c.Follow}, {"localFollow", &c.localFollow}, {"backup", &c.Backup}, {"diff", &c.Diff}, {"unsafeWrites", &c.Unsafe}} {
		v, set, err := task.Bool(b.name)
		if err != nil {
			return err
		}
		if set {
			*b.v = v
		}
	}
	if c.Attrs, err = fileattrs.Read(true); err != nil {
		return err
	}
	if c.dirMode, err = fileattrs.ParseMode("directoryMode", task.Input("directoryMode"), false); err != nil {
		return err
	}
	if c.Validate, err = fileattrs.ParseValidate(); err != nil {
		return err
	}
	var sum *checksum.Checksum
	if v := task.Input("checksum"); v != "" {
		s, err := checksum.Parse(v, "sha1", "", nil)
		if err != nil {
			return fmt.Errorf("the input checksum: %w", err)
		}
		sum = &s
	}

	switch {
	case src != "" && content != "":
		return errors.New("set the input src or the input content, not both")
	case src == "" && content == "":
		return errors.New("the input src or the input content is required")
	case content != "" && c.Attrs.Mode != nil && c.Attrs.Mode.Preserve:
		return errors.New("the input mode cannot be preserve with content, which has no mode to keep")
	case content != "" && strings.HasSuffix(dest, "/"):
		return fmt.Errorf("the input dest %q must name a file when content is set", dest)
	}

	if content != "" {
		if sum != nil {
			if err := checkSum(*sum, []byte(content), contentLabel); err != nil {
				return err
			}
		}
		target := filepath.Clean(dest)
		if fi, err := os.Stat(target); err == nil && fi.IsDir() {
			return fmt.Errorf("the input dest %s is a folder; content needs a file name", dest)
		}
		if err := fileattrs.ParentExists(target); err != nil {
			return err
		}
		return c.single(r, fileattrs.File{Dest: target, Data: []byte(content), Label: contentLabel, Secret: true})
	}

	if err := fileattrs.CheckPath("src", src); err != nil {
		return err
	}
	if remote && !filepath.IsAbs(src) {
		return fmt.Errorf("the input src %q must be an absolute path when remoteSrc is true", src)
	}
	contents := strings.HasSuffix(src, "/") // a folder's contents, not the folder itself
	if src, err = filepath.Abs(src); err != nil {
		return err
	}
	if src == "/" {
		return errors.New("the input src cannot be the root folder")
	}
	sfi, err := os.Stat(src)
	if err != nil {
		return fmt.Errorf("the input src %s: %w", src, errors.Unwrap(err))
	}

	if sfi.Mode().IsRegular() {
		target := filepath.Clean(dest)
		dirDest := strings.HasSuffix(dest, "/")
		if fi, err := os.Stat(target); err == nil && fi.IsDir() {
			dirDest = true
		}
		if dirDest {
			target = filepath.Join(target, filepath.Base(src))
		} else if err := fileattrs.ParentExists(target); err != nil {
			return err
		}
		data, err := os.ReadFile(src)
		if err != nil {
			return err
		}
		if sum != nil {
			if err := checkSum(*sum, data, src); err != nil {
				return err
			}
		}
		if dirDest {
			if err := c.dir(r, filepath.Dir(target)); err != nil {
				return err
			}
		}
		return c.single(r, fileattrs.File{Dest: target, Data: data, SrcMode: sfi.Mode(), Label: src})
	}

	if !sfi.IsDir() {
		return fmt.Errorf("the input src %s is not a file or folder", src)
	}
	if sum != nil {
		return errors.New("the input checksum is for a file src, not a folder")
	}
	root := filepath.Clean(dest)
	if !contents {
		root = filepath.Join(root, filepath.Base(src))
	}
	if fi, err := os.Stat(root); err == nil && !fi.IsDir() {
		return fmt.Errorf("%s is a file, but src %s is a folder", root, src)
	}
	if fileattrs.Within(src, root) {
		return fmt.Errorf("the input dest %s is inside the folder src %s", dest, src)
	}
	task.SetOutput("dest", root)
	task.SetOutput("checksum", "") // only a single file has one
	task.SetOutput("size", "")
	c.root = root
	err = c.tree(r, src, root, map[string]bool{})
	c.outputs()
	return err
}

// single copies one file and sets the outputs that describe it.
func (c *copier) single(r *task.Run, f fileattrs.File) error {
	task.SetOutput("dest", f.Dest)
	sum := ""
	if !f.Secret { // a hash of content that may be a secret could be guessed back
		h := sha1.Sum(f.Data)
		sum = hex.EncodeToString(h[:])
	}
	task.SetOutput("checksum", sum)
	task.SetOutput("size", strconv.Itoa(len(f.Data)))
	err := c.Put(r, f)
	c.outputs()
	return err
}

func (c *copier) outputs() { task.SetOutput("backupFile", c.BackupFile) }

// contentLabel names the content input in messages; checkSum keeps its hash out of them.
const contentLabel = "the content input"

// checkSum fails when data does not have the expected checksum.
func checkSum(want checksum.Checksum, data []byte, what string) error {
	got, err := checksum.Sum(want.Algo, bytes.NewReader(data))
	if err != nil {
		return err
	}
	if got != want.Hex && what == contentLabel { // as in single: the hash of a secret could be guessed back
		return fmt.Errorf("the input checksum: the %s checksum of %s is not %s", want.Algo, what, want.Hex)
	}
	if got != want.Hex {
		return fmt.Errorf("the input checksum: the %s checksum of %s is %s, not %s", want.Algo, what, got, want.Hex)
	}
	return nil
}

// tree copies the folder src to dest, file by file. A link inside is followed with localFollow, else copied as a link.
func (c *copier) tree(r *task.Run, src, dest string, seen map[string]bool) error {
	real, err := filepath.EvalSymlinks(src)
	if err != nil {
		return err
	}
	for s := range seen {
		if fileattrs.Within(real, s) {
			return fmt.Errorf("the link %s leads back to a folder being copied", src)
		}
	}
	if len(seen) > 0 && fileattrs.Within(real, c.root) {
		return fmt.Errorf("the link %s leads to a folder that holds dest %s", src, c.root)
	}
	seen[real] = true
	defer delete(seen, real)
	if err := c.dir(r, dest); err != nil {
		return err
	}
	entries, err := os.ReadDir(src)
	if err != nil {
		return err
	}
	for _, e := range entries {
		s, d := filepath.Join(src, e.Name()), filepath.Join(dest, e.Name())
		fi, err := os.Lstat(s)
		if err != nil {
			return err
		}
		if fi.Mode()&fs.ModeSymlink != 0 {
			if !c.localFollow {
				if err := c.link(r, s, d); err != nil {
					return err
				}
				continue
			}
			if fi, err = os.Stat(s); err != nil {
				task.Warning(fmt.Sprintf("Skipped %s: the link's target is missing", s))
				continue
			}
		}
		switch {
		case fi.IsDir():
			err = c.tree(r, s, d, seen)
		case fi.Mode().IsRegular():
			var data []byte
			// shortcut: each file is read whole into memory; stream it if multi-GB files must be copied.
			if data, err = os.ReadFile(s); err == nil {
				err = c.Put(r, fileattrs.File{Dest: d, Data: data, SrcMode: fi.Mode(), Label: s})
			}
		default:
			task.Warning(fmt.Sprintf("Skipped %s: not a file, folder or link", s))
		}
		if err != nil {
			return err
		}
	}
	return nil
}

// dir makes sure path is a folder; one it creates gets directoryMode (else 0755), owner and group.
func (c *copier) dir(r *task.Run, path string) error {
	fi, err := os.Stat(path)
	switch {
	case err == nil && fi.IsDir():
		return nil
	case err == nil:
		return fmt.Errorf("%s exists and is not a folder", path)
	case !errors.Is(err, fs.ErrNotExist):
		return err
	}
	mode := fs.FileMode(0o755)
	if c.dirMode != nil {
		mode = c.dirMode.Apply(mode, true, 0)
	}
	return r.Change(fmt.Sprintf("create the folder %s (mode %04o)", path, fileattrs.Octal(mode)), func() error {
		var missing []string // path and its missing parents, deepest first
		for p := path; ; p = filepath.Dir(p) {
			if _, err := os.Stat(p); err == nil || filepath.Dir(p) == p {
				break
			}
			missing = append(missing, p)
		}
		for i := len(missing) - 1; i >= 0; i-- {
			p := missing[i]
			if err := os.Mkdir(p, 0o700); err != nil {
				return fileattrs.RootErr(err)
			}
			if c.Attrs.UID >= 0 || c.Attrs.GID >= 0 {
				if err := os.Chown(p, c.Attrs.UID, c.Attrs.GID); err != nil {
					return fileattrs.RootErr(err)
				}
			}
			if err := os.Chmod(p, mode); err != nil {
				return err
			}
		}
		return nil
	})
}

// link makes dest a symbolic link like src.
func (c *copier) link(r *task.Run, src, dest string) error {
	to, err := os.Readlink(src)
	if err != nil {
		return err
	}
	fi, err := os.Lstat(dest)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return r.Change("link "+dest+" to "+to, func() error { return fileattrs.RootErr(os.Symlink(to, dest)) })
	case err != nil:
		return err
	case fi.IsDir():
		return fmt.Errorf("%s is a folder, but %s is a link", dest, src)
	}
	if cur, _ := os.Readlink(dest); fi.Mode()&fs.ModeSymlink != 0 && cur == to {
		return nil
	}
	if !c.Force {
		task.Log("Skipped %s: it exists and force is false", dest)
		return nil
	}
	return r.Change("replace "+dest+" by a link to "+to, func() error {
		tmp := filepath.Join(filepath.Dir(dest), fmt.Sprintf(".%s.%d.tmp", filepath.Base(dest), os.Getpid()))
		if err := os.Symlink(to, tmp); err != nil {
			return fileattrs.RootErr(err)
		}
		if err := os.Rename(tmp, dest); err != nil {
			os.Remove(tmp)
			return fileattrs.RootErr(err)
		}
		return nil
	})
}
