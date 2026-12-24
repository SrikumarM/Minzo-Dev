// SPDX-License-Identifier: Apache-2.0

package main

import (
	"errors"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"

	"minzo.dev/plugins/internal/task"
	"minzo.dev/plugins/internal/textfile"
)

const (
	limitsConf  = "/etc/security/limits.conf"
	limitsD     = "/etc/security/limits.d"
	defaultFile = limitsD + "/90-minzo.conf"
)

var items = []string{"core", "data", "fsize", "memlock", "nofile", "rss", "stack", "cpu", "nproc", "as",
	"maxlogins", "maxsyslogins", "priority", "locks", "sigpending", "msgqueue", "nice", "rtprio"}

var (
	nameDomain  = regexp.MustCompile(`^@?[A-Za-z_][A-Za-z0-9_.-]{0,31}\$?$`)
	rangeDomain = regexp.MustCompile(`^@?([0-9]{0,10}):([0-9]{0,10})$`)
	confName    = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9_.-]*\.conf$`)
)

// run keeps the entry in the limits file under root ("/" on a real machine); isRoot says whether it may write.
func run(r *task.Run, root string, isRoot bool) error {
	domain, err := task.Required("domain")
	if err != nil {
		return err
	}
	if err := checkDomain(domain); err != nil {
		return err
	}
	typ, err := task.Choice("limitType", "soft", "hard", "both")
	if err != nil {
		return err
	}
	if typ == "" {
		return errors.New("the input limitType is required: soft, hard or both")
	}
	if typ == "both" {
		typ = "-"
	}
	item, err := task.Choice("item", items...)
	if err != nil {
		return err
	}
	if item == "" {
		return errors.New("the input item is required, such as nofile or nproc")
	}
	value, err := checkValue(item, task.Input("value"))
	if err != nil {
		return err
	}
	state, err := task.Choice("state", "present", "absent")
	if err != nil {
		return err
	}
	if state == "" {
		state = "present"
	}
	if state == "present" && value == "" {
		return errors.New("the input value is required when the state is present")
	}
	file := task.Input("file")
	if file == "" {
		file = defaultFile
	}
	if err := checkFile(file); err != nil {
		return err
	}

	real := filepath.Join(root, filepath.FromSlash(file))
	d, err := textfile.Read(real)
	if err != nil {
		return err
	}
	want := domain + "\t" + typ + "\t" + item + "\t" + value
	key := domain + " " + typ + " " + item
	var kept []string
	found, dirty := false, false
	for _, l := range d.Lines {
		f := fields(l)
		if len(f) < 3 || f[0] != domain || f[1] != typ || f[2] != item {
			kept = append(kept, l)
			continue
		}
		switch {
		case state == "absent" || found: // one line per entry: later copies go
			dirty = true
		case len(f) == 4 && same(f[3], value):
			kept = append(kept, l)
		default:
			kept = append(kept, want)
			dirty = true
		}
		found = true
	}
	if state == "present" && !found {
		kept = append(kept, want)
		dirty = true
	}
	if !dirty {
		return nil
	}
	if !d.Exists {
		if _, err := os.Stat(filepath.Dir(real)); err != nil {
			return fmt.Errorf("the folder %s does not exist; is PAM (pam_limits) installed?", path.Dir(file))
		}
	}
	if !r.CheckOnly && !isRoot {
		return fmt.Errorf("changing %s needs root: run the agent as root", file)
	}
	d.Lines = kept
	what := "set " + key + " to " + value
	if state == "absent" {
		what = "remove " + key
	}
	if err := textfile.Save(r, real, d, false, what); err != nil {
		return err
	}
	if !r.CheckOnly {
		task.Log("The limit applies to sessions that start from now on; running sessions keep theirs.")
	}
	return nil
}

// fields splits a limits line into its fields, without the comment pam_limits ignores.
func fields(l string) []string {
	if i := strings.IndexByte(l, '#'); i >= 0 {
		l = l[:i]
	}
	return strings.Fields(l)
}

// same reports whether two values mean the same limit: pam_limits reads -1, unlimited and infinity alike.
func same(a, b string) bool {
	canon := func(s string) string {
		if s = strings.ToLower(s); s == "-1" || s == "infinity" {
			return "unlimited"
		}
		return s
	}
	return canon(a) == canon(b)
}

func checkDomain(d string) error {
	if d == "*" || nameDomain.MatchString(d) {
		return nil
	}
	if m := rangeDomain.FindStringSubmatch(d); m != nil && (m[1] != "" || m[2] != "") {
		lo, errLo := strconv.ParseUint(m[1], 10, 32)
		hi, errHi := strconv.ParseUint(m[2], 10, 32)
		if m[1] != "" && errLo != nil || m[2] != "" && errHi != nil {
			return fmt.Errorf("the input domain %q has an id over 4294967295", d)
		}
		if m[1] != "" && m[2] != "" && lo > hi {
			return fmt.Errorf("the input domain %q is a range whose first id is above its last", d)
		}
		return nil
	}
	return fmt.Errorf("the input domain %q must be a user name, @group, *, or an id range such as 1000: or @1000:2000", d)
}

// checkValue returns the value as it is written to the file; empty stays empty.
func checkValue(item, v string) (string, error) {
	if v == "" {
		return "", nil
	}
	if item == "nice" || item == "priority" {
		n, err := strconv.Atoi(v)
		if err != nil || n < -20 || n > 19 || v != strconv.Itoa(n) {
			return "", fmt.Errorf("the input value %q must be a whole number from -20 to 19 for %s", v, item)
		}
		return v, nil
	}
	if l := strings.ToLower(v); l == "unlimited" || l == "infinity" {
		return l, nil
	}
	if _, err := strconv.ParseUint(v, 10, 64); err != nil {
		return "", fmt.Errorf("the input value %q must be a whole number of 0 or more, or unlimited, for %s", v, item)
	}
	return v, nil
}

func checkFile(f string) error {
	if f == limitsConf {
		return nil
	}
	if path.Clean(f) == f && path.Dir(f) == limitsD && confName.MatchString(path.Base(f)) {
		return nil
	}
	return fmt.Errorf("the input file %q must be %s or a .conf file directly in %s, such as %s", f, limitsConf, limitsD, defaultFile)
}
