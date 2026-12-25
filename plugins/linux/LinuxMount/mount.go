// SPDX-License-Identifier: Apache-2.0

package main

import (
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

	"minzo.dev/plugins/internal/task"
	"minzo.dev/plugins/internal/textfile"
)

// sys is the machine the task works on; tests pass fakes, so nothing is mounted or made outside a temp folder.
type sys struct {
	mountinfo string                                  // /proc/self/mountinfo
	run       func(name string, args ...string) error // runs mount or umount
	euid      func() int
	has       func(name string) bool // tells whether a tool is on PATH
	mkdir     func(path string) error
	exists    func(path string) bool
}

var (
	// validPath and validSrc leave out shell characters, quotes, backslashes and control characters.
	validPath   = regexp.MustCompile(`^/[A-Za-z0-9/_.@+,:~ -]*$`)
	validSrc    = regexp.MustCompile(`^[A-Za-z0-9/_.:=@+,~\[\] -]+$`)
	validFstype = regexp.MustCompile(`^[a-z0-9][a-z0-9._+-]{0,31}$`)
	validOpts   = regexp.MustCompile(`^[A-Za-z0-9_.,=:/@+%~-]+$`)
	unescaper   = regexp.MustCompile(`\\[0-7]{3}`)
)

// entry is one fstab line's six fields, unescaped.
type entry [6]string

func run(r *task.Run, s sys) error {
	p, err := task.Required("path")
	if err != nil {
		return err
	}
	// The mount point is a Linux path whatever OS runs the tests, so the slash-only path package checks it.
	if !validPath.MatchString(p) || slices.Contains(strings.Split(p, "/"), "..") {
		return fmt.Errorf("the input path %q must be an absolute path of letters, digits, spaces and / _ . @ + , : ~ -, without .. parts", p)
	}
	if p = path.Clean(p); p == "/" {
		return errors.New("the input path must not be the root folder /")
	}
	src := task.Input("src")
	if src != "" && (!validSrc.MatchString(src) || src[0] == '-') {
		return fmt.Errorf("the input src %q is not valid: use a device, UUID=..., LABEL=... or server:/export, of letters, digits, spaces and / _ . : = @ + , ~ [ ] -, not starting with -", src)
	}
	fstype := task.Input("fstype")
	if fstype != "" && !validFstype.MatchString(fstype) {
		return fmt.Errorf("the input fstype %q is not valid: use lower-case letters, digits and . _ + -, such as ext4", fstype)
	}
	opts := task.Input("opts")
	if opts == "" {
		opts = "defaults"
	}
	if !validOpts.MatchString(opts) || opts[0] == '-' || opts[0] == ',' {
		return fmt.Errorf("the input opts %q is not valid: use comma-separated options of letters, digits and _ . = : / @ + %% ~ -, without spaces or quotes", opts)
	}
	dump, err := task.Int("dump", 0)
	if err != nil {
		return err
	}
	if dump < 0 || dump > 1 {
		return fmt.Errorf("the input dump is %d, not 0 or 1", dump)
	}
	passno, err := task.Int("passno", 0)
	if err != nil {
		return err
	}
	if passno < 0 || passno > 2 {
		return fmt.Errorf("the input passno is %d, not 0, 1 or 2", passno)
	}
	state, err := task.Choice("state", "mounted", "present", "unmounted", "absent", "remounted")
	if err != nil {
		return err
	}
	if state == "" {
		state = "mounted"
	}
	fstab := task.Input("fstab")
	if fstab == "" {
		fstab = "/etc/fstab"
	}
	if !filepath.IsAbs(fstab) || slices.Contains(strings.Split(filepath.ToSlash(fstab), "/"), "..") ||
		strings.ContainsFunc(fstab, func(c rune) bool { return c < ' ' || c == 0x7f }) {
		return fmt.Errorf("the input fstab %q must be an absolute file path without .. parts", fstab)
	}
	if state == "mounted" || state == "present" {
		if src == "" {
			return fmt.Errorf("the input src is required when the state is %s", state)
		}
		if fstype == "" {
			return fmt.Errorf("the input fstype is required when the state is %s", state)
		}
	}

	d, err := textfile.Read(fstab)
	if err != nil {
		return fmt.Errorf("read the input fstab %s: %w", fstab, err)
	}
	mounted, err := isMounted(s.mountinfo, p)
	if err != nil {
		return err
	}
	task.Log("%s is %s", p, map[bool]string{true: "mounted", false: "not mounted"}[mounted])

	switch state {
	case "remounted":
		if !mounted {
			return fmt.Errorf("%s is not mounted, so it cannot be remounted; use the state mounted", p)
		}
		remount := "remount"
		if task.Input("opts") != "" {
			remount += "," + opts
		}
		return s.change(r, "remount "+p, "mount", func() error { return s.run("mount", "-o", remount, "--", p) })
	case "unmounted", "absent":
		if mounted {
			if err := s.change(r, "unmount "+p, "umount", func() error { return s.run("umount", "--", p) }); err != nil {
				return err
			}
		}
		if state == "absent" {
			return save(r, fstab, d, setLine(d, p, nil), "remove the line for "+p)
		}
		return nil
	}

	want := entry{src, p, fstype, opts, strconv.Itoa(dump), strconv.Itoa(passno)}
	edited := setLine(d, p, &want)
	if err := save(r, fstab, d, edited, "set the line for "+p); err != nil || state == "present" {
		return err
	}
	if !s.exists(p) {
		if err := s.change(r, "create the mount point folder "+p, "mount", func() error { return s.mkdir(p) }); err != nil {
			return err
		}
	}
	if !mounted {
		return s.change(r, "mount "+src+" on "+p, "mount", func() error {
			return s.run("mount", "-t", fstype, "-o", opts, "--", src, p)
		})
	}
	// shortcut: a changed src or fstype on a mounted path is remounted, not moved; unmount first to switch devices.
	if edited {
		return s.change(r, "remount "+p+" with the new fstab line", "mount", func() error {
			return s.run("mount", "-o", "remount,"+opts, "--", p)
		})
	}
	return nil
}

