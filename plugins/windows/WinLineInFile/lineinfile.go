// SPDX-License-Identifier: Apache-2.0

package main

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"unicode/utf16"

	"minzo.dev/plugins/internal/task"
	"minzo.dev/plugins/internal/textfile"
	"minzo.dev/plugins/windows/internal/check"
	"minzo.dev/plugins/windows/internal/ready"
)

// The Windows attribute bits this task reads.
const (
	readOnly = 0x1
	hidden   = 0x2
	system   = 0x4
)

// attrs reads a file's Windows attributes and adds bits to them; tests replace it.
type attrs interface {
	Get(path string) (uint32, error)
	Add(path string, bits uint32) error
}

func run(r *task.Run, a attrs) error {
	path, err := task.Required("path")
	if err != nil {
		return err
	}
	if err := check.Path("path", path); err != nil {
		return err
	}
	line := textfile.Input("line")
	// A line holding a line break would never match itself, so every run would insert it again.
	if strings.ContainsAny(line, "\r\n") {
		return fmt.Errorf("the input line holds a line break; give one line, or use one step per line")
	}
	state, err := task.Choice("state", "present", "absent")
	if err != nil {
		return err
	}
	if state == "" {
		state = "present"
	}
	newline, err := task.Choice("newline", "auto", "windows", "unix")
	if err != nil {
		return err
	}
	var re *regexp.Regexp
	if expr := textfile.Input("regexp"); expr != "" {
		if re, err = regexp.Compile(expr); err != nil {
			return fmt.Errorf("the input regexp %q is not a valid regular expression: %w", expr, err)
		}
	}
	after, before := textfile.Input("insertAfter"), textfile.Input("insertBefore")
	create, _, err := task.Bool("create")
	if err != nil {
		return err
	}
	backup, _, err := task.Bool("backup")
	if err != nil {
		return err
	}
	backrefs, _, err := task.Bool("backrefs")
	if err != nil {
		return err
	}
	enc, err := task.Choice("encoding", "auto", "utf-8", "utf-16le", "utf-16be")
	if err != nil {
		return err
	}
	argv, err := parseValidate()
	if err != nil {
		return err
	}
	if state == "present" && backrefs && re == nil {
		return errors.New("the input regexp is required when backrefs is true")
	}
	if state == "present" && line == "" {
		return errors.New("the input line is required when the state is present")
	}
	if state == "absent" && line == "" && re == nil {
		return errors.New("the input line or regexp is required when the state is absent")
	}

	raw, err := os.ReadFile(path)
	exists := err == nil
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	f, err := decode(path, raw, exists, enc)
	if err != nil {
		return err
	}
	d := textfile.Parse(f.text)
	d.Exists = exists
	if !d.Exists && state == "present" && !create {
		return fmt.Errorf("the file %s does not exist; set create to true to make it", path)
	}
	at, err := textfile.Position(d.Lines, after, before)
	if err != nil {
		return err
	}
	switch {
	case newline == "windows", newline != "unix" && !bytes.Contains(f.text, []byte("\n")): // a new or one-line file has no line ending to keep
		d.EOL, d.Mixed = "\r\n", false // not Mixed: every line ending is written, also in a file that mixes them
	case newline == "unix":
		d.EOL, d.Mixed = "\n", false
	}

	if state == "absent" {
		n := len(d.Lines)
		d.Lines = slices.DeleteFunc(d.Lines, func(l string) bool {
			if re != nil {
				return re.MatchString(l)
			}
			return l == line
		})
		return save(r, a, path, d, f, backup, argv, fmt.Sprintf("remove %d line(s)", n-len(d.Lines)))
	}
	if re != nil {
		for i := len(d.Lines) - 1; i >= 0; i-- {
			if re.MatchString(d.Lines[i]) {
				want := line
				if backrefs {
					want = string(re.ExpandString(nil, line, d.Lines[i], re.FindStringSubmatchIndex(d.Lines[i])))
				}
				d.Lines[i] = want
				return save(r, a, path, d, f, backup, argv, fmt.Sprintf("replace line %d", i+1))
			}
		}
	}
	what := "write the line endings"
	// With backrefs and no match there is nothing to expand the groups from, so nothing is added.
	if !backrefs && !slices.Contains(d.Lines, line) {
		d.Lines = slices.Insert(d.Lines, at, line)
		what = fmt.Sprintf("insert the line at line %d", at+1)
	}
	return save(r, a, path, d, f, backup, argv, what)
}

// save is textfile.Save for Windows: a read-only file fails clearly, and the new file it writes gets the
// hidden and system attributes of the old one back.
func save(r *task.Run, a attrs, path string, d *textfile.Doc, f file, backup bool, argv []string, what string) error {
	text := d.Bytes()
	if d.Exists && bytes.Equal(text, f.text) || !d.Exists && len(d.Lines) == 0 {
		return nil
	}
	out := f.encode(text)
	var keep uint32
	if d.Exists {
		cur, err := a.Get(path)
		if err != nil {
			return fmt.Errorf("read the attributes of %s: %w", path, err)
		}
		if msg := fmt.Sprintf("the file %s is read-only; clear the attribute first, for example with WinFile and readonly false", path); cur&readOnly != 0 && !r.CheckOnly {
			return errors.New(msg)
		} else if cur&readOnly != 0 {
			task.Warning(msg)
		}
		keep = cur & (hidden | system)
	}
	verb := "update "
	if !d.Exists {
		verb = "create "
	}
	// The validate command runs before the change counts, so a missing or refusing one reports no change.
	checkNew := func() error {
		if argv == nil {
			return nil
		}
		return validate(argv, path, out)
	}
	// textfile.Save would write the UTF-8 text, so its steps are taken here around the encoded bytes.
	err := ready.Change(r, verb+path+": "+what, checkNew, func() error {
		if backup && d.Exists {
			name, err := textfile.Backup(path)
			if err != nil {
				return err
			}
			task.Log("Backed up %s to %s", path, name)
		}
		return textfile.Write(path, out)
	})
	if err != nil || keep == 0 || r.CheckOnly {
		return err
	}
	return a.Add(path, keep)
}

