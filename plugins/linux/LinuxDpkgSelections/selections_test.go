// SPDX-License-Identifier: Apache-2.0

package main

import (
	"bytes"
	"fmt"
	"io"
	"slices"
	"sort"
	"strings"
	"testing"

	"minzo.dev/plugins/internal/task"
)

// fake is dpkg's selection list, answering as dpkg 1.22 on Debian trixie does. It records each
// --set-selections call and its stdin.
type fake struct {
	sel      map[string]string // name[:arch] as dpkg lists it -> selection
	missing  bool              // dpkg is not on PATH
	calls    []string
	stdins   []string
	getErr   *result
	setRes   *result         // what --set-selections returns when set
	avail    map[string]bool // packages of the available database that are not installed
	availErr *result
	stale    bool // --set-selections ignores even an available package, as with a stale list
}

func (f *fake) has(name string) bool { return name == "dpkg" && !f.missing }

func (f *fake) run(stdin, name string, args ...string) (result, error) {
	if name != "dpkg" {
		return result{}, fmt.Errorf("exec: %q: executable file not found in $PATH", name)
	}
	switch {
	case len(args) == 3 && args[0] == "--get-selections" && args[1] == "--":
		if f.getErr != nil {
			return *f.getErr, nil
		}
		want := args[2]
		var names []string
		for n := range f.sel {
			// dpkg matches the name with or without the arch; with an arch only that arch.
			if n == want || base(n) == want || strings.Contains(want, ":") && n == base(want) {
				names = append(names, n)
			}
		}
		if len(names) == 0 {
			return result{errOut: "dpkg: no packages found matching " + want + "\n"}, nil
		}
		sort.Strings(names)
		var b strings.Builder
		for _, n := range names {
			fmt.Fprintf(&b, "%s\t\t\t\t\t%s\n", n, f.sel[n])
		}
		return result{out: b.String()}, nil
	case len(args) == 3 && args[0] == "--print-avail" && args[1] == "--":
		if f.availErr != nil {
			return *f.availErr, nil
		}
		if f.avail[args[2]] {
			return result{out: "Package: " + args[2] + "\n"}, nil
		}
		return result{errOut: "dpkg-query: package '" + args[2] + "' is not available\n", code: 1}, nil
	case len(args) == 1 && args[0] == "--set-selections":
		f.calls = append(f.calls, "dpkg --set-selections")
		f.stdins = append(f.stdins, stdin)
		if f.setRes != nil {
			return *f.setRes, nil
		}
		fl := strings.Fields(stdin)
		for n := range f.sel {
			if n == fl[0] || base(n) == fl[0] || n == base(fl[0]) {
				f.sel[n] = fl[1]
				return result{}, nil
			}
		}
		if f.avail[fl[0]] && !f.stale {
			f.sel[fl[0]] = fl[1]
			return result{}, nil
		}
		return result{errOut: "dpkg: warning: package not in status nor available database at line 1: " + fl[0] + "\n" +
			"dpkg: warning: found unknown packages; this might mean the available database\nis outdated\n"}, nil
	}
	return result{code: 2, errOut: "dpkg: error: unknown option"}, nil
}

func machine() (*system, *fake) {
	f := &fake{sel: map[string]string{"bash": "install", "libc6:amd64": "install", "mzheld": "hold", "mzgone": "deinstall",
		"multi:amd64": "install", "multi:i386": "install"}, avail: map[string]bool{"mzavail": true}}
	return &system{isRoot: true, has: f.has, run: f.run}, f
}

func capture(t *testing.T, r *task.Run, s *system) (string, error) {
	t.Helper()
	var b bytes.Buffer
	task.Out = &b
	defer func() { task.Out = io.Discard }()
	err := run(r, s)
	return b.String(), err
}

