// SPDX-License-Identifier: Apache-2.0

package main

import (
	"errors"
	"fmt"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strings"

	"minzo.dev/plugins/internal/task"
)

// options are the task's inputs, all checked before anything runs.
type options struct {
	specs            []spec
	deb              string // absolute path of a local file, or a URL
	debURL           bool
	state            string // present, absent, latest, build-dep or fixed
	updateCache      bool
	cacheValidTime   int // seconds; 0 means always update
	retries          int
	retryMaxDelay    int    // seconds
	recommends       string // "yes", "no", or "" for apt's own setting
	purge            bool
	autoremove       bool
	autoclean        bool
	clean            bool
	upgrade          string // "", "yes", "safe", "full" or "dist"
	release          string
	allowDowngrade   bool
	allowHeld        bool
	allowUnauth      bool
	force            bool
	dpkgOptions      []string
	onlyUpgrade      bool
	policyRcD        int // -1 when not set
	lockTimeout      int
	failOnAutoremove bool
	diff             bool
}

// spec is one entry of the name input: name[:arch], then optionally =version or >=version.
type spec struct {
	raw, name, arch, op, version string
	glob                         bool // name is a pattern
}

var (
	// namePattern is a package name, which may hold the pattern signs * ? [ ].
	namePattern = regexp.MustCompile(`^[A-Za-z0-9*?\[][A-Za-z0-9.+*?\[\]-]*$`)
	archPattern = regexp.MustCompile(`^[a-z0-9][a-z0-9-]*$`)
	// versionPattern is a Debian version, which may hold * and ? to match several.
	versionPattern = regexp.MustCompile(`^[0-9*?][A-Za-z0-9.+~:*?-]*$`)
	// releasePattern is a release name, code name or version for -t, such as trixie-backports.
	releasePattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9.+~_/-]*$`)
	// dpkgOption is one dpkg option without its leading --, such as force-confold or path-exclude=/usr/share/doc/*.
	dpkgOption = regexp.MustCompile(`^[a-z][a-z0-9-]*(=[A-Za-z0-9._/*?+,:@-]+)?$`)
)

func parseSpec(s string) (spec, error) {
	sp := spec{raw: s}
	rest := s
	if i := strings.Index(s, ">="); i >= 0 {
		sp.op, sp.version, rest = ">=", s[i+2:], s[:i]
	} else if i := strings.IndexByte(s, '='); i >= 0 {
		sp.op, sp.version, rest = "=", s[i+1:], s[:i]
	}
	sp.name, sp.arch, _ = strings.Cut(rest, ":")
	bad := func(why string) (spec, error) { return spec{}, fmt.Errorf("the input name has %q: %s", s, why) }
	if !namePattern.MatchString(sp.name) {
		return bad("not a package name")
	}
	// apt-get reads a word that ends in - as "remove this package", whichever command it is given.
	if strings.HasSuffix(s, "-") {
		return bad("it ends in -, which apt-get reads as an order to remove the package")
	}
	if strings.Contains(rest, ":") && !archPattern.MatchString(sp.arch) {
		return bad("not an architecture after the colon")
	}
	if sp.op != "" && !versionPattern.MatchString(sp.version) {
		return bad("not a package version after " + sp.op)
	}
	if sp.op == ">=" && strings.ContainsAny(sp.version, "*?") {
		return bad("a version pattern works only with =")
	}
	if sp.glob = strings.ContainsAny(sp.name, "*?["); sp.glob {
		if _, err := path.Match(sp.name, ""); err != nil {
			return bad("not a valid name pattern")
		}
		if sp.op != "" {
			return bad("a name pattern cannot have a version")
		}
	}
	return sp, nil
}

// target is the spec as apt-get takes it, with the version given, or none.
func (sp spec) target(version string) string {
	t := sp.name
	if sp.arch != "" {
		t += ":" + sp.arch
	}
	if version != "" {
		t += "=" + version
	}
	return t
}

// intInput reads an integer input in [lo, hi], def when empty.
func intInput(name string, def, lo, hi int) (int, error) {
	n, err := task.Int(name, def)
	if err != nil {
		return 0, err
	}
	if n < lo || n > hi {
		return 0, fmt.Errorf("the input %s is %d, not between %d and %d", name, n, lo, hi)
	}
	return n, nil
}

// oneLine fails when the input holds a line break or another control character.
func oneLine(name, v string) error {
	if strings.ContainsFunc(v, func(r rune) bool { return r < 0x20 || r == 0x7f }) {
		return fmt.Errorf("the input %s must be one line without control characters", name)
	}
	return nil
}

func readOptions() (options, error) {
	o := options{policyRcD: -1}
	var err error
	bools := []struct {
		name string
		dst  *bool
	}{
		{"updateCache", &o.updateCache}, {"purge", &o.purge}, {"autoremove", &o.autoremove}, {"autoclean", &o.autoclean},
		{"clean", &o.clean}, {"allowDowngrade", &o.allowDowngrade}, {"allowChangeHeldPackages", &o.allowHeld},
		{"allowUnauthenticated", &o.allowUnauth}, {"force", &o.force}, {"onlyUpgrade", &o.onlyUpgrade},
		{"failOnAutoremove", &o.failOnAutoremove}, {"diff", &o.diff},
	}
	for _, b := range bools {
		if *b.dst, _, err = task.Bool(b.name); err != nil {
			return o, err
		}
	}
	rec, recSet, err := task.Bool("installRecommends")
	if err != nil {
		return o, err
	}
	if recSet {
		o.recommends = map[bool]string{true: "yes", false: "no"}[rec]
	}

	if o.state, err = task.Choice("state", "present", "absent", "latest", "build-dep", "fixed"); err != nil {
		return o, err
	}
	if o.state == "" {
		o.state = "present"
	}
	if o.upgrade, err = task.Choice("upgrade", "no", "yes", "safe", "full", "dist"); err != nil {
		return o, err
	}
	if o.upgrade == "no" {
		o.upgrade = ""
	}
	if o.cacheValidTime, err = intInput("cacheValidTime", 0, 0, 10*365*24*3600); err != nil {
		return o, err
	}
	if o.cacheValidTime > 0 {
		o.updateCache = true // a validity time asks for an update when the lists are older
	}
	if o.retries, err = intInput("updateCacheRetries", 5, 1, 100); err != nil {
		return o, err
	}
	if o.retryMaxDelay, err = intInput("updateCacheRetryMaxDelay", 12, 0, 3600); err != nil {
		return o, err
	}
	if o.lockTimeout, err = intInput("lockTimeout", 60, 0, 24*3600); err != nil {
		return o, err
	}
	if task.Input("policyRcD") != "" {
		if o.policyRcD, err = intInput("policyRcD", 0, 0, 255); err != nil {
			return o, err
		}
	}

	o.release = task.Input("defaultRelease")
	if o.release != "" && !releasePattern.MatchString(o.release) {
		return o, fmt.Errorf("the input defaultRelease is %q, not a release name such as stable or trixie-backports", o.release)
	}
	if v := task.Input("dpkgOptions"); v != "" {
		if err := oneLine("dpkgOptions", v); err != nil {
			return o, err
		}
	}
	o.dpkgOptions = task.List("dpkgOptions")
	if task.Input("dpkgOptions") == "" {
		o.dpkgOptions = []string{"force-confdef", "force-confold"}
	}
	for _, d := range o.dpkgOptions {
		if !dpkgOption.MatchString(d) {
			return o, fmt.Errorf("the input dpkgOptions has %q, not a dpkg option such as force-confold (written without --)", d)
		}
	}

	for _, s := range task.List("name") {
		sp, err := parseSpec(s)
		if err != nil {
			return o, err
		}
		if sp.op == "=" && o.state == "latest" {
			return o, fmt.Errorf("the input name has %q: a version pinned with = cannot go with state latest", s)
		}
		if o.state == "build-dep" && (sp.op != "" || sp.arch != "") {
			return o, fmt.Errorf("the input name has %q: build-dep takes plain package names", s)
		}
		o.specs = append(o.specs, sp)
	}

	if o.deb = task.Input("deb"); o.deb != "" {
		if err := checkDeb(&o); err != nil {
			return o, err
		}
	}

	// The same pairs the module refuses, and what is needed to do anything at all.
	switch {
	case o.deb != "" && len(o.specs) > 0:
		return o, errors.New("the inputs deb and name cannot be used together")
	case o.deb != "" && o.upgrade != "":
		return o, errors.New("the inputs deb and upgrade cannot be used together")
	case len(o.specs) > 0 && o.upgrade != "":
		return o, errors.New("the inputs name and upgrade cannot be used together")
	case o.deb != "" && o.state != "present":
		return o, fmt.Errorf("the input deb works only with state present, not %s", o.state)
	case o.state == "build-dep" && len(o.specs) == 0:
		return o, errors.New("the input name is required with state build-dep")
	case o.failOnAutoremove && o.state == "absent":
		return o, errors.New("the input failOnAutoremove cannot go with state absent, which removes packages")
	case o.failOnAutoremove && o.autoremove:
		return o, errors.New("the inputs failOnAutoremove and autoremove cannot both be true")
	case len(o.specs) == 0 && o.deb == "" && o.upgrade == "" && !o.updateCache && !o.autoremove && !o.autoclean &&
		!o.clean && o.state != "fixed":
		return o, errors.New("nothing to do: give name, deb, upgrade, updateCache, autoremove, autoclean or clean")
	}
	return o, nil
}

// checkDeb checks the deb input: an https URL, or a .deb file that exists, made absolute.
// A plain http URL is refused: apt installs the downloaded file without a signature check.
func checkDeb(o *options) error {
	if err := oneLine("deb", o.deb); err != nil {
		return err
	}
	if strings.Contains(o.deb, "://") {
		u, err := url.Parse(o.deb)
		if err == nil && u.Scheme == "http" {
			return errors.New("the input deb is a plain http URL, and apt installs the file without a signature check: give an https URL, or download the file first with LinuxGetUrl and a checksum and give its path")
		}
		if err != nil || u.Scheme != "https" || u.Host == "" {
			return errors.New("the input deb is not an https URL")
		}
		o.debURL = true
		return nil
	}
	if !strings.HasSuffix(o.deb, ".deb") {
		return fmt.Errorf("the input deb is %q, not a .deb file", o.deb)
	}
	abs, err := filepath.Abs(o.deb)
	if err != nil {
		return fmt.Errorf("the input deb: %w", err)
	}
	fi, err := os.Stat(abs)
	switch {
	case err != nil:
		return fmt.Errorf("the input deb: %w", err)
	case !fi.Mode().IsRegular():
		return fmt.Errorf("the input deb: %s is not a file", abs)
	}
	o.deb = abs
	return nil
}
