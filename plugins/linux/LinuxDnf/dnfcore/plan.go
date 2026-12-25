// SPDX-License-Identifier: Apache-2.0

package dnfcore

import (
	"fmt"
	"slices"
	"strings"

	"minzo.dev/plugins/internal/task"
)

// op is one planned change: the dnf command it goes into, the spec it passes ("" for every package),
// and how it reads in the log, the results output and the diff.
type op struct {
	verb, spec, label, what string
	before, after           string
}

type planner struct {
	s   System
	t   tool
	c   *config
	r   *task.Run
	ops []op
	// check holds installed package names whose updates check-update decides, with state latest.
	check []string
	all   bool // state latest with *
}

// arches are the architecture suffixes a spec may end with (curl.x86_64).
var arches = []string{"x86_64", "noarch", "i686", "i386", "aarch64", "ppc64le", "s390x", "armv7hl", "riscv64", "src"}

func (p *planner) add(o op) { p.ops = append(p.ops, o) }

func (p *planner) install(sp spec, what, before string, downgrade bool) {
	label, after := "Installed", "installed"
	switch {
	case p.c.downloadOnly:
		label, after = "Downloaded", "downloaded, not installed"
	case downgrade:
		label, after = "Downgraded", "installed in the version asked for"
	case before != "not installed":
		label, after = "Upgraded", "installed in the version asked for"
	}
	file := sp.text
	if sp.file != "" {
		file = sp.file
	}
	p.add(op{verb: "install", spec: file, label: label, what: what, before: before, after: after})
}

func (p *planner) plan() error {
	for _, sp := range p.c.specs {
		var err error
		switch p.c.state {
		case "absent":
			err = p.absent(sp)
		default:
			err = p.present(sp)
		}
		if err != nil {
			return err
		}
	}
	if p.c.state == "latest" && (len(p.check) > 0 || p.all) {
		if err := p.updates(); err != nil {
			return err
		}
	}
	if p.c.autoremove {
		out, err := p.dnfQuery("repoquery", "--unneeded", "--queryformat=%{name}\n")
		if err != nil {
			return err
		}
		for _, n := range uniqueLines(out) {
			p.add(op{verb: "autoremove", label: "Removed", what: n, before: "installed, needed by nothing", after: "not installed"})
		}
	}
	return nil
}

// present plans one spec for state present or latest.
func (p *planner) present(sp spec) error {
	latest := p.c.state == "latest"
	missing := func(before string) {
		if latest && p.c.updateOnly && before == "not installed" {
			task.Log("%s is not installed; updateOnly leaves it so", sp.text)
			return
		}
		p.install(sp, sp.text, before, false)
	}
	switch sp.kind {
	case kindAll:
		p.all = true
		return nil
	case kindGroup, kindModule:
		ok, err := p.groupInstalled(sp)
		if err != nil || !ok {
			if err == nil {
				missing("not installed")
			}
			return err
		}
		if latest {
			return p.groupUpgrade(sp)
		}
		return nil
	case kindLocal, kindURL:
		return p.file(sp, missing)
	case kindCompare:
		evrs, err := p.evrs(sp.name)
		if err != nil {
			return err
		}
		want, _ := parseEVR(sp.version)
		if slices.ContainsFunc(evrs, func(e evr) bool { return satisfies(compareEVR(e, want), sp.op) }) {
			if latest && (sp.op == ">" || sp.op == ">=") {
				p.check = append(p.check, sp.name)
			}
			return nil
		}
		return p.versioned(sp, sp.text, evrs, want, missing)
	}
	// A name, a glob or a path: the installed packages it names.
	names, err := p.owners(sp, true)
	if err != nil {
		return err
	}
	if len(names) > 0 {
		if latest && !p.pinned(sp, names) {
			p.check = append(p.check, names...)
		}
		return nil
	}
	if sp.kind == kindName && !strings.ContainsAny(sp.text, "*?") {
		// name-version that is not installed: is another version of the name installed?
		for _, cand := range splits(sp.text) {
			evrs, err := p.evrs(cand[0])
			if err != nil {
				return err
			}
			if len(evrs) > 0 {
				want, _ := parseEVR(cand[1])
				return p.versioned(sp, sp.text, evrs, want, missing)
			}
		}
	}
	missing("not installed")
	return nil
}

