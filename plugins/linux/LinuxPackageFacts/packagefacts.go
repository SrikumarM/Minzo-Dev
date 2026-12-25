// SPDX-License-Identifier: Apache-2.0

package main

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"minzo.dev/plugins/internal/infoout"
	"minzo.dev/plugins/internal/task"
)

// The package databases read as files; tests point them at a sandbox.
var (
	apkDB      = "/lib/apk/db/installed"
	pacmanDB   = "/var/lib/pacman/local"
	portageDB  = "/var/db/pkg"
	autoOrder  = []string{"apt", "rpm", "apk", "pacman", "portage"}
	allManager = append(slices.Clone(autoOrder), "pkg")
)

// pkg is one installed copy of a package. Version is as the manager writes it; managers that keep
// the epoch and release apart (rpm, pacman, portage) fill those too.
type pkg struct {
	Name    string `json:"name"`
	Version string `json:"version"`
	Release string `json:"release,omitempty"`
	Epoch   *int   `json:"epoch,omitempty"`
	Arch    string `json:"arch,omitempty"`
	Source  string `json:"source"`
}

// manager is how to find and read one package manager.
type manager struct {
	needs     string // what must be on the machine, for messages
	available func() bool
	read      func() ([]pkg, error)
}

var managers = map[string]manager{
	"apt":     {"dpkg-query on PATH", func() bool { return lookPath("dpkg-query") }, readApt},
	"rpm":     {"rpm on PATH", func() bool { return lookPath("rpm") }, readRpm},
	"apk":     {"the file " + apkDB, func() bool { return exists(apkDB) }, readApk},
	"pacman":  {"the folder " + pacmanDB, func() bool { return exists(pacmanDB) }, readPacman},
	"portage": {"the folder " + portageDB, func() bool { return exists(portageDB) }, readPortage},
	"pkg":     {"pkg on PATH", func() bool { return lookPath("pkg") }, readPkg},
}

func exists(p string) bool { _, err := os.Stat(p); return err == nil }

type opts struct {
	list     []string        // the managers to try, in order
	named    map[string]bool // those named in the input, not only through auto
	strategy string
}

// readInputs checks every input before anything is read.
func readInputs() (opts, error) {
	o := opts{named: map[string]bool{}}
	for _, m := range task.List("manager") {
		m = strings.ToLower(m)
		switch {
		case m == "auto":
			o.list = append(o.list, autoOrder...)
		case slices.Contains(allManager, m):
			o.list = append(o.list, m)
			o.named[m] = true
		default:
			return o, fmt.Errorf("the input manager has %q, not one of auto, %s", m, strings.Join(allManager, ", "))
		}
	}
	if len(o.list) == 0 {
		o.list = autoOrder
	}
	var seen []string
	for _, m := range o.list {
		if !slices.Contains(seen, m) {
			seen = append(seen, m)
		}
	}
	o.list = seen
	var err error
	o.strategy, err = task.Choice("strategy", "first", "all")
	return o, err
}

func run() error {
	o, err := readInputs()
	if err != nil {
		return err
	}
	pkgs := map[string][]pkg{}
	var used []string
	for _, name := range o.list {
		m := managers[name]
		if !m.available() {
			if o.named[name] {
				task.Warning(fmt.Sprintf("The package manager %s is not on this machine (it needs %s)", name, m.needs))
			}
			continue
		}
		ps, err := m.read()
		if err != nil {
			return fmt.Errorf("read the %s packages: %w", name, err)
		}
		for _, p := range ps {
			pkgs[p.Name] = append(pkgs[p.Name], p)
		}
		used = append(used, name)
		task.Log("%d packages from %s", len(ps), name)
		if o.strategy != "all" {
			break
		}
	}
	if len(used) == 0 {
		return fmt.Errorf("no supported package manager found: tried %s", strings.Join(o.list, ", "))
	}
	return infoout.Write("LinuxPackageFacts", pkgs, map[string]string{"count": strconv.Itoa(len(pkgs))})
}

// fields splits tab-separated query output into rows of n fields, skipping blank lines.
func fields(out string, n int) ([][]string, error) {
	var rows [][]string
	for _, line := range strings.Split(out, "\n") {
		if line = strings.TrimRight(line, "\r"); line == "" {
			continue
		}
		f := strings.Split(line, "\t")
		if len(f) != n {
			return nil, fmt.Errorf("unexpected line %q", line)
		}
		rows = append(rows, f)
	}
	return rows, nil
}

func readApt() ([]pkg, error) {
	out, err := command("dpkg-query", "-W", "-f=${Package}\t${Version}\t${Architecture}\t${db:Status-Abbrev}\n")
	if err != nil {
		return nil, err
	}
	rows, err := fields(out, 4)
	var ps []pkg
	for _, f := range rows {
		// The second letter of the status is the package's state; i, t and W are installed
		// (t and W only wait for triggers). Others, such as c (config files left), are not.
		if len(f[3]) > 1 && strings.ContainsRune("itW", rune(f[3][1])) {
			ps = append(ps, pkg{Name: f[0], Version: f[1], Arch: f[2], Source: "apt"})
		}
	}
	return ps, err
}

