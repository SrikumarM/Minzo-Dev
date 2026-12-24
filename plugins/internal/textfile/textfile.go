// SPDX-License-Identifier: Apache-2.0

// Package textfile reads a text file into lines and writes it back the same way: its line ending,
// final newline and UTF-8 byte order mark are kept. Writes are atomic and keep the file's mode and owner.
package textfile

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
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
	orig     []byte
}

// Parse splits data into lines. An empty input gives no lines and FinalEOL true, so added lines end with a newline.
func Parse(data []byte) *Doc {
	d := &Doc{EOL: "\n", FinalEOL: true, Exists: true}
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
	if d.EOL == "\r\n" {
		for i, l := range d.Lines {
			d.Lines[i] = strings.TrimSuffix(l, "\r")
		}
	}
	return d
}

// Bytes joins the lines back as Parse found them.
func (d *Doc) Bytes() []byte {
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
	d := Parse(data)
	d.orig = data
	return d, nil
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
// An existing file keeps its mode and owner, and a symbolic link keeps pointing at it; a new file gets 0644.
func Write(path string, data []byte) error {
	if real, err := filepath.EvalSymlinks(path); err == nil {
		path = real
	}
	fi, err := os.Stat(path)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return write(path, data, fi)
}

// write writes data to path through a temporary file, with the mode and owner of like (nil: 0644, our owner).
func write(path string, data []byte, like fs.FileInfo) (err error) {
	f, err := os.CreateTemp(filepath.Dir(path), "."+filepath.Base(path)+".*.tmp")
	if err != nil {
		return err
	}
	defer func() {
		if err != nil {
			f.Close()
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
	if _, err = f.Write(data); err != nil {
		return err
	}
	if err = f.Chmod(mode); err != nil {
		return err
	}
	if err = f.Sync(); err != nil {
		return err
	}
	if err = f.Close(); err != nil {
		return err
	}
	return os.Rename(f.Name(), path)
}

// Backup copies path to <path>.<timestamp>~ with the same mode and owner, and returns the copy's name.
func Backup(path string) (string, error) {
	if real, err := filepath.EvalSymlinks(path); err == nil {
		path = real
	}
	fi, err := os.Stat(path)
	if err != nil {
		return "", err
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return "", err
	}
	name := path + "." + time.Now().Format("20060102T150405.000000") + "~"
	return name, write(name, data, fi)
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
