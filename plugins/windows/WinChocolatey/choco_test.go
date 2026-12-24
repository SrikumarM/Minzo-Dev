// SPDX-License-Identifier: Apache-2.0

package main

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"minzo.dev/plugins/internal/task"
)

const exe = `C:\ProgramData\chocolatey\bin\choco.exe`

// fake is a Chocolatey install held in maps. Exec changes them as choco would, so a second run of
// the same inputs sees the result of the first.
type fake struct {
	version   string            // what choco --version prints
	installed map[string]string // id as listed -> version
	latest    map[string]string // id -> newest version on the source
	pinned    map[string]bool
	missing   bool // no choco.exe
	notAdmin  bool
	code      int  // exit code of every Exec
	noop      bool // Exec exits code but changes nothing
	listCode  int
	readErr   error
	reads     []string
	calls     []string // changing calls only
}

func newFake() *fake {
	return &fake{version: "2.4.1", installed: map[string]string{}, latest: map[string]string{}, pinned: map[string]bool{}}
}

func (f *fake) Find() (string, error) {
	if f.missing {
		return "", errNoChoco
	}
	return exe, nil
}

func (f *fake) Elevated() bool { return !f.notAdmin }

func (f *fake) old() bool { return !strings.HasPrefix(f.version, "2.") }

func (f *fake) Read(path string, args ...string) (string, int, error) {
	if path != exe {
		return "", 1, fmt.Errorf("ran %s", path)
	}
	line := strings.Join(args, " ")
	f.reads = append(f.reads, line)
	if f.readErr != nil {
		return "", 0, f.readErr
	}
	var b strings.Builder
	switch {
	case line == "--version":
		return f.version + "\n", 0, nil
	case line == "list --limit-output" && !f.old(), line == "list --local-only --limit-output" && f.old():
		if f.listCode != 0 {
			return "Chocolatey failed\n", f.listCode, nil
		}
		for _, id := range sorted(f.installed) {
			fmt.Fprintf(&b, "%s|%s\r\n", id, f.installed[id])
		}
		if len(f.installed) == 0 {
			return "", 2, nil // enhanced exit codes: nothing found
		}
	case strings.HasPrefix(line, "outdated --limit-output"):
		n := 0
		for _, id := range sorted(f.installed) {
			if l, ok := f.latest[strings.ToLower(id)]; ok && l != f.installed[id] {
				fmt.Fprintf(&b, "%s|%s|%s|%v\n", id, f.installed[id], l, f.pinned[strings.ToLower(id)])
				n++
			}
		}
		if n > 0 {
			return b.String(), 2, nil
		}
	case line == "pin list --limit-output":
		for _, id := range sorted(f.installed) {
			if f.pinned[strings.ToLower(id)] {
				fmt.Fprintf(&b, "%s|%s\n", id, f.installed[id])
			}
		}
	default:
		return "unknown command", 1, nil
	}
	return b.String(), 0, nil
}

func (f *fake) Exec(path string, args ...string) (int, error) {
	f.calls = append(f.calls, strings.Join(args, " "))
	if f.noop || f.code != 0 && f.code != 3010 && f.code != 1641 {
		return f.code, nil
	}
	val := func(flag string) string {
		for i, a := range args {
			if a == flag && i+1 < len(args) {
				return args[i+1]
			}
		}
		return ""
	}
	switch args[0] {
	case "install", "upgrade":
		id := strings.ToLower(args[1])
		if args[0] == "upgrade" && f.pinned[id] {
			return 0, nil // choco skips a pinned package and still exits 0
		}
		v := val("--version")
		if v == "" {
			if v = f.latest[id]; v == "" {
				v = "1.0.0"
			}
		}
		f.installed[f.key(args[1])] = v
	case "uninstall":
		delete(f.installed, f.key(args[1]))
		delete(f.pinned, strings.ToLower(args[1]))
	case "pin":
		f.pinned[strings.ToLower(val("--name"))] = args[1] == "add"
	}
	return f.code, nil
}

