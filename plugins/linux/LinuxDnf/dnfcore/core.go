// SPDX-License-Identifier: Apache-2.0

// Package dnfcore installs, upgrades and removes packages with dnf 4 or dnf5. It is the whole of the
// LinuxDnf and LinuxDnf5 tasks; their main packages only pick the options.
//
// What is installed is read from the rpm database, which needs no root, so checkOnly works for any
// user and predicts the run. dnf itself only runs to change packages, to list updates and repositories,
// and to tell whether a group upgrade would change anything.
package dnfcore

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
	"time"

	"minzo.dev/plugins/internal/task"
	"minzo.dev/plugins/internal/textdiff"
)

// System is the machine as the task sees it; tests give a fake.
type System struct {
	// Query runs a program that only reads and returns its standard output and exit code. err is set
	// when the program did not start or exited non-zero.
	Query func(name string, args ...string) (out string, code int, err error)
	// Exec runs a program that changes the machine; its output goes to the step log.
	Exec func(name string, args ...string) error
	// Has tells whether a program is on PATH.
	Has func(name string) bool
	// Root is true when the task runs as root.
	Root bool
	// LockHolder returns the process id of a live process that holds a dnf 4 lock under the given
	// install root, or 0 when none does.
	LockHolder func(root string) int
	Sleep      func(time.Duration)
	// Download fetches an http or https URL into dir and returns the file's path.
	Download func(url, dir string, verify bool) (string, error)
	// TempDir makes a new folder for downloads, which the task removes when it ends.
	TempDir func() (string, error)
}

// Options are what differ between the two tasks.
type Options struct {
	Task     string // the task's name, for messages
	Backends bool   // the task has the useBackend input and runs dnf 4 or dnf5
}

// tool is the dnf program that runs and which major version it is.
type tool struct {
	prog string
	dnf5 bool
}

func (t tool) pick(dnf4, dnf5 string) string {
	if t.dnf5 {
		return dnf5
	}
	return dnf4
}

// Run is one run of the task.
func Run(r *task.Run, s System, o Options) error {
	c, err := readConfig(o.Backends)
	if err != nil {
		return err
	}
	t, err := pickTool(c, s, o)
	if err != nil {
		return err
	}
	if t.dnf5 {
		for _, sp := range c.specs {
			if sp.kind == kindModule {
				return fmt.Errorf("the input name holds %q, a module stream: dnf5 does not install modules", sp.text)
			}
		}
	}
	if !s.Has("rpm") {
		return fmt.Errorf("rpm is not on PATH: %s reads the installed packages with it", o.Task)
	}
	task.Log("Package manager: %s (dnf %s)", t.prog, t.pick("4", "5"))

	// Refreshing the metadata changes no package, so it is not a change.
	if c.updateCache {
		switch {
		case r.CheckOnly:
			task.Log("Would refresh the package metadata (checkOnly)")
		case !s.Root:
			task.Warning("updateCache is skipped: refreshing the system's package metadata needs root")
		default:
			if err := s.Exec(t.prog, slices.Concat(t.global(c), []string{"--refresh", "makecache"})...); err != nil {
				return err
			}
		}
	}
	if c.list != "" {
		return listPackages(s, t, c)
	}

	if slices.ContainsFunc(c.specs, func(sp spec) bool { return sp.kind == kindURL }) {
		dir, err := s.TempDir()
		if err != nil {
			return fmt.Errorf("make a folder for downloads: %w", err)
		}
		defer os.RemoveAll(dir)
		for i, sp := range c.specs {
			if sp.kind != kindURL {
				continue
			}
			task.Log("Downloading %s", sp.text)
			if c.specs[i].file, err = s.Download(sp.text, dir, c.validateCerts); err != nil {
				return fmt.Errorf("download %s: %w", sp.text, err)
			}
		}
	}

	p := &planner{s: s, t: t, c: c, r: r}
	if err := p.plan(); err != nil {
		return err
	}
	if len(p.ops) == 0 {
		task.SetOutput("results", "[]")
		return nil
	}
	if c.diff {
		var before, after strings.Builder
		for _, o := range p.ops {
			fmt.Fprintf(&before, "%s: %s\n", o.what, o.before)
			fmt.Fprintf(&after, "%s: %s\n", o.what, o.after)
		}
		textdiff.Log("packages", []byte(before.String()), []byte(after.String()))
	}
	if !r.CheckOnly {
		if !s.Root {
			return errors.New("needs root: run the agent as root")
		}
		if err := waitLock(s, t, c); err != nil {
			return err
		}
	}
	for _, verb := range []string{"remove", "install", "upgrade", "autoremove"} {
		var specs, what []string
		all := false
		for _, o := range p.ops {
			if o.verb != verb {
				continue
			}
			what = append(what, verbs[o.label]+" "+o.what)
			if o.spec == "" {
				all = true
			} else {
				specs = append(specs, o.spec)
			}
		}
		if len(what) == 0 {
			continue
		}
		if all {
			specs = nil
		}
		args := t.txn(c, verb, specs)
		if err := r.Change(strings.Join(what, ", "), func() error { return s.Exec(t.prog, args...) }); err != nil {
			return err
		}
	}
	// A check changed nothing, so it sets no results a later step could take as done.
	if r.CheckOnly {
		return nil
	}
	var results []string
	for _, o := range p.ops {
		results = append(results, o.label+": "+o.what)
	}
	if b, _ := json.Marshal(results); len(task.Escape(string(b))) <= 16<<10 {
		task.SetOutput("results", string(b))
	} else {
		task.Log("The results are too long for the results output; the list is in the log above")
	}
	return nil
}