// versioned plans a spec that asks for a version when other versions are installed (or none).
func (p *planner) versioned(sp spec, what string, evrs []evr, want evr, missing func(string)) error {
	if len(evrs) == 0 {
		missing("not installed")
		return nil
	}
	have := evrList(evrs)
	if slices.ContainsFunc(evrs, func(e evr) bool { return compareEVR(e, want) > 0 }) {
		if !p.c.allowDowngrade {
			task.Log("%s: a newer version is installed (%s); allowDowngrade is off, so it stays", what, have)
			return nil
		}
		p.install(sp, what, "installed "+have, true)
		return nil
	}
	p.install(sp, what, "installed "+have, false)
	return nil
}

// file plans an .rpm file: installed when its exact package is.
func (p *planner) file(sp spec, missing func(string)) error {
	name, e, arch, err := p.fileNEVRA(sp.file)
	if err != nil {
		return err
	}
	ok, err := p.rpmOK("-q", "--", nevra(name, e, arch))
	if err != nil || ok {
		return err
	}
	evrs, err := p.evrs(name)
	if err != nil {
		return err
	}
	return p.versioned(sp, sp.text, evrs, e, missing)
}

// absent plans one spec for state absent. Only real package names count, not what a package provides,
// so asking to remove webserver does not remove httpd.
func (p *planner) absent(sp spec) error {
	remove := func(what, spec string) {
		p.add(op{verb: "remove", spec: spec, label: "Removed", what: what, before: "installed", after: "not installed"})
	}
	switch sp.kind {
	case kindGroup, kindModule:
		ok, err := p.groupInstalled(sp)
		if ok {
			remove(sp.text, sp.text)
		}
		return err
	case kindLocal, kindURL:
		name, e, arch, err := p.fileNEVRA(sp.file)
		if err != nil {
			return err
		}
		n := nevra(name, e, arch)
		ok, err := p.rpmOK("-q", "--", n)
		if ok {
			remove(sp.text, n)
		}
		return err
	case kindCompare:
		evrs, err := p.evrs(sp.name)
		if err != nil {
			return err
		}
		want, _ := parseEVR(sp.version)
		// Each matching version by itself: kernel < 6.0 must not remove the kernels of 6.0 and later.
		for _, e := range evrs {
			if satisfies(compareEVR(e, want), sp.op) {
				nvr := sp.name + "-" + e.version + "-" + e.release
				remove(nvr, nvr)
			}
		}
		return nil
	}
	names, err := p.owners(sp, false)
	if err != nil {
		return err
	}
	switch {
	case len(names) == 0:
	case sp.kind == kindPath:
		for _, n := range names {
			remove(n, n)
		}
	default:
		remove(sp.text, sp.text)
	}
	return nil
}

// pinned tells whether a spec that matched installed packages asks for a version (curl-8.6.0), which
// state latest must not upgrade past.
func (p *planner) pinned(sp spec, names []string) bool {
	if sp.kind != kindName || strings.ContainsAny(sp.text, "*?") || slices.Contains(names, stripArch(sp.text)) {
		return false
	}
	return slices.ContainsFunc(splits(sp.text), func(c [2]string) bool { return slices.Contains(names, c[0]) })
}