// key is the listed spelling of id, or id itself when it is not installed.
func (f *fake) key(id string) string {
	for k := range f.installed {
		if strings.EqualFold(k, id) {
			return k
		}
	}
	return id
}

func sorted(m map[string]string) []string {
	var ks []string
	for k := range m {
		ks = append(ks, k)
	}
	sort.Strings(ks)
	return ks
}

func setInputs(t *testing.T, in map[string]string) {
	t.Helper()
	for _, k := range []string{"names", "state", "source", "pin"} {
		t.Setenv("INPUT_"+task.EnvName(k), in[k])
	}
}

func TestRun(t *testing.T) {
	feed := t.TempDir()
	tests := []struct {
		name      string
		inputs    map[string]string
		version   string
		installed map[string]string
		latest    map[string]string
		pinned    []string
		code      int
		checkOnly bool
		calls     string
		out       string
	}{
		{name: "install a missing package", inputs: map[string]string{"names": "git"},
			calls: "install git -y --no-progress", out: "restartNeeded;isOutput=true]false"},
		{name: "installed is kept", inputs: map[string]string{"names": "git"}, installed: map[string]string{"git": "2.43.0"},
			out: "Package git: installed, version 2.43.0"},
		{name: "ids match without case", inputs: map[string]string{"names": "GIT"}, installed: map[string]string{"git": "2.43.0"}},
		{name: "chocolatey 1.x lists with --local-only", version: "1.4.0", inputs: map[string]string{"names": "git"},
			calls: "install git -y --no-progress"},
		{name: "chocolatey 0.10 is old too", version: "0.10.15", inputs: map[string]string{"names": "git"},
			installed: map[string]string{"git": "2.0"}},
		{name: "several names, one with a version", inputs: map[string]string{"names": "git, 7zip\n\n nodejs-lts = 20.11.1 \r\n"},
			installed: map[string]string{"7zip": "23.1.0"},
			calls:     "install git -y --no-progress|install nodejs-lts -y --no-progress --version 20.11.1"},
		{name: "another version is changed", inputs: map[string]string{"names": "git=2.40.0"}, installed: map[string]string{"git": "2.43.0"},
			calls: "upgrade git -y --no-progress --version 2.40.0 --allow-downgrade"},
		{name: "the same version written otherwise is kept", inputs: map[string]string{"names": "git=2.40"},
			installed: map[string]string{"git": "2.40.0.0"}},
		{name: "a prerelease version", inputs: map[string]string{"names": "tool=2.0.0-beta.1"},
			calls: "install tool -y --no-progress --version 2.0.0-beta.1"},
		{name: "present does not upgrade", inputs: map[string]string{"names": "git"},
			installed: map[string]string{"git": "2.40.0"}, latest: map[string]string{"git": "2.43.0"}},
		{name: "latest upgrades an outdated package", inputs: map[string]string{"names": "git", "state": "Latest"},
			installed: map[string]string{"git": "2.40.0"}, latest: map[string]string{"git": "2.43.0"},
			calls: "upgrade git -y --no-progress", out: "upgrade git from 2.40.0 to 2.43.0"},
		{name: "latest keeps an up to date package", inputs: map[string]string{"names": "git", "state": "latest"},
			installed: map[string]string{"git": "2.43.0"}, latest: map[string]string{"git": "2.43.0"}},
		{name: "latest installs a missing package", inputs: map[string]string{"names": "git", "state": "latest"},
			calls: "install git -y --no-progress"},
		{name: "a source is passed on", inputs: map[string]string{"names": "git\nvim", "state": "latest", "source": "https://feed.example.test/api/v2/"},
			installed: map[string]string{"vim": "9.0"}, latest: map[string]string{"vim": "9.1"},
			calls: "install git -y --no-progress --source https://feed.example.test/api/v2/|upgrade vim -y --no-progress --source https://feed.example.test/api/v2/",
			out:   "Source: https://feed.example.test/api/v2/"},
		{name: "a local folder source", inputs: map[string]string{"names": "mzapp=1.0.0", "source": feed},
			calls: "install mzapp -y --no-progress --version 1.0.0 --source " + feed},
		{name: "absent removes", inputs: map[string]string{"names": "git\nvim", "state": "absent"},
			installed: map[string]string{"git": "2.43.0"}, pinned: []string{"git"}, calls: "uninstall git -y --no-progress"},
		{name: "absent keeps a missing package", inputs: map[string]string{"names": "git", "state": "absent"}},
		{name: "pin an installed package", inputs: map[string]string{"names": "git", "pin": "true"},
			installed: map[string]string{"git": "2.43.0"}, calls: "pin add --name git"},
		{name: "a pinned package is kept", inputs: map[string]string{"names": "git", "pin": "TRUE"},
			installed: map[string]string{"git": "2.43.0"}, pinned: []string{"git"}},
		{name: "unpin", inputs: map[string]string{"names": "git", "pin": "false"},
			installed: map[string]string{"git": "2.43.0"}, pinned: []string{"git"}, calls: "pin remove --name git"},
		{name: "unpin of an unpinned package changes nothing", inputs: map[string]string{"names": "git", "pin": "false"},
			installed: map[string]string{"git": "2.43.0"}},
		{name: "install and pin", inputs: map[string]string{"names": "git", "pin": "true"},
			calls: "install git -y --no-progress|pin add --name git"},
		{name: "latest on a pinned package with pin true", inputs: map[string]string{"names": "git", "state": "latest", "pin": "true"},
			installed: map[string]string{"git": "2.40.0"}, latest: map[string]string{"git": "2.43.0"}, pinned: []string{"git"},
			calls: "pin remove --name git|upgrade git -y --no-progress|pin add --name git"},
		{name: "version change on a pinned package with pin false", inputs: map[string]string{"names": "git=2.43.0", "pin": "false"},
			installed: map[string]string{"git": "2.40.0"}, pinned: []string{"git"},
			calls: "pin remove --name git|upgrade git -y --no-progress --version 2.43.0 --allow-downgrade"},
		{name: "a pinned package needing no change is fine without pin", inputs: map[string]string{"names": "git=2.40.0"},
			installed: map[string]string{"git": "2.40.0"}, pinned: []string{"git"}},
		{name: "3010 asks for a restart", inputs: map[string]string{"names": "dotnet-runtime"}, code: 3010,
			calls: "install dotnet-runtime -y --no-progress", out: "restartNeeded;isOutput=true]true"},
		{name: "1641 asks for a restart", inputs: map[string]string{"names": "dotnet-runtime"}, code: 1641,
			calls: "install dotnet-runtime -y --no-progress", out: "A restart is needed"},
		{name: "checkOnly changes nothing", inputs: map[string]string{"names": "git\nvim=9.1", "pin": "true"}, checkOnly: true,
			installed: map[string]string{"vim": "9.0"}, out: "Would install git (checkOnly)"},
		{name: "checkOnly on an unpinned latest upgrade", inputs: map[string]string{"names": "git", "state": "latest"}, checkOnly: true,
			installed: map[string]string{"git": "2.40.0"}, latest: map[string]string{"git": "2.43.0"}, out: "Would upgrade git from 2.40.0 to 2.43.0"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			setInputs(t, tt.inputs)
			f := newFake()
			if tt.version != "" {
				f.version = tt.version
			}
			for k, v := range tt.installed {
				f.installed[k] = v
			}
			for k, v := range tt.latest {
				f.latest[k] = v
			}
			for _, p := range tt.pinned {
				f.pinned[p] = true
			}
			f.code = tt.code
			before := fmt.Sprint(f.installed, f.pinned)

			var out bytes.Buffer
			task.Out = &out
			r := &task.Run{CheckOnly: tt.checkOnly}
			if err := run(r, f); err != nil {
				t.Fatalf("%v\n%s", err, out.String())
			}
			want := tt.calls
			if tt.checkOnly {
				want = ""
			}
			if got := strings.Join(f.calls, "|"); got != want {
				t.Errorf("calls %q, want %q", got, want)
			}
			if wantChanged := tt.calls != "" || tt.checkOnly; r.Changed != wantChanged {
				t.Errorf("changed %v, want %v", r.Changed, wantChanged)
			}
			if !strings.Contains(out.String(), tt.out) {
				t.Errorf("output %q lacks %q", out.String(), tt.out)
			}
			if tt.checkOnly {
				if after := fmt.Sprint(f.installed, f.pinned); after != before {
					t.Errorf("checkOnly changed the state: %s, was %s", after, before)
				}
				return
			}
			// The second run of the same inputs changes nothing.
			f.calls, f.code = nil, 0
			r = &task.Run{}
			if err := run(r, f); err != nil || r.Changed || len(f.calls) > 0 {
				t.Errorf("second run: err %v changed %v calls %q", err, r.Changed, f.calls)
			}
		})
	}
}