// change records and makes a change that needs root and the tool (mount or umount; a mount point is made
// only to mount there). Both are checked before r.Change, so a run that cannot do it reports no change.
func (s sys) change(r *task.Run, what, tool string, apply func() error) error {
	if !r.CheckOnly {
		if s.euid() != 0 {
			return errors.New("needs root: run the agent as root to mount, unmount or make the mount point")
		}
		if !s.has(tool) {
			return notOnPath(tool)
		}
	}
	return r.Change(what, apply)
}

// notOnPath is the error for a missing mount or umount.
func notOnPath(name string) error {
	return fmt.Errorf("%s is not on PATH: LinuxMount needs util-linux or busybox mount and umount", name)
}

// save writes the fstab when setLine edited it; a write without rights fails as "needs root".
func save(r *task.Run, fstab string, d *textfile.Doc, edited bool, what string) error {
	if !edited {
		return nil
	}
	err := textfile.Save(r, fstab, d, false, what)
	if errors.Is(err, fs.ErrPermission) {
		return fmt.Errorf("writing %s needs root: %w", fstab, err)
	}
	return err
}

// setLine makes the first fstab line for mountPoint hold want, or drops every such line when want is nil.
// Later lines for the same mount point are dropped; other lines and comments are kept as they are.
// It reports whether anything changed. A line that already holds want keeps its own spacing.
func setLine(d *textfile.Doc, mountPoint string, want *entry) bool {
	edited, done := false, false
	var out []string
	for _, l := range d.Lines {
		e, ok := parseLine(l)
		if !ok || e[1] != mountPoint {
			out = append(out, l)
			continue
		}
		switch {
		case want == nil || done:
			edited = true
		case e == *want:
			out, done = append(out, l), true
		default:
			out, done, edited = append(out, format(*want)), true, true
		}
	}
	if want != nil && !done {
		out, edited = append(out, format(*want)), true
	}
	if edited {
		d.Lines = out
	}
	return edited
}

// parseLine reads an fstab line's fields; ok is false for a comment, a blank line or a line of fewer than two fields.
func parseLine(l string) (e entry, ok bool) {
	f := strings.Fields(l)
	if len(f) < 2 || strings.HasPrefix(f[0], "#") {
		return e, false
	}
	e = entry{"", "", "", "defaults", "0", "0"} // fstab(5) defaults for the fields a line leaves out
	for i := 0; i < len(f) && i < len(e); i++ {
		e[i] = unescape(f[i])
	}
	e[1] = path.Clean(e[1])
	return e, true
}

// format writes the fields with spaces escaped as \040, as fstab and mountinfo spell them.
func format(e entry) string {
	for i := range e {
		e[i] = strings.ReplaceAll(e[i], " ", `\040`)
	}
	return strings.Join(e[:], " ")
}

// unescape turns the octal escapes of fstab and mountinfo, such as \040 for a space, back into bytes.
func unescape(s string) string {
	return unescaper.ReplaceAllStringFunc(s, func(m string) string {
		n, err := strconv.ParseUint(m[1:], 8, 8)
		if err != nil {
			return m // above \377: not an escape
		}
		return string([]byte{byte(n)})
	})
}

// isMounted reports whether mountPoint is a mount point in a /proc/self/mountinfo file.
func isMounted(mountinfo, mountPoint string) (bool, error) {
	data, err := os.ReadFile(mountinfo)
	if err != nil {
		return false, fmt.Errorf("read the current mounts: %w", err)
	}
	for l := range strings.Lines(string(data)) {
		// Fields: id, parent id, major:minor, root, mount point, ...
		if f := strings.Fields(l); len(f) >= 5 && path.Clean(unescape(f[4])) == mountPoint {
			return true, nil
		}
	}
	return false, nil
}
