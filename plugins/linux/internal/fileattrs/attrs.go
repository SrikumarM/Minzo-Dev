// SPDX-License-Identifier: Apache-2.0

// Package fileattrs is what the Linux tasks that write files share: the owner, group, mode, chattr flags
// and SELinux context of a written file, the validate command, and the writes.
package fileattrs

import (
	"bytes"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode"

	"minzo.dev/plugins/internal/task"
	"minzo.dev/plugins/internal/textfile"
)

// ModeBits are the parts of a mode the mode inputs set.
const ModeBits = fs.ModePerm | fs.ModeSetuid | fs.ModeSetgid | fs.ModeSticky

// Attrs is the wanted owner, group, mode, chattr flags and SELinux context; -1, nil and "" mean "leave it".
type Attrs struct {
	UID, GID int
	Mode     *ModeSpec
	Flags    *FlagSpec
	SE       [4]string // SELinux user, role, type and level
}

// sePart is what an SELinux user, role or type may be, and what a level (s0-s0:c0.c1023) may be.
var sePart = [2]*regexp.Regexp{regexp.MustCompile(`^[A-Za-z][A-Za-z0-9_.]*$`), regexp.MustCompile(`^[A-Za-z][A-Za-z0-9_.:,-]*$`)}

// Read reads and checks the inputs owner, group, mode, attributes, seuser, serole, setype and selevel.
func Read(preserve bool) (Attrs, error) {
	a := Attrs{UID: -1, GID: -1}
	var err error
	if a.UID, err = lookupID("owner", func(n string) (string, error) {
		u, err := user.Lookup(n)
		if err != nil {
			return "", err
		}
		return u.Uid, nil
	}); err != nil {
		return a, err
	}
	if a.GID, err = lookupID("group", func(n string) (string, error) {
		g, err := user.LookupGroup(n)
		if err != nil {
			return "", err
		}
		return g.Gid, nil
	}); err != nil {
		return a, err
	}
	if a.Mode, err = ParseMode("mode", task.Input("mode"), preserve); err != nil {
		return a, err
	}
	if a.Flags, err = parseFlags(task.Input("attributes")); err != nil {
		return a, err
	}
	for i, name := range []string{"seuser", "serole", "setype", "selevel"} {
		v := task.Input(name)
		switch {
		case v == "_default":
			return a, fmt.Errorf("the input %s is _default, which needs the SELinux policy tools; give the value itself", name)
		case v != "" && !sePart[i/3].MatchString(v):
			return a, fmt.Errorf("the input %s %q is not an SELinux name such as system_u or s0", name, v)
		}
		a.SE[i] = v
	}
	return a, nil
}

// lookupID reads the input name as a number or a name looked up by lookup; -1 when it is empty.
// shortcut: os/user without cgo reads /etc/passwd and /etc/group only, so LDAP or SSSD names need their ids.
func lookupID(name string, lookup func(string) (string, error)) (int, error) {
	v := task.Input(name)
	if v == "" {
		return -1, nil
	}
	if n, err := strconv.Atoi(v); err == nil && n >= 0 {
		return n, nil
	}
	s, err := lookup(v)
	if err != nil {
		return 0, fmt.Errorf("the %s %q does not exist on this machine", name, v)
	}
	return strconv.Atoi(s)
}

// ModeSpec is a mode input: octal, symbolic (u+rwx,g-w) or preserve.
type ModeSpec struct {
	octal    uint32
	isOctal  bool
	Preserve bool
	clauses  []clause
}

type clause struct {
	who uint32 // the bits the clause may touch: 04700 for u, 02070 for g, 01007 for o
	ops []modeOp
}

type modeOp struct {
	op    byte   // + - =
	perms string // of rwxXst, or a single u, g or o to copy
}

