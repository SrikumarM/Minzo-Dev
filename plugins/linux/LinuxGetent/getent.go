// SPDX-License-Identifier: Apache-2.0

package main

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"

	"minzo.dev/plugins/internal/infoout"
	"minzo.dev/plugins/internal/task"
)

// runner runs getent with args; err is set only when getent could not run. Tests pass a fake.
type runner func(args ...string) (stdout, stderr string, rc int, err error)

var (
	validDatabase = regexp.MustCompile(`^[a-z][a-z0-9_]{0,31}$`)
	// A service as nsswitch.conf names it, or database:service; never starting with - (an option).
	validService = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9_.:+-]{0,127}$`)
	colonSplit   = map[string]bool{"passwd": true, "group": true, "shadow": true, "gshadow": true}
)

type opts struct {
	database, key, split, service string
	failKey                       bool
}

// readInputs checks every input before getent runs.
func readInputs() (opts, error) {
	var o opts
	var err error
	if o.database, err = task.Required("database"); err != nil {
		return o, err
	}
	if !validDatabase.MatchString(o.database) {
		return o, fmt.Errorf("the input database %q is not valid: use lower-case letters, digits and _, starting with a letter", o.database)
	}
	o.key = task.Input("key")
	if bad(o.key) || len(o.key) > 1024 {
		return o, fmt.Errorf("the input key %q must be one line of at most 1024 bytes without control characters", o.key)
	}
	// getent of musl takes no --, so a key that looks like an option is refused instead.
	if strings.HasPrefix(o.key, "-") {
		return o, fmt.Errorf("the input key %q must not start with -", o.key)
	}
	o.split = task.Input("split")
	if bad(o.split) || len(o.split) > 16 {
		return o, fmt.Errorf("the input split %q must be one line of at most 16 bytes without control characters", o.split)
	}
	failKey, set, err := task.Bool("failKey")
	if err != nil {
		return o, err
	}
	o.failKey = failKey || !set
	if o.service = task.Input("service"); o.service != "" && !validService.MatchString(o.service) {
		return o, fmt.Errorf("the input service %q is not valid: use letters, digits and _ . : + -, not starting with -", o.service)
	}
	return o, nil
}

func bad(s string) bool {
	return strings.ContainsFunc(s, func(c rune) bool { return c < 0x20 || c == 0x7f })
}

func run(getent runner) error {
	o, err := readInputs()
	if err != nil {
		return err
	}
	var args []string
	if o.service != "" {
		args = append(args, "-s", o.service)
	}
	args = append(args, o.database)
	if o.key != "" {
		args = append(args, o.key)
	}
	stdout, stderr, rc, err := getent(args...)
	if err != nil {
		return err
	}
	switch rc {
	case 0:
	case 2:
		if o.key == "" {
			break // an empty database
		}
		if o.failKey {
			return fmt.Errorf("the key %q is not in the database %s (set failKey to false to only set exists to false)", o.key, o.database)
		}
		task.Log("The key %q is not in the database %s", o.key, o.database)
	case 3:
		return fmt.Errorf("the database %s cannot be listed whole: give a key", o.database)
	default:
		if o.service != "" && strings.Contains(stderr, "`-s'") {
			return fmt.Errorf("this getent (musl, as on Alpine) does not support the input service: leave it empty")
		}
		return fmt.Errorf("getent %s failed with exit code %d: %s", o.database, rc, firstLine(stderr))
	}
	entries, n := parse(stdout, o.split, o.database)
	task.Log("%d records in %s", n, o.database)
	return infoout.Write("LinuxGetent", entries, map[string]string{"exists": strconv.FormatBool(n > 0), "count": strconv.Itoa(n)})
}

// parse maps the first field of each line to its records' other fields. A key can have several
// records, such as an address in ahosts, so every key holds a list.
func parse(out, split, database string) (map[string][][]string, int) {
	entries, n := map[string][][]string{}, 0
	for _, line := range strings.Split(out, "\n") {
		if line = strings.TrimRight(line, "\r"); strings.TrimSpace(line) == "" {
			continue
		}
		if database == "shadow" || database == "gshadow" {
			line = hideHash(line)
		}
		var f []string
		switch {
		case split != "":
			f = strings.Split(line, split)
		case colonSplit[database]:
			f = strings.Split(line, ":")
		default:
			f = strings.Fields(line)
		}
		entries[f[0]] = append(entries[f[0]], append([]string{}, f[1:]...))
		n++
	}
	return entries, n
}

// hideHash replaces the password hash of a shadow or gshadow line with ********, as the outputs reach the
// server and later jobs; the ! of a locked account and the * or empty field of one without a password stay.
func hideHash(line string) string {
	f := strings.SplitN(line, ":", 3)
	if len(f) < 2 {
		return line
	}
	if h := strings.TrimLeft(f[1], "!"); h != "" && h != "*" {
		f[1] = f[1][:len(f[1])-len(h)] + "********"
	}
	return strings.Join(f, ":")
}

func firstLine(s string) string {
	for _, l := range strings.Split(s, "\n") {
		if l = strings.TrimSpace(l); l != "" {
			return l
		}
	}
	return "no error text"
}