// verbs turns a result label into the words of a log line: "Would install zsh".
var verbs = map[string]string{"Installed": "install", "Upgraded": "upgrade", "Downgraded": "downgrade", "Downloaded": "download", "Removed": "remove"}

// pickTool finds the dnf to run. dnf is dnf5 on Fedora 41 and later, so the version it reports
// decides, not the program's name.
func pickTool(c *config, s System, o Options) (tool, error) {
	major := func(prog string) (int, error) {
		if !s.Has(prog) {
			return 0, nil
		}
		out, _, err := s.Query(prog, "--version")
		if err != nil {
			return 0, fmt.Errorf("%s --version: %w", prog, err)
		}
		f := strings.Fields(out)
		switch {
		case strings.Contains(out, "dnf5"), len(f) > 0 && strings.HasPrefix(f[0], "5."):
			return 5, nil
		case len(f) > 0 && strings.HasPrefix(f[0], "4."):
			return 4, nil
		}
		return 0, fmt.Errorf("%s --version does not say dnf 4 or dnf5", prog)
	}
	find := func(want int, progs ...string) (tool, error) {
		for _, p := range progs {
			v, err := major(p)
			if err != nil {
				return tool{}, err
			}
			if v != 0 && (want == 0 || v == want) {
				return tool{prog: p, dnf5: v == 5}, nil
			}
		}
		return tool{}, nil
	}
	var t tool
	var err error
	switch {
	case !o.Backends:
		t, err = find(5, "dnf5", "dnf")
		if err == nil && t.prog == "" {
			if d, _ := find(4, "dnf", "dnf-3"); d.prog != "" {
				return t, fmt.Errorf("%s needs dnf5, and this machine has dnf 4: use LinuxDnf", o.Task)
			}
			return t, fmt.Errorf("dnf5 is not on PATH: %s needs it", o.Task)
		}
	case c.backend == "dnf5":
		t, err = find(5, "dnf5", "dnf")
		if err == nil && t.prog == "" {
			return t, errors.New("useBackend is dnf5, and dnf5 is not on PATH")
		}
	case c.backend == "" || c.backend == "auto":
		t, err = find(0, "dnf", "dnf5", "dnf-3")
		if err == nil && t.prog == "" {
			return t, fmt.Errorf("dnf is not on PATH: %s needs dnf 4 or dnf5", o.Task)
		}
	default: // dnf, dnf4, yum and yum4 all mean dnf 4 now
		t, err = find(4, "dnf", "dnf-3", "dnf4", "yum")
		if err == nil && t.prog == "" {
			return t, fmt.Errorf("useBackend is %s, and dnf 4 is not on PATH (set useBackend to auto or dnf5 to use dnf5)", c.backend)
		}
	}
	return t, err
}

