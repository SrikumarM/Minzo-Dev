// SPDX-License-Identifier: Apache-2.0

package dnfcore

import (
	"fmt"
	"slices"
	"strconv"
	"strings"

	"minzo.dev/plugins/internal/infoout"
)

// rpm runs an rpm query in the install root. Exit code 1 means "not installed" or "nothing provides
// it", which is an answer, not an error; rpm writes that answer to stdout, so the output is dropped.
func (p *planner) rpm(args ...string) (string, bool, error) {
	if p.c.installRoot != "/" {
		args = append([]string{"--root", p.c.installRoot}, args...)
	}
	out, code, err := p.s.Query("rpm", args...)
	switch code {
	case 0:
		return out, true, nil
	case 1:
		return "", false, nil
	}
	if err == nil {
		err = fmt.Errorf("rpm %s: exit code %d", strings.Join(args, " "), code)
	}
	return "", false, err
}

func (p *planner) rpmOK(args ...string) (bool, error) {
	_, ok, err := p.rpm(args...)
	return ok, err
}

func (p *planner) rpmNames(args ...string) ([]string, error) {
	out, _, err := p.rpm(args...)
	return uniqueLines(out), err
}

// owners returns the names of the installed packages a name, glob or path spec stands for. With
// provides, a package that provides the spec counts too (webserver, provided by httpd); a path always
// goes by the package that provides it.
func (p *planner) owners(sp spec, provides bool) ([]string, error) {
	const qf = "%{NAME}\n"
	switch {
	case sp.kind == kindPath:
		return p.rpmNames("-q", "--queryformat", qf, "--whatprovides", "--", sp.text)
	case strings.ContainsAny(sp.text, "*?"):
		return p.rpmNames("-qa", "--queryformat", qf, "--", sp.text)
	}
	names, err := p.rpmNames("-q", "--queryformat", qf, "--", sp.text)
	if err != nil || len(names) > 0 || !provides {
		return names, err
	}
	return p.rpmNames("-q", "--queryformat", qf, "--whatprovides", "--", sp.text)
}

// evrs returns the installed versions of the package name, one per installed instance. rpm -q also
// takes name-version, so only the lines of a package called name count: curl-8.6.0 is not a name.
func (p *planner) evrs(name string) ([]evr, error) {
	out, _, err := p.rpm("-q", "--queryformat", "%{NAME}\t%{EPOCHNUM}:%{VERSION}-%{RELEASE}\n", "--", name)
	if err != nil {
		return nil, err
	}
	var evrs []evr
	for _, l := range uniqueLines(out) {
		n, v, _ := strings.Cut(l, "\t")
		if n != name {
			continue
		}
		if e, ok := parseEVR(v); ok {
			evrs = append(evrs, e)
		}
	}
	return evrs, nil
}

// fileNEVRA reads the name, version and architecture of an .rpm file. The file is read where it is,
// outside any install root.
func (p *planner) fileNEVRA(file string) (string, evr, string, error) {
	out, _, err := p.s.Query("rpm", "-qp", "--nosignature", "--queryformat", "%{NAME}\t%{EPOCHNUM}:%{VERSION}-%{RELEASE}\t%{ARCH}\n", "--", file)
	if err != nil {
		return "", evr{}, "", fmt.Errorf("read the package file %s: %w", file, err)
	}
	f := strings.Split(strings.TrimSpace(out), "\t")
	if len(f) == 3 && plainSpec.MatchString(f[0]) && plainSpec.MatchString(f[2]) {
		if e, ok := parseEVR(f[1]); ok && e.release != "" {
			return f[0], e, f[2], nil
		}
	}
	return "", evr{}, "", fmt.Errorf("read the package file %s: rpm gave %q, not a name, version and architecture", file, out)
}

// dnfQuery runs a dnf command that only reads, with the same options a change would get.
func (p *planner) dnfQuery(args ...string) (string, error) {
	out, _, err := p.s.Query(p.t.prog, slices.Concat(p.t.global(p.c), []string{"-q"}, args)...)
	return out, err
}

