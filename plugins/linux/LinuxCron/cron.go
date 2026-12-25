// SPDX-License-Identifier: Apache-2.0

package main

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"minzo.dev/plugins/internal/task"
	"minzo.dev/plugins/internal/textfile"
)

// system is the machine the task works on; tests pass fakes and a temporary root.
type system struct {
	crontab func(stdin string, args ...string) (string, error) // runs crontab, returns its stdout
	root    string                                             // prefix of /etc/cron.d
	euid    int
	self    string // the agent's own user name
}

const markerPrefix = "# minzo: "

var (
	validName = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9 _.@:+-]{0,99}$`)
	validVar  = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]{0,99}$`)
	validUser = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9_.-]{0,31}$`)
	validFile = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9_-]{0,63}$`) // what run-parts and cron read in /etc/cron.d
)

// timeField is one of the five cron time fields with its range and the names it takes.
type timeField struct {
	input    string
	min, max int
	names    []string // names[i] is the value min+i
}

var timeFields = []timeField{
	{"minute", 0, 59, nil},
	{"hour", 0, 23, nil},
	{"day", 1, 31, nil},
	{"month", 1, 12, []string{"jan", "feb", "mar", "apr", "may", "jun", "jul", "aug", "sep", "oct", "nov", "dec"}},
	{"weekday", 0, 7, []string{"sun", "mon", "tue", "wed", "thu", "fri", "sat", "sun"}},
}

func run(r *task.Run, s system) error {
	name, err := task.Required("name")
	if err != nil {
		return err
	}
	env, _, err := task.Bool("env")
	if err != nil {
		return err
	}
	if env && !validVar.MatchString(name) {
		return fmt.Errorf("the input name %q is not a variable name: use letters, digits and _, not starting with a digit", name)
	}
	if !validName.MatchString(name) {
		return fmt.Errorf("the input name %q is not valid: use letters, digits, space and _ . @ : + -, at most 100, not starting with - or a space", name)
	}
	state, err := task.Choice("state", "present", "absent")
	if err != nil {
		return err
	}
	present := state != "absent"
	job := task.Input("job")
	if strings.ContainsAny(job, "\r\n\x00") {
		return errors.New("the input job may not hold a line break")
	}
	if present && job == "" {
		return errors.New("the input job is required when state is present")
	}
	special, err := task.Choice("special", "reboot", "hourly", "daily", "weekly", "monthly", "yearly")
	if err != nil {
		return err
	}
	var times []string
	for _, f := range timeFields {
		v := task.Input(f.input)
		if v != "" && (special != "" || env) {
			return fmt.Errorf("the input %s cannot be set together with special or env", f.input)
		}
		if v == "" {
			v = "*"
		}
		if err := f.check(v); err != nil {
			return err
		}
		times = append(times, v)
	}
	if env && special != "" {
		return errors.New("set the input special or env, not both")
	}
	user := task.Input("user")
	if user == "" {
		user = "root"
	}
	if !validUser.MatchString(user) {
		return fmt.Errorf("the input user %q is not a valid user name", user)
	}
	cronFile := task.Input("cronFile")
	if cronFile != "" && !validFile.MatchString(cronFile) {
		return fmt.Errorf("the input cronFile %q is not a safe file name: use letters, digits, _ and -, not starting with -, no folders", cronFile)
	}
	disabled, _, err := task.Bool("disabled")
	if err != nil {
		return err
	}
	backup, _, err := task.Bool("backup")
	if err != nil {
		return err
	}
	p := place{after: task.Input("insertAfter"), before: task.Input("insertBefore")}
	for _, in := range [][2]string{{"insertAfter", p.after}, {"insertBefore", p.before}} {
		switch {
		case in[1] != "" && !env:
			return fmt.Errorf("the input %s needs env", in[0])
		case in[1] != "" && !validVar.MatchString(in[1]):
			return fmt.Errorf("the input %s %q is not a variable name", in[0], in[1])
		}
	}
	if p.after != "" && p.before != "" {
		return errors.New("set the input insertAfter or insertBefore, not both")
	}

	when := strings.Join(times, " ")
	if special != "" {
		when = "@" + special
	}
	if cronFile != "" {
		when += " " + user // a file in /etc/cron.d names the user on each line
	}
	line := when + " " + job
	if env {
		line = name + "=" + job
	}
	if disabled {
		line = "#" + line
	}

	p.top = env
	if cronFile != "" {
		return inFile(r, s, filepath.Join(s.root, "etc", "cron.d", cronFile), name, line, present, p, backup)
	}
	return inCrontab(r, s, user, name, line, present, p, backup)
}

// place is where a new entry goes: at the end, or with top at the start or next to the variable after or before.
type place struct {
	top           bool
	after, before string
}

// inCrontab edits the user's crontab through the crontab tool.
func inCrontab(r *task.Run, s system, user, name, line string, present bool, p place, backup bool) error {
	if s.euid != 0 && user != s.self {
		return fmt.Errorf("the crontab of %s can only be read and changed by an agent running as root: LinuxCron needs root", user)
	}
	old, err := s.crontab("", "-l", "-u", user)
	if err != nil {
		// Debian and cronie say "no crontab for <user>", BusyBox "can't open '<user>': No such file or directory".
		if msg := err.Error(); !strings.Contains(msg, "no crontab for") && !strings.Contains(msg, "No such file or directory") {
			return err
		}
		old = ""
	}
	text, what, err := edit(old, name, line, present, p)
	if err != nil || text == old {
		return err
	}
	return r.Change(what+" in the crontab of "+user, func() error {
		if backup && old != "" {
			// A crontab has no file of its own to copy, so the backup is a private temporary file.
			f, err := os.CreateTemp("", "crontab-"+user+"-*")
			if err == nil {
				_, err = f.WriteString(old)
				err = errors.Join(err, f.Close())
				setBackup(f.Name())
			}
			if err != nil {
				return fmt.Errorf("back up the crontab: %w", err)
			}
		}
		_, err := s.crontab(text, "-u", user, "-")
		return err
	})
}

