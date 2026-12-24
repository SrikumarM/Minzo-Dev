// SPDX-License-Identifier: Apache-2.0

package main

import (
	"bytes"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"syscall"

	"minzo.dev/plugins/internal/task"
	"minzo.dev/plugins/internal/textfile"
)

// info is what a path is, with its owner; uid and gid are -1 where the OS has none.
type info struct {
	mode     fs.FileMode
	uid, gid int
}

// osys is every call that reads owners or changes the machine apart from the file write; tests pass a fake.
type osys interface {
	stat(p string) (info, error) // does not follow a last symbolic link
	mkdir(p string) error
	chown(p string, uid, gid int) error
	chmod(p string, mode fs.FileMode) error
	euid() int // -1 where the OS has none
}

type realOS struct{}

func (realOS) stat(p string) (info, error) {
	fi, err := os.Lstat(p)
	if err != nil {
		return info{}, err
	}
	uid, gid, ok := textfile.Owner(fi)
	if !ok {
		uid, gid = -1, -1
	}
	return info{fi.Mode(), uid, gid}, nil
}
func (realOS) mkdir(p string) error                   { return os.Mkdir(p, 0o700) }
func (realOS) chown(p string, uid, gid int) error     { return os.Lchown(p, uid, gid) }
func (realOS) chmod(p string, mode fs.FileMode) error { return os.Chmod(p, mode) }
func (realOS) euid() int                              { return os.Geteuid() }

// validName keeps user names the shadow tools accept and that cannot be read as an option.
var validName = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9_.-]{0,31}$`)

// keyTypes are the public key types sshd takes in authorized_keys.
var keyTypes = []string{"ssh-ed25519", "ssh-rsa", "ssh-dss", "ecdsa-sha2-nistp256", "ecdsa-sha2-nistp384",
	"ecdsa-sha2-nistp521", "sk-ssh-ed25519@openssh.com", "sk-ecdsa-sha2-nistp256@openssh.com"}

// validOptions is a comma list of name or name="value", where a value may hold \" but no line break.
var validOptions = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9-]*(="(?:[^"\\]|\\.)*")?(,[A-Za-z][A-Za-z0-9-]*(="(?:[^"\\]|\\.)*")?)*$`)

// key is one public key; id is what keys are compared by (type and key text, not the comment).
type key struct{ typ, blob, comment string }

func (k key) id() string { return k.typ + " " + k.blob }

func (k key) line(opts string) string {
	s := k.id()
	if k.comment != "" {
		s += " " + k.comment
	}
	if opts != "" {
		s = opts + " " + s
	}
	return s
}

// blobOK is whether blob is base64 of an SSH key that starts with its type name, as every key does.
func blobOK(typ, blob string) bool {
	b, err := base64.StdEncoding.DecodeString(blob)
	return err == nil && len(b) >= 4 && int(binary.BigEndian.Uint32(b)) == len(typ) && string(b[4:min(len(b), 4+len(typ))]) == typ
}

// hasControl is whether s holds a control character other than a tab.
func hasControl(s string) bool {
	return strings.ContainsFunc(s, func(r rune) bool { return r < 0x20 && r != '\t' || r == 0x7f })
}

func parseKeys(raw string) ([]key, error) {
	var keys []key
	seen := map[string]bool{}
	for i, l := range strings.Split(raw, "\n") {
		l = strings.TrimSpace(l)
		if l == "" {
			continue
		}
		bad := func(why string) error {
			return fmt.Errorf("line %d of the input keys is not a public key: %s", i+1, why)
		}
		if hasControl(l) {
			return nil, bad("it holds a control character")
		}
		f := strings.Fields(l)
		if !slices.Contains(keyTypes, f[0]) {
			return nil, bad(fmt.Sprintf("%q is not a known key type (%s); put options in keyOptions", f[0], strings.Join(keyTypes, ", ")))
		}
		if len(f) < 2 || !blobOK(f[0], f[1]) {
			return nil, bad("the key after " + f[0] + " is not valid base64 of a " + f[0] + " key")
		}
		k := key{f[0], f[1], strings.Join(f[2:], " ")}
		if !seen[k.id()] {
			seen[k.id()] = true
			keys = append(keys, k)
		}
	}
	if len(keys) == 0 {
		return nil, errors.New("the input keys is required")
	}
	return keys, nil
}

// parseLine splits a line of authorized_keys into its options and its key; ok is false for a line that holds no key.
func parseLine(l string) (opts string, k key, ok bool) {
	rest := strings.TrimSpace(l)
	if strings.HasPrefix(rest, "#") {
		return "", key{}, false
	}
	// Any type name counts, so certificates and newer types are keys too.
	if f := strings.Fields(rest); len(f) < 2 || !blobOK(f[0], f[1]) {
		opts, rest = splitOptions(rest)
	}
	f := strings.Fields(rest)
	if len(f) < 2 || !blobOK(f[0], f[1]) {
		return "", key{}, false
	}
	return opts, key{f[0], f[1], strings.Join(f[2:], " ")}, true
}

