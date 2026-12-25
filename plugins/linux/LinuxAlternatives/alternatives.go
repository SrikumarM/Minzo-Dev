// SPDX-License-Identifier: Apache-2.0

package main

import (
	"errors"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"

	"minzo.dev/plugins/internal/task"
)

// runner runs the alternatives tool with args and returns its stdout; tests pass a fake.
type runner func(args ...string) (string, error)

// system is the machine the task acts on.
type system struct {
	tool   string // path of update-alternatives or alternatives; empty when neither is on PATH
	rhel   bool   // the tool is RHEL's alternatives, read with --display
	root   string // "/" on a real machine, a test folder in tests
	isRoot bool
	run    runner
}

// validName is the group name alphabet, not starting with - (an option).
var validName = regexp.MustCompile(`^[A-Za-z0-9_.+][A-Za-z0-9_.+-]{0,254}$`)

const defaultPriority = 50

// group is what the tool reports about one alternatives group.
type group struct {
	exists bool
	manual bool
	value  string         // the alternative the link points to now; empty when none
	link   string         // the generic link; empty when the tool does not say
	alts   map[string]int // alternative path to its priority
}

func run(r *task.Run, s *system) error {
	name, err := task.Required("name")
	if err != nil {
		return err
	}
	if !validName.MatchString(name) || strings.Trim(name, ".") == "" {
		return fmt.Errorf("the input name %q is not valid: use letters, digits and _ . + -, not starting with -", name)
	}
	state, err := task.Choice("state", "selected", "present", "auto", "absent")
	if err != nil {
		return err
	}
	if state == "" {
		state = "selected"
	}
	p, link := task.Input("path"), task.Input("link")
	prioSet := task.Input("priority") != ""
	prio, err := task.Int("priority", defaultPriority)
	if err != nil {
		return err
	}
	if prio < 0 {
		return fmt.Errorf("the input priority is %d: use 0 or more", prio)
	}
	switch {
	case state == "auto" && p != "":
		return errors.New("the input path is not used with state auto: leave it empty")
	case state != "auto" && p == "":
		return fmt.Errorf("the input path is required with state %s", state)
	case (state == "auto" || state == "absent") && link != "":
		return fmt.Errorf("the input link is not used with state %s: leave it empty", state)
	case (state == "auto" || state == "absent") && prioSet:
		return fmt.Errorf("the input priority is not used with state %s: leave it empty", state)
	}
	if p != "" {
		if err := checkPath("path", p); err != nil {
			return err
		}
		if state != "absent" {
			if _, err := os.Stat(filepath.Join(s.root, p)); err != nil {
				return fmt.Errorf("the input path %s does not exist on this machine", p)
			}
		}
	}
	if link != "" {
		if err := checkPath("link", link); err != nil {
			return err
		}
		if link == p {
			return errors.New("the input link must differ from the input path: link is the generic name, such as /usr/bin/java")
		}
	}
	if s.tool == "" {
		return errors.New("neither update-alternatives nor alternatives is on PATH: LinuxAlternatives needs one (dpkg on Debian and Ubuntu, alternatives on RHEL and Fedora)")
	}

	g, err := s.query(name)
	if err != nil {
		return err
	}
	if g.exists {
		mode := map[bool]string{true: "manual", false: "auto"}[g.manual]
		task.Log("Group %s: %s mode, points to %s", name, mode, orNone(g.value))
	} else {
		task.Log("Group %s does not exist", name)
	}

	switch state {
	case "selected", "present":
		if have, ok := g.alts[p]; ok {
			if prioSet && have != prio {
				task.Warning(fmt.Sprintf("%s has priority %d in %s, not %d: the priority of an alternative that exists is kept", p, have, name, prio))
			}
		} else {
			if g.link != "" {
				if link != "" && link != g.link {
					task.Warning(fmt.Sprintf("the group %s provides %s, not %s: an existing group keeps its link", name, g.link, link))
				}
				link = g.link
			}
			if link == "" {
				if g.exists {
					return fmt.Errorf("the input link is needed to add %s: this tool does not say which link the group %s provides", p, name)
				}
				return fmt.Errorf("the input link is needed: the group %s does not exist yet", name)
			}
			what := fmt.Sprintf("add %s to %s (link %s, priority %d)", p, name, link, prio)
			if err := s.change(r, what, "--install", link, name, p, strconv.Itoa(prio)); err != nil {
				return err
			}
		}
		if state == "selected" && !(g.manual && g.value == p) {
			return s.change(r, "select "+p+" for "+name, "--set", name, p)
		}
	case "auto":
		if !g.exists {
			return fmt.Errorf("the group %s does not exist on this machine", name)
		}
		if g.manual {
			return s.change(r, "set "+name+" back to automatic mode", "--auto", name)
		}
	case "absent":
		if _, ok := g.alts[p]; ok {
			return s.change(r, "remove "+p+" from "+name, "--remove", name, p)
		}
	}
	return nil
}

