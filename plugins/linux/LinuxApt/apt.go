// SPDX-License-Identifier: Apache-2.0

package main

import (
	"errors"
	"fmt"
	"io/fs"
	"math/rand/v2"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"minzo.dev/plugins/internal/task"
	"minzo.dev/plugins/internal/textdiff"
)

// system is what the task needs from the machine; tests pass a fake.
type system struct {
	// query runs a program that changes nothing and returns its stdout. err is set when it did not run or
	// exited non-zero, and then holds the exit code and stderr.
	query func(name string, args ...string) (string, error)
	// change runs a program that changes the machine, its output going to the step log.
	change func(name string, args ...string) error
	has    func(name string) bool
	root   func() bool
	// fetch downloads url into the file dest.
	fetch func(url, dest string) error
	sleep func(time.Duration)
	// fsRoot is put before the system paths the task reads and writes itself; empty on a real machine.
	fsRoot string
}

var errNoRoot = errors.New("needs root: run the agent as root")

const policyPath = "/usr/sbin/policy-rc.d"

type apt struct {
	r *task.Run
	s system
	o options

	db        []entry  // the dpkg database, read once
	names     []string // the package names apt knows, read once for name patterns
	cacheUpd  bool
	updatedAt time.Time

	policySet   bool
	policySaved *saved
}

// entry is one package of the dpkg database.
type entry struct {
	key, name, arch, version, status string // key is name, or name:arch for a package installed for several
	provides                         []string
}

func (e entry) installed() bool   { return strings.HasSuffix(e.status, " installed") }
func (e entry) configFiles() bool { return strings.HasSuffix(e.status, " config-files") }

// saved is the policy-rc.d file found before the task put its own: its bytes and mode, or a link target.
type saved struct {
	data []byte
	mode fs.FileMode
	link string
}

func run(r *task.Run, s system) (err error) {
	o, err := readOptions()
	if err != nil {
		return err
	}
	if !s.has("apt-get") || !s.has("dpkg-query") {
		return errors.New("LinuxApt needs apt-get and dpkg-query on PATH: it runs on Debian, Ubuntu and their derivatives")
	}
	a := &apt{r: r, s: s, o: o}
	defer func() {
		err = errors.Join(err, a.policyOff())
		a.outputs()
	}()
	for _, step := range []func() error{a.updateCache, a.installDeb, a.packages, a.upgrade, a.autoremove, a.autoclean, a.clean} {
		if err := step(); err != nil {
			return err
		}
	}
	return nil
}

func (a *apt) outputs() {
	task.SetOutput("cacheUpdated", strconv.FormatBool(a.cacheUpd))
	t := a.updatedAt
	if t.IsZero() {
		t, _ = a.cacheTime()
	}
	var n int64
	if !t.IsZero() {
		n = t.Unix()
	}
	task.SetOutput("cacheUpdateTime", strconv.FormatInt(n, 10))
}

// cacheTime is when the package lists were last updated: the stamp apt's periodic job and Ubuntu's
// update hook touch, else the time the lists folder last changed.
func (a *apt) cacheTime() (time.Time, bool) {
	for _, p := range []string{"/var/lib/apt/periodic/update-success-stamp", "/var/lib/apt/lists"} {
		if fi, err := os.Stat(a.s.fsRoot + p); err == nil {
			return fi.ModTime(), true
		}
	}
	return time.Time{}, false
}

// updateCache runs apt-get update, unless the lists are newer than cacheValidTime. Fresh lists change no
// package, so this does not count as a change; the cacheUpdated output says whether it ran.
func (a *apt) updateCache() error {
	if !a.o.updateCache {
		return nil
	}
	if a.o.cacheValidTime > 0 {
		if t, ok := a.cacheTime(); ok {
			if age := time.Since(t); age < time.Duration(a.o.cacheValidTime)*time.Second {
				task.Log("The package lists were updated %s ago, within cacheValidTime: not updated", age.Round(time.Second))
				return nil
			}
		}
	}
	if a.r.CheckOnly {
		task.Log("Would update the package lists (checkOnly)")
		return nil
	}
	if !a.s.root() {
		return errNoRoot
	}
	var err error
	for i := range a.o.retries {
		task.Log("Updating the package lists")
		if err = a.s.change("apt-get", "-q", "-o", "DPkg::Lock::Timeout="+strconv.Itoa(a.o.lockTimeout), "update"); err == nil {
			a.cacheUpd, a.updatedAt = true, time.Now()
			return nil
		}
		if i+1 < a.o.retries {
			d := min(time.Duration(1<<min(i, 20))*time.Second+rand.N(time.Second), time.Duration(a.o.retryMaxDelay)*time.Second)
			task.Log("The update failed (%v); trying again in %s", err, d.Round(time.Millisecond))
			a.s.sleep(d)
		}
	}
	return fmt.Errorf("updating the package lists failed after %d tries: %w", a.o.retries, err)
}

