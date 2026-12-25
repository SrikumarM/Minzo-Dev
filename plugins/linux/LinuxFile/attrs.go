// SPDX-License-Identifier: Apache-2.0

package main

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"slices"
	"strings"
	"time"
	"unicode"

	"minzo.dev/plugins/internal/task"
)

// readLabel reads and checks the inputs seuser, serole, setype and selevel.
func readLabel() ([4]string, error) {
	var se [4]string
	for i, name := range []string{"seuser", "serole", "setype", "selevel"} {
		v := task.Input(name)
		switch {
		case v == "_default":
			return se, fmt.Errorf("the input %s is _default, which needs the SELinux policy tools; give the value itself", name)
		case strings.ContainsFunc(v, func(r rune) bool { return unicode.IsSpace(r) || unicode.IsControl(r) }):
			return se, fmt.Errorf("the input %s %q has a space or control character", name, v)
		case i < 3 && strings.Contains(v, ":"):
			return se, fmt.Errorf("the input %s %q must not hold a colon", name, v)
		case len(v) > 255:
			return se, fmt.Errorf("the input %s is longer than 255 characters", name)
		}
		se[i] = v
	}
	return se, nil
}

// flagSpec is the attributes input: chattr letters after +, - or = (none means =).
type flagSpec struct {
	op    byte
	flags uint32
}

// flagBits are the chattr letters and their kernel flag values (linux/fs.h).
var flagBits = map[rune]uint32{
	's': 0x1, 'u': 0x2, 'c': 0x4, 'S': 0x8, 'i': 0x10, 'a': 0x20, 'd': 0x40, 'A': 0x80, 'm': 0x400,
	'j': 0x4000, 't': 0x8000, 'D': 0x10000, 'T': 0x20000, 'e': 0x80000, 'C': 0x800000, 'x': 0x2000000,
	'P': 0x20000000, 'F': 0x40000000,
}

func parseFlags(s string) (*flagSpec, error) {
	if s == "" {
		return nil, nil
	}
	f := &flagSpec{op: '='}
	letters := s
	if strings.IndexByte("+-=", s[0]) >= 0 {
		f.op, letters = s[0], s[1:]
	}
	if letters == "" && f.op != '=' {
		return nil, fmt.Errorf("the input attributes %q names no attribute", s)
	}
	for _, r := range letters {
		b, ok := flagBits[r]
		if !ok {
			return nil, fmt.Errorf("the input attributes %q has %q, which is not a chattr letter", s, r)
		}
		f.flags |= b
	}
	return f, nil
}

// apply gives the flags f makes of cur. = sets every known letter but e, which only the file system sets.
func (f *flagSpec) apply(cur uint32) uint32 {
	switch f.op {
	case '+':
		return cur | f.flags
	case '-':
		return cur &^ f.flags
	}
	var known uint32
	for _, b := range flagBits {
		known |= b
	}
	known &^= flagBits['e']
	return cur&^known | f.flags&^flagBits['e']
}

// letters writes flags as chattr letters, for the log.
func letters(flags uint32) string {
	var out []string
	for r, b := range flagBits {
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

// errUnsupported is what getFlags and getLabel return where the file system or kernel lacks the feature.
var errUnsupported = errors.New("not supported")

// rootErr adds the hint that a refused change needs root.
func rootErr(err error) error {
	if err != nil && errors.Is(err, fs.ErrPermission) && os.Geteuid() != 0 {
		return fmt.Errorf("%w: needs root: run the agent as root", err)
	}
	return err
}

// stamp is a wanted access or modification time: now, a fixed time, or neither to leave it.
type stamp struct {
	now bool
	at  time.Time
}

func (s stamp) set() bool { return s.now || !s.at.IsZero() }

func (s stamp) String() string {
	if s.now {
		return "now"
	}
	return s.at.Format(showTime)
}

const showTime = "2006-01-02 15:04:05.999999999 -0700"

// readStamp reads the time input name and its Format input. Empty is now for touch, and leave it otherwise.
func readStamp(name string, touch bool) (stamp, error) {
	layout, err := strftime(name+"Format", task.Input(name+"Format"))
	if err != nil {
		return stamp{}, err
	}
	switch v := task.Input(name); v {
	case "":
		return stamp{now: touch}, nil
	case "preserve":
		return stamp{}, nil
	case "now":
		return stamp{now: true}, nil
	default:
		t, err := time.ParseInLocation(layout, v, time.Local)
		if err != nil {
			return stamp{}, fmt.Errorf("the input %s %q is not now, preserve or a time in the format of %sFormat", name, v, name)
		}
		return stamp{at: t}, nil
	}
}

// strftimeLayout maps the strftime letters the format inputs take to Go's layout.
var strftimeLayout = map[byte]string{
	'Y': "2006", 'y': "06", 'm': "01", 'd': "02", 'j': "002", 'H': "15", 'I': "03", 'M': "04", 'S': "05",
	'p': "PM", 'b': "Jan", 'B': "January", 'a': "Mon", 'A': "Monday", 'z': "-0700", 'Z': "MST", '%': "%",
}

// strftime turns a strftime format such as %Y%m%d%H%M.%S (the default when empty) into a Go layout.
// Only the separators " -_:./,T" may stand between the % letters, so no other text reads as a layout token.
func strftime(name, f string) (string, error) {
	if f == "" {
		f = "%Y%m%d%H%M.%S"
	}
	var b strings.Builder
	for i := 0; i < len(f); i++ {
		switch c := f[i]; {
		case c == '%' && i+1 < len(f) && strftimeLayout[f[i+1]] != "":
			b.WriteString(strftimeLayout[f[i+1]])
			i++
		case strings.IndexByte(" -_:./,T", c) >= 0:
			b.WriteByte(c)
		default:
			return "", fmt.Errorf("the input %s %q may hold only %%Y %%y %%m %%d %%j %%H %%I %%M %%S %%p %%b %%B %%a %%A %%z %%Z %%%% and the separators space - _ : . / , T", name, f)
		}
	}
	return b.String(), nil
}

// setStamps sets the access and modification times of p (a link itself) where they differ from fi.
// shortcut: times go before the attributes, so a file that is immutable (+i) now cannot get new times in the same run.
func setStamps(r *task.Run, p string, fi fs.FileInfo, atime, mtime stamp) error {
	curA, curM := fileTimes(fi)
	var what []string
	var a, m time.Time
	now := time.Now()
	for _, x := range []struct {
		s    stamp
		cur  time.Time
		name string
		to   *time.Time
	}{{atime, curA, "access", &a}, {mtime, curM, "modification", &m}} {
		if x.s.now || !x.s.at.IsZero() && !x.s.at.Equal(x.cur) {
			what = append(what, fmt.Sprintf("the %s time to %s (was %s)", x.name, x.s, x.cur.Format(showTime)))
			*x.to = x.s.at
			if x.s.now {
				*x.to = now
			}
		}
	}
	if len(what) == 0 {
		return nil
	}
	return r.Change("set "+strings.Join(what, " and ")+" of "+p, func() error { return rootErr(setTimes(p, a, m)) })
}