func TestReadsOnlyWhatIsNeeded(t *testing.T) {
	task.Out = &bytes.Buffer{}
	setInputs(t, map[string]string{"names": "git"})
	f := newFake()
	if err := run(&task.Run{}, f); err != nil {
		t.Fatal(err)
	}
	// Present without a pin needs no outdated or pin list; after the install the list is read again.
	if got := strings.Join(f.reads, "|"); got != "--version|list --limit-output|list --limit-output" {
		t.Errorf("reads %q", got)
	}
}

func TestRunErrors(t *testing.T) {
	boom := errors.New("boom")
	tests := []struct {
		name   string
		inputs map[string]string
		setup  func(f *fake)
		want   string
		calls  string
	}{
		{"choco missing", map[string]string{"names": "git"}, func(f *fake) { f.missing = true }, "Chocolatey is not installed", ""},
		{"version unreadable", map[string]string{"names": "git"}, func(f *fake) { f.version = "Chocolatey" }, "cannot read the Chocolatey version", ""},
		{"read fails", map[string]string{"names": "git"}, func(f *fake) { f.readErr = boom }, "boom", ""},
		{"list fails", map[string]string{"names": "git"}, func(f *fake) { f.listCode = 1 }, "exited with code 1", ""},
		{"not administrator", map[string]string{"names": "git"}, func(f *fake) { f.notAdmin = true }, "needs an agent running as administrator", ""},
		{"install fails", map[string]string{"names": "nosuchpkg"}, func(f *fake) { f.code = 1 }, "choco install exited with code 1", "install nosuchpkg -y --no-progress"},
		{"pending reboot code is a failure", map[string]string{"names": "git"}, func(f *fake) { f.code = 350 }, "code 350", "install git -y --no-progress"},
		{"install reports success but installs nothing", map[string]string{"names": "git"}, func(f *fake) { f.noop = true },
			"git is still not installed", "install git -y --no-progress"},
		{"version not reached", map[string]string{"names": "git=2.40"}, func(f *fake) { f.installed["git"] = "2.43.0"; f.noop = true },
			"not 2.40", "upgrade git -y --no-progress --version 2.40 --allow-downgrade"},
		{"uninstall leaves it", map[string]string{"names": "git", "state": "absent"}, func(f *fake) { f.installed["git"] = "2.43.0"; f.noop = true },
			"still installed", "uninstall git -y --no-progress"},
		{"pinned version change without pin", map[string]string{"names": "git=2.43.0"},
			func(f *fake) { f.installed["git"] = "2.40.0"; f.pinned["git"] = true }, "set the input pin", ""},
		{"pinned latest without pin", map[string]string{"names": "vim\ngit", "state": "latest"},
			func(f *fake) { f.installed["git"] = "2.40.0"; f.latest["git"] = "2.43.0"; f.pinned["git"] = true }, "git is pinned", ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			task.Out = &bytes.Buffer{}
			setInputs(t, tt.inputs)
			f := newFake()
			tt.setup(f)
			r := &task.Run{}
			err := run(r, f)
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Errorf("err %v, want %q", err, tt.want)
			}
			if got := strings.Join(f.calls, "|"); got != tt.calls {
				t.Errorf("calls %q, want %q", got, tt.calls)
			}
		})
	}
}