// kind is which apt-get options a command takes.
type kind int

const (
	kInstall kind = iota // install, build-dep and the upgrades
	kRemove
	kOther // autoremove, autoclean
)

// args is the apt-get command line: simulated (-s) or for real (-y), the options, then cmd and the targets
// after --, so no target can be read as an option.
func (a *apt) args(sim bool, k kind, cmd []string, targets []string) []string {
	o := a.o
	args := []string{"-q", "-y"}
	if sim {
		args[1] = "-s"
	}
	args = append(args, "-o", "DPkg::Lock::Timeout="+strconv.Itoa(o.lockTimeout))
	for _, d := range o.dpkgOptions {
		args = append(args, "-o", "Dpkg::Options::=--"+d)
	}
	if o.release != "" {
		args = append(args, "-t", o.release)
	}
	if o.allowDowngrade || o.force {
		args = append(args, "--allow-downgrades")
	}
	if o.allowHeld || o.force {
		args = append(args, "--allow-change-held-packages")
	}
	if o.allowUnauth || o.force {
		args = append(args, "--allow-unauthenticated")
	}
	if o.force {
		args = append(args, "--allow-remove-essential")
	}
	if k == kInstall {
		if o.recommends != "" {
			args = append(args, "-o", "APT::Install-Recommends="+o.recommends)
		}
		if o.failOnAutoremove {
			args = append(args, "--no-remove")
		}
	}
	args = append(args, cmd...)
	if len(targets) > 0 {
		args = append(append(args, "--"), targets...)
	}
	return args
}

// plan is what a simulated apt-get run would do: its Inst, Remv, Purg and Del lines.
type plan []string

var (
	instLine = regexp.MustCompile(`^Inst (\S+)(?: \[([^\]]*)\])? \((\S+)`)
	remvLine = regexp.MustCompile(`^(?:Remv|Purg) (\S+)(?: \[([^\]]*)\])?`)
)

func parsePlan(out string) plan {
	var p plan
	for line := range strings.Lines(out) {
		line = strings.TrimRight(line, "\r\n")
		for _, w := range []string{"Inst ", "Remv ", "Purg ", "Del "} {
			if strings.HasPrefix(line, w) {
				p = append(p, line)
			}
		}
	}
	return p
}

func (p plan) summary() string {
	count := map[string]int{}
	for _, l := range p {
		w, _, _ := strings.Cut(l, " ")
		count[w]++
	}
	var parts []string
	for _, w := range []struct{ key, text string }{{"Inst", "to install or upgrade"}, {"Remv", "to remove"}, {"Purg", "to purge"}, {"Del", "files to delete"}} {
		if n := count[w.key]; n > 0 {
			parts = append(parts, fmt.Sprintf("%d %s", n, w.text))
		}
	}
	return strings.Join(parts, ", ")
}

// diff logs the plan as the package versions before and after.
func (p plan) diff() {
	var before, after []string
	for _, l := range p {
		if m := instLine.FindStringSubmatch(l); m != nil {
			if m[2] != "" {
				before = append(before, m[1]+" "+m[2])
			}
			after = append(after, m[1]+" "+m[3])
		} else if m := remvLine.FindStringSubmatch(l); m != nil {
			before = append(before, strings.TrimSpace(m[1]+" "+m[2]))
		}
	}
	slices.Sort(before)
	slices.Sort(after)
	join := func(s []string) []byte {
		if len(s) == 0 {
			return nil
		}
		return []byte(strings.Join(s, "\n") + "\n")
	}
	textdiff.Log("packages", join(before), join(after))
}