// global is the options every dnf call gets, queries too, so a check sees what a run would.
func (t tool) global(c *config) []string {
	var a []string
	add := func(s ...string) { a = append(a, s...) }
	if c.confFile != "" {
		add("--config=" + c.confFile)
	}
	if c.installRoot != "/" {
		add("--installroot=" + c.installRoot)
	}
	if c.releaseVer != "" {
		add("--releasever=" + c.releaseVer)
	}
	// Disabled first, so disablerepo * with enablerepo x leaves x on.
	for _, r := range c.disableRepo {
		add(t.pick("--disablerepo=", "--disable-repo=") + r)
	}
	for _, r := range c.enableRepo {
		add(t.pick("--enablerepo=", "--enable-repo=") + r)
	}
	for _, x := range c.exclude {
		add("--exclude=" + x)
	}
	if c.disableExcludes != "" {
		add(t.pick("--disableexcludes=", "--setopt=disable_excludes=") + c.disableExcludes)
	}
	for _, p := range c.enablePlugin {
		add(t.pick("--enableplugin=", "--enable-plugin=") + p)
	}
	for _, p := range c.disablePlugin {
		add(t.pick("--disableplugin=", "--disable-plugin=") + p)
	}
	if c.cacheOnly {
		add("--cacheonly")
	}
	if !c.sslVerify {
		add("--setopt=sslverify=False")
	}
	if c.disableGPG {
		add(t.pick("--nogpgcheck", "--no-gpgchecks"))
	}
	if c.best != nil {
		if *c.best {
			add("--best")
		} else {
			add(t.pick("--nobest", "--no-best"))
		}
	}
	if !c.installWeakDeps {
		add("--setopt=install_weak_deps=False")
	}
	// dnf5 has --skip-broken on install only, so the setting is used for every command.
	if c.skipBroken {
		add(t.pick("--skip-broken", "--setopt=skip_broken=True"))
	}
	return a
}

// txn is the argument list of a changing dnf command; specs nil means every package (upgrade, autoremove).
func (t tool) txn(c *config, verb string, specs []string) []string {
	a := slices.Concat(t.global(c), []string{"-y", verb})
	switch verb {
	case "install", "upgrade":
		if c.allowErasing {
			a = append(a, "--allowerasing")
		}
		if c.downloadOnly {
			a = append(a, "--downloadonly")
			if c.downloadDir != "" {
				a = append(a, t.pick("--downloaddir=", "--setopt=destdir=")+c.downloadDir)
			}
		}
		if verb == "upgrade" {
			a = append(a, t.advisories(c)...)
		}
	case "remove":
		// dnf removes the dependencies nothing else needs only when autoremove is on.
		if !c.autoremove {
			a = append(a, "--setopt=clean_requirements_on_remove=False")
		}
	}
	if len(specs) > 0 {
		a = append(a, "--")
		a = append(a, specs...)
	}
	return a
}

func (t tool) advisories(c *config) []string {
	var a []string
	if c.security {
		a = append(a, "--security")
	}
	if c.bugfix {
		a = append(a, "--bugfix")
	}
	return a
}

// waitLock waits up to lockTimeout seconds while another process holds a dnf 4 lock. dnf 4 itself
// waits for ever, so the wait is bounded here, before dnf starts. dnf5 has no such setting.
func waitLock(s System, t tool, c *config) error {
	if t.dnf5 || s.LockHolder == nil {
		return nil
	}
	for waited := 0; ; waited++ {
		pid := s.LockHolder(c.installRoot)
		if pid == 0 {
			return nil
		}
		if waited >= c.lockTimeout {
			return fmt.Errorf("process %d still holds the dnf lock after lockTimeout (%d seconds)", pid, c.lockTimeout)
		}
		if waited == 0 {
			task.Log("Waiting up to %d seconds for process %d to release the dnf lock", c.lockTimeout, pid)
		}
		s.Sleep(time.Second)
	}
}
