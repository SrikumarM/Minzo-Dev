// SPDX-License-Identifier: Apache-2.0

package dnfcore

import (
	"errors"
	"fmt"
	"net/url"
	"os"
	"path"
	"regexp"
	"strings"

	"minzo.dev/plugins/internal/task"
)

// kind is the form a package spec takes; each form is checked against the machine in its own way.
type kind int

const (
	kindName    kind = iota // a name, name-version, name.arch or a glob of them
	kindCompare             // "name >= version" and the other comparisons
	kindPath                // an absolute path of a file that a package provides, such as /usr/bin/cowsay
	kindLocal               // an .rpm file on this machine
	kindURL                 // an .rpm file to download
	kindGroup               // @group or @^environment
	kindModule              // @module:stream/profile (dnf 4 only)
	kindAll                 // * with state latest: every installed package
)

// spec is one entry of the name input.
type spec struct {
	text string // as dnf gets it
	kind kind
	// For kindCompare: the name, operator and version.
	name, op, version string
	file              string // kindLocal and kindURL: the .rpm file on this machine, set once downloaded
}

// config is every input, read and checked.
type config struct {
	specs                                     []spec
	list                                      string
	state                                     string // present, absent or latest
	enableRepo, disableRepo, exclude          []string
	enablePlugin, disablePlugin               []string
	confFile, installRoot, releaseVer         string
	disableExcludes, downloadDir, backend     string
	autoremove, skipBroken, updateCache       bool
	updateOnly, security, bugfix              bool
	disableGPG, allowDowngrade, downloadOnly  bool
	allowErasing, cacheOnly, diff             bool
	installWeakDeps, sslVerify, validateCerts bool
	best                                      *bool // nil: the machine's setting
	lockTimeout                               int
}