// apply simulates the apt-get command and, when it would change something, logs the plan and runs it
// (checkOnly: only logs it).
func (a *apt) apply(what string, k kind, cmd, targets []string) error {
	out, err := a.s.query("apt-get", a.args(true, k, cmd, targets)...)
	if err != nil {
		return fmt.Errorf("%s: %w", what, err)
	}
	p := parsePlan(out)
	if len(p) == 0 {
		task.Log("%s: apt has nothing to do", what)
		return nil
	}
	for _, l := range p {
		task.Log("  %s", l)
	}
	if a.o.diff {
		p.diff()
	}
	if !a.r.CheckOnly && !a.s.root() {
		return errNoRoot
	}
	return a.r.Change(what+" ("+p.summary()+")", func() error {
		if err := a.policyOn(); err != nil {
			return err
		}
		return a.s.change("apt-get", a.args(false, k, cmd, targets)...)
	})
}

// readDB reads every package of the dpkg database once.
func (a *apt) readDB() ([]entry, error) {
	if a.db != nil {
		return a.db, nil
	}
	out, err := a.s.query("dpkg-query", "-W", `-f=${binary:Package}\t${Package}\t${Architecture}\t${Version}\t${Status}\t${Provides}\n`)
	if err != nil {
		return nil, fmt.Errorf("reading the dpkg database: %w", err)
	}
	a.db = []entry{}
	for line := range strings.Lines(out) {
		f := strings.Split(strings.TrimRight(line, "\r\n"), "\t")
		if len(f) < 5 {
			continue
		}
		e := entry{key: f[0], name: f[1], arch: f[2], version: f[3], status: f[4]}
		if len(f) > 5 {
			for _, p := range strings.Split(f[5], ",") {
				if n := strings.Fields(p); len(n) > 0 {
					name, _, _ := strings.Cut(n[0], ":")
					e.provides = append(e.provides, name)
				}
			}
		}
		a.db = append(a.db, e)
	}
	return a.db, nil
}

// entries returns the database entries of sp's name and architecture.
func entries(db []entry, sp spec) []entry {
	var out []entry
	for _, e := range db {
		if e.name == sp.name && (sp.arch == "" || e.arch == sp.arch) {
			out = append(out, e)
		}
	}
	return out
}

// matchVersion says whether an installed version meets sp's version.
func matchVersion(sp spec, v string) bool {
	switch sp.op {
	case "":
		return true
	case ">=":
		return compareVersions(v, sp.version) >= 0
	}
	if strings.ContainsAny(sp.version, "*?") {
		ok, _ := path.Match(sp.version, v)
		return ok
	}
	return compareVersions(v, sp.version) == 0
}

// expand replaces each name pattern with the names it matches: among installed packages for state absent,
// else among the packages apt knows and the installed ones. A pattern that matches nothing is an error,
// except for absent.
func (a *apt) expand(db []entry) ([]spec, error) {
	var out []spec
	for _, sp := range a.o.specs {
		if !sp.glob {
			out = append(out, sp)
			continue
		}
		pool := map[string]bool{}
		for _, e := range db {
			if e.installed() || e.configFiles() {
				pool[e.name] = true
			}
		}
		if a.o.state != "absent" {
			if a.names == nil {
				list, err := a.s.query("apt-cache", "pkgnames")
				if err != nil {
					return nil, fmt.Errorf("listing the package names: %w", err)
				}
				a.names = strings.Fields(list)
			}
			for _, n := range a.names {
				pool[n] = true
			}
		}
		var hits []string
		for n := range pool {
			if ok, _ := path.Match(sp.name, n); ok {
				hits = append(hits, n)
			}
		}
		if len(hits) == 0 && a.o.state != "absent" {
			return nil, fmt.Errorf("no package matches %q", sp.raw)
		}
		slices.Sort(hits)
		task.Log("%s matches %s", sp.raw, list(hits))
		for _, n := range hits {
			out = append(out, spec{raw: sp.raw, name: n, arch: sp.arch})
		}
	}
	return out, nil
}

