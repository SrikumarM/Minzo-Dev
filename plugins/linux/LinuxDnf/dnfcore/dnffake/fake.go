// SPDX-License-Identifier: Apache-2.0

// Package dnffake is a fake machine with rpm and dnf for the tests of LinuxDnf and LinuxDnf5. Only
// tests import it. It answers the read-only queries from its fields and records every changing call.
package dnffake

import (
	"errors"
	"maps"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"minzo.dev/plugins/linux/LinuxDnf/dnfcore"
)

// Fake is the machine. The zero value has no dnf; set Tools.
type Fake struct {
	// Tools maps a program on PATH to what its --version prints: "4.14.0" or "dnf5 version 5.2.8.1".
	Tools map[string]string
	NoRPM bool
	Root  bool
	// Installed maps a package name to its installed versions, "E:V-R" each; the arch is x86_64.
	Installed map[string][]string
	// Provides maps a capability or a file path to the installed package that provides it.
	Provides map[string]string
	// Updates are package names with an update; Security lists those whose update is a security fix.
	Updates, Security []string
	// Groups are installed groups as "Name|id".
	Groups []string
	// Modules is what dnf 4 module list --installed prints.
	Modules string
	// Unneeded are the packages autoremove would remove.
	Unneeded []string
	// Available are the package names repoquery --available knows.
	Available []string
	// Files maps an .rpm path to "name\tE:V-R\tarch"; URLFiles does the same for a URL, whose download
	// lands in a new file under the download folder.
	Files, URLFiles map[string]string
	// GroupUpgrade says that a group upgrade would change something.
	GroupUpgrade bool
	// Lock are the answers of successive lock checks; when used up, the lock is free.
	Lock []int
	// ExecErr makes every changing call fail.
	ExecErr error
	// QueryErr makes every dnf query other than --version fail with exit code 1.
	QueryErr error

	Calls, Queries []string
	Slept          time.Duration
}

// System is the fake as the task sees it.
func (f *Fake) System() dnfcore.System {
	return dnfcore.System{
		Query: f.query,
		Exec: func(name string, args ...string) error {
			f.Calls = append(f.Calls, name+" "+strings.Join(args, " "))
			return f.ExecErr
		},
		Has: func(name string) bool {
			if name == "rpm" {
				return !f.NoRPM
			}
			_, ok := f.Tools[name]
			return ok
		},
		Root: f.Root,
		LockHolder: func(string) int {
			if len(f.Lock) == 0 {
				return 0
			}
			pid := f.Lock[0]
			f.Lock = f.Lock[1:]
			return pid
		},
		Sleep: func(d time.Duration) { f.Slept += d },
		Download: func(url, dir string, verify bool) (string, error) {
			line, ok := f.URLFiles[url]
			if !ok {
				return "", errors.New("404 Not Found")
			}
			p := filepath.Join(dir, path.Base(url))
			if err := os.WriteFile(p, nil, 0o644); err != nil {
				return "", err
			}
			if f.Files == nil {
				f.Files = map[string]string{}
			}
			f.Files[p] = line
			return p, nil
		},
		TempDir: func() (string, error) { return os.MkdirTemp("", "dnffake-") },
	}
}

func after(args []string, flag string) string {
	if i := slices.Index(args, flag); i >= 0 && i+1 < len(args) {
		return args[i+1]
	}
	return ""
}

func rest(args []string) []string {
	if i := slices.Index(args, "--"); i >= 0 {
		return args[i+1:]
	}
	return nil
}