// groupInstalled tells whether a group, environment (@^name) or module stream (@name:stream/profile)
// is installed, by its id or its name, case ignored.
func (p *planner) groupInstalled(sp spec) (bool, error) {
	want := strings.TrimPrefix(strings.TrimPrefix(sp.text, "@"), "^")
	if sp.kind == kindModule {
		return p.moduleInstalled(want)
	}
	if !p.t.dnf5 {
		// "   Development Tools (development)", under "Installed Groups:" and "Installed Environment Groups:".
		out, err := p.dnfQuery("group", "list", "--installed", "--hidden", "--ids")
		if err != nil {
			return false, err
		}
		for _, l := range strings.Split(out, "\n") {
			l = strings.TrimSpace(l)
			if i := strings.LastIndex(l, " ("); i > 0 && strings.HasSuffix(l, ")") {
				if strings.EqualFold(l[:i], want) || strings.EqualFold(l[i+2:len(l)-1], want) {
					return true, nil
				}
			} else if strings.EqualFold(l, want) {
				return true, nil
			}
		}
		return false, nil
	}
	// A table of id, name and installed (yes or no).
	args, listed := []string{"group", "list", "--installed", "--hidden"}, true
	if strings.HasPrefix(sp.text, "@^") {
		args, listed = []string{"environment", "list"}, false
	}
	out, err := p.dnfQuery(args...)
	if err != nil {
		return false, err
	}
	for _, l := range strings.Split(out, "\n") {
		f := strings.Fields(l)
		if len(f) < 2 || strings.EqualFold(f[0], "ID") {
			continue
		}
		installed, rest := listed, f[1:]
		if last := rest[len(rest)-1]; last == "yes" || last == "no" {
			installed, rest = last == "yes", rest[:len(rest)-1]
		}
		if installed && (strings.EqualFold(f[0], want) || strings.EqualFold(strings.Join(rest, " "), want)) {
			return true, nil
		}
	}
	return false, nil
}

// moduleInstalled reads dnf 4's table of module streams with an installed profile:
// "postgresql  9.6 [e]  client [i], server [d]  summary".
func (p *planner) moduleInstalled(want string) (bool, error) {
	name, profile, _ := strings.Cut(want, "/")
	name, stream, _ := strings.Cut(name, ":")
	out, code, err := p.s.Query(p.t.prog, slices.Concat(p.t.global(p.c), []string{"-q", "module", "list", "--installed", "--", name})...)
	switch {
	case code == 1:
		return false, nil // no stream of it has an installed profile
	case err != nil:
		return false, err
	}
	for _, l := range strings.Split(out, "\n") {
		f := strings.Fields(l)
		if len(f) < 2 || !strings.EqualFold(f[0], name) || stream != "" && f[1] != stream {
			continue
		}
		if profile == "" {
			return true, nil
		}
		// A profile's marks follow it as words of their own: "common [d] [i]," when it is the default too.
		for j := range f {
			if strings.TrimSuffix(f[j], ",") != profile {
				continue
			}
			for k := j + 1; k < len(f) && strings.HasPrefix(f[k], "["); k++ {
				if strings.Contains(f[k], "i]") {
					return true, nil
				}
			}
		}
	}
	return false, nil
}

// pkgInfo is one package of the list output.
type pkgInfo struct {
	Name     string `json:"name"`
	Epoch    string `json:"epoch"`
	Version  string `json:"version"`
	Release  string `json:"release"`
	Arch     string `json:"arch"`
	Repo     string `json:"repo"`
	Yumstate string `json:"yumstate"`
}

type repoInfo struct {
	RepoID string `json:"repoid"`
	Name   string `json:"name"`
	State  string `json:"state"`
}

// listPackages answers the list input; it changes nothing.
func listPackages(s System, t tool, c *config) error {
	p := &planner{s: s, t: t, c: c}
	var result any
	n := 0
	if c.list == "repos" {
		out, err := p.dnfQuery("repolist", "--enabled")
		if err != nil {
			return err
		}
		repos := []repoInfo{}
		for _, l := range strings.Split(out, "\n") {
			f := strings.Fields(l)
			if len(f) == 0 || len(f) > 1 && strings.EqualFold(f[0], "repo") && strings.EqualFold(f[1], "id") {
				continue
			}
			repos = append(repos, repoInfo{RepoID: f[0], Name: strings.Join(f[1:], " "), State: "enabled"})
		}
		result, n = repos, len(repos)
	} else {
		pkgs := []pkgInfo{}
		query := func(state string, args ...string) error {
			// A tab between fields; dnf 4 ends each package with a line break of its own, dnf5 does not.
			out, err := p.dnfQuery(slices.Concat([]string{"repoquery", "--queryformat=%{name}\t%{epoch}\t%{version}\t%{release}\t%{arch}\t%{repoid}\n"}, args)...)
			if err != nil {
				return err
			}
			for _, l := range strings.Split(out, "\n") {
				f := strings.Split(strings.TrimRight(l, "\r"), "\t")
				if len(f) != 6 {
					continue
				}
				if _, err := strconv.Atoi(f[1]); err != nil {
					continue
				}
				pkgs = append(pkgs, pkgInfo{f[0], f[1], f[2], f[3], f[4], f[5], state})
			}
			return nil
		}
		var err error
		switch c.list {
		case "installed":
			err = query("installed", "--installed")
		case "updates", "upgrades":
			err = query("available", "--upgrades")
		case "available":
			err = query("available", "--available")
		default:
			if err = query("installed", "--installed", "--", c.list); err == nil {
				err = query("available", "--available", "--", c.list)
			}
		}
		if err != nil {
			return err
		}
		result, n = pkgs, len(pkgs)
	}
	return infoout.Write("dnf-list", result, map[string]string{"count": strconv.Itoa(n)})
}