// ParseMode reads a mode input; empty gives nil. preserve allows the word preserve.
func ParseMode(name, s string, preserve bool) (*ModeSpec, error) {
	bad := func() (*ModeSpec, error) {
		return nil, fmt.Errorf("the input %s %q is not a mode such as 0644 or u+rwx,g-w", name, s)
	}
	switch {
	case s == "":
		return nil, nil
	case s == "preserve" && preserve:
		return &ModeSpec{Preserve: true}, nil
	case s == "preserve":
		return nil, fmt.Errorf("the input %s cannot be preserve here", name)
	case s[0] >= '0' && s[0] <= '9':
		n, err := strconv.ParseUint(s, 8, 32)
		if err != nil || n > 0o7777 {
			return bad()
		}
		return &ModeSpec{octal: uint32(n), isOctal: true}, nil
	}
	m := &ModeSpec{}
	for _, c := range strings.Split(s, ",") {
		var cl clause
		i := 0
		for ; i < len(c) && strings.IndexByte("ugoa", c[i]) >= 0; i++ {
			cl.who |= map[byte]uint32{'u': 0o4700, 'g': 0o2070, 'o': 0o1007, 'a': 0o7777}[c[i]]
		}
		if cl.who == 0 {
			cl.who = 0o7777 // no who: everyone, without the umask chmod would apply
		}
		if i == len(c) {
			return bad()
		}
		for i < len(c) {
			if strings.IndexByte("+-=", c[i]) < 0 {
				return bad()
			}
			op := modeOp{op: c[i]}
			for i++; i < len(c) && strings.IndexByte("+-=", c[i]) < 0; i++ {
				op.perms += c[i : i+1]
			}
			switch p := op.perms; {
			case p == "u" || p == "g" || p == "o":
			case strings.Trim(p, "rwxXst") != "":
				return bad()
			}
			cl.ops = append(cl.ops, op)
		}
		m.clauses = append(m.clauses, cl)
	}
	return m, nil
}

// Apply gives the mode m makes of cur; src is the source's mode, for preserve.
func (m *ModeSpec) Apply(cur fs.FileMode, dir bool, src fs.FileMode) fs.FileMode {
	switch {
	case m.Preserve:
		return src & ModeBits
	case m.isOctal:
		return ToMode(m.octal)
	}
	n := Octal(cur)
	for _, cl := range m.clauses {
		for _, op := range cl.ops {
			var bits uint32
			switch op.perms {
			case "u":
				bits = (n >> 6 & 7) * 0o111
			case "g":
				bits = (n >> 3 & 7) * 0o111
			case "o":
				bits = (n & 7) * 0o111
			default:
				for _, p := range op.perms {
					bits |= map[rune]uint32{'r': 0o444, 'w': 0o222, 'x': 0o111, 's': 0o6000, 't': 0o1000}[p]
					if p == 'X' && (dir || n&0o111 != 0) {
						bits |= 0o111
					}
				}
			}
			bits &= cl.who
			switch op.op {
			case '+':
				n |= bits
			case '-':
				n &^= bits
			case '=':
				n = n&^cl.who | bits
			}
		}
	}
	return ToMode(n)
}

// ToMode turns an octal chmod number into Go's mode bits.
func ToMode(n uint32) fs.FileMode {
	m := fs.FileMode(n & 0o777)
	for bit, flag := range map[uint32]fs.FileMode{0o4000: fs.ModeSetuid, 0o2000: fs.ModeSetgid, 0o1000: fs.ModeSticky} {
		if n&bit != 0 {
			m |= flag
		}
	}
	return m
}

// octal writes Go's mode bits as the octal number chmod takes.
func Octal(m fs.FileMode) uint32 {
	n := uint32(m.Perm())
	for bit, flag := range map[uint32]fs.FileMode{0o4000: fs.ModeSetuid, 0o2000: fs.ModeSetgid, 0o1000: fs.ModeSticky} {
		if m&flag != 0 {
			n |= bit
		}
	}
	return n
}

// FlagSpec is the attributes input: chattr letters after +, - or = (none means =).
type FlagSpec struct {
	op    byte
	flags uint32
}

// FlagBits are the chattr letters and their kernel flag values (linux/fs.h).
var FlagBits = map[rune]uint32{
	's': 0x1, 'u': 0x2, 'c': 0x4, 'S': 0x8, 'i': 0x10, 'a': 0x20, 'd': 0x40, 'A': 0x80, 'm': 0x400,
	'j': 0x4000, 't': 0x8000, 'D': 0x10000, 'T': 0x20000, 'e': 0x80000, 'C': 0x800000, 'x': 0x2000000,
	'P': 0x20000000, 'F': 0x40000000,
}

func parseFlags(s string) (*FlagSpec, error) {
	if s == "" {
		return nil, nil
	}
	f := &FlagSpec{op: '='}
	letters := s
	if strings.IndexByte("+-=", s[0]) >= 0 {
		f.op, letters = s[0], s[1:]
	}
	if letters == "" && f.op != '=' {
		return nil, fmt.Errorf("the input attributes %q names no attribute", s)
	}
	for _, r := range letters {
		b, ok := FlagBits[r]
		if !ok {
			return nil, fmt.Errorf("the input attributes %q has %q, which is not a chattr letter", s, r)
		}
		f.flags |= b
	}
	return f, nil
}