// file is a text file as UTF-8 text, with what is needed to write it back in its own encoding.
type file struct {
	text []byte // UTF-8; a UTF-8 file's byte order mark stays in it, where textfile keeps it
	enc  string // utf-8, utf-16le or utf-16be
	bom  bool   // a UTF-16 byte order mark to write back
}

// decode reads raw as encoding enc (auto: the byte order mark says, else UTF-8). A file it cannot read back
// byte for byte fails, so the edit never garbles it. A new UTF-16 file gets a byte order mark, as Windows tools expect.
func decode(path string, raw []byte, exists bool, enc string) (file, error) {
	le, be := bytes.HasPrefix(raw, []byte{0xFF, 0xFE}), bytes.HasPrefix(raw, []byte{0xFE, 0xFF})
	found := map[bool]string{true: "UTF-16 LE"}[le] + map[bool]string{true: "UTF-16 BE"}[be]
	switch {
	case enc == "" || enc == "auto":
		enc = "utf-8"
		if le {
			enc = "utf-16le"
		} else if be {
			enc = "utf-16be"
		}
	case enc == "utf-8" && found != "", enc == "utf-16le" && (be || bytes.HasPrefix(raw, []byte{0xEF, 0xBB, 0xBF})),
		enc == "utf-16be" && (le || bytes.HasPrefix(raw, []byte{0xEF, 0xBB, 0xBF})):
		if found == "" {
			found = "UTF-8"
		}
		return file{}, fmt.Errorf("the file %s starts with a %s byte order mark, but the input encoding is %s", path, found, enc)
	}
	if enc == "utf-8" {
		if bytes.IndexByte(raw, 0) >= 0 {
			return file{}, fmt.Errorf("the file %s holds NUL bytes, so it looks like UTF-16 without a byte order mark, or binary; set the input encoding to the file's own, utf-16le or utf-16be, or leave the file as it is", path)
		}
		return file{text: raw, enc: enc}, nil
	}
	f := file{enc: enc, bom: !exists || le || be}
	body := raw
	if le || be {
		body = raw[2:]
	}
	order := binary.ByteOrder(binary.LittleEndian)
	if enc == "utf-16be" {
		order = binary.BigEndian
	}
	if len(body)%2 != 0 {
		return file{}, fmt.Errorf("the file %s has an odd number of bytes, so it is not %s text", path, strings.ToUpper(enc))
	}
	u := make([]uint16, len(body)/2)
	for i := range u {
		u[i] = order.Uint16(body[2*i:])
	}
	f.text = []byte(string(utf16.Decode(u)))
	if exists && !bytes.Equal(f.encode(f.text), raw) {
		return file{}, fmt.Errorf("the file %s is not valid %s text: it holds an unpaired surrogate or a stray byte order mark, so it is left as it is", path, strings.ToUpper(enc))
	}
	return f, nil
}

// encode writes UTF-8 text in the file's encoding.
func (f file) encode(text []byte) []byte {
	if f.enc == "utf-8" {
		return text
	}
	order := binary.AppendByteOrder(binary.LittleEndian)
	if f.enc == "utf-16be" {
		order = binary.BigEndian
	}
	var out []byte
	if f.bom {
		out = order.AppendUint16(out, 0xFEFF)
	}
	for _, c := range utf16.Encode([]rune(string(text))) {
		out = order.AppendUint16(out, c)
	}
	return out
}

// parseValidate reads the validate input: a program and its arguments split on blanks, with %s where the file
// to check goes. nil when the input is empty.
// shortcut: blanks always split, so a program under C:\Program Files needs its short path; add quoting if users ask.
func parseValidate() ([]string, error) {
	v := task.Input("validate")
	if v == "" {
		return nil, nil
	}
	if err := check.Line("validate", v); err != nil {
		return nil, err
	}
	argv := strings.Fields(v)
	switch {
	case !strings.Contains(v, "%s"):
		return nil, fmt.Errorf("the input validate %q needs %%s where the file to check goes", v)
	case strings.HasPrefix(argv[0], "-") || strings.Contains(argv[0], "%s"):
		return nil, fmt.Errorf("the input validate %q must start with a program, not an option or %%s", v)
	}
	return argv, nil
}

// runValidate runs the validate command; tests replace it.
var runValidate = func(argv []string) error {
	out, err := exec.Command(argv[0], argv[1:]...).CombinedOutput()
	if errors.Is(err, exec.ErrNotFound) {
		return fmt.Errorf("the program %s of the input validate is not on this machine", argv[0])
	}
	if err != nil {
		return fmt.Errorf("the input validate %s rejected the new content: %w: %s", argv[0], err, strings.TrimSpace(string(out)))
	}
	return nil
}

// validate writes data to a temporary file with the extension of path, runs argv on it and removes it.
func validate(argv []string, path string, data []byte) error {
	tmp, err := os.CreateTemp("", "mz-validate-*"+filepath.Ext(path))
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	_, err = tmp.Write(data)
	if cerr := tmp.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return err
	}
	args := make([]string, len(argv))
	for i, a := range argv {
		args[i] = strings.ReplaceAll(a, "%s", tmp.Name())
	}
	return runValidate(args)
}
