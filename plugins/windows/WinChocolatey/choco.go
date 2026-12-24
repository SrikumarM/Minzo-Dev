// SPDX-License-Identifier: Apache-2.0

package main

import (
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"

	"minzo.dev/plugins/internal/task"
	"minzo.dev/plugins/windows/internal/check"
)

// machine runs choco.exe. Find returns its path, or errNoChoco. Read runs a command that changes
// nothing and returns its stdout and exit code; Exec runs a changing command with its output in the
// step log. Every value is its own argument: nothing goes through a shell.
type machine interface {
	Find() (string, error)
	Elevated() bool
	Read(exe string, args ...string) (stdout string, code int, err error)
	Exec(exe string, args ...string) (code int, err error)
}

var errNoChoco = errors.New(`Chocolatey is not installed on this agent: choco.exe is neither on the PATH nor in %ChocolateyInstall%\bin. Install Chocolatey first; this task never installs it`)

// findChoco looks for choco.exe on the PATH, then in %ChocolateyInstall%\bin.
func findChoco(look func(string) (string, error), getenv func(string) string, isFile func(string) bool) (string, error) {
	if p, err := look("choco.exe"); err == nil {
		return p, nil
	}
	if dir := getenv("ChocolateyInstall"); dir != "" && filepath.IsAbs(dir) {
		if p := filepath.Join(dir, "bin", "choco.exe"); isFile(p) {
			return p, nil
		}
	}
	return "", errNoChoco
}

// pkg is one line of the names input: an id, and the exact version wanted or "".
type pkg struct{ id, version string }

// spec is the checked inputs.
type spec struct {
	pkgs        []pkg
	state       string // present, absent or latest
	source      string
	pin, pinSet bool
}

var (
	// validID is a package id: letters, digits and . _ -, not starting with . or - (an option).
	validID = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9._-]{0,99}$`)
	// validVersion is a version such as 1.2, 1.2.3.4 or 2.0.0-beta.1.
	validVersion = regexp.MustCompile(`^[0-9]{1,9}(\.[0-9]{1,9}){0,3}(-[0-9A-Za-z][0-9A-Za-z.-]{0,63})?$`)
	leadVersion  = regexp.MustCompile(`^v?([0-9]+)\.[0-9]+`)
)

// parse checks every input before anything is read or run.
func parse(names, state, source, pin string) (spec, error) {
	var sp spec
	seen := map[string]bool{}
	for _, item := range strings.FieldsFunc(names, func(r rune) bool { return r == ',' || r == '\n' || r == '\r' }) {
		if item = strings.TrimSpace(item); item == "" {
			continue
		}
		id, ver, hasVer := strings.Cut(item, "=")
		id, ver = strings.TrimSpace(id), strings.TrimSpace(ver)
		if !validID.MatchString(id) {
			return sp, fmt.Errorf("the input names holds %q, which is not a package id: at most 100 letters, digits and . _ -, starting with a letter, digit or _", item)
		}
		if hasVer && !validVersion.MatchString(ver) {
			return sp, fmt.Errorf("the input names holds %q, whose version is not valid: write id=version, such as %s=1.2.3 or %s=2.0.0-beta1", item, id, id)
		}
		key := strings.ToLower(id)
		if seen[key] {
			return sp, fmt.Errorf("the input names holds the package %s twice", id)
		}
		seen[key] = true
		sp.pkgs = append(sp.pkgs, pkg{id, ver})
	}
	if len(sp.pkgs) == 0 {
		return sp, errors.New("the input names is required")
	}

	switch st := strings.ToLower(strings.TrimSpace(state)); st {
	case "":
		sp.state = "present"
	case "present", "absent", "latest":
		sp.state = st
	default:
		return sp, fmt.Errorf("the input state is %q, not one of present, absent, latest", strings.TrimSpace(state))
	}

	switch v := strings.ToLower(strings.TrimSpace(pin)); v {
	case "":
	case "true", "false":
		sp.pin, sp.pinSet = v == "true", true
	default:
		return sp, fmt.Errorf("the input pin is %q, not true or false", strings.TrimSpace(pin))
	}

	for _, p := range sp.pkgs {
		if p.version != "" && sp.state != "present" {
			return sp, fmt.Errorf("the input names gives the version %s for %s, which only state present uses", p.version, p.id)
		}
		if sp.state == "absent" && strings.EqualFold(p.id, "chocolatey") {
			return sp, errors.New("the input names holds chocolatey with state absent; this task does not remove Chocolatey itself")
		}
	}
	if sp.pinSet && sp.state == "absent" {
		return sp, errors.New("the input pin cannot be used with state absent")
	}

	src, err := parseSource(strings.TrimSpace(source))
	if err != nil {
		return sp, err
	}
	sp.source = src
	return sp, nil
}

// parseSource checks the source input: empty, an https feed URL, or an existing local folder.
func parseSource(s string) (string, error) {
	if s == "" {
		return "", nil
	}
	if err := check.Line("source", s); err != nil {
		return "", err
	}
	// Chocolatey reads ; as a separator between sources.
	if strings.Contains(s, ";") {
		return "", fmt.Errorf("the input source is %q; give one source, without ;", s)
	}
	if u, err := url.Parse(s); err == nil && len(u.Scheme) > 1 {
		switch {
		case u.Scheme != "https":
			return "", fmt.Errorf("the input source is %q; a feed URL must start with https://", s)
		case u.User != nil:
			return "", fmt.Errorf("the input source is %q; a feed URL cannot hold a user name or password, set them up with choco source add", u.Redacted())
		case u.Host == "" || strings.ContainsAny(s, " \"'`<>\\") || u.RawQuery != "" || u.ForceQuery || u.Fragment != "":
			return "", fmt.Errorf("the input source is %q; a feed URL needs a host, and no spaces, quotes, ? query or # part", s)
		}
		return s, nil
	} else if strings.Contains(s, "://") {
		return "", fmt.Errorf("the input source is %q, which is not a valid URL", s)
	}
	if err := check.Path("source", s); err != nil {
		return "", err
	}
	if c := filepath.Clean(s); filepath.Dir(c) == c {
		return "", fmt.Errorf("the input source is %q, a drive root; give the folder that holds the .nupkg files", s)
	}
	if fi, err := os.Stat(s); err != nil || !fi.IsDir() {
		return "", fmt.Errorf("the input source is %q, which is not a folder on this agent", s)
	}
	return s, nil
}