// splitOptions cuts s at the first space or tab outside double quotes.
func splitOptions(s string) (opts, rest string) {
	quoted := false
	for i := 0; i < len(s); i++ {
		switch c := s[i]; {
		case c == '\\' && quoted:
			i++
		case c == '"':
			quoted = !quoted
		case (c == ' ' || c == '\t') && !quoted:
			return s[:i], strings.TrimSpace(s[i:])
		}
	}
	return s, ""
}

// inside is whether p is dir or below it.
func inside(p, dir string) bool {
	rel, err := filepath.Rel(dir, p)
	return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) && !filepath.IsAbs(rel)
}

// resolve follows every symbolic link of p, also when its last parts do not exist yet.
func resolve(p string) (string, error) {
	var rest []string
	for {
		real, err := filepath.EvalSymlinks(p)
		if err == nil {
			return filepath.Join(append([]string{real}, rest...)...), nil
		}
		if !errors.Is(err, fs.ErrNotExist) && !errors.Is(err, syscall.ENOTDIR) { // ENOTDIR: a file where a folder goes, reported later
			return "", err
		}
		parent := filepath.Dir(p)
		if parent == p {
			return "", err
		}
		rest = append([]string{filepath.Base(p)}, rest...)
		p = parent
	}
}

type account struct {
	uid, gid int
	home     string
}

func readAccount(root, name string) (account, error) {
	data, err := os.ReadFile(filepath.Join(root, "etc", "passwd"))
	if err != nil {
		return account{}, fmt.Errorf("read /etc/passwd: %w", err)
	}
	for l := range strings.Lines(string(data)) {
		f := strings.Split(strings.TrimRight(l, "\r\n"), ":")
		if len(f) < 7 || f[0] != name {
			continue
		}
		uid, err1 := strconv.Atoi(f[2])
		gid, err2 := strconv.Atoi(f[3])
		if err1 != nil || err2 != nil || uid < 0 || gid < 0 {
			return account{}, fmt.Errorf("/etc/passwd has a bad uid or gid for %s", name)
		}
		if !path.IsAbs(f[5]) || path.Clean(f[5]) == "/" {
			return account{}, fmt.Errorf("the user %s has no usable home folder in /etc/passwd (%q); set the input path", name, f[5])
		}
		return account{uid, gid, path.Clean(f[5])}, nil
	}
	return account{}, fmt.Errorf("the input user: %s is not a user in /etc/passwd", name)
}