// setBackup logs and outputs the name of the backup copy.
func setBackup(name string) {
	task.Log("Backed up the old entries to %s", name)
	task.SetOutput("backupFile", name)
}

// inFile edits a file in /etc/cron.d, removing it when nothing is left in it.
func inFile(r *task.Run, s system, path, name, line string, present bool, p place, backup bool) error {
	data, err := os.ReadFile(path)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	old := string(data)
	text, what, err := edit(old, name, line, present, p)
	if err != nil || text == old {
		return err
	}
	if !r.CheckOnly && s.euid != 0 {
		return fmt.Errorf("changing %s needs root", path)
	}
	return r.Change(what+" in "+path, func() error {
		if backup && old != "" {
			// The copy ends in ~, which cron skips (Debian cron also skips any name with a dot).
			bak, err := textfile.Backup(path)
			if err != nil {
				return fmt.Errorf("back up %s: %w", path, err)
			}
			setBackup(bak)
		}
		if text == "" {
			return os.Remove(path)
		}
		return textfile.Write(path, []byte(text))
	})
}

// edit returns text with the entry name set to line (or removed), and what that does. Every other line keeps its bytes.
// The entry is its marker comment and the line below it, unless that line is another entry's marker.
func edit(text, name, line string, present bool, p place) (string, string, error) {
	marker := markerPrefix + name
	lines := strings.SplitAfter(text, "\n")
	if lines[len(lines)-1] == "" {
		lines = lines[:len(lines)-1]
	}
	strip := func(l string) string { return strings.TrimRight(l, "\r\n") }
	var out []string
	found := false
	for i := 0; i < len(lines); i++ {
		if strip(lines[i]) != marker {
			out = append(out, lines[i])
			continue
		}
		if i+1 < len(lines) && !strings.HasPrefix(strip(lines[i+1]), markerPrefix) {
			i++
		}
		if present && !found { // a second entry of the same name is dropped
			out = append(out, marker+"\n", line+"\n")
		}
		found = true
	}
	what := "remove the entry " + name
	switch {
	case present && found:
		what = "update the entry " + name + " to: " + line
	case present && p.top:
		what = "add the entry " + name + ": " + line
		at := 0
		if other := p.after + p.before; other != "" {
			// The variable's line, not commented out; spaces around = are allowed.
			re := regexp.MustCompile(`^\s*` + other + `\s*=`)
			at = slices.IndexFunc(out, func(l string) bool { return re.MatchString(l) })
			if at < 0 {
				return text, "", fmt.Errorf("the variable %s, named by insertAfter or insertBefore, is not set in the crontab", other)
			}
			if p.after != "" {
				at++
			} else if at > 0 && strip(out[at-1]) == markerPrefix+other {
				at-- // before the other entry's marker too
			}
		}
		if at > 0 && !strings.HasSuffix(out[at-1], "\n") {
			out[at-1] += "\n"
		}
		out = slices.Insert(out, at, marker+"\n", line+"\n")
	case present:
		what = "add the entry " + name + ": " + line
		if n := len(out); n > 0 && !strings.HasSuffix(out[n-1], "\n") {
			out[n-1] += "\n"
		}
		out = append(out, marker+"\n", line+"\n")
	}
	return strings.Join(out, ""), what, nil
}

// check validates one time field: lists of *, numbers or names, ranges a-b, each with an optional step /n on * or a range.
func (f timeField) check(v string) error {
	bad := fmt.Errorf("the input %s %q is not valid: use *, a number %d-%d, a range a-b, a step */n or a-b/n, or a list of these such as 1,5", f.input, v, f.min, f.max)
	for _, item := range strings.Split(v, ",") {
		rng, step, hasStep := strings.Cut(item, "/")
		if hasStep {
			if n, ok := number(step); !ok || n < 1 || n > f.max {
				return bad
			}
		}
		if rng == "*" {
			continue
		}
		lo, hi, isRange := strings.Cut(rng, "-")
		a, ok := f.value(lo)
		if !ok || hasStep && !isRange {
			return bad
		}
		if isRange {
			if b, ok := f.value(hi); !ok || b < a {
				return bad
			}
		}
	}
	return nil
}

// value is s as a number in the field's range, or one of its names.
func (f timeField) value(s string) (int, bool) {
	if i := slices.Index(f.names, strings.ToLower(s)); i >= 0 {
		return f.min + i, true
	}
	n, ok := number(s)
	return n, ok && n >= f.min && n <= f.max
}

// number reads one or two digits, so signs, spaces and huge values are refused.
func number(s string) (int, bool) {
	if len(s) == 0 || len(s) > 2 || strings.Trim(s, "0123456789") != "" {
		return 0, false
	}
	n, _ := strconv.Atoi(s)
	return n, true
}