// normVersion makes versions that Chocolatey sees as the same equal: 1.2, 1.2.0 and 01.2.0.0.
func normVersion(v string) string {
	v = strings.ToLower(strings.TrimSpace(v))
	v, _, _ = strings.Cut(v, "+")
	num, pre, hasPre := strings.Cut(v, "-")
	parts := strings.Split(num, ".")
	for i, p := range parts {
		if t := strings.TrimLeft(p, "0"); t != "" {
			parts[i] = t
		} else {
			parts[i] = "0"
		}
	}
	for len(parts) > 1 && parts[len(parts)-1] == "0" {
		parts = parts[:len(parts)-1]
	}
	v = strings.Join(parts, ".")
	if hasPre {
		v += "-" + pre
	}
	return v
}

// pairs reads --limit-output lines, id|field|..., into a map by lower-case id; other lines are skipped.
func pairs(out string) map[string][]string {
	m := map[string][]string{}
	for _, line := range strings.Split(out, "\n") {
		f := strings.Split(strings.TrimSpace(line), "|")
		if len(f) >= 2 && validID.MatchString(f[0]) {
			m[strings.ToLower(f[0])] = f
		}
	}
	return m
}

// step is one changing choco command.
type step struct {
	what string
	args []string
}

func run(r *task.Run, m machine) error {
	sp, err := parse(task.Input("names"), task.Input("state"), task.Input("source"), task.Input("pin"))
	if err != nil {
		return err
	}
	return apply(r, m, sp)
}

