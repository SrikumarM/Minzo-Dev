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

// runner runs a program in the folder dir and returns its stdout; a failed run returns an error naming it.
// Tests pass a fake.
type runner func(dir, name string, args ...string) (string, error)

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

// opts is the checked inputs.
type opts struct {
	state       string
	specs       []spec   // packages by name
	paths       []string // editable project folders, instead of specs
	venv        string
	venvCmd     []string // the program and options that create the virtualenv
	python      string   // runs pip, and venv when no virtualenvCommand is given
	pip         []string // the pip command
	extra       []string // extraArgs
	dir         string   // the working folder of every command
	umask       int      // -1 to leave it
	breakSystem bool
}

func run(r *task.Run, sh runner, has func(string) bool) error {
	o, err := readOpts()
	if err != nil {
		return err
	}
	// The venv exists when it holds pyvenv.cfg; another non-empty folder is refused rather than written into.
	venvExists := false
	if o.venv != "" {
		if _, err := os.Stat(filepath.Join(o.venv, "pyvenv.cfg")); err == nil {
			venvExists = true
		} else if fi, err := os.Stat(o.venv); err == nil {
			if !fi.IsDir() {
				return fmt.Errorf("the virtualenv %s is a file, not a folder", o.venv)
			}
			if entries, _ := os.ReadDir(o.venv); len(entries) > 0 {
				return fmt.Errorf("the virtualenv %s is a folder that is not a virtualenv (no pyvenv.cfg)", o.venv)
			}
		}
	}
	switch prog := o.pip[0]; {
	case o.venv != "" && !venvExists && !has(o.venvCmd[0]):
		return fmt.Errorf("%s is not on PATH: LinuxPip needs it to create the virtualenv", o.venvCmd[0])
	case o.venv == "" && !has(prog):
		return fmt.Errorf("%s is not on PATH: LinuxPip needs Python 3 with pip (and venv for a virtualenv)", prog)
	}
	if o.umask >= 0 {
		defer setUmask(setUmask(o.umask))
	}
	pipRun := func(args ...string) (string, error) { return sh(o.dir, o.pip[0], slices.Concat(o.pip[1:], args)...) }

	if o.venv != "" && !venvExists {
		if o.state == "absent" {
			task.Log("The virtualenv %s does not exist, so no package is installed in it", o.venv)
			return nil
		}
		if err := r.Change("create the virtualenv "+o.venv, func() error {
			_, err := sh(o.dir, o.venvCmd[0], slices.Concat(o.venvCmd[1:], []string{"--", o.venv})...)
			return err
		}); err != nil {
			return err
		}
	}
	listed := venvExists || o.venv == "" // a venv made in checkOnly has nothing installed

	var install, upgrade, remove []string
	if o.paths != nil {
		install, remove, err = editables(o, pipRun, listed)
	} else {
		install, upgrade, remove, err = packages(o, pipRun, listed)
	}
	if err != nil {
		return err
	}
	if o.venv == "" && o.pip[0] == o.python && !r.CheckOnly && len(install)+len(upgrade)+len(remove) > 0 && !userLevel(o.extra) && !isRoot() {
		return errors.New("changing the system's Python packages needs root: run the agent as root (or set virtualenv)")
	}
	verb, installCmd := "install", []string{"install"}
	if o.state == "forcereinstall" {
		verb, installCmd = "reinstall", []string{"install", "--upgrade", "--force-reinstall"}
	}
	if err := change(r, pipRun, o, verb, installCmd, install); err != nil {
		return err
	}
	if err := change(r, pipRun, o, "upgrade", []string{"install", "--upgrade"}, upgrade); err != nil {
		return err
	}
	return change(r, pipRun, o, "remove", []string{"uninstall", "-y"}, remove)
}