// packages brings the name input to its state.
func (a *apt) packages() error {
	o := a.o
	if len(o.specs) == 0 {
		if o.state == "fixed" {
			return a.apply("fix broken dependencies", kInstall, []string{"install", "--fix-broken"}, nil)
		}
		return nil
	}
	db, err := a.readDB()
	if err != nil {
		return err
	}
	specs, err := a.expand(db)
	if err != nil {
		return err
	}
	switch o.state {
	case "absent":
		var targets []string
		for _, sp := range specs {
			for _, e := range entries(db, sp) {
				if (e.installed() || o.purge && e.configFiles()) && matchVersion(sp, e.version) && !slices.Contains(targets, e.key) {
					targets = append(targets, e.key)
				}
			}
		}
		if len(targets) == 0 {
			task.Log("None of the packages is installed")
			return nil
		}
		cmd := "remove"
		if o.purge {
			cmd = "purge"
		}
		return a.apply(cmd+" "+strings.Join(targets, " "), kRemove, []string{cmd}, targets)
	case "build-dep":
		var names []string
		for _, sp := range specs {
			names = append(names, sp.name)
		}
		return a.apply("install the build dependencies of "+strings.Join(names, " "), kInstall, []string{"build-dep"}, names)
	}

	// present, fixed and latest.
	var targets []string
	for _, sp := range specs {
		t, err := a.installTarget(db, sp)
		if err != nil {
			return err
		}
		if t != "" {
			targets = append(targets, t)
		}
	}
	cmd := []string{"install"}
	if o.state == "fixed" {
		cmd = append(cmd, "--fix-broken")
	}
	if o.onlyUpgrade {
		cmd = append(cmd, "--only-upgrade")
	}
	if len(targets) == 0 && o.state != "fixed" {
		task.Log("All the packages are installed")
		return nil
	}
	what := "install " + strings.Join(targets, " ")
	switch {
	case o.state == "latest":
		what = "install or upgrade " + strings.Join(targets, " ")
	case len(targets) == 0:
		what = "fix broken dependencies"
	}
	return a.apply(what, kInstall, cmd, targets)
}

// installTarget is what apt-get install gets for sp, or "" when sp is met already (state present and fixed).
// With state latest every package goes to apt-get, which upgrades it only when there is a newer version.
func (a *apt) installTarget(db []entry, sp spec) (string, error) {
	have := entries(db, sp)
	installed := slices.ContainsFunc(have, entry.installed)
	if a.o.state == "latest" {
		if sp.op == ">=" {
			if err := a.checkCandidate(sp); err != nil {
				return "", err
			}
		}
		return sp.target(""), nil
	}
	for _, e := range have {
		if e.installed() && matchVersion(sp, e.version) {
			return "", nil
		}
	}
	switch sp.op {
	case "":
		if !installed && sp.arch == "" && slices.ContainsFunc(db, func(e entry) bool {
			return e.installed() && slices.Contains(e.provides, sp.name)
		}) {
			task.Log("%s is provided by an installed package", sp.name)
			return "", nil
		}
		return sp.target(""), nil
	case ">=":
		return sp.target(""), a.checkCandidate(sp)
	}
	v := sp.version
	if strings.ContainsAny(v, "*?") {
		var err error
		if v, err = a.newestMatch(sp); err != nil {
			return "", err
		}
	}
	for _, e := range have {
		if e.installed() && compareVersions(e.version, v) > 0 && !a.o.allowDowngrade && !a.o.force {
			return "", fmt.Errorf("%s %s is installed, newer than %s: set allowDowngrade to install the older version", e.key, e.version, v)
		}
	}
	return sp.target(v), nil
}

// newestMatch is the newest version apt knows of sp's package that matches its version pattern.
func (a *apt) newestMatch(sp spec) (string, error) {
	if !a.s.has("apt-cache") {
		return "", errors.New("apt-cache is not on PATH")
	}
	out, err := a.s.query("apt-cache", "madison", "--", sp.target(""))
	if err != nil {
		return "", fmt.Errorf("listing the versions of %s: %w", sp.name, err)
	}
	best := ""
	for line := range strings.Lines(out) {
		f := strings.Split(line, "|")
		if len(f) < 3 || !strings.Contains(f[2], "Packages") {
			continue
		}
		v := strings.TrimSpace(f[1])
		if ok, _ := path.Match(sp.version, v); ok && (best == "" || compareVersions(v, best) > 0) {
			best = v
		}
	}
	if best == "" {
		return "", fmt.Errorf("no version of %s matches %s", sp.name, sp.version)
	}
	return best, nil
}