// apply gives the flags f makes of cur. = sets every known letter but e, which only the file system sets.
func (f *FlagSpec) apply(cur uint32) uint32 {
	switch f.op {
	case '+':
		return cur | f.flags
	case '-':
		return cur &^ f.flags
	}
	var known uint32
	for _, b := range FlagBits {
		known |= b
	}
	known &^= FlagBits['e']
	return cur&^known | f.flags&^FlagBits['e']
}

// letters writes flags as chattr letters, for the log.
func letters(flags uint32) string {
	var out []string
	for r, b := range FlagBits {
		if flags&b != 0 {
			out = append(out, string(r))
		}
	}
	slices.Sort(out)
	if len(out) == 0 {
		return "none"
	}
	return strings.Join(out, "")
}

// warned keeps a warning about an unsupported feature to one per run.
var warned = map[string]bool{}

func warnOnce(msg string) {
	if !warned[msg] {
		warned[msg] = true
		task.Warning(msg)
	}
}

// ForgetWarnings lets the next warning of each kind show again; for tests that look for one.
func ForgetWarnings() { clear(warned) }

// SetOwnerMode sets the owner, group and mode of path (not a link) where they differ from fi.
func (a Attrs) SetOwnerMode(r *task.Run, path string, fi fs.FileInfo, want fs.FileMode) error {
	if uid, gid, ok := textfile.Owner(fi); ok && (a.UID >= 0 && uid != a.UID || a.GID >= 0 && gid != a.GID) {
		if err := r.Change(fmt.Sprintf("set the owner of %s to %s:%s (was %d:%d)", path, id(a.UID), id(a.GID), uid, gid), func() error {
			return RootErr(os.Chown(path, a.UID, a.GID))
		}); err != nil {
			return err
		}
		// chown clears setuid and setgid on a file, so the mode is compared with the new state.
		if !r.CheckOnly {
			var err error
			if fi, err = os.Stat(path); err != nil {
				return err
			}
		}
	}
	if cur := fi.Mode() & ModeBits; cur != want {
		return r.Change(fmt.Sprintf("set the mode of %s to %04o (was %04o)", path, Octal(want), Octal(cur)), func() error {
			return RootErr(os.Chmod(path, want))
		})
	}
	return nil
}

func id(n int) string {
	if n < 0 {
		return "-"
	}
	return strconv.Itoa(n)
}

// SetFlagsLabel sets the chattr flags and the SELinux context of path where the inputs ask and they differ.
// Where the file system or the kernel has neither, a warning says so and nothing counts as changed.
func (a Attrs) SetFlagsLabel(r *task.Run, path string) error {
	if a.Flags != nil {
		cur, err := GetFlags(path)
		switch {
		case errors.Is(err, errUnsupported):
			warnOnce("The file system has no chattr attributes; the input attributes is left out")
		case err != nil:
			return fmt.Errorf("read the attributes of %s: %w", path, err)
		default:
			if want := a.Flags.apply(cur); want != cur {
				if err := r.Change(fmt.Sprintf("set the attributes of %s to %s (was %s)", path, letters(want), letters(cur)), func() error {
					return RootErr(SetFlags(path, want))
				}); err != nil {
					return err
				}
			}
		}
	}
	if a.SE == [4]string{} {
		return nil
	}
	cur, err := getLabel(path)
	if errors.Is(err, errUnsupported) {
		warnOnce("SELinux is not enabled on this machine; seuser, serole, setype and selevel are left out")
		return nil
	}
	if err != nil {
		return fmt.Errorf("read the SELinux context of %s: %w", path, err)
	}
	parts := strings.SplitN(cur, ":", 4)
	for len(parts) < 4 {
		parts = append(parts, "")
	}
	for i, v := range a.SE {
		if v != "" {
			parts[i] = v
		}
	}
	want := strings.TrimSuffix(strings.Join(parts, ":"), ":")
	if want == cur {
		return nil
	}
	return r.Change(fmt.Sprintf("set the SELinux context of %s to %s (was %s)", path, want, cur), func() error {
		return RootErr(setLabel(path, want))
	})
}