// updates asks dnf which of p.check (or, with *, which installed packages) have an update.
func (p *planner) updates() error {
	names := uniq(p.check)
	args := slices.Concat([]string{p.t.pick("check-update", "check-upgrade")}, p.t.advisories(p.c))
	if !p.all {
		args = append(append(args, "--"), names...)
	}
	out, code, err := p.s.Query(p.t.prog, slices.Concat(p.t.global(p.c), []string{"-q"}, args)...)
	switch code {
	case 0:
		return nil
	case 100: // updates exist
	default:
		return err
	}
	// Lines of name.arch, version and repository, which dnf may wrap; every word is tried as name.arch.
	var found []string
	for _, w := range strings.Fields(out) {
		i := strings.LastIndexByte(w, '.')
		if i <= 0 || !slices.Contains(arches, w[i+1:]) {
			continue
		}
		if n := w[:i]; (p.all || slices.Contains(names, n)) && !slices.Contains(found, n) {
			found = append(found, n)
		}
	}
	if p.all {
		if len(found) == 0 {
			found = []string{"every package with an update"}
		}
		p.add(op{verb: "upgrade", label: "Upgraded", what: strings.Join(found, " "), before: "installed, updates available", after: "upgraded"})
		return nil
	}
	for _, n := range found {
		label := "Upgraded"
		if p.c.downloadOnly {
			label = "Downloaded"
		}
		p.add(op{verb: "upgrade", spec: n, label: label, what: n, before: "installed, an update is available", after: "upgraded"})
	}
	return nil
}

// groupUpgrade asks dnf, without changing anything, whether upgrading an installed group would.
// That needs root; without it a check assumes it would.
func (p *planner) groupUpgrade(sp spec) error {
	o := op{verb: "upgrade", spec: sp.text, label: "Upgraded", what: sp.text, before: "installed", after: "upgraded"}
	if !p.s.Root {
		// A check reports that it would; a real run fails on root before anything runs.
		if p.r.CheckOnly {
			task.Warning(fmt.Sprintf("Without root dnf cannot tell whether upgrading %s changes anything; reporting that it would", sp.text))
		}
		p.add(o)
		return nil
	}
	args := slices.Concat(p.t.global(p.c), []string{"--assumeno", "upgrade"}, p.t.advisories(p.c), []string{"--", sp.text})
	out, code, err := p.s.Query(p.t.prog, args...)
	switch {
	case code == 0:
		return nil
	case strings.Contains(strings.ToLower(out), "aborted") || err != nil && strings.Contains(strings.ToLower(err.Error()), "aborted"):
		p.add(o)
		return nil
	}
	return err
}

func satisfies(cmp int, op string) bool {
	switch op {
	case "<":
		return cmp < 0
	case "<=":
		return cmp <= 0
	case ">":
		return cmp > 0
	case ">=":
		return cmp >= 0
	}
	return cmp == 0
}

// splits returns the ways a spec can be name-version or name-version-release, after any .arch:
// pairs of name and version, the version starting with a digit.
func splits(s string) [][2]string {
	s = stripArch(s)
	var out [][2]string
	for i, cut := len(s), 0; cut < 2; cut++ {
		i = strings.LastIndexByte(s[:i], '-')
		if i <= 0 {
			break
		}
		if v := s[i+1:]; v != "" && isDigit(v[0]) && plainSpec.MatchString(s[:i]) {
			if _, ok := parseEVR(v); ok {
				out = append(out, [2]string{s[:i], v})
			}
		}
	}
	return out
}

func stripArch(s string) string {
	if i := strings.LastIndexByte(s, '.'); i > 0 && slices.Contains(arches, s[i+1:]) {
		return s[:i]
	}
	return s
}

func nevra(name string, e evr, arch string) string {
	return name + "-" + e.version + "-" + e.release + "." + arch
}

func evrList(evrs []evr) string {
	var s []string
	for _, e := range evrs {
		v := e.version + "-" + e.release
		if e.epoch != 0 {
			v = fmt.Sprintf("%d:%s", e.epoch, v)
		}
		s = append(s, v)
	}
	return strings.Join(s, ", ")
}

func uniq(s []string) []string {
	var out []string
	for _, v := range s {
		if !slices.Contains(out, v) {
			out = append(out, v)
		}
	}
	return out
}

func uniqueLines(out string) []string {
	var s []string
	for _, l := range strings.Split(out, "\n") {
		if l = strings.TrimSpace(l); l != "" {
			s = append(s, l)
		}
	}
	return uniq(s)
}