func apply(r *task.Run, m machine, sp spec) error {
	exe, err := m.Find()
	if err != nil {
		return err
	}
	// read runs a command that changes nothing. Exit code 2 is how Chocolatey's enhanced exit codes
	// say "nothing found" (list) or "some are outdated" (outdated), so it is not an error.
	read := func(args ...string) (map[string][]string, error) {
		out, code, err := m.Read(exe, args...)
		if err != nil {
			return nil, fmt.Errorf("choco %s: %w", strings.Join(args, " "), err)
		}
		if code != 0 && code != 2 {
			return nil, fmt.Errorf("choco %s exited with code %d: %s", strings.Join(args, " "), code, lastLine(out))
		}
		return pairs(out), nil
	}

	out, code, err := m.Read(exe, "--version")
	if err != nil {
		return fmt.Errorf("choco --version: %w", err)
	}
	major, verLine := -1, ""
	for _, line := range strings.Split(out, "\n") {
		if mm := leadVersion.FindStringSubmatch(strings.TrimSpace(line)); mm != nil {
			major, _ = strconv.Atoi(mm[1])
			verLine = strings.TrimSpace(line)
			break
		}
	}
	if code != 0 || major < 0 {
		return fmt.Errorf("cannot read the Chocolatey version from choco --version (exit code %d): %q", code, lastLine(out))
	}
	listArgs := []string{"list", "--limit-output"}
	if major < 2 {
		// Before 2.0, a plain list asked the remote source; --local-only lists what is installed.
		listArgs = []string{"list", "--local-only", "--limit-output"}
	}
	installed, err := read(listArgs...)
	if err != nil {
		return err
	}
	task.Log("Chocolatey %s, %s", verLine, exe)
	if sp.source != "" {
		task.Log("Source: %s", sp.source)
	}

	outdated := map[string][]string{}
	if sp.state == "latest" {
		some := false
		for _, p := range sp.pkgs {
			some = some || installed[strings.ToLower(p.id)] != nil
		}
		if some {
			args := []string{"outdated", "--limit-output"}
			if sp.source != "" {
				args = append(args, "--source", sp.source)
			}
			if outdated, err = read(args...); err != nil {
				return err
			}
		}
	}

	// What each package needs: install, a version change, or removal.
	type need struct {
		p      pkg
		change *step
		moves  bool // the change gives an installed package another version, which a pin blocks
	}
	var needs []need
	anyMove := false
	for _, p := range sp.pkgs {
		key := strings.ToLower(p.id)
		cur := installed[key]
		if cur != nil {
			task.Log("Package %s: installed, version %s", p.id, cur[1])
		} else {
			task.Log("Package %s: not installed", p.id)
		}
		n := need{p: p}
		switch {
		case sp.state == "absent" && cur != nil:
			n.change = &step{"uninstall " + p.id, []string{"uninstall", p.id, "-y", "--no-progress"}}
		case sp.state != "absent" && cur == nil:
			args, what := []string{"install", p.id, "-y", "--no-progress"}, "install "+p.id
			if p.version != "" {
				args, what = append(args, "--version", p.version), what+" "+p.version
			}
			n.change = &step{what, withSource(args, sp)}
		case sp.state == "present" && p.version != "" && normVersion(cur[1]) != normVersion(p.version):
			n.change = &step{"change " + p.id + " from " + cur[1] + " to " + p.version,
				withSource([]string{"upgrade", p.id, "-y", "--no-progress", "--version", p.version, "--allow-downgrade"}, sp)}
			n.moves = true
		case sp.state == "latest" && cur != nil && outdated[key] != nil && len(outdated[key]) >= 3 &&
			normVersion(outdated[key][2]) != normVersion(outdated[key][1]):
			n.change = &step{"upgrade " + p.id + " from " + outdated[key][1] + " to " + outdated[key][2],
				withSource([]string{"upgrade", p.id, "-y", "--no-progress"}, sp)}
			n.moves = true
		}
		anyMove = anyMove || n.moves
		needs = append(needs, n)
	}

	pinned := map[string][]string{}
	if sp.pinSet || anyMove {
		if pinned, err = read("pin", "list", "--limit-output"); err != nil {
			return err
		}
	}
	var steps []step
	unpin := func(id string) step { return step{"unpin " + id, []string{"pin", "remove", "--name", id}} }
	for _, n := range needs {
		key := strings.ToLower(n.p.id)
		isPinned := pinned[key] != nil
		if n.moves && isPinned {
			if !sp.pinSet {
				return fmt.Errorf("the package %s is pinned, so Chocolatey would not change its version; set the input pin to true to keep it pinned after the change, or false to remove the pin", n.p.id)
			}
			steps = append(steps, unpin(n.p.id))
			isPinned = false
		}
		if n.change != nil {
			steps = append(steps, *n.change)
		}
		if n.change != nil && sp.state == "absent" {
			continue
		}
		switch {
		case sp.pinSet && sp.pin && !isPinned:
			steps = append(steps, step{"pin " + n.p.id, []string{"pin", "add", "--name", n.p.id}})
		case sp.pinSet && !sp.pin && isPinned:
			steps = append(steps, unpin(n.p.id))
		}
	}

	if len(steps) > 0 && !r.CheckOnly && !m.Elevated() {
		return errors.New("changing Chocolatey packages needs an agent running as administrator")
	}
	restart := false
	for _, s := range steps {
		if err := r.Change(s.what, func() error {
			code, err := m.Exec(exe, s.args...)
			if err != nil {
				return err
			}
			switch code {
			case 0:
			case 1641, 3010:
				restart = true
			default:
				return fmt.Errorf("choco %s exited with code %d", s.args[0], code)
			}
			return nil
		}); err != nil {
			return err
		}
	}

	// A change that choco reported as done but did not make would repeat on every run.
	if len(steps) > 0 && !r.CheckOnly {
		now, err := read(listArgs...)
		if err != nil {
			return err
		}
		for _, p := range sp.pkgs {
			cur := now[strings.ToLower(p.id)]
			switch {
			case sp.state == "absent" && cur != nil:
				return fmt.Errorf("choco uninstall succeeded, but %s is still installed", p.id)
			case sp.state != "absent" && cur == nil:
				return fmt.Errorf("choco succeeded, but %s is still not installed", p.id)
			case p.version != "" && normVersion(cur[1]) != normVersion(p.version):
				return fmt.Errorf("choco succeeded, but %s has version %s, not %s", p.id, cur[1], p.version)
			}
		}
	}
	if restart {
		task.Warning("A restart is needed to finish the change; this task does not restart the machine")
	}
	task.SetOutput("restartNeeded", strconv.FormatBool(restart))
	return nil
}

func withSource(args []string, sp spec) []string {
	if sp.source != "" {
		args = append(args, "--source", sp.source)
	}
	return args
}

func lastLine(out string) string {
	lines := strings.Split(strings.TrimSpace(out), "\n")
	return strings.TrimSpace(lines[len(lines)-1])
}