var (
	// plainSpec is a name with an optional version, release, epoch, architecture or glob.
	plainSpec = regexp.MustCompile(`^[A-Za-z0-9_*?][A-Za-z0-9._+:~^*?-]*$`)
	// compareSpec is a name, a comparison operator and a version, spaces around the operator optional.
	compareSpec = regexp.MustCompile(`^([A-Za-z0-9_][A-Za-z0-9._+-]*) *(<=|>=|=|<|>) *([A-Za-z0-9._+:~^-]+)$`)
	groupSpec   = regexp.MustCompile(`^@\^?[A-Za-z0-9_][A-Za-z0-9 ._+-]*$`)
	moduleSpec  = regexp.MustCompile(`^@[A-Za-z0-9_][A-Za-z0-9._+-]*(:[A-Za-z0-9._+-]+)?(/[A-Za-z0-9._+-]+)?$`)
	filePath    = regexp.MustCompile(`^/[A-Za-z0-9._+@:~/-]*$`)
	repoID      = regexp.MustCompile(`^[A-Za-z0-9_*?][A-Za-z0-9_.:*?-]*$`)
	pluginName  = regexp.MustCompile(`^[A-Za-z0-9_*?][A-Za-z0-9_.*?-]*$`)
	releaseVer  = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]*$`)
	urlPath     = regexp.MustCompile(`^[A-Za-z0-9._+~%/-]+$`)
)

// readConfig reads and checks every input before anything runs; backends says whether the task has
// the useBackend input.
func readConfig(backends bool) (*config, error) {
	c := &config{}
	var err error
	bools := []struct {
		name string
		v    *bool
		def  bool
	}{
		{"autoremove", &c.autoremove, false}, {"skipBroken", &c.skipBroken, false}, {"updateCache", &c.updateCache, false},
		{"updateOnly", &c.updateOnly, false}, {"security", &c.security, false}, {"bugfix", &c.bugfix, false},
		{"disableGpgCheck", &c.disableGPG, false}, {"allowDowngrade", &c.allowDowngrade, false},
		{"downloadOnly", &c.downloadOnly, false}, {"allowerasing", &c.allowErasing, false},
		{"cacheonly", &c.cacheOnly, false}, {"diff", &c.diff, false},
		{"installWeakDeps", &c.installWeakDeps, true}, {"sslverify", &c.sslVerify, true}, {"validateCerts", &c.validateCerts, true},
	}
	for _, b := range bools {
		v, set, err := task.Bool(b.name)
		if err != nil {
			return nil, err
		}
		*b.v = b.def
		if set {
			*b.v = v
		}
	}
	best, bestSet, err := task.Bool("best")
	if err != nil {
		return nil, err
	}
	nobest, nobestSet, err := task.Bool("nobest")
	if err != nil {
		return nil, err
	}
	switch {
	case bestSet && nobestSet && best == nobest:
		return nil, fmt.Errorf("the inputs best and nobest say opposite things: set only one of them")
	case bestSet:
		c.best = &best
	case nobestSet:
		v := !nobest
		c.best = &v
	}

	state, err := task.Choice("state", "present", "installed", "latest", "absent", "removed")
	if err != nil {
		return nil, err
	}
	switch state {
	case "installed":
		state = "present"
	case "removed":
		state = "absent"
	case "":
		state = "present"
		if c.autoremove {
			state = "absent"
		}
	}
	c.state = state

	if backends {
		if c.backend, err = task.Choice("useBackend", "auto", "dnf", "dnf4", "dnf5", "yum", "yum4"); err != nil {
			return nil, err
		}
	}
	if c.lockTimeout, err = task.Int("lockTimeout", 30); err != nil {
		return nil, err
	}
	if c.lockTimeout < 0 || c.lockTimeout > 86400 {
		return nil, fmt.Errorf("the input lockTimeout is %d, not between 0 and 86400 seconds", c.lockTimeout)
	}

	for _, l := range []struct {
		name  string
		to    *[]string
		check *regexp.Regexp
	}{
		{"enablerepo", &c.enableRepo, repoID}, {"disablerepo", &c.disableRepo, repoID},
		{"enablePlugin", &c.enablePlugin, pluginName}, {"disablePlugin", &c.disablePlugin, pluginName},
		{"exclude", &c.exclude, plainSpec},
	} {
		for _, v := range task.List(l.name) {
			if len(v) > 256 || !l.check.MatchString(v) {
				return nil, fmt.Errorf("the input %s holds %q, which is not a valid id or pattern", l.name, v)
			}
			*l.to = append(*l.to, v)
		}
	}
	if v := task.Input("disableExcludes"); v != "" {
		if len(v) > 256 || !repoID.MatchString(v) || strings.ContainsAny(v, "*?") {
			return nil, fmt.Errorf("the input disableExcludes is %q: give all, main or one repository id", v)
		}
		c.disableExcludes = v
	}
	if v := task.Input("releasever"); v != "" {
		if len(v) > 64 || !releaseVer.MatchString(v) {
			return nil, fmt.Errorf("the input releasever is %q, which is not a release version such as 41 or 9.4", v)
		}
		c.releaseVer = v
	}
	if c.installRoot, err = absPath("installroot", true, false); err != nil {
		return nil, err
	}
	if c.installRoot == "" {
		c.installRoot = "/"
	}
	if c.confFile, err = absPath("confFile", false, true); err != nil {
		return nil, err
	}
	if c.downloadDir, err = absPath("downloadDir", false, false); err != nil {
		return nil, err
	}

	names := task.List("name")
	c.list = task.Input("list")
	switch {
	case c.list != "" && len(names) > 0:
		return nil, errors.New("the inputs name and list cannot be used together: list only reads")
	case c.list != "":
		if strings.ContainsAny(c.list, "\r\n") {
			return nil, fmt.Errorf("the input list is %q, which is not one line", c.list)
		}
		switch strings.ToLower(c.list) {
		case "installed", "updates", "upgrades", "available", "repos":
			c.list = strings.ToLower(c.list)
		default:
			if len(c.list) > 1024 || !plainSpec.MatchString(c.list) {
				return nil, fmt.Errorf("the input list is %q: give installed, updates, available, repos or a package name", c.list)
			}
		}
	case len(names) == 0 && !c.autoremove && !c.updateCache:
		return nil, errors.New("the input name is required (or set list, autoremove or updateCache)")
	}
	for _, n := range names {
		s, err := parseSpec(n)
		if err != nil {
			return nil, err
		}
		c.specs = append(c.specs, s)
	}

	// Inputs that only mean something with another one.
	switch {
	case c.autoremove && c.state != "absent":
		return nil, fmt.Errorf("the input autoremove goes with state absent or alone, not with state %s", c.state)
	case c.updateCache && c.cacheOnly:
		return nil, errors.New("the inputs updateCache and cacheonly cannot be used together")
	case c.downloadDir != "" && !c.downloadOnly:
		return nil, errors.New("the input downloadDir is only used with downloadOnly")
	case c.downloadOnly && c.state == "absent":
		return nil, errors.New("the input downloadOnly goes with state present or latest, not absent")
	case c.list == "" && c.state != "latest" && (c.security || c.bugfix || c.updateOnly):
		return nil, fmt.Errorf("the inputs security, bugfix and updateOnly go with state latest, not %s", c.state)
	}
	for _, s := range c.specs {
		if s.kind == kindAll && (c.state != "latest" || len(c.specs) > 1) {
			return nil, errors.New("the input name * means every installed package: it goes alone, with state latest")
		}
	}
	return c, nil
}

// absPath reads a path input: absolute, clean, no "..", not the root itself unless root is allowed,
// and an existing regular file when file is set or an existing folder for installroot.
func absPath(name string, root, file bool) (string, error) {
	p := task.Input(name)
	if p == "" {
		return "", nil
	}
	bad := func(why string) error { return fmt.Errorf("the input %s is %q: %s", name, p, why) }
	switch {
	case len(p) > 4096 || !filePath.MatchString(p):
		return "", bad("give an absolute path of letters, digits and . _ + @ : ~ / -")
	case path.Clean(p) != p || strings.Contains(p, "/../") || strings.HasSuffix(p, "/.."):
		return "", bad("give a clean path, without .. or a trailing /")
	case p == "/" && !root:
		return "", bad("the root folder is not a valid value here")
	}
	if p == "/" {
		return "", nil
	}
	fi, err := os.Stat(p)
	switch {
	case file && err != nil:
		return "", bad("the file does not exist")
	case file && !fi.Mode().IsRegular():
		return "", bad("not a regular file")
	case root && (err != nil || !fi.IsDir()):
		return "", bad("the folder does not exist")
	}
	return p, nil
}

// parseSpec reads one package spec and tells its form. Nothing in a spec can start an option or reach
// a shell: the allowed bytes leave out quotes, ;, |, &, $, backticks and line breaks.
func parseSpec(n string) (spec, error) {
	bad := func(why string) error { return fmt.Errorf("the input name holds %q, %s", n, why) }
	if len(n) > 1024 {
		return spec{}, bad("which is too long")
	}
	switch {
	case n == "*":
		return spec{text: n, kind: kindAll}, nil
	case strings.HasPrefix(n, "@"):
		if strings.ContainsAny(n, ":/") {
			if !moduleSpec.MatchString(n) {
				return spec{}, bad("which is not a module spec such as @nodejs:20/common")
			}
			return spec{text: n, kind: kindModule}, nil
		}
		if !groupSpec.MatchString(n) || strings.Contains(n, "  ") || strings.HasSuffix(n, " ") {
			return spec{}, bad("which is not a group name such as @Development Tools")
		}
		return spec{text: n, kind: kindGroup}, nil
	case len(n) >= 7 && strings.EqualFold(n[:7], "http://"):
		// The task installs a downloaded .rpm without a signature check, so plain http could swap it on the way.
		return spec{}, bad("a plain http URL, and the file it names is installed without a signature check: give an https URL, or download the file first with LinuxGetUrl and a checksum and give its path")
	case strings.HasPrefix(n, "https://"):
		u, err := url.Parse(n)
		if err != nil || strings.ContainsAny(n, " \t") || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || !urlPath.MatchString(u.EscapedPath()) ||
			!strings.HasSuffix(u.Path, ".rpm") || strings.ContainsAny(u.Host, "@ ") {
			return spec{}, bad("which is not an https URL of an .rpm file, without a query or a user")
		}
		return spec{text: n, kind: kindURL}, nil
	case strings.Contains(n, "://"):
		return spec{}, bad("a URL this task cannot download: use https")
	case strings.HasPrefix(n, "/"):
		if !filePath.MatchString(n) || path.Clean(n) != n || n == "/" {
			return spec{}, bad("which is not a clean absolute path")
		}
		if strings.HasSuffix(n, ".rpm") {
			fi, err := os.Stat(n)
			if err != nil || !fi.Mode().IsRegular() {
				return spec{}, bad("an .rpm file that does not exist on this machine")
			}
			return spec{text: n, kind: kindLocal, file: n}, nil
		}
		return spec{text: n, kind: kindPath}, nil
	}
	if m := compareSpec.FindStringSubmatch(n); m != nil {
		if _, ok := parseEVR(m[3]); !ok {
			return spec{}, bad("whose version is not valid")
		}
		return spec{text: m[1] + " " + m[2] + " " + m[3], kind: kindCompare, name: m[1], op: m[2], version: m[3]}, nil
	}
	if !plainSpec.MatchString(n) {
		return spec{}, bad("which is not a package name, name-version, group, path or URL")
	}
	return spec{text: n, kind: kindName}, nil
}