func (f *Fake) query(name string, args ...string) (string, int, error) {
	f.Queries = append(f.Queries, name+" "+strings.Join(args, " "))
	if len(args) == 1 && args[0] == "--version" {
		return f.Tools[name] + "\n", 0, nil
	}
	if name == "rpm" {
		return f.rpm(args)
	}
	if f.QueryErr != nil {
		return "", 1, f.QueryErr
	}
	var words []string
	for _, a := range args {
		if a == "--" {
			break
		}
		if !strings.HasPrefix(a, "-") {
			words = append(words, a)
		}
	}
	verb := strings.Join(words, " ")
	dnf5 := strings.Contains(f.Tools[name], "dnf5")
	var b strings.Builder
	switch {
	case verb == "check-update" || verb == "check-upgrade":
		names := rest(args)
		for _, u := range f.Updates {
			if (len(names) == 0 || slices.Contains(names, u)) && (!slices.Contains(args, "--security") || slices.Contains(f.Security, u)) {
				b.WriteString(u + ".x86_64    9.9-1.fc41    updates\n")
			}
		}
		if b.Len() > 0 {
			return "\n" + b.String(), 100, errors.New("exit code 100")
		}
		return "", 0, nil
	case verb == "group list" && !dnf5:
		b.WriteString("Installed Groups:\n")
		for _, g := range f.Groups {
			n, id, _ := strings.Cut(g, "|")
			b.WriteString("   " + n + " (" + id + ")\n")
		}
		return b.String(), 0, nil
	case verb == "group list", verb == "environment list":
		b.WriteString("ID                   Name                     Installed\n")
		for _, g := range f.Groups {
			n, id, _ := strings.Cut(g, "|")
			b.WriteString(id + "   " + n + "   yes\n")
		}
		return b.String(), 0, nil
	case verb == "module list":
		if f.Modules == "" {
			return "", 1, errors.New("No matching Modules to list")
		}
		return f.Modules, 0, nil
	case strings.HasPrefix(verb, "repoquery"):
		switch {
		case slices.Contains(args, "--unneeded"):
			for _, u := range f.Unneeded {
				b.WriteString(u + "\n")
			}
		case slices.Contains(args, "--installed"):
			for _, n := range slices.Sorted(maps.Keys(f.Installed)) {
				if p := rest(args); len(p) == 1 && !match(p[0], n) {
					continue
				}
				for _, v := range f.Installed[n] {
					e, vr, _ := strings.Cut(v, ":")
					ver, rel, _ := strings.Cut(vr, "-")
					b.WriteString(strings.Join([]string{n, e, ver, rel, "x86_64", "@System"}, "\t") + "\n")
				}
			}
		case slices.Contains(args, "--upgrades"):
			for _, u := range f.Updates {
				b.WriteString(u + "\t0\t9.9\t1.fc41\tx86_64\tupdates\n")
			}
		default:
			for _, a := range f.Available {
				if p := rest(args); len(p) == 1 && !match(p[0], a) {
					continue
				}
				b.WriteString(a + "\t0\t1.0\t1.fc41\tx86_64\tfedora\n")
			}
		}
		return b.String(), 0, nil
	case verb == "repolist":
		return "repo id      repo name\nfedora       Fedora 41 - x86_64\nupdates      Fedora 41 - x86_64 - Updates\n", 0, nil
	case slices.Contains(args, "--assumeno"):
		if f.GroupUpgrade {
			return "Transaction Summary\n", 1, errors.New("Operation aborted.")
		}
		return "Nothing to do.\n", 0, nil
	}
	return "", 2, errors.New("the fake does not know: " + verb)
}

func match(pattern, name string) bool { ok, _ := path.Match(pattern, name); return ok }

// rpm answers rpm -q, -qa and -qp as rpm does: exit code 1 and a message on stdout when nothing matches.
func (f *Fake) rpm(args []string) (string, int, error) {
	if args[0] == "--root" {
		args = args[2:]
	}
	targets := rest(args)
	if len(targets) != 1 {
		return "", 2, errors.New("the fake wants one target after --")
	}
	target, qf := targets[0], after(args, "--queryformat")
	line := func(n, v string) string { // v is E:V-R
		_, vr, _ := strings.Cut(v, ":")
		switch qf {
		case "%{NAME}\n":
			return n + "\n"
		case "":
			return n + "-" + vr + ".x86_64\n"
		case "%{NAME}\t%{EPOCHNUM}:%{VERSION}-%{RELEASE}\n":
			return n + "\t" + v + "\n"
		}
		return v + "\n" // the EPOCHNUM:VERSION-RELEASE format
	}
	switch args[0] {
	case "-qp":
		if l, ok := f.Files[target]; ok {
			return l + "\n", 0, nil
		}
		return "", 1, errors.New("open of " + target + " failed")
	case "-qa":
		var b strings.Builder
		for _, n := range slices.Sorted(maps.Keys(f.Installed)) {
			if match(target, n) {
				b.WriteString(line(n, f.Installed[n][0]))
			}
		}
		return b.String(), 0, nil
	}
	if slices.Contains(args, "--whatprovides") {
		if n, ok := f.Provides[target]; ok && len(f.Installed[n]) > 0 {
			return line(n, f.Installed[n][0]), 0, nil
		}
		return "no package provides " + target + "\n", 1, errors.New("exit code 1")
	}
	var b strings.Builder
	for _, n := range slices.Sorted(maps.Keys(f.Installed)) {
		for _, v := range f.Installed[n] {
			_, vr, _ := strings.Cut(v, ":")
			ver, _, _ := strings.Cut(vr, "-")
			for _, form := range []string{n, n + ".x86_64", n + "-" + ver, n + "-" + vr, n + "-" + vr + ".x86_64"} {
				if form == target {
					b.WriteString(line(n, v))
					break
				}
			}
		}
	}
	if b.Len() == 0 {
		return "package " + target + " is not installed\n", 1, errors.New("exit code 1")
	}
	return b.String(), 0, nil
}