// checkCandidate fails when the version apt would install of sp's package is older than sp's >= version.
func (a *apt) checkCandidate(sp spec) error {
	if !a.s.has("apt-cache") {
		return errors.New("apt-cache is not on PATH")
	}
	args := []string{}
	if a.o.release != "" {
		args = append(args, "-o", "APT::Default-Release="+a.o.release)
	}
	out, err := a.s.query("apt-cache", append(args, "policy", "--", sp.target(""))...)
	if err != nil {
		return fmt.Errorf("reading the candidate version of %s: %w", sp.name, err)
	}
	cand := ""
	for line := range strings.Lines(out) {
		if v, ok := strings.CutPrefix(strings.TrimSpace(line), "Candidate:"); ok {
			cand = strings.TrimSpace(v)
		}
	}
	if cand == "" || cand == "(none)" {
		return fmt.Errorf("no version of %s can be installed", sp.name)
	}
	if compareVersions(cand, sp.version) < 0 {
		return fmt.Errorf("the newest version of %s apt can install is %s, older than %s", sp.name, cand, sp.version)
	}
	return nil
}

var debField = regexp.MustCompile(`^(Package|Version|Architecture): *(.*)$`)

// installDeb installs the deb input, unless the same version is installed.
func (a *apt) installDeb() error {
	o := a.o
	if o.deb == "" {
		return nil
	}
	if !a.s.has("dpkg-deb") {
		return errors.New("dpkg-deb is not on PATH")
	}
	file := o.deb
	if o.debURL {
		dir, err := os.MkdirTemp("", "linuxapt-")
		if err != nil {
			return err
		}
		defer os.RemoveAll(dir)
		// apt reads a local file as its _apt user when it can, and warns when it cannot.
		if err := os.Chmod(dir, 0o755); err != nil {
			return err
		}
		file = filepath.Join(dir, "package.deb")
		task.Log("Downloading the package")
		if err := a.s.fetch(o.deb, file); err != nil {
			return fmt.Errorf("the input deb: %w", err)
		}
	}
	out, err := a.s.query("dpkg-deb", "--field", file, "Package", "Version", "Architecture")
	if err != nil {
		return fmt.Errorf("reading the package fields of the deb file: %w", err)
	}
	f := map[string]string{}
	for line := range strings.Lines(out) {
		if m := debField.FindStringSubmatch(strings.TrimRight(line, "\r\n")); m != nil {
			f[m[1]] = strings.TrimSpace(m[2])
		}
	}
	name, ver, arch := f["Package"], f["Version"], f["Architecture"]
	if !namePattern.MatchString(name) || strings.ContainsAny(name, "*?[]") || !versionPattern.MatchString(ver) ||
		strings.ContainsAny(ver, "*?") || !archPattern.MatchString(arch) {
		return errors.New("the deb file is not a valid package: its Package, Version or Architecture field is missing or odd")
	}
	db, err := a.readDB()
	if err != nil {
		return err
	}
	var inst *entry
	for i, e := range db {
		if e.name == name && e.installed() && (e.arch == arch || e.arch == "all" || arch == "all") {
			inst = &db[i]
		}
	}
	switch {
	case inst != nil && compareVersions(inst.version, ver) == 0:
		task.Log("%s %s is installed already", name, ver)
		return nil
	case inst != nil && compareVersions(inst.version, ver) > 0 && !o.allowDowngrade && !o.force:
		return fmt.Errorf("%s %s is installed, newer than the deb file's %s: set allowDowngrade to install it", name, inst.version, ver)
	case inst == nil && o.onlyUpgrade:
		task.Log("%s is not installed and onlyUpgrade is set: not installed", name)
		return nil
	}
	cmd := []string{"install"}
	return a.apply(fmt.Sprintf("install %s %s (%s) from the deb file", name, ver, arch), kInstall, cmd, []string{file})
}

func (a *apt) upgrade() error {
	switch a.o.upgrade {
	case "yes", "safe":
		return a.apply("upgrade the installed packages ("+a.o.upgrade+")", kInstall, []string{"upgrade", "--with-new-pkgs"}, nil)
	case "full", "dist":
		return a.apply("upgrade the installed packages ("+a.o.upgrade+")", kInstall, []string{"dist-upgrade"}, nil)
	}
	return nil
}