func TestRun(t *testing.T) {
	tests := []struct {
		name, pkg, selection string
		checkOnly            bool
		stdin                string
		changed              bool
		before, after        string
	}{
		{"hold", "bash", "hold", false, "bash hold\n", true, "install", "hold"},
		{"install kept", "bash", "install", false, "", false, "install", "install"},
		{"unhold", "mzheld", "install", false, "mzheld install\n", true, "hold", "install"},
		{"hold kept", "mzheld", "hold", false, "", false, "hold", "hold"},
		{"purge", "mzgone", "purge", false, "mzgone purge\n", true, "deinstall", "purge"},
		{"deinstall kept", "mzgone", "deinstall", false, "", false, "deinstall", "deinstall"},
		{"name without the arch", "libc6", "hold", false, "libc6 hold\n", true, "install", "hold"},
		{"name with the arch", "libc6:amd64", "hold", false, "libc6:amd64 hold\n", true, "install", "hold"},
		{"one arch of a package of two", "multi:i386", "hold", false, "multi:i386 hold\n", true, "install", "hold"},
		{"arch given for a package listed without", "bash:amd64", "hold", false, "bash:amd64 hold\n", true, "install", "hold"},
		{"unknown deinstall", "nosuchpkg", "deinstall", false, "", false, "not present", "not present"},
		{"unknown purge", "nosuchpkg", "purge", false, "", false, "not present", "not present"},
		{"pick list in any case", "bash", "HOLD", false, "bash hold\n", true, "install", "hold"},
		{"checkOnly change", "bash", "hold", true, "", true, "install", "hold"},
		{"checkOnly kept", "bash", "install", true, "", false, "install", "install"},
		{"available package held", "mzavail", "hold", false, "mzavail hold\n", true, "not present", "hold"},
		{"checkOnly available package", "mzavail", "install", true, "", true, "not present", "install"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Setenv("INPUT_NAME", tt.pkg)
			t.Setenv("INPUT_SELECTION", tt.selection)
			s, f := machine()
			r := &task.Run{CheckOnly: tt.checkOnly}
			out, err := capture(t, r, s)
			if err != nil {
				t.Fatal(err)
			}
			if got := strings.Join(f.stdins, ""); got != tt.stdin || r.Changed != tt.changed {
				t.Errorf("stdin %q changed %v, want %q %v", got, r.Changed, tt.stdin, tt.changed)
			}
			if !strings.Contains(out, "variable=before;isOutput=true]"+tt.before+"\n") || !strings.Contains(out, "variable=after;isOutput=true]"+tt.after+"\n") {
				t.Errorf("want before %q after %q:\n%s", tt.before, tt.after, out)
			}
			f.calls, f.stdins = nil, nil
			r = &task.Run{CheckOnly: tt.checkOnly}
			if _, err := capture(t, r, s); err != nil {
				t.Fatal(err)
			}
			if !tt.checkOnly && (r.Changed || len(f.calls) != 0) {
				t.Errorf("second run: calls %q changed %v, want none", f.calls, r.Changed)
			}
		})
	}
}

func TestDiff(t *testing.T) {
	t.Setenv("INPUT_NAME", "bash")
	t.Setenv("INPUT_SELECTION", "hold")
	t.Setenv("INPUT_DIFF", "true")
	s, _ := machine()
	out, err := capture(t, &task.Run{CheckOnly: true}, s)
	if err != nil || !strings.Contains(out, "-install\n") || !strings.Contains(out, "+hold\n") || !strings.Contains(out, "Would set the selection of bash from install to hold") {
		t.Errorf("err %v\n%s", err, out)
	}
	t.Setenv("INPUT_DIFF", "false")
	if out, _ := capture(t, &task.Run{CheckOnly: true}, s); strings.Contains(out, "+hold") {
		t.Errorf("diff false logs a diff:\n%s", out)
	}
}