// checkPath accepts an absolute, clean path below / on one line.
func checkPath(input, p string) error {
	for _, c := range p {
		if c < 0x20 || c == 0x7f {
			return fmt.Errorf("the input %s holds a control character: give one absolute path", input)
		}
	}
	if !path.IsAbs(p) || p == "/" || path.Clean(p) != p {
		return fmt.Errorf("the input %s %q is not valid: give an absolute path without . or .. parts, such as /usr/bin/java", input, p)
	}
	return nil
}

func orNone(s string) string {
	if s == "" {
		return "nothing"
	}
	return s
}

// change records and makes a change that runs the tool with args, which needs root. The root check comes
// before r.Change, so a run without root does not report a change it never made.
func (s *system) change(r *task.Run, what string, args ...string) error {
	if !r.CheckOnly && !s.isRoot {
		return errors.New("changing alternatives needs root: run the agent as root")
	}
	return r.Change(what, func() error {
		_, err := s.run(args...)
		return err
	})
}

// query reads the group; a group that does not exist is not an error.
func (s *system) query(name string) (group, error) {
	if s.rhel {
		// alternatives --display fails without a message for a missing group, so look for its file first.
		if _, err := os.Stat(filepath.Join(s.root, "var/lib/alternatives", name)); errors.Is(err, os.ErrNotExist) {
			return group{}, nil
		}
		out, err := s.run("--display", name)
		if err != nil {
			return group{}, err
		}
		return parseDisplay(out), nil
	}
	out, err := s.run("--query", name)
	if err != nil {
		if strings.Contains(err.Error(), "no alternatives for") {
			return group{}, nil
		}
		return group{}, err
	}
	return parseQuery(out), nil
}

// parseQuery reads update-alternatives --query: "Key: value" lines, the group's first, then a block per alternative.
func parseQuery(out string) group {
	g := group{exists: true, alts: map[string]int{}}
	alt := ""
	for line := range strings.Lines(out) {
		k, v, ok := strings.Cut(strings.TrimRight(line, "\r\n"), ": ")
		if !ok || strings.HasPrefix(k, " ") {
			continue // a slave line
		}
		switch k {
		case "Status":
			g.manual = v == "manual"
		case "Value":
			if v != "none" {
				g.value = v
			}
		case "Link":
			if alt == "" {
				g.link = v
			}
		case "Alternative":
			alt = v
			g.alts[alt] = 0
		case "Priority":
			if alt != "" {
				g.alts[alt], _ = strconv.Atoi(v)
			}
		}
	}
	return g
}

// parseDisplay reads alternatives --display: "<name> - status is auto.", " link currently points to <path>",
// optionally " link <name> is <link>", then "<path> - priority <n>" (or "- family <f> priority <n>") per alternative.
func parseDisplay(out string) group {
	g := group{exists: true, alts: map[string]int{}}
	first := true
	for line := range strings.Lines(out) {
		line = strings.TrimRight(line, "\r\n")
		switch {
		case first:
			first = false
			g.manual = strings.Contains(line, "status is manual")
		case strings.HasPrefix(line, " link currently points to "):
			g.value = strings.TrimPrefix(line, " link currently points to ")
		case strings.HasPrefix(line, " link ") && strings.Contains(line, " is "):
			_, g.link, _ = strings.Cut(strings.TrimPrefix(line, " link "), " is ")
		case !strings.HasPrefix(line, " ") && strings.Contains(line, " priority "):
			i := strings.LastIndex(line, " - ")
			if i < 0 {
				continue
			}
			f := strings.Fields(line[i:])
			n, err := strconv.Atoi(f[len(f)-1])
			if err != nil {
				continue
			}
			g.alts[line[:i]] = n
		}
	}
	return g
}