// packages compares the named packages with what pip lists and returns what to install, upgrade and remove.
func packages(o opts, pip func(...string) (string, error), listed bool) (install, upgrade, remove []string, err error) {
	installed := map[string]string{} // PEP 503 name -> version
	if listed {
		if installed, err = list(pip, "list", "--format=json"); err != nil {
			return nil, nil, nil, err
		}
	}
	for _, s := range o.specs {
		have, ok := installed[s.key()]
		switch {
		case o.state == "absent":
			if ok {
				remove = append(remove, s.name)
			}
		case o.state == "forcereinstall" || !ok:
			install = append(install, s.String())
		case s.op != "" && !satisfies(have, s.op, s.version):
			task.Log("%s %s is installed, %s is wanted", s.name, have, s)
			install = append(install, s.String())
		default:
			task.Log("%s %s is installed", s.name, have)
			if o.state == "latest" {
				upgrade = append(upgrade, s.name)
			}
		}
	}
	if len(upgrade) > 0 {
		outdated, err := list(pip, slices.Concat([]string{"list", "--outdated", "--format=json"}, indexArgs(o.extra))...)
		if err != nil {
			return nil, nil, nil, err
		}
		// Only the names asked for: pip, setuptools and the rest stay as they are.
		upgrade = slices.DeleteFunc(upgrade, func(n string) bool { _, ok := outdated[spec{name: n}.key()]; return !ok })
	}
	return install, upgrade, remove, nil
}

// editables compares the project folders with pip's editable installs; the results are pip arguments.
func editables(o opts, pip func(...string) (string, error), listed bool) (install, remove []string, err error) {
	byPath := map[string]string{} // project folder -> package name
	if listed {
		out, err := pip(slices.Concat([]string{"list", "--editable", "--format=json"}, pipFlags)...)
		if err != nil {
			return nil, nil, err
		}
		var pkgs []struct {
			Name     string
			Location string `json:"editable_project_location"`
		}
		if err := json.Unmarshal([]byte(strings.TrimSpace(out)), &pkgs); err != nil {
			return nil, nil, fmt.Errorf("pip list gave output that is not JSON: %w", err)
		}
		for _, p := range pkgs {
			byPath[filepath.Clean(p.Location)] = p.Name
		}
	}
	for _, p := range o.paths {
		name, ok := byPath[p]
		switch {
		case o.state == "absent":
			if ok {
				remove = append(remove, name)
			}
		case ok && o.state != "forcereinstall":
			task.Log("%s is installed from %s", name, p)
		default:
			install = append(install, "--editable="+p) // = keeps the folder the option's value
		}
	}
	return install, remove, nil
}

// change runs pip once for all of pkgs, with -- before names, or nothing when pkgs is empty.
func change(r *task.Run, pip func(...string) (string, error), o opts, verb string, cmd, pkgs []string) error {
	if len(pkgs) == 0 {
		return nil
	}
	args := slices.Concat(cmd, o.extra, pipFlags)
	if o.breakSystem {
		args = append(args, "--break-system-packages")
	}
	if !strings.HasPrefix(pkgs[0], "--editable=") {
		args = append(args, "--")
	}
	return r.Change(verb+" "+strings.Join(pkgs, " "), func() error {
		_, err := pip(append(args, pkgs...)...)
		return err
	})
}

