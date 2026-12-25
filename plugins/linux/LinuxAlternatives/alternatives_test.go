// SPDX-License-Identifier: Apache-2.0

package main

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"testing"

	"minzo.dev/plugins/internal/task"
)

// fgroup is one group of the fake machine.
type fgroup struct {
	link, value string
	manual      bool
	alts        map[string]int
}

func (g *fgroup) best() string {
	b, bp := "", -1
	for p, n := range g.alts {
		if n > bp || n == bp && p < b {
			b, bp = p, n
		}
	}
	return b
}

// fake answers --query or --display from its groups, records every other call and applies it.
type fake struct {
	root   string
	rhel   bool
	groups map[string]*fgroup
	calls  []string
	fail   error // returned by every changing call when set
}

func (f *fake) run(args ...string) (string, error) {
	if args[0] == "--query" || args[0] == "--display" {
		g := f.groups[args[1]]
		if g == nil {
			if f.rhel {
				return "", errors.New("alternatives --display " + args[1] + ": ")
			}
			return "", errors.New("update-alternatives --query " + args[1] + ": update-alternatives: error: no alternatives for " + args[1])
		}
		return f.show(args[1], g), nil
	}
	f.calls = append(f.calls, strings.Join(args, " "))
	if f.fail != nil {
		return "", f.fail
	}
	switch args[0] {
	case "--install":
		name := args[2]
		g := f.groups[name]
		if g == nil {
			g = &fgroup{link: args[1], alts: map[string]int{}}
			f.groups[name] = g
		}
		g.alts[args[3]], _ = strconv.Atoi(args[4])
		if !g.manual {
			g.value = g.best()
		}
	case "--set":
		g := f.groups[args[1]]
		g.manual, g.value = true, args[2]
	case "--auto":
		g := f.groups[args[1]]
		g.manual, g.value = false, g.best()
	case "--remove":
		g := f.groups[args[1]]
		delete(g.alts, args[2])
		if len(g.alts) == 0 {
			delete(f.groups, args[1])
		} else if g.value == args[2] || !g.manual {
			g.manual, g.value = false, g.best()
		}
	}
	f.sync()
	return "", nil
}

// show writes the group as the real tool does.
func (f *fake) show(name string, g *fgroup) string {
	var paths []string
	for p := range g.alts {
		paths = append(paths, p)
	}
	sort.Strings(paths)
	var b strings.Builder
	mode := map[bool]string{true: "manual", false: "auto"}[g.manual]
	if f.rhel {
		fmt.Fprintf(&b, "%s - status is %s.\n link currently points to %s\n", name, mode, g.value)
		for _, p := range paths {
			fmt.Fprintf(&b, "%s - family x priority %d\n slave %s.1.gz: /usr/share/man/x.1.gz\n", p, g.alts[p], name)
		}
		fmt.Fprintf(&b, "Current `best' version is %s.\n", g.best())
		return b.String()
	}
	value := g.value
	if value == "" {
		value = "none"
	}
	fmt.Fprintf(&b, "Name: %s\nLink: %s\nSlaves:\n %s.1.gz /usr/share/man/man1/%s.1.gz\nStatus: %s\nBest: %s\nValue: %s\n", name, g.link, name, name, mode, g.best(), value)
	for _, p := range paths {
		fmt.Fprintf(&b, "\nAlternative: %s\nPriority: %d\nSlaves:\n %s.1.gz /usr/share/man/x.1.gz\n", p, g.alts[p], name)
	}
	return b.String()
}

// sync keeps root/var/lib/alternatives/<name> for every group, as RHEL does.
func (f *fake) sync() {
	if !f.rhel {
		return
	}
	dir := filepath.Join(f.root, "var", "lib", "alternatives")
	os.MkdirAll(dir, 0o755)
	entries, _ := os.ReadDir(dir)
	for _, e := range entries {
		if f.groups[e.Name()] == nil {
			os.Remove(filepath.Join(dir, e.Name()))
		}
	}
	for name := range f.groups {
		os.WriteFile(filepath.Join(dir, name), []byte("x\n"), 0o644)
	}
}

