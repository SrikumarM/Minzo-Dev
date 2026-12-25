// SPDX-License-Identifier: Apache-2.0

package main

import (
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"minzo.dev/plugins/internal/task"
)

// runner runs svn with the shared options (no prompts, no saved password, the password on stdin).
// read runs it in checkOnly too and keeps its output out of the log; change runs it through cmdrun,
// which logs it, counts it as a change and skips it in checkOnly.
type runner interface {
	read(args ...string) (string, error)
	change(r *task.Run, args ...string) error
}

// maker finds svn and returns a runner for the checked inputs; tests pass a fake.
type maker func(in inputs) (runner, error)

type inputs struct {
	repo, dest, rev                  string
	force, inPlace, checkout, update bool
	export, switchURL, validateCerts bool
	user, pass, exe                  string
}

type outcome struct{ before, after string }

var (
	validRev  = regexp.MustCompile(`^(HEAD|BASE|COMMITTED|PREV|[0-9]{1,10}|\{[0-9A-Za-z:.+-]{1,40}\})$`)
	validExe  = regexp.MustCompile(`^[A-Za-z0-9._+][A-Za-z0-9._+-]*$`)
	validUser = regexp.MustCompile(`^[^\s-][^\s]{0,255}$`)
	schemes   = []string{"svn", "svn+ssh", "http", "https", "file"}
)

func run(r *task.Run, mk maker) error {
	in, err := read()
	if err != nil {
		return err
	}
	s, err := mk(in)
	if err != nil {
		return err
	}
	var o outcome
	err = apply(r, s, in, &o)
	task.SetOutput("before", o.before)
	task.SetOutput("after", o.after)
	return err
}

// read masks the password, then reads and checks every input before svn runs.
func read() (inputs, error) {
	var in inputs
	// Masked first, so no later line can show it. Read raw: a password may start or end with a space.
	if in.pass = os.Getenv("INPUT_PASSWORD"); in.pass != "" {
		fmt.Fprintf(task.Out, "##mz[task.setsecret]%s\n", task.Escape(in.pass))
		if strings.ContainsAny(in.pass, "\r\n\x00") {
			return in, errors.New("the input password must be one line")
		}
	}
	var err error
	if in.repo, err = task.Required("repo"); err != nil {
		return in, err
	}
	u, err := url.Parse(in.repo)
	switch {
	case bad(in.repo) || strings.ContainsAny(in.repo, " \t"):
		return in, errors.New("the input repo holds a space or a control character")
	case err != nil || !slices.Contains(schemes, strings.ToLower(u.Scheme)) || u.Host == "" && u.Scheme != "file":
		// Not shown: a password in it is not masked, and the password check below needs a URL that parses.
		return in, errors.New("the input repo is not an svn, svn+ssh, http, https or file URL")
	case u.User != nil && func() bool { _, ok := u.User.Password(); return ok }():
		return in, errors.New("the input repo holds a password: give it in the input password instead")
	}
	in.repo = strings.TrimRight(in.repo, "/")
	bools := []struct {
		name string
		p    *bool
		def  bool
	}{{"force", &in.force, false}, {"inPlace", &in.inPlace, false}, {"checkout", &in.checkout, true}, {"update", &in.update, true},
		{"export", &in.export, false}, {"switch", &in.switchURL, true}, {"validateCerts", &in.validateCerts, true}}
	for _, b := range bools {
		v, set, err := task.Bool(b.name)
		if err != nil {
			return in, err
		}
		*b.p = v || !set && b.def
	}
	if in.dest = task.Input("dest"); in.dest == "" {
		if in.checkout || in.update || in.export {
			return in, errors.New("the input dest is required, unless checkout, update and export are all false")
		}
	} else if bad(in.dest) || !filepath.IsAbs(in.dest) || slices.Contains(strings.Split(in.dest, "/"), "..") || filepath.Clean(in.dest) == "/" {
		return in, fmt.Errorf("the input dest %q must be an absolute path, without .., and not /", in.dest)
	} else if strings.Contains(in.dest, "@") {
		// svn reads an @ as a revision, and checkout and export do not take the trailing @ that escapes it.
		return in, fmt.Errorf("the input dest %q must not hold @", in.dest)
	} else {
		in.dest = filepath.Clean(in.dest)
	}
	if in.rev = task.Input("revision"); in.rev == "" {
		in.rev = "HEAD"
	}
	if !validRev.MatchString(in.rev) {
		return in, fmt.Errorf("the input revision %q is not a number, HEAD or a {date}", in.rev)
	}
	if in.user = task.Input("username"); in.user != "" && (bad(in.user) || !validUser.MatchString(in.user)) {
		return in, fmt.Errorf("the input username %q must be one word, not starting with -", in.user)
	}
	if in.exe = task.Input("executable"); in.exe == "" {
		in.exe = "svn"
	} else if bad(in.exe) || !filepath.IsAbs(in.exe) && !validExe.MatchString(in.exe) {
		return in, fmt.Errorf("the input executable %q must be an absolute path or a program name", in.exe)
	}
	return in, nil
}

