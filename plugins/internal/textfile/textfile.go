// SPDX-License-Identifier: Apache-2.0

// Package textfile reads a text file into lines and writes it back the same way: its line ending,
// final newline and UTF-8 byte order mark are kept. Writes are atomic and keep the file's mode, owner and
// permissions (Linux ACLs and extended attributes, the Windows DACL).
package textfile

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"minzo.dev/plugins/internal/task"
)

var bom = []byte{0xEF, 0xBB, 0xBF}

// Doc is a text file as lines without their line endings.
type Doc struct {
	Lines    []string
	EOL      string // "\n" or "\r\n", taken from the first line ending
	FinalEOL bool   // whether the last line ends with EOL
	BOM      bool
	Exists   bool // false when Read found no file
	// Mixed: the file has both CRLF and LF line endings. While no line changes, Bytes gives the file back as
	// it was; once one does, every line ends with EOL. Set it false to write every line with EOL anyway.
	Mixed bool
	orig  []byte
}

// Parse splits data into lines. An empty input gives no lines and FinalEOL true, so added lines end with a newline.
// The CR of every CRLF ending is removed, whichever ending the first line has.
func Parse(data []byte) *Doc {
	d := &Doc{EOL: "\n", FinalEOL: true, Exists: true, orig: data}
	if bytes.HasPrefix(data, bom) {
		d.BOM, data = true, data[len(bom):]
	}
	if len(data) == 0 {
		return d
	}
	text := string(data)
	if i := strings.IndexByte(text, '\n'); i > 0 && text[i-1] == '\r' {
		d.EOL = "\r\n"
	}
	text, d.FinalEOL = strings.CutSuffix(text, "\n")
	d.Lines = strings.Split(text, "\n")
	ended, crlf := len(d.Lines), 0 // the lines a "\n" follows, and how many of them end in "\r\n"
	if !d.FinalEOL {
		ended--
	}
	for i := range ended {
		if l, ok := strings.CutSuffix(d.Lines[i], "\r"); ok {
			d.Lines[i], crlf = l, crlf+1
		}
	}
	d.Mixed = crlf != 0 && crlf != ended
	if d.Mixed { // an edited mixed file takes the ending most of its lines have
		d.EOL = "\n"
		if 2*crlf > ended {
			d.EOL = "\r\n"
		}
	}
	return d
}

// Bytes joins the lines back as Parse found them.
// shortcut: a mixed file that changed gets EOL on every line; keep each line's own ending if users ask for it.
func (d *Doc) Bytes() []byte {
	if d.Mixed {
		if o := Parse(d.orig); slices.Equal(d.Lines, o.Lines) && d.EOL == o.EOL && d.FinalEOL == o.FinalEOL && d.BOM == o.BOM {
			return bytes.Clone(d.orig)
		}
	}
	var b bytes.Buffer
	if d.BOM {
		b.Write(bom)
	}
	b.WriteString(strings.Join(d.Lines, d.EOL))
	if d.FinalEOL && len(d.Lines) > 0 {
		b.WriteString(d.EOL)
	}
	return b.Bytes()
}

// Text is the lines joined with "\n", whatever the file's line ending, for a match over the whole file.
func (d *Doc) Text() string { return strings.Join(d.Lines, "\n") }

// SetText replaces the lines with text split on "\n".
func (d *Doc) SetText(text string) {
	d.Lines = nil
	if text != "" {
		d.Lines = strings.Split(text, "\n")
	}
}

// Input is the value of input name with only its final line break removed: task.Input trims every space,
// which would drop a line's indent or change what a regular expression matches.
func Input(name string) string {
	return strings.TrimRight(os.Getenv("INPUT_"+task.EnvName(name)), "\r\n")
}

// Read reads path; a missing file is an empty Doc with Exists false.
func Read(path string) (*Doc, error) {
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		d := Parse(nil)
		d.Exists = false
		return d, nil
	}
	if err != nil {
		return nil, err
	}
	return Parse(data), nil
}

// Save writes d to path when its bytes differ from what Read found, through r so checkOnly changes nothing.
// A missing file left without lines is not created. With backup, an existing file is copied first.
func Save(r *task.Run, path string, d *Doc, backup bool, what string) error {
	data := d.Bytes()
	if d.Exists && bytes.Equal(data, d.orig) || !d.Exists && len(d.Lines) == 0 {
		return nil
	}
	verb := "update "
	if !d.Exists {
		verb = "create "
	}
	return r.Change(verb+path+": "+what, func() error {
		if backup && d.Exists {
			name, err := Backup(path)
			if err != nil {
				return err
			}
			task.Log("Backed up %s to %s", path, name)
		}
		return Write(path, data)
	})
}