// Reading and checkOnly work without administrator rights.
func TestCheckOnlyNeedsNoAdmin(t *testing.T) {
	task.Out = &bytes.Buffer{}
	setInputs(t, map[string]string{"names": "git"})
	f := newFake()
	f.notAdmin = true
	r := &task.Run{CheckOnly: true}
	if err := run(r, f); err != nil || !r.Changed || len(f.calls) > 0 {
		t.Errorf("err %v changed %v calls %q", err, r.Changed, f.calls)
	}
}

func TestFindChoco(t *testing.T) {
	dir := t.TempDir()
	bin := filepath.Join(dir, "bin", "choco.exe")
	os.MkdirAll(filepath.Dir(bin), 0o755)
	os.WriteFile(bin, nil, 0o644)
	isFile := func(p string) bool { fi, err := os.Stat(p); return err == nil && fi.Mode().IsRegular() }
	notFound := func(string) (string, error) { return "", errors.New("not found") }
	env := func(v string) func(string) string {
		return func(k string) string {
			if k == "ChocolateyInstall" {
				return v
			}
			return ""
		}
	}
	if p, err := findChoco(func(string) (string, error) { return `C:\on\path\choco.exe`, nil }, env(""), isFile); err != nil || p != `C:\on\path\choco.exe` {
		t.Errorf("PATH: %q %v", p, err)
	}
	if p, err := findChoco(notFound, env(dir), isFile); err != nil || p != bin {
		t.Errorf("ChocolateyInstall: %q %v", p, err)
	}
	for _, v := range []string{"", "relative", t.TempDir()} {
		if _, err := findChoco(notFound, env(v), isFile); !errors.Is(err, errNoChoco) {
			t.Errorf("ChocolateyInstall %q: %v, want errNoChoco", v, err)
		}
	}
	if !strings.Contains(errNoChoco.Error(), "never installs it") {
		t.Error(errNoChoco)
	}
}