func TestErrors(t *testing.T) {
	tests := []struct {
		name, pkg, selection string
		setup                func(s *system, f *fake)
		want                 string
		changed              bool
	}{
		{"no dpkg", "bash", "hold", func(_ *system, f *fake) { f.missing = true }, "dpkg is not on PATH", false},
		{"not root", "bash", "hold", func(s *system, _ *fake) { s.isRoot = false }, "needs root: run the agent as root", true},
		{"two architectures", "multi", "hold", nil, "more than one architecture (multi:amd64, multi:i386)", false},
		{"get fails", "bash", "hold", func(_ *system, f *fake) { f.getErr = &result{code: 2, errOut: "dpkg: error: database locked"} }, "database locked", false},
		{"set fails", "bash", "hold", func(_ *system, f *fake) { f.setRes = &result{code: 2, errOut: "dpkg: error: unknown wanted status"} }, "exited with code 2: dpkg: error: unknown wanted status", true},
		{"unknown install", "nosuchpkg", "install", nil, "dpkg ignored the selection: nosuchpkg", false},
		{"unknown hold", "nosuchpkg", "hold", nil, "dpkg ignored the selection", false},
		{"stale available list", "mzavail", "hold", func(_ *system, f *fake) { f.stale = true }, "dpkg ignored the selection: mzavail", false},
		{"print-avail fails", "nosuchpkg", "hold", func(_ *system, f *fake) { f.availErr = &result{code: 2, errOut: "dpkg-query: error: db locked"} }, "--print-avail nosuchpkg exited with code 2: dpkg-query: error: db locked", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			task.Out = io.Discard
			t.Setenv("INPUT_NAME", tt.pkg)
			t.Setenv("INPUT_SELECTION", tt.selection)
			s, f := machine()
			if tt.setup != nil {
				tt.setup(s, f)
			}
			r := &task.Run{}
			err := run(r, s)
			if err == nil || !strings.Contains(err.Error(), tt.want) || r.Changed != tt.changed {
				t.Errorf("err %v changed %v, want an error with %q, changed %v", err, r.Changed, tt.want, tt.changed)
			}
			// Only a started change may call --set-selections; not root stops before the call. With a stale
			// available list dpkg is called and ignores the selection, so nothing changed.
			if tt.name != "stale available list" && (!tt.changed || tt.name == "not root") {
				if len(f.calls) != 0 {
					t.Errorf("calls %q", f.calls)
				}
			}
		})
	}
}

// checkOnly only reads, so it works without root.
func TestCheckOnlyNotRoot(t *testing.T) {
	task.Out = io.Discard
	t.Setenv("INPUT_NAME", "bash")
	t.Setenv("INPUT_SELECTION", "hold")
	s, f := machine()
	s.isRoot = false
	r := &task.Run{CheckOnly: true}
	if err := run(r, s); err != nil || !r.Changed || len(f.calls) != 0 {
		t.Errorf("err %v changed %v calls %q", err, r.Changed, f.calls)
	}
}

// The name goes to dpkg after --, and the stdin is one line.
func TestArgs(t *testing.T) {
	task.Out = io.Discard
	t.Setenv("INPUT_NAME", "bash")
	t.Setenv("INPUT_SELECTION", "hold")
	var got [][]string
	s, f := machine()
	s.run = func(stdin, name string, args ...string) (result, error) {
		got = append(got, append([]string{name}, args...))
		return f.run(stdin, name, args...)
	}
	if err := run(&task.Run{}, s); err != nil {
		t.Fatal(err)
	}
	want := [][]string{{"dpkg", "--get-selections", "--", "bash"}, {"dpkg", "--set-selections"}}
	if !slices.EqualFunc(got, want, slices.Equal) || f.stdins[0] != "bash hold\n" {
		t.Errorf("got %q stdin %q", got, f.stdins)
	}
}

// A package dpkg cannot take fails the same way in checkOnly as in a real run, before any change.
func TestUnknownCheckOnly(t *testing.T) {
	task.Out = io.Discard
	t.Setenv("INPUT_NAME", "nosuchpkg")
	t.Setenv("INPUT_SELECTION", "install")
	for _, checkOnly := range []bool{false, true} {
		s, f := machine()
		r := &task.Run{CheckOnly: checkOnly}
		err := run(r, s)
		if err == nil || !strings.Contains(err.Error(), "dpkg ignored the selection") || r.Changed || len(f.calls) != 0 {
			t.Errorf("checkOnly %v: err %v changed %v calls %q", checkOnly, err, r.Changed, f.calls)
		}
	}
}