func (a *apt) autoremove() error {
	if !a.o.autoremove {
		return nil
	}
	cmd := []string{"autoremove"}
	if a.o.purge {
		cmd = append(cmd, "--purge")
	}
	return a.apply("remove the packages no longer needed", kOther, cmd, nil)
}

func (a *apt) autoclean() error {
	if !a.o.autoclean {
		return nil
	}
	return a.apply("delete the downloaded package files that can no longer be downloaded", kOther, []string{"autoclean"}, nil)
}

// clean deletes every downloaded package file, when there is one.
func (a *apt) clean() error {
	if !a.o.clean {
		return nil
	}
	dir := "/var/cache/apt/archives/"
	if out, err := a.s.query("apt-config", "shell", "D", "Dir::Cache::archives/d"); err == nil {
		if v, ok := strings.CutPrefix(strings.TrimSpace(out), "D='"); ok && strings.HasSuffix(v, "'") && !strings.Contains(v[:len(v)-1], "'") {
			dir = v[:len(v)-1]
		}
	}
	var n int
	for _, d := range []string{dir, filepath.Join(dir, "partial")} {
		files, _ := filepath.Glob(filepath.Join(a.s.fsRoot+d, "*.deb"))
		n += len(files)
	}
	if n == 0 {
		task.Log("No downloaded package files to delete")
		return nil
	}
	if !a.r.CheckOnly && !a.s.root() {
		return errNoRoot
	}
	return a.r.Change(fmt.Sprintf("delete %d downloaded package files", n), func() error {
		return a.s.change("apt-get", "-q", "-o", "DPkg::Lock::Timeout="+strconv.Itoa(a.o.lockTimeout), "clean")
	})
}

// policyOn puts a policy-rc.d that answers policyRcD, so package scripts do not start or stop services
// against it, keeping the file that was there for policyOff.
func (a *apt) policyOn() error {
	if a.o.policyRcD < 0 || a.policySet {
		return nil
	}
	p := a.s.fsRoot + policyPath
	fi, err := os.Lstat(p)
	switch {
	case err == nil && fi.Mode()&fs.ModeSymlink != 0:
		l, err := os.Readlink(p)
		if err != nil {
			return err
		}
		a.policySaved = &saved{link: l}
	case err == nil && fi.Mode().IsRegular():
		data, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		a.policySaved = &saved{data: data, mode: fi.Mode().Perm()}
	case err == nil:
		return fmt.Errorf("%s is not a file", policyPath)
	case !errors.Is(err, fs.ErrNotExist):
		return err
	}
	a.policySet = true // from here policyOff puts the old file back
	if a.policySaved != nil {
		if err := os.Remove(p); err != nil {
			return err
		}
	}
	task.Log("Writing %s, which answers %d while packages change", policyPath, a.o.policyRcD)
	if err := writeExec(p, fmt.Appendf(nil, "#!/bin/sh\nexit %d\n", a.o.policyRcD), 0o755); err != nil {
		return err
	}
	return nil
}

// policyOff puts back the policy-rc.d that was there before policyOn, or removes the task's own.
func (a *apt) policyOff() error {
	if !a.policySet {
		return nil
	}
	a.policySet = false
	p := a.s.fsRoot + policyPath
	if err := os.Remove(p); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("removing %s: %w", policyPath, err)
	}
	switch s := a.policySaved; {
	case s == nil:
		task.Log("Removed %s", policyPath)
		return nil
	case s.link != "":
		return os.Symlink(s.link, p)
	default:
		task.Log("Put back the earlier %s", policyPath)
		return writeExec(p, s.data, s.mode)
	}
}

// writeExec creates the file p, which must not exist, with data and mode, whatever the umask.
func writeExec(p string, data []byte, mode fs.FileMode) error {
	f, err := os.OpenFile(p, os.O_WRONLY|os.O_CREATE|os.O_EXCL, mode)
	if err != nil {
		return err
	}
	_, err = f.Write(data)
	if e := f.Close(); err == nil {
		err = e
	}
	if err == nil {
		err = os.Chmod(p, mode)
	}
	return err
}

// list joins names for the log, "nothing" when there is none.
func list(s []string) string {
	if len(s) == 0 {
		return "nothing"
	}
	return strings.Join(s, ", ")
}