func TestNormVersion(t *testing.T) {
	same := [][2]string{{"1.2", "1.2.0"}, {"1.2.0.0", "1.2"}, {"01.02", "1.2"}, {"1.0-Beta", "1-beta"}, {"2.0.0+build5", "2"}, {"0", "0.0.0"}}
	for _, p := range same {
		if normVersion(p[0]) != normVersion(p[1]) {
			t.Errorf("%s and %s differ: %s %s", p[0], p[1], normVersion(p[0]), normVersion(p[1]))
		}
	}
	differ := [][2]string{{"1.2", "1.20"}, {"1.2.1", "1.2"}, {"1.0", "1.0-beta"}, {"10", "1.0"}}
	for _, p := range differ {
		if normVersion(p[0]) == normVersion(p[1]) {
			t.Errorf("%s and %s are the same", p[0], p[1])
		}
	}
}

func TestPairsSkipsNoise(t *testing.T) {
	m := pairs("Chocolatey v1.4.0\r\ngit|2.43.0\r\n\r\n-bad|1\r\nWARNING: x\r\n7zip|23.1.0|23.1.0|false\r\n2 packages installed.\r\n")
	if len(m) != 2 || m["git"][1] != "2.43.0" || m["7zip"][3] != "false" {
		t.Errorf("%q", m)
	}
}