func readRpm() ([]pkg, error) {
	out, err := command("rpm", "-qa", "--qf", "%{NAME}\t%{VERSION}\t%{RELEASE}\t%{EPOCH}\t%{ARCH}\n")
	if err != nil {
		return nil, err
	}
	rows, err := fields(out, 5)
	var ps []pkg
	for _, f := range rows {
		none := func(s string) string { return strings.TrimPrefix(s, "(none)") }
		ps = append(ps, pkg{Name: f[0], Version: f[1], Release: none(f[2]), Epoch: epoch(none(f[3])), Arch: none(f[4]), Source: "rpm"})
	}
	return ps, err
}

func readPkg() ([]pkg, error) {
	out, err := command("pkg", "query", "%n\t%v\t%q\n")
	if err != nil {
		return nil, err
	}
	rows, err := fields(out, 3)
	var ps []pkg
	for _, f := range rows {
		ps = append(ps, pkg{Name: f[0], Version: f[1], Arch: f[2], Source: "pkg"})
	}
	return ps, err
}

func epoch(s string) *int {
	if n, err := strconv.Atoi(s); err == nil {
		return &n
	}
	return nil
}

// readApk reads apk's database, where each package is a block of "X:value" lines; P is the name,
// V the version and A the architecture. Reading it avoids splitting "name-version" from apk info.
func readApk() ([]pkg, error) {
	b, err := os.ReadFile(apkDB)
	if err != nil {
		return nil, err
	}
	var ps []pkg
	for _, block := range strings.Split(strings.ReplaceAll(string(b), "\r", ""), "\n\n") {
		p := pkg{Source: "apk"}
		for _, line := range strings.Split(block, "\n") {
			switch k, v, _ := strings.Cut(line, ":"); k {
			case "P":
				p.Name = v
			case "V":
				p.Version = v
			case "A":
				p.Arch = v
			}
		}
		if p.Name != "" {
			ps = append(ps, p)
		}
	}
	return ps, nil
}

// readPacman reads the desc file of each installed package: sections such as %NAME% with the value on the next lines.
func readPacman() ([]pkg, error) {
	ents, err := os.ReadDir(pacmanDB)
	if err != nil {
		return nil, err
	}
	var ps []pkg
	for _, e := range ents {
		if !e.IsDir() {
			continue // ALPM_DB_VERSION
		}
		b, err := os.ReadFile(filepath.Join(pacmanDB, e.Name(), "desc"))
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return nil, err
		}
		val := map[string]string{}
		lines := strings.Split(strings.ReplaceAll(string(b), "\r", ""), "\n")
		for i := 0; i+1 < len(lines); i++ {
			if l := lines[i]; strings.HasPrefix(l, "%") && strings.HasSuffix(l, "%") && len(l) > 2 {
				val[l] = lines[i+1]
			}
		}
		if val["%NAME%"] == "" {
			continue
		}
		p := pkg{Name: val["%NAME%"], Arch: val["%ARCH%"], Source: "pacman"}
		p.Epoch, p.Version, p.Release = splitVersion(val["%VERSION%"])
		ps = append(ps, p)
	}
	return ps, nil
}

// splitVersion splits pacman's [epoch:]version-release.
func splitVersion(v string) (*int, string, string) {
	var e *int
	if before, after, ok := strings.Cut(v, ":"); ok {
		if e = epoch(before); e != nil {
			v = after
		}
	}
	if i := strings.LastIndexByte(v, '-'); i > 0 {
		return e, v[:i], v[i+1:]
	}
	return e, v, ""
}

var portageRelease = regexp.MustCompile(`-(r[0-9]+)$`)

// readPortage reads the <category>/<name>-<version>[-r<n>] folders of the installed packages.
func readPortage() ([]pkg, error) {
	cats, err := os.ReadDir(portageDB)
	if err != nil {
		return nil, err
	}
	var ps []pkg
	for _, c := range cats {
		if !c.IsDir() {
			continue
		}
		ents, err := os.ReadDir(filepath.Join(portageDB, c.Name()))
		if err != nil {
			return nil, err
		}
		for _, e := range ents {
			pf, rel := e.Name(), ""
			if m := portageRelease.FindStringSubmatch(pf); m != nil {
				pf, rel = strings.TrimSuffix(pf, m[0]), m[1]
			}
			i := strings.LastIndexByte(pf, '-')
			if !e.IsDir() || i <= 0 || strings.HasPrefix(pf, "-MERGING-") {
				continue
			}
			ps = append(ps, pkg{Name: c.Name() + "/" + pf[:i], Version: pf[i+1:], Release: rel, Source: "portage"})
		}
	}
	return ps, nil
}