func bad(s string) bool {
	return strings.ContainsFunc(s, func(r rune) bool { return r < 0x20 || r == 0x7f })
}

// at is the repo URL pinned to the revision. A peg revision also keeps an @ in the URL from being read as one.
func (in inputs) at() string { return in.repo + "@" + in.rev }

func info(s runner, item, path string) (string, error) {
	out, err := s.read("info", "--show-item", item, "--", path)
	return strings.TrimSpace(out), err
}

func apply(r *task.Run, s runner, in inputs, o *outcome) error {
	if in.dest == "" { // checkout, update and export are off: only report the repo's revision
		rev, err := info(s, "revision", in.at())
		o.after = rev
		return err
	}
	kind, err := inspect(in.dest)
	if err != nil {
		return err
	}
	if in.export {
		return export(r, s, in, kind, o)
	}
	switch kind {
	case "missing", "empty":
		if !in.checkout {
			task.Log("%s is not a working copy and checkout is false: nothing to do", in.dest)
			o.after, err = info(s, "revision", in.at())
			return err
		}
		return checkout(r, s, in, o, false)
	case "other":
		if !in.checkout || !in.inPlace {
			return fmt.Errorf("%s exists and is not a working copy: set inPlace to true to check out over its files", in.dest)
		}
		return checkout(r, s, in, o, true)
	}
	return updateCopy(r, s, in, o)
}

// inspect tells a missing or empty folder, a working copy, and a folder of other files apart.
func inspect(dest string) (string, error) {
	fi, err := os.Stat(dest)
	switch {
	case errors.Is(err, os.ErrNotExist):
		return "missing", nil
	case err != nil:
		return "", fmt.Errorf("the input dest: %w", err)
	case !fi.IsDir():
		return "", fmt.Errorf("the input dest: %s is a file, not a folder", dest)
	}
	if _, err := os.Stat(filepath.Join(dest, ".svn")); err == nil {
		return "wc", nil
	}
	if entries, err := os.ReadDir(dest); err != nil || len(entries) > 0 {
		return "other", err
	}
	return "empty", nil
}

func checkout(r *task.Run, s runner, in inputs, o *outcome, over bool) error {
	args := []string{"checkout", "--quiet"}
	if over {
		args = append(args, "--force") // files already there become part of the working copy
	}
	if err := s.change(r, append(args, "--", in.at(), in.dest)...); err != nil {
		return err
	}
	return after(r, s, in, o)
}

// after is the revision dest is at, or in checkOnly the one it would be at.
func after(r *task.Run, s runner, in inputs, o *outcome) error {
	var err error
	if r.CheckOnly {
		o.after, err = info(s, "revision", in.at())
	} else {
		o.after, err = info(s, "revision", in.dest)
	}
	return err
}

// export writes the files without a working copy: only into a missing or empty folder, or with force
// over what is there, which is then a change on every run.
func export(r *task.Run, s runner, in inputs, kind string, o *outcome) error {
	if kind != "missing" && kind != "empty" && !in.force {
		task.Log("%s exists: an export writes only a missing or empty folder, or any folder with force", in.dest)
		return nil
	}
	args := []string{"export", "--quiet"}
	if kind != "missing" {
		args = append(args, "--force")
	}
	if err := s.change(r, append(args, "--", in.at(), in.dest)...); err != nil {
		return err
	}
	var err error
	o.after, err = info(s, "revision", in.at())
	return err
}

func updateCopy(r *task.Run, s runner, in inputs, o *outcome) error {
	before, err := info(s, "revision", in.dest)
	if err != nil {
		return err
	}
	o.before, o.after = before, before
	if !in.update {
		task.Log("update is false: %s stays at revision %s", in.dest, before)
		return nil
	}
	st, err := s.read("status", "--quiet", "--ignore-externals", "--", in.dest)
	if err != nil {
		return err
	}
	for line := range strings.Lines(st) {
		if l := strings.TrimSpace(line); l != "" && !strings.HasPrefix(l, "X") && !strings.HasPrefix(l, "Performing") {
			if !in.force {
				return fmt.Errorf("%s has local changes: commit them, or set force to true to discard them", in.dest)
			}
			if err := s.change(r, "revert", "--quiet", "--recursive", "--", in.dest); err != nil {
				return err
			}
			break
		}
	}
	url, err := info(s, "url", in.dest)
	if err != nil {
		return err
	}
	if strings.TrimRight(url, "/") != in.repo {
		if in.switchURL {
			if err := s.change(r, "switch", "--quiet", "--", in.at(), in.dest); err != nil {
				return err
			}
			return after(r, s, in, o)
		}
		in.repo = strings.TrimRight(url, "/") // switch is off: update on the URL it has
	}
	// Last-changed revisions, so a commit elsewhere in the repo is no reason to update.
	have, err := info(s, "last-changed-revision", in.dest)
	if err != nil {
		return err
	}
	wantRev, err := info(s, "last-changed-revision", in.at())
	if err != nil {
		return err
	}
	if have == wantRev {
		return nil
	}
	if err := s.change(r, "update", "--quiet", "--revision", in.rev, "--", in.dest); err != nil {
		return err
	}
	return after(r, s, in, o)
}