func run(r *task.Run, root string, o osys) error {
	name, err := task.Required("user")
	if err != nil {
		return err
	}
	if !validName.MatchString(name) {
		return fmt.Errorf("the input user %q is not a valid user name: use letters, digits, _, . and -, at most 32, not starting with - or .", name)
	}
	keys, err := parseKeys(task.Input("keys"))
	if err != nil {
		return err
	}
	opts := task.Input("keyOptions")
	if opts != "" && (hasControl(opts) || !validOptions.MatchString(opts)) {
		return fmt.Errorf("the input keyOptions %q is not a valid options list: write name or name=\"value\" separated by commas, without spaces outside the quotes", opts)
	}
	state, err := task.Choice("state", "present", "absent")
	if err != nil {
		return err
	}
	if state == "" {
		state = "present"
	}
	exclusive, _, err := task.Bool("exclusive")
	if err != nil {
		return err
	}
	manage, set, err := task.Bool("manageDir")
	if err != nil {
		return err
	}
	manage = manage || !set
	p := task.Input("path")
	if p != "" && (hasControl(p) || strings.Contains(p, "\t") || !path.IsAbs(p) || slices.Contains(strings.Split(p, "/"), "..") ||
		strings.HasSuffix(p, "/")) {
		return fmt.Errorf("the input path %q must be the absolute path of a file, without .. parts", p)
	}
	if exclusive && state == "absent" {
		return errors.New("the input exclusive works with the state present only")
	}

	acct, err := readAccount(root, name)
	if err != nil {
		return err
	}
	if p == "" {
		p = path.Join(acct.home, ".ssh", "authorized_keys")
	}
	home, err := filepath.EvalSymlinks(filepath.Join(root, acct.home))
	if err != nil {
		return fmt.Errorf("the home folder of %s: %w", name, err)
	}
	given := filepath.Join(root, filepath.FromSlash(path.Clean(p)))
	file, err := resolve(given)
	if err != nil {
		return err
	}
	// A user may own their home: a link there to /root/.ssh or /etc/shadow would hand that file to them.
	if file != given && !inside(file, home) {
		return fmt.Errorf("the input path %s is, or goes through, a symbolic link to %s, outside the home folder %s of %s; refusing to follow it", p, file, acct.home, name)
	}
	if file == home || inside(home, file) {
		return fmt.Errorf("the input path %s is the home folder of %s, or above it, not a file", p, name)
	}
	dir := filepath.Dir(file)
	managed := manage && inside(dir, home) && dir != home

	dirInfo, err := o.stat(dir)
	dirMissing := errors.Is(err, fs.ErrNotExist)
	switch {
	case dirMissing && state == "absent":
		task.Log("The folder %s does not exist: no keys to remove", dir)
		return nil
	case dirMissing && !managed:
		return fmt.Errorf("the folder %s does not exist; create it first, or let manageDir create a folder inside the home folder", dir)
	case dirMissing:
		if _, err := o.stat(filepath.Dir(dir)); err != nil {
			return fmt.Errorf("the folder %s cannot be created: %w", dir, err)
		}
	case err != nil:
		return err
	case !dirInfo.mode.IsDir():
		return fmt.Errorf("%s is not a folder", dir)
	}
	var data []byte
	fileInfo, err := o.stat(file)
	exists := err == nil
	switch {
	case exists && !fileInfo.mode.IsRegular():
		return fmt.Errorf("%s is not a regular file", file)
	case exists:
		if data, err = os.ReadFile(file); err != nil {
			return err
		}
	case !errors.Is(err, fs.ErrNotExist):
		return err
	}
	if !exists && state == "absent" {
		task.Log("%s does not exist: no keys to remove", file)
		return nil
	}

	d := textfile.Parse(data)
	want := map[string]bool{}
	for _, k := range keys {
		want[k.id()] = false // false: not yet found in the file
	}
	var lines []string
	var added, removed, updated int
	for i, l := range d.Lines {
		lo, k, ok := parseLine(l)
		if !ok {
			if strings.TrimSpace(l) != "" && !strings.HasPrefix(strings.TrimSpace(l), "#") {
				return fmt.Errorf("line %d of %s is not a key, a comment or empty; is the input path right?", i+1, file)
			}
			if !exclusive {
				lines = append(lines, l)
			} else {
				removed++
			}
			continue
		}
		found, wanted := want[k.id()]
		switch {
		case state == "absent" && wanted, exclusive && (!wanted || found):
			task.Log("Key %s %s on line %d goes", k.typ, k.comment, i+1)
			removed++
			continue
		case state == "present" && wanted:
			want[k.id()] = true
			if opts != "" && lo != opts {
				task.Log("Key %s %s on line %d gets the options %s", k.typ, k.comment, i+1, opts)
				l = opts + " " + strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(l), lo))
				updated++
			}
		}
		lines = append(lines, l)
	}
	if state == "present" {
		for _, k := range keys {
			if !want[k.id()] {
				task.Log("Key %s %s is added", k.typ, k.comment)
				lines = append(lines, k.line(opts))
				added++
			}
		}
	}
	d.Lines = lines

	// The agent may run as the user itself; another user's file needs root.
	needsRoot := o.euid() > 0 && o.euid() != acct.uid
	change := func(what string, apply func() error) error {
		if needsRoot && !r.CheckOnly {
			return fmt.Errorf("%s needs root: the agent runs as uid %d, not as root or as %s", what, o.euid(), name)
		}
		return r.Change(what, apply)
	}
	// own gives p the user as owner and mode; a path a checkOnly run would create is skipped.
	own := func(p string, mode fs.FileMode) error {
		in, err := o.stat(p)
		if errors.Is(err, fs.ErrNotExist) && r.CheckOnly {
			return nil
		} else if err != nil {
			return err
		}
		if in.uid >= 0 && (in.uid != acct.uid || in.gid != acct.gid) {
			what := fmt.Sprintf("set the owner of %s to %s (%d:%d, was %d:%d)", p, name, acct.uid, acct.gid, in.uid, in.gid)
			if err := change(what, func() error { return o.chown(p, acct.uid, acct.gid) }); err != nil {
				return err
			}
		}
		if cur := in.mode.Perm(); cur != mode {
			return change(fmt.Sprintf("set the mode of %s to %04o (was %04o)", p, mode, cur), func() error { return o.chmod(p, mode) })
		}
		return nil
	}

	if dirMissing {
		if err := change("create the folder "+dir, func() error { return o.mkdir(dir) }); err != nil {
			return err
		}
	}
	if managed {
		if err := own(dir, 0o700); err != nil {
			return err
		}
	}
	if out := d.Bytes(); !exists || !bytes.Equal(out, data) {
		verb := "update "
		if !exists {
			verb = "create "
		}
		what := fmt.Sprintf("%s%s: add %d key(s), remove %d line(s), set the options of %d key(s)", verb, file, added, removed, updated)
		if err := change(what, func() error { return textfile.Write(file, out) }); err != nil {
			return err
		}
	}
	if state == "present" {
		return own(file, 0o600)
	}
	return nil
}
