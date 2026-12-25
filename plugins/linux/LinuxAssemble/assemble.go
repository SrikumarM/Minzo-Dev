// SPDX-License-Identifier: Apache-2.0

package main

import (
	"bytes"
	"crypto/sha1"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"

	"minzo.dev/plugins/internal/task"
	"minzo.dev/plugins/internal/textfile"
	"minzo.dev/plugins/linux/internal/fileattrs"
)

func run(r *task.Run) error {
	src, err := task.Required("src")
	if err != nil {
		return err
	}
	if err := fileattrs.CheckPath("src", src); err != nil {
		return err
	}
	dest, err := fileattrs.ReadDest()
	if err != nil {
		return err
	}
	if strings.HasSuffix(dest, "/") {
		return fmt.Errorf("the input dest %q must name a file", dest)
	}
	dest = filepath.Clean(dest)
	remote, set, err := task.Bool("remoteSrc")
	if err != nil {
		return err
	}
	if !set {
		remote = true
	}
	if remote && !filepath.IsAbs(src) {
		return fmt.Errorf("the input src %q must be an absolute path when remoteSrc is true; set remoteSrc to false for a folder of the repository", src)
	}
	w := &fileattrs.Writer{Force: true, Follow: true}
	for _, b := range []struct {
		name string
		v    *bool
	}{{"backup", &w.Backup}, {"diff", &w.Diff}, {"unsafeWrites", &w.Unsafe}} {
		if *b.v, _, err = task.Bool(b.name); err != nil {
			return err
		}
	}
	hidden, _, err := task.Bool("ignoreHidden")
	if err != nil {
		return err
	}
	if w.Attrs, err = fileattrs.Read(false); err != nil {
		return err
	}
	if w.Validate, err = fileattrs.ParseValidate(); err != nil {
		return err
	}
	var re *regexp.Regexp
	if v := textfile.Input("regexp"); v != "" {
		if re, err = regexp.Compile(v); err != nil {
			return fmt.Errorf("the input regexp %q is not a valid regular expression: %w", v, err)
		}
	}
	delim, err := unescape(textfile.Input("delimiter"))
	if err != nil {
		return err
	}

	if src, err = filepath.Abs(src); err != nil {
		return err
	}
	if fi, err := os.Stat(src); err != nil {
		return fmt.Errorf("the input src %s: %w", src, errors.Unwrap(err))
	} else if !fi.IsDir() {
		return fmt.Errorf("the input src %s is not a folder", src)
	}
	if fileattrs.Within(src, filepath.Dir(dest)) && fileattrs.Within(filepath.Dir(dest), src) {
		return fmt.Errorf("the input dest %s is in the folder src, so it would be a fragment of itself", dest)
	}
	if fi, err := os.Stat(dest); err == nil && fi.IsDir() {
		return fmt.Errorf("the input dest %s is a folder", dest)
	}
	if err := fileattrs.ParentExists(dest); err != nil {
		return err
	}
	data, n, err := assemble(src, re, hidden, delim)
	if err != nil {
		return err
	}
	task.Log("Assembled %d fragments of %s", n, src)
	task.SetOutput("dest", dest)
	h := sha1.Sum(data)
	task.SetOutput("checksum", hex.EncodeToString(h[:]))
	task.SetOutput("size", strconv.Itoa(len(data)))
	err = w.Put(r, fileattrs.File{Dest: dest, Data: data, Label: "the fragments in " + src})
	task.SetOutput("backupFile", w.BackupFile)
	return err
}

// assemble joins the files of the folder src, in byte order of their names: only regular files (or links
// to one) whose name matches re, without dot files when hidden is set. A fragment not ending in a line
// break gets one before the next; delim goes between fragments, followed by a line break if it has none.
func assemble(src string, re *regexp.Regexp, hidden bool, delim string) ([]byte, int, error) {
	entries, err := os.ReadDir(src) // sorted by name
	if err != nil {
		return nil, 0, err
	}
	var b bytes.Buffer
	n := 0
	for _, e := range entries {
		name := e.Name()
		if re != nil && !re.MatchString(name) || hidden && strings.HasPrefix(name, ".") {
			continue
		}
		p := filepath.Join(src, name)
		if fi, err := os.Stat(p); err != nil || !fi.Mode().IsRegular() {
			continue
		}
		data, err := os.ReadFile(p)
		if err != nil {
			return nil, 0, err
		}
		if n > 0 {
			if b.Len() > 0 && !bytes.HasSuffix(b.Bytes(), []byte("\n")) {
				b.WriteByte('\n')
			}
			if delim != "" {
				b.WriteString(delim)
				if !strings.HasSuffix(delim, "\n") {
					b.WriteByte('\n')
				}
			}
		}
		b.Write(data)
		n++
	}
	return b.Bytes(), n, nil
}

// unescape turns \n, \t, \r, \\, \0 and \xHH in the delimiter into the characters they stand for.
func unescape(s string) (string, error) {
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] != '\\' || i+1 == len(s) {
			b.WriteByte(s[i])
			continue
		}
		i++
		switch c := s[i]; c {
		case 'n':
			b.WriteByte('\n')
		case 't':
			b.WriteByte('\t')
		case 'r':
			b.WriteByte('\r')
		case '\\':
			b.WriteByte('\\')
		case '0':
			b.WriteByte(0)
		case 'x':
			if i+2 >= len(s) {
				return "", fmt.Errorf("the input delimiter has \\x without two hex digits")
			}
			v, err := strconv.ParseUint(s[i+1:i+3], 16, 8)
			if err != nil {
				return "", fmt.Errorf("the input delimiter has \\x without two hex digits")
			}
			b.WriteByte(byte(v))
			i += 2
		default:
			b.WriteByte('\\')
			b.WriteByte(c)
		}
	}
	return b.String(), nil
}