// readOpts reads and checks every input before anything runs.
func readOpts() (o opts, err error) {
	names := task.List("names")
	reqFile := task.Input("requirements")
	editable, _, err := task.Bool("editable")
	if err != nil {
		return o, err
	}
	switch {
	case len(names) > 0 && reqFile != "":
		return o, errors.New("the inputs names and requirements cannot both be set: give one of them")
	case len(names) == 0 && reqFile == "":
		return o, errors.New("the input names or requirements is required")
	case editable && reqFile != "":
		return o, errors.New("the input editable takes project folders in names, not a requirements file")
	}
	if o.state, err = task.Choice("state", "present", "absent", "latest", "forcereinstall"); err != nil {
		return o, err
	}
	if o.state == "" {
		o.state = "present"
	}
	if o.venv = task.Input("virtualenv"); o.venv != "" {
		if err := checkPath("virtualenv", o.venv, true); err != nil {
			return o, err
		}
	}
	python := task.Input("python")
	if python == "" {
		python = "python3"
	}
	if o.python, err = checkProgram("python", python); err != nil {
		return o, err
	}
	version := task.Input("version")

	switch {
	case editable:
		if version != "" {
			return o, errors.New("the input version cannot be used with editable: the project folder decides the version")
		}
		if o.state == "latest" {
			return o, errors.New("the state latest does not apply to editable installs, which always run the folder's current code")
		}
		for _, p := range names {
			if err := checkPath("names", p, true); err != nil {
				return o, fmt.Errorf("with editable, each entry of names is a project folder: %w", err)
			}
			if fi, err := os.Stat(p); err != nil || !fi.IsDir() {
				return o, fmt.Errorf("the input names: %s is not a folder on this machine", p)
			}
			if !exists(filepath.Join(p, "pyproject.toml")) && !exists(filepath.Join(p, "setup.py")) {
				return o, fmt.Errorf("the input names: %s holds no pyproject.toml or setup.py", p)
			}
			if slices.Contains(o.paths, p) {
				return o, fmt.Errorf("the project folder %s is listed twice", p)
			}
			o.paths = append(o.paths, p)
		}
	case reqFile != "":
		if o.specs, err = readRequirements(reqFile); err != nil {
			return o, err
		}
	default:
		for _, n := range names {
			s, err := parseSpec(n, "the input names: the entry")
			if err != nil {
				return o, err
			}
			o.specs = append(o.specs, s)
		}
	}
	if version != "" {
		switch {
		case len(o.specs) != 1 || reqFile != "":
			return o, errors.New("the input version needs exactly one package in names")
		case o.specs[0].op != "":
			return o, fmt.Errorf("the input version cannot be used with %s, which has a version already", o.specs[0])
		}
		v := version
		if v[0] >= '0' && v[0] <= '9' {
			v = "==" + v
		}
		s, err := parseSpec(o.specs[0].name+v, "the input version: the package")
		if err != nil || s.op == "" || s.name != o.specs[0].name { // a version such as -1 would read as part of the name
			return o, fmt.Errorf("the input version %q is not a version such as 2.32.3, >=2.0 or ~=1.4", version)
		}
		o.specs[0] = s
	}
	seen := map[string]bool{}
	for _, s := range o.specs {
		if seen[s.key()] {
			return o, fmt.Errorf("the package %s is listed twice", s.name)
		}
		seen[s.key()] = true
		if s.op != "" && o.state != "present" && o.state != "forcereinstall" {
			return o, fmt.Errorf("the package %s has a version, which only the states present and forcereinstall take", s)
		}
	}

	// The virtualenv inputs.
	vpython := task.Input("virtualenvPython")
	if vpython != "" {
		if vpython, err = checkProgram("virtualenvPython", vpython); err != nil {
			return o, err
		}
	}
	sitePackages, _, err := task.Bool("virtualenvSitePackages")
	if err != nil {
		return o, err
	}
	if strings.ContainsFunc(task.Input("virtualenvCommand"), unicode.IsControl) {
		return o, errors.New("the input virtualenvCommand must be one line, without control characters")
	}
	vcmd := strings.Fields(task.Input("virtualenvCommand"))
	if len(vcmd) > 0 {
		if vcmd[0], err = checkProgram("virtualenvCommand", vcmd[0]); err != nil {
			return o, err
		}
		for _, w := range vcmd[1:] {
			if !pathRe.MatchString(w) || w == "--" {
				return o, fmt.Errorf("the input virtualenvCommand has %q: its words may hold only letters, digits and / . _ - ~ + @ , =", w)
			}
		}
	}
	switch {
	case o.venv == "" && (vpython != "" || sitePackages || len(vcmd) > 0):
		return o, errors.New("the inputs virtualenvCommand, virtualenvPython and virtualenvSitePackages need the input virtualenv")
	case vpython != "" && len(vcmd) > 0 && (slices.Contains(vcmd, "venv") || strings.HasPrefix(filepath.Base(vcmd[0]), "pyvenv")):
		return o, errors.New("the input virtualenvPython cannot pick the Python of a virtualenvCommand that runs venv: start the command with that Python instead")
	}
	switch {
	case len(vcmd) > 0:
		o.venvCmd = vcmd
		if vpython != "" {
			o.venvCmd = append(o.venvCmd, "-p", vpython)
		}
	case vpython != "":
		o.venvCmd = []string{vpython, "-I", "-m", "venv"}
	default:
		o.venvCmd = []string{o.python, "-I", "-m", "venv"}
	}
	if sitePackages {
		o.venvCmd = append(o.venvCmd, "--system-site-packages")
	}

	// The pip command: -I keeps the working folder off sys.path, so a planted pip folder there never runs.
	o.pip = []string{o.python, "-I", "-m", "pip"}
	if o.venv != "" {
		o.pip = []string{filepath.Join(o.venv, "bin", "pip")}
	}
	if exe := task.Input("executable"); exe != "" {
		if o.venv != "" {
			return o, errors.New("the inputs executable and virtualenv cannot both be set: the virtualenv has its own pip")
		}
		if exe, err = checkProgram("executable", exe); err != nil {
			return o, err
		}
		o.pip = []string{exe}
	}

	if o.extra, err = readExtraArgs(); err != nil {
		return o, err
	}
	o.dir = "/"
	if d := task.Input("chdir"); d != "" && d != "/" {
		if err := checkPath("chdir", d, false); err != nil {
			return o, err
		}
		if fi, err := os.Stat(d); err != nil || !fi.IsDir() {
			return o, fmt.Errorf("the input chdir %s is not a folder on this machine", d)
		}
		o.dir = d
	}
	o.umask = -1
	if u := task.Input("umask"); u != "" {
		n, err := strconv.ParseUint(u, 8, 32)
		if err != nil || n > 0o777 {
			return o, fmt.Errorf("the input umask %q is not an octal number from 0 to 0777, such as 0022", u)
		}
		o.umask = int(n)
	}
	if o.breakSystem, _, err = task.Bool("breakSystemPackages"); err != nil {
		return o, err
	}
	return o, nil
}