// Write replaces path with data atomically: a temporary file in the same folder, synced, then renamed.
// An existing file keeps its mode, owner and permissions, and a symbolic link keeps pointing at it, also when
// its target does not exist yet; a new file gets 0644.
func Write(path string, data []byte) error { return WriteFrom(path, bytes.NewReader(data)) }

// WriteFrom is Write with the new content read from src, so a large file is never held in memory.
func WriteFrom(path string, src io.Reader) error {
	path, err := resolve(path)
	if err != nil {
		return err
	}
	if _, err := os.Stat(path); err == nil {
		return write(path, src, path)
	} else if !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return write(path, src, "")
}

// resolve follows the symbolic links of path, also a link whose target is missing, so that a write goes to
// the target and the link stays.
func resolve(path string) (string, error) {
	if real, err := filepath.EvalSymlinks(path); err == nil {
		return real, nil
	}
	for range 40 {
		fi, err := os.Lstat(path)
		if err != nil || fi.Mode()&fs.ModeSymlink == 0 {
			return path, nil
		}
		to, err := os.Readlink(path)
		if err != nil {
			return "", err
		}
		if !filepath.IsAbs(to) {
			// From the folder's real place: the kernel follows .. there, not in the path as written.
			dir := filepath.Dir(path)
			if d, err := filepath.EvalSymlinks(dir); err == nil {
				dir = d
			}
			to = filepath.Join(dir, to)
		}
		path = to
	}
	return "", fmt.Errorf("%s: too many levels of symbolic links", path)
}

// write writes src to path through a temporary file, with the mode, owner and permissions of the file from
// ("": 0644, our owner, the folder's permissions).
func write(path string, src io.Reader, from string) (err error) {
	var like fs.FileInfo
	if from != "" {
		if like, err = os.Stat(from); err != nil {
			return err
		}
	}
	f, err := os.CreateTemp(filepath.Dir(path), "."+filepath.Base(path)+".*.tmp")
	if err != nil {
		return err
	}
	secured := false
	defer func() {
		if err != nil {
			f.Close()
			if secured {
				releaseSecurity(f.Name()) // the copied permissions may not let us delete it
			}
			os.Remove(f.Name())
		}
	}()
	mode := fs.FileMode(0o644)
	if like != nil {
		mode = like.Mode() & (fs.ModePerm | fs.ModeSetuid | fs.ModeSetgid | fs.ModeSticky)
		if uid, gid, ok := Owner(like); ok {
			tfi, _ := f.Stat()
			if tuid, tgid, _ := Owner(tfi); tuid != uid || tgid != gid {
				if err = f.Chown(uid, gid); err != nil {
					return fmt.Errorf("keep the owner of %s: %w", path, err)
				}
			}
		}
	}
	// Before the content: on Windows the temporary file has its folder's permissions until now, and a handle
	// opened then would keep reading what the file's own DACL keeps out. Our open handle keeps its write access.
	// Before the chmod: a read-only temporary file refuses a user.* attribute to a non-root agent. The chmod
	// after a Linux ACL sets its mask from the group bits, which are the original mask already.
	var warning string
	if from != "" {
		secured = true
		if warning, err = keepSecurity(f.Name(), from); err != nil {
			return fmt.Errorf("keep the permissions of %s: %w", from, err)
		}
	}
	if _, err = io.Copy(f, src); err != nil {
		return err
	}
	if err = f.Sync(); err != nil {
		return err
	}
	if err = f.Close(); err != nil {
		return err
	}
	if err = os.Chmod(f.Name(), mode); err != nil {
		return err
	}
	if err = os.Rename(f.Name(), path); err == nil && warning != "" {
		task.Warning(warning) // only now: a caller that falls back to writing in place keeps the owner after all
	}
	return err
}

// Backup copies path to <path>.<timestamp>~ with the same mode, owner and permissions, and returns the copy's name.
func Backup(path string) (string, error) {
	if real, err := filepath.EvalSymlinks(path); err == nil {
		path = real
	}
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	name := path + "." + time.Now().Format("20060102T150405.000000") + "~"
	return name, write(name, f, path)
}

// Position is the index to insert new lines at. after and before are a regular expression matched
// against each line (the last match wins), or EOF and BOF; with neither, or no match, it is the end.
func Position(lines []string, after, before string) (int, error) {
	if after != "" && before != "" {
		return 0, errors.New("set insertAfter or insertBefore, not both")
	}
	switch {
	case after == "" && before == "", after == "EOF":
		return len(lines), nil
	case before == "BOF":
		return 0, nil
	}
	expr, offset := after, 1
	if before != "" {
		expr, offset = before, 0
	}
	re, err := regexp.Compile(expr)
	if err != nil {
		return 0, fmt.Errorf("the expression %q is not valid: %w", expr, err)
	}
	for i := len(lines) - 1; i >= 0; i-- {
		if re.MatchString(lines[i]) {
			return i + offset, nil
		}
	}
	return len(lines), nil
}