// machine is a fake machine with the programs /opt/a and /opt/b and, when withGroup, the group mz with both.
func machine(t *testing.T, rhel, withGroup bool) (*system, *fake) {
	t.Helper()
	root := t.TempDir()
	for _, p := range []string{"opt/a", "opt/b", "opt/c"} {
		if err := os.MkdirAll(filepath.Join(root, filepath.Dir(p)), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(root, p), []byte("#!/bin/sh\n"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	f := &fake{root: root, rhel: rhel, groups: map[string]*fgroup{}}
	if withGroup {
		f.groups["mz"] = &fgroup{link: "/usr/local/bin/mz", value: "/opt/b", alts: map[string]int{"/opt/a": 10, "/opt/b": 20}}
	}
	f.sync()
	tool := "update-alternatives"
	if rhel {
		tool = "alternatives"
	}
	return &system{tool: tool, rhel: rhel, root: root, isRoot: true, run: f.run}, f
}

func TestRun(t *testing.T) {
	task.Out = io.Discard
	tests := []struct {
		name      string
		withGroup bool
		inputs    map[string]string
		checkOnly bool
		calls     string
		changed   bool
	}{
		{"select in a new group", false, map[string]string{"PATH": "/opt/a", "LINK": "/usr/local/bin/mz"}, false,
			"--install /usr/local/bin/mz mz /opt/a 50|--set mz /opt/a", true},
		{"select is the default state", true, map[string]string{"PATH": "/opt/a"}, false, "--set mz /opt/a", true},
		{"select an auto choice pins it", true, map[string]string{"PATH": "/opt/b", "STATE": "selected"}, false, "--set mz /opt/b", true},
		{"add and select in an existing group", true, map[string]string{"PATH": "/opt/c", "PRIORITY": "5"}, false,
			"--install /usr/local/bin/mz mz /opt/c 5|--set mz /opt/c", true},
		{"present adds only", true, map[string]string{"PATH": "/opt/c", "STATE": "present"}, false,
			"--install /usr/local/bin/mz mz /opt/c 50", true},
		{"present kept", true, map[string]string{"PATH": "/opt/a", "STATE": "present"}, false, "", false},
		{"present new group", false, map[string]string{"PATH": "/opt/a", "LINK": "/usr/local/bin/mz", "STATE": "present"}, false,
			"--install /usr/local/bin/mz mz /opt/a 50", true},
		{"existing priority kept", true, map[string]string{"PATH": "/opt/a", "STATE": "present", "PRIORITY": "99"}, false, "", false},
		{"existing link kept", true, map[string]string{"PATH": "/opt/c", "STATE": "present", "LINK": "/usr/bin/other"}, false,
			"--install /usr/local/bin/mz mz /opt/c 50", true},
		{"auto already", true, map[string]string{"STATE": "auto"}, false, "", false},
		{"absent removes", true, map[string]string{"PATH": "/opt/a", "STATE": "absent"}, false, "--remove mz /opt/a", true},
		{"absent missing alternative", true, map[string]string{"PATH": "/opt/c", "STATE": "absent"}, false, "", false},
		{"absent missing group", false, map[string]string{"PATH": "/opt/gone", "STATE": "absent"}, false, "", false},
		{"checkOnly new group", false, map[string]string{"PATH": "/opt/a", "LINK": "/usr/local/bin/mz"}, true, "", true},
		{"checkOnly select", true, map[string]string{"PATH": "/opt/a"}, true, "", true},
		{"checkOnly absent", true, map[string]string{"PATH": "/opt/a", "STATE": "absent"}, true, "", true},
		{"checkOnly kept", true, map[string]string{"PATH": "/opt/a", "STATE": "present"}, true, "", false},
	}
	for _, rhel := range []bool{false, true} {
		for _, tt := range tests {
			t.Run(fmt.Sprintf("%s/rhel=%v", tt.name, rhel), func(t *testing.T) {
				t.Setenv("INPUT_NAME", "mz")
				for k, v := range tt.inputs {
					t.Setenv("INPUT_"+k, v)
				}
				s, f := machine(t, rhel, tt.withGroup)
				if rhel && tt.calls != "" && tt.withGroup && strings.Contains(tt.calls, "--install") {
					// --display shows no link, so an existing group's link comes from the input.
					t.Setenv("INPUT_LINK", "/usr/local/bin/mz")
				}
				r := &task.Run{CheckOnly: tt.checkOnly}
				if err := run(r, s); err != nil {
					t.Fatal(err)
				}
				if got := strings.Join(f.calls, "|"); got != tt.calls || r.Changed != tt.changed {
					t.Errorf("calls %q changed %v, want %q %v", got, r.Changed, tt.calls, tt.changed)
				}
				// The second identical run changes nothing.
				f.calls = nil
				r = &task.Run{CheckOnly: tt.checkOnly}
				if err := run(r, s); err != nil {
					t.Fatal(err)
				}
				if !tt.checkOnly && (r.Changed || len(f.calls) != 0) {
					t.Errorf("second run: calls %q changed %v, want none", f.calls, r.Changed)
				}
			})
		}
	}
}

func TestAutoFromManual(t *testing.T) {
	task.Out = io.Discard
	t.Setenv("INPUT_NAME", "mz")
	t.Setenv("INPUT_STATE", "auto")
	for _, rhel := range []bool{false, true} {
		s, f := machine(t, rhel, true)
		f.groups["mz"].manual, f.groups["mz"].value = true, "/opt/a"
		r := &task.Run{}
		if err := run(r, s); err != nil || !r.Changed || strings.Join(f.calls, "|") != "--auto mz" {
			t.Errorf("rhel=%v: err %v changed %v calls %q", rhel, err, r.Changed, f.calls)
		}
		if f.groups["mz"].value != "/opt/b" {
			t.Errorf("rhel=%v: value %q, want the best /opt/b", rhel, f.groups["mz"].value)
		}
	}
}

func TestRunErrors(t *testing.T) {
	task.Out = io.Discard
	tests := []struct {
		name      string
		rhel      bool
		withGroup bool
		notRoot   bool
		noTool    bool
		inputs    map[string]string
		want      string
	}{
		{"new group needs link", false, false, false, false, map[string]string{"PATH": "/opt/a"}, "input link is needed"},
		{"rhel new alternative needs link", true, true, false, false, map[string]string{"PATH": "/opt/c"}, "input link is needed"},
		{"auto on a missing group", false, false, false, false, map[string]string{"STATE": "auto"}, "does not exist"},
		{"path does not exist", false, true, false, false, map[string]string{"PATH": "/opt/nope"}, "input path /opt/nope does not exist"},
		{"no tool", false, true, false, true, map[string]string{"PATH": "/opt/a"}, "neither update-alternatives nor alternatives"},
		{"not root", false, true, true, false, map[string]string{"PATH": "/opt/a"}, "needs root"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Setenv("INPUT_NAME", "mz")
			for k, v := range tt.inputs {
				t.Setenv("INPUT_"+k, v)
			}
			s, f := machine(t, tt.rhel, tt.withGroup)
			s.isRoot = !tt.notRoot
			if tt.noTool {
				s.tool = ""
			}
			r := &task.Run{}
			err := run(r, s)
			// None of these failures changed anything (the root check runs before r.Change), so none reports a change.
			if err == nil || !strings.Contains(err.Error(), tt.want) || len(f.calls) != 0 || r.Changed {
				t.Errorf("err %v, calls %q, changed %v; want an error with %q, no calls and no change", err, f.calls, r.Changed, tt.want)
			}
		})
	}
}

// Not root still allows a checkOnly run, which only reads.
func TestCheckOnlyNotRoot(t *testing.T) {
	task.Out = io.Discard
	t.Setenv("INPUT_NAME", "mz")
	t.Setenv("INPUT_PATH", "/opt/a")
	s, f := machine(t, false, true)
	s.isRoot = false
	r := &task.Run{CheckOnly: true}
	if err := run(r, s); err != nil || !r.Changed || len(f.calls) != 0 {
		t.Errorf("err %v changed %v calls %q", err, r.Changed, f.calls)
	}
}

func TestToolErrors(t *testing.T) {
	task.Out = io.Discard
	t.Setenv("INPUT_NAME", "mz")
	t.Setenv("INPUT_PATH", "/opt/a")
	s, f := machine(t, false, true)
	f.fail = errors.New("update-alternatives --set mz /opt/a: boom")
	if err := run(&task.Run{}, s); err == nil || !strings.Contains(err.Error(), "boom") {
		t.Errorf("err %v", err)
	}
	// A query that fails for another reason than a missing group is an error, not "missing".
	boom := errors.New("update-alternatives --query mz: permission denied")
	s.run = func(...string) (string, error) { return "", boom }
	if err := run(&task.Run{}, s); !errors.Is(err, boom) {
		t.Errorf("err %v", err)
	}
}

// The parsers read the real outputs captured from Debian trixie and a RHEL style --display.
func TestParse(t *testing.T) {
	q := parseQuery("Name: mzfake\nLink: /usr/local/bin/mzfake\nStatus: manual\nBest: /usr/local/bin/mzb\nValue: /usr/local/bin/mza\n\n" +
		"Alternative: /usr/local/bin/mza\nPriority: 10\n\nAlternative: /usr/local/bin/mzb\nPriority: 20\n")
	if !q.manual || q.value != "/usr/local/bin/mza" || q.link != "/usr/local/bin/mzfake" || q.alts["/usr/local/bin/mzb"] != 20 || len(q.alts) != 2 {
		t.Errorf("query %+v", q)
	}
	d := parseDisplay("java - status is auto.\n link currently points to /usr/lib/jvm/j17/bin/java\n link java is /usr/bin/java\n" +
		"/usr/lib/jvm/j17/bin/java - family java-17 priority 17000\n slave keytool: /usr/lib/jvm/j17/bin/keytool\n" +
		"/usr/lib/jvm/j21/bin/java - priority 21000\nCurrent `best' version is /usr/lib/jvm/j21/bin/java.\n")
	if d.manual || d.value != "/usr/lib/jvm/j17/bin/java" || d.link != "/usr/bin/java" || d.alts["/usr/lib/jvm/j17/bin/java"] != 17000 ||
		d.alts["/usr/lib/jvm/j21/bin/java"] != 21000 || len(d.alts) != 2 {
		t.Errorf("display %+v", d)
	}
}