func exists(p string) bool { _, err := os.Stat(p); return err == nil }

// checkProgram checks a program input: a name found on PATH, such as python3.12, or a clean absolute path.
func checkProgram(name, v string) (string, error) {
	if strings.ContainsFunc(v, unicode.IsControl) {
		return "", fmt.Errorf("the input %s must be one line, without control characters", name)
	}
	if strings.Contains(v, "/") {
		return v, checkPath(name, v, true)
	}
	if !pythonRe.MatchString(v) {
		return "", fmt.Errorf("the input %s %q is not a program name such as python3, or an absolute path", name, v)
	}
	return v, nil
}

// readExtraArgs reads extraArgs: pip options split on blanks, as no shell runs them.
func readExtraArgs() ([]string, error) {
	v := task.Input("extraArgs")
	if strings.ContainsFunc(v, unicode.IsControl) {
		return nil, errors.New("the input extraArgs must be one line, without control characters")
	}
	args := strings.Fields(v)
	switch {
	case len(args) == 0:
		return nil, nil
	case len(v) > 4096:
		return nil, errors.New("the input extraArgs is longer than 4096 characters")
	case strings.ContainsAny(v, `"'`+"`\\"):
		return nil, errors.New("the input extraArgs has a quote or backslash: its words are split on blanks only, without quoting")
	case !strings.HasPrefix(args[0], "-"):
		return nil, fmt.Errorf("the input extraArgs must start with a pip option such as --index-url, not %q", args[0])
	case slices.Contains(args, "--"):
		return nil, errors.New("the input extraArgs must not hold --, which would end pip's options")
	}
	return args, nil
}

// indexArgs is the part of extraArgs that says where pip looks for packages, for pip list --outdated.
func indexArgs(extra []string) []string {
	withValue := map[string]bool{"-i": true, "--index-url": true, "--extra-index-url": true, "-f": true, "--find-links": true, "--trusted-host": true}
	var out []string
	for i := 0; i < len(extra); i++ {
		w := extra[i]
		name, _, eq := strings.Cut(w, "=")
		switch {
		case w == "--no-index" || w == "--pre" || eq && withValue[name]:
			out = append(out, w)
		case withValue[w] && i+1 < len(extra):
			out = append(out, w, extra[i+1])
			i++
		}
	}
	return out
}

// userLevel tells whether extraArgs installs outside the system's folders, which needs no root.
func userLevel(extra []string) bool {
	for _, w := range extra {
		name, _, _ := strings.Cut(w, "=")
		if slices.Contains([]string{"--user", "--target", "-t", "--prefix", "--root"}, name) {
			return true
		}
	}
	return false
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