// errUnsupported is what GetFlags and getLabel return where the file system or kernel lacks the feature.
var errUnsupported = errors.New("not supported")

// RootErr adds the hint that a refused change needs root.
func RootErr(err error) error {
	if err != nil && errors.Is(err, fs.ErrPermission) && os.Geteuid() != 0 {
		return fmt.Errorf("%w: needs root: run the agent as root", err)
	}
	return err
}

// ParseValidate reads the validate input: a command whose words are split on blanks, with %s for the file.
// shortcut: no quotes in the command, as it runs without a shell; use cmdrun's splitter if one is needed.
func ParseValidate() ([]string, error) {
	v := task.Input("validate")
	if v == "" {
		return nil, nil
	}
	argv := strings.Fields(v)
	switch {
	case !strings.Contains(v, "%s"):
		return nil, fmt.Errorf("the input validate %q needs %%s where the file to check goes", v)
	case strings.HasPrefix(argv[0], "-"):
		return nil, fmt.Errorf("the input validate %q must start with a program, not an option", v)
	case strings.ContainsFunc(v, unicode.IsControl):
		return nil, errors.New("the input validate has a control character")
	}
	if _, err := exec.LookPath(argv[0]); err != nil {
		return nil, fmt.Errorf("the program %s of the input validate is not on this machine", argv[0])
	}
	return argv, nil
}

// validate writes data to a private temporary file and runs argv with %s as its path; nonzero exit fails.
func Validate(argv []string, data []byte) error {
	f, err := os.CreateTemp("", "mz-validate-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	if _, err = f.Write(data); err == nil {
		err = f.Close()
	} else {
		f.Close()
	}
	if err != nil {
		return err
	}
	args := make([]string, len(argv))
	for i, w := range argv {
		args[i] = strings.ReplaceAll(w, "%s", f.Name())
	}
	var l task.LineLog
	cmd := exec.Command(args[0], args[1:]...)
	cmd.Stdout, cmd.Stderr = &l, &l
	err = cmd.Run()
	l.Flush()
	if err != nil {
		return fmt.Errorf("the validate command %s rejected the new content: %w", argv[0], err)
	}
	return nil
}

// sameContent reports whether the file at path holds data, by size and then SHA-256.
func sameContent(path string, data []byte) (bool, error) {
	f, err := os.Open(path)
	if err != nil {
		return false, err
	}
	defer f.Close()
	if fi, err := f.Stat(); err != nil || fi.Size() != int64(len(data)) {
		return false, err
	}
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return false, err
	}
	want := sha256.Sum256(data)
	return bytes.Equal(h.Sum(nil), want[:]), nil
}

// isText reports whether data looks like text worth a diff.
func isText(data []byte) bool { return !bytes.ContainsRune(data, 0) && len(data) < 1<<20 }

// create puts a new file at path holding data, with the owner and mode: a private temporary file in the same
// folder is filled and renamed into place, so the content never shows with looser rights. A link at path
// is replaced, not followed.
func Create(path string, data []byte, uid, gid int, mode fs.FileMode) (err error) {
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
	if uid >= 0 || gid >= 0 {
		if err = f.Chown(uid, gid); err != nil {
			return err
		}
	}
	if _, err = f.Write(data); err != nil {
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
	return os.Rename(f.Name(), path)
}

// replace writes data over the existing file at path atomically, keeping its mode, owner and permissions.
// With unsafe, a failed atomic write (a bind-mounted file cannot be renamed over) writes the file in place.
func Replace(path string, data []byte, unsafe bool) error {
	err := textfile.Write(path, data)
	if err == nil || !unsafe {
		return err
	}
	task.Log("The atomic write of %s failed (%v); writing it in place, as unsafeWrites allows", path, err)
	return os.WriteFile(path, data, 0)
}

// ControlChar reports whether s holds a line break, tab or other control character.
func ControlChar(s string) bool { return strings.ContainsFunc(s, unicode.IsControl) }

// CheckPath checks a path input: no control characters and no .. parts.
func CheckPath(name, p string) error {
	switch {
	case ControlChar(p):
		return fmt.Errorf("the input %s %q has a control character", name, p)
	case strings.HasPrefix(p, "-"):
		return fmt.Errorf("the input %s %q must not start with -", name, p)
	case slices.Contains(strings.Split(filepath.ToSlash(p), "/"), ".."):
		return fmt.Errorf("the input %s %q must be a path without .. parts", name, p)
	}
	return nil
}
