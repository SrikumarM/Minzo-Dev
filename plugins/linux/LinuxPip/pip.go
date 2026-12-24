// SPDX-License-Identifier: Apache-2.0

package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode"

	"minzo.dev/plugins/internal/task"
)

// runner runs a program and returns its stdout; a failed run returns an error naming it. Tests pass a fake.
type runner func(name string, args ...string) (string, error)

// pipFlags go on every pip call, so pip never asks a question or looks for its own update.
var pipFlags = []string{"--disable-pip-version-check", "--no-input"}

// specRe is a PEP 508 name with at most one ==, >=, <= or ~= and a numeric version.
// shortcut: no extras, markers, wildcards or pre-release versions; widen it when someone needs them.
var specRe = regexp.MustCompile(`^([A-Za-z0-9](?:[A-Za-z0-9._-]{0,98}[A-Za-z0-9])?)\s*(?:(==|>=|<=|~=)\s*([0-9]{1,9}(?:\.[0-9]{1,9}){0,9}))?$`)

// pythonRe is a program name found on PATH, such as python3 or python3.12.
var pythonRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._+-]{0,63}$`)

var separators = regexp.MustCompile(`[-_.]+`)

// archiveRe is a name pip would take for a local archive file when one by that name exists.
var archiveRe = regexp.MustCompile(`(?i)\.(whl|zip|egg|tar|tgz|tbz|txz|tlz|tar\.gz|tar\.bz2|tar\.xz|tar\.lz|tar\.lzma)$`)

// isRoot tells whether the task may change the system's packages; tests replace it.
var isRoot = func() bool { return os.Geteuid() == 0 }

// spec is one package the task manages.
type spec struct {
	name, op, version string // name as written; op and version empty when none was given
}

func (s spec) key() string { return strings.ToLower(separators.ReplaceAllString(s.name, "-")) } // PEP 503

func (s spec) String() string { return s.name + s.op + s.version }

// parseSpec checks one entry of names or of the requirements file; where says which, for the error.
func parseSpec(v, where string) (spec, error) {
	m := specRe.FindStringSubmatch(v)
	if m == nil || archiveRe.MatchString(m[1]) {
		return spec{}, fmt.Errorf("%s %q is not a package name with an optional ==, >=, <= or ~= version: URLs, paths, options and other syntax are refused", where, v)
	}
	if m[2] == "~=" && !strings.Contains(m[3], ".") {
		return spec{}, fmt.Errorf("%s %q: ~= needs a version with at least two parts, such as ~=1.4", where, v)
	}
	return spec{m[1], m[2], m[3]}, nil
}

// pathRe is the characters a virtualenv or python path may hold.
var pathRe = regexp.MustCompile(`^[A-Za-z0-9 /._~+@,=-]+$`)

// checkPath refuses a path that is relative, not clean, the root folder, or holds shell or control characters.
func checkPath(name, p string, strict bool) error {
	if strings.ContainsFunc(p, unicode.IsControl) {
		return fmt.Errorf("the input %s must be one line, without control characters", name)
	}
	if strict && !pathRe.MatchString(p) {
		return fmt.Errorf("the input %s %q may hold only letters, digits, spaces and / . _ - ~ + @ , =", name, p)
	}
	if !filepath.IsAbs(p) || filepath.Clean(p) != p || filepath.Dir(p) == p {
		return fmt.Errorf("the input %s %q must be a clean absolute path without .. parts, and not the root folder", name, p)
	}
	return nil
}

func run(r *task.Run, sh runner, has func(string) bool) error {
	names := task.List("names")
	reqFile := task.Input("requirements")
	switch {
	case len(names) > 0 && reqFile != "":
		return errors.New("the inputs names and requirements cannot both be set: give one of them")
	case len(names) == 0 && reqFile == "":
		return errors.New("the input names or requirements is required")
	}
	state, err := task.Choice("state", "present", "absent", "latest")
	if err != nil {
		return err
	}
	if state == "" {
		state = "present"
	}
	venv := task.Input("virtualenv")
	if venv != "" {
		if err := checkPath("virtualenv", venv, true); err != nil {
			return err
		}
	}
	python := task.Input("python")
	if python == "" {
		python = "python3"
	}
	if strings.ContainsFunc(python, unicode.IsControl) {
		return errors.New("the input python must be one line, without control characters")
	}
	if strings.Contains(python, "/") || filepath.IsAbs(python) {
		if err := checkPath("python", python, true); err != nil {
			return err
		}
	} else if !pythonRe.MatchString(python) {
		return fmt.Errorf("the input python %q is not a program name such as python3, or an absolute path", python)
	}

	var specs []spec
	if reqFile != "" {
		if specs, err = readRequirements(reqFile); err != nil {
			return err
		}
	} else {
		for _, n := range names {
			s, err := parseSpec(n, "the input names: the entry")
			if err != nil {
				return err
			}
			specs = append(specs, s)
		}
	}
	seen := map[string]bool{}
	for _, s := range specs {
		if seen[s.key()] {
			return fmt.Errorf("the package %s is listed twice", s.name)
		}
		seen[s.key()] = true
		if s.op != "" && state != "present" {
			return fmt.Errorf("the package %s has a version, which only the state present takes", s)
		}
	}

	// The venv exists when it holds pyvenv.cfg; another non-empty folder is refused rather than written into.
	venvExists := false
	if venv != "" {
		if _, err := os.Stat(filepath.Join(venv, "pyvenv.cfg")); err == nil {
			venvExists = true
		} else if fi, err := os.Stat(venv); err == nil {
			if !fi.IsDir() {
				return fmt.Errorf("the virtualenv %s is a file, not a folder", venv)
			}
			if entries, _ := os.ReadDir(venv); len(entries) > 0 {
				return fmt.Errorf("the virtualenv %s is a folder that is not a virtualenv (no pyvenv.cfg)", venv)
			}
		}
	}
	if !venvExists && !has(python) {
		return fmt.Errorf("%s is not on PATH: LinuxPip needs Python 3 with pip (and venv for a virtualenv)", python)
	}

	// -I keeps the working folder off sys.path, so a planted pip or venv folder there never runs.
	pip := []string{python, "-I", "-m", "pip"}
	if venv != "" {
		pip = []string{filepath.Join(venv, "bin", "pip")}
	}
	pipRun := func(args ...string) (string, error) { return sh(pip[0], slices.Concat(pip[1:], args)...) }

	if venv != "" && !venvExists {
		if state == "absent" {
			task.Log("The virtualenv %s does not exist, so no package is installed in it", venv)
			return nil
		}
		if err := r.Change("create the virtualenv "+venv, func() error {
			_, err := sh(python, "-I", "-m", "venv", "--", venv)
			return err
		}); err != nil {
			return err
		}
	}

	installed := map[string]string{} // PEP 503 name -> version
	if venvExists || venv == "" {
		if installed, err = list(pipRun, "list", "--format=json"); err != nil {
			return err
		}
	}

	var install, remove, upgrade []string
	for _, s := range specs {
		have, ok := installed[s.key()]
		switch {
		case state == "absent":
			if ok {
				remove = append(remove, s.name)
			}
		case !ok:
			install = append(install, s.String())
		case s.op != "" && !satisfies(have, s.op, s.version):
			task.Log("%s %s is installed, %s is wanted", s.name, have, s)
			install = append(install, s.String())
		default:
			task.Log("%s %s is installed", s.name, have)
			if state == "latest" {
				upgrade = append(upgrade, s.name)
			}
		}
	}
	if len(upgrade) > 0 {
		outdated, err := list(pipRun, "list", "--outdated", "--format=json")
		if err != nil {
			return err
		}
		// Only the names asked for: pip, setuptools and the rest stay as they are.
		upgrade = slices.DeleteFunc(upgrade, func(n string) bool { _, ok := outdated[spec{name: n}.key()]; return !ok })
	}
	if venv == "" && !r.CheckOnly && len(install)+len(upgrade)+len(remove) > 0 && !isRoot() {
		return errors.New("changing the system's Python packages needs root (or set virtualenv)")
	}

	if err := change(r, pipRun, "install", []string{"install"}, install); err != nil {
		return err
	}
	if err := change(r, pipRun, "upgrade", []string{"install", "--upgrade"}, upgrade); err != nil {
		return err
	}
	return change(r, pipRun, "remove", []string{"uninstall", "-y"}, remove)
}

// change runs pip once for all of pkgs, with -- before them, or nothing when pkgs is empty.
func change(r *task.Run, pip func(...string) (string, error), verb string, cmd, pkgs []string) error {
	if len(pkgs) == 0 {
		return nil
	}
	return r.Change(verb+" "+strings.Join(pkgs, " "), func() error {
		_, err := pip(slices.Concat(cmd, pipFlags, []string{"--"}, pkgs)...)
		return err
	})
}

// list runs pip list with args and returns the packages by PEP 503 name.
func list(pip func(...string) (string, error), args ...string) (map[string]string, error) {
	out, err := pip(slices.Concat(args, pipFlags)...)
	if err != nil {
		return nil, err
	}
	var pkgs []struct{ Name, Version string }
	if err := json.Unmarshal([]byte(strings.TrimSpace(out)), &pkgs); err != nil {
		return nil, fmt.Errorf("pip list gave output that is not JSON: %w", err)
	}
	m := map[string]string{}
	for _, p := range pkgs {
		m[spec{name: p.Name}.key()] = p.Version
	}
	return m, nil
}

// readRequirements reads a requirements file holding only package names with optional versions,
// one per line, with # comments; every pip option in it is refused, as the task offers none.
func readRequirements(p string) ([]spec, error) {
	if err := checkPath("requirements", p, false); err != nil {
		return nil, err
	}
	fi, err := os.Stat(p)
	switch {
	case err != nil:
		return nil, fmt.Errorf("the input requirements: %w", err)
	case !fi.Mode().IsRegular():
		return nil, fmt.Errorf("the input requirements %s is not a regular file", p)
	case fi.Size() > 1<<20:
		return nil, fmt.Errorf("the input requirements %s is larger than 1 MiB", p)
	}
	data, err := os.ReadFile(p)
	if err != nil {
		return nil, fmt.Errorf("the input requirements: %w", err)
	}
	if bytes.IndexByte(data, 0) >= 0 {
		return nil, fmt.Errorf("the input requirements %s is not a text file", p)
	}
	var specs []spec
	for i, line := range strings.Split(string(data), "\n") {
		if c := strings.Index(line, "#"); c >= 0 {
			line = line[:c]
		}
		if line = strings.TrimSpace(line); line == "" {
			continue
		}
		s, err := parseSpec(line, fmt.Sprintf("the input requirements: line %d", i+1))
		if err != nil {
			return nil, err
		}
		specs = append(specs, s)
	}
	if len(specs) == 0 {
		return nil, fmt.Errorf("the input requirements %s lists no package", p)
	}
	return specs, nil
}

// satisfies compares an installed version with op and want, part by part as numbers, 1.0 being 1.
// shortcut: not full PEP 440 (1.0rc1 and 1.0.post1 count as 1.0); use a PEP 440 parser if that matters.
func satisfies(have, op, want string) bool {
	h, w := numbers(have), numbers(want)
	c := compare(h, w)
	switch op {
	case "==":
		return c == 0
	case ">=":
		return c >= 0
	case "<=":
		return c <= 0
	case "~=": // >= want, and the same leading parts but the last
		p := w[:len(w)-1]
		return c >= 0 && compare(h[:min(len(h), len(p))], p) == 0
	}
	return false
}

// numbers is the leading numeric parts of a version: 2.31.0 is [2 31 0], 1.0rc1 is [1 0].
func numbers(v string) []int {
	var n []int
	for part := range strings.SplitSeq(v, ".") {
		end := strings.IndexFunc(part, func(r rune) bool { return r < '0' || r > '9' })
		if end < 0 {
			end = len(part)
		}
		x, err := strconv.Atoi(part[:end])
		if err != nil {
			break
		}
		n = append(n, x)
		if end < len(part) {
			break
		}
	}
	return n
}

// compare orders two versions, a missing part counting as 0.
func compare(a, b []int) int {
	for i := range max(len(a), len(b)) {
		x, y := 0, 0
		if i < len(a) {
			x = a[i]
		}
		if i < len(b) {
			y = b[i]
		}
		if x != y {
			if x < y {
				return -1
			}
			return 1
		}
	}
	return 0
}
