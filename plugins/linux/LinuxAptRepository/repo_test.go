// SPDX-License-Identifier: Apache-2.0

package main

import (
	"bytes"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"minzo.dev/plugins/internal/task"
)

const (
	armored = "-----BEGIN PGP PUBLIC KEY BLOCK-----\n\nmQINBF\n-----END PGP PUBLIC KEY BLOCK-----\n"
	fpr     = "0123456789ABCDEF0123456789ABCDEF01234567"
	repoA   = "deb https://repo.example.com/apt stable main"
	listA   = "/etc/apt/sources.list.d/repo_example_com_apt.list"
)

// machine is a temp root with apt-get, root rights and an Ubuntu os-release; calls records apt-get update
// runs and downloads, sleeps the waits between tries.
type machine struct {
	sys
	calls      []string
	sleeps     []time.Duration
	failUpdate int // how many updates fail before one works; -1 for all
	insecure   []bool
	notRoot    bool
	noApt      bool
}

func newMachine(t *testing.T) *machine {
	m := &machine{}
	m.sys = sys{
		root:   t.TempDir(),
		isRoot: func() bool { return !m.notRoot },
		has:    func(n string) bool { return n == "apt-get" && !m.noApt },
		update: func() error {
			m.calls = append(m.calls, "apt-get update")
			if m.failUpdate != 0 {
				m.failUpdate--
				return errors.New("exit code 100")
			}
			return nil
		},
		sleep: func(d time.Duration) { m.sleeps = append(m.sleeps, d) },
		get: func(u string, insecure bool) ([]byte, error) {
			m.calls = append(m.calls, "get "+u)
			m.insecure = append(m.insecure, insecure)
			if strings.Contains(u, "launchpad.net") {
				return []byte(`{"signing_key_fingerprint": "` + fpr + `"}`), nil
			}
			return []byte(armored), nil
		},
	}
	m.write(t, "/etc/os-release", "ID=ubuntu\nVERSION_CODENAME=noble\nUBUNTU_CODENAME=noble\n")
	m.write(t, "/etc/apt/sources.list", "# the main archive\ndeb http://archive.example.com/ubuntu noble main\n")
	return m
}

func (m *machine) write(t *testing.T, p, s string) {
	t.Helper()
	full := filepath.Join(m.root, filepath.FromSlash(p))
	if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(full, []byte(s), 0o644); err != nil {
		t.Fatal(err)
	}
}

func (m *machine) read(p string) (string, bool) {
	b, err := os.ReadFile(filepath.Join(m.root, filepath.FromSlash(p)))
	return string(b), err == nil
}

func (m *machine) mode(t *testing.T, p string) os.FileMode {
	t.Helper()
	fi, err := os.Stat(filepath.Join(m.root, filepath.FromSlash(p)))
	if err != nil {
		t.Fatal(err)
	}
	return fi.Mode().Perm()
}

func setInputs(t *testing.T, in map[string]string) {
	for k, v := range in {
		t.Setenv("INPUT_"+k, v)
	}
}

// try runs the task once and returns whether it changed anything, its log and its error.
func try(m *machine, checkOnly bool) (bool, string, error) {
	var log bytes.Buffer
	task.Out = &log
	defer func() { task.Out = io.Discard }()
	r := &task.Run{CheckOnly: checkOnly}
	err := run(r, m.sys)
	return r.Changed, log.String(), err
}

func runOnce(t *testing.T, m *machine, checkOnly bool) (bool, string) {
	t.Helper()
	changed, log, err := try(m, checkOnly)
	if err != nil {
		t.Fatal(err)
	}
	return changed, log
}

func TestAddCheckOnlyThenRealThenAgain(t *testing.T) {
	setInputs(t, map[string]string{"REPO": repoA})
	m := newMachine(t)
	m.notRoot = true // checkOnly needs no root
	changed, log := runOnce(t, m, true)
	if !changed || !strings.Contains(log, "Would create "+listA) || !strings.Contains(log, "Would update the package cache") {
		t.Errorf("checkOnly: changed %v, log:\n%s", changed, log)
	}
	if _, ok := m.read(listA); ok || len(m.calls) != 0 {
		t.Fatalf("checkOnly wrote the file or made calls %q", m.calls)
	}

	m.notRoot = false
	changed, log = runOnce(t, m, false)
	if !changed {
		t.Error("first run reported no change")
	}
	if got, _ := m.read(listA); got != repoA+"\n" {
		t.Errorf("file holds %q", got)
	}
	if m.mode(t, listA) != 0o644 {
		t.Errorf("a new file has mode %o, want 644", m.mode(t, listA))
	}
	if !slices.Equal(m.calls, []string{"apt-get update"}) {
		t.Errorf("calls %q, want one apt-get update", m.calls)
	}
	for _, out := range []string{"variable=repo;isOutput=true]" + repoA, "variable=sourcesAdded;isOutput=true]" + task.Escape(`["`+listA+`"]`),
		"variable=sourcesRemoved;isOutput=true]" + task.Escape("[]")} {
		if !strings.Contains(log, out) {
			t.Errorf("log has no %q:\n%s", out, log)
		}
	}

	m.calls = nil
	if changed, _ := runOnce(t, m, false); changed || len(m.calls) != 0 {
		t.Errorf("second run: changed %v, calls %q", changed, m.calls)
	}
}

// The same source written another way (spacing, option order, a final /) is already there.
func TestAlreadyPresentElsewhere(t *testing.T) {
	setInputs(t, map[string]string{"REPO": "deb [arch=amd64 signed-by=/k.asc] https://repo.example.com/apt stable main contrib"})
	m := newMachine(t)
	m.write(t, "/etc/apt/sources.list", "deb   [ signed-by=/k.asc arch=amd64 ]  https://repo.example.com/apt/ stable main contrib # ours\n")
	if changed, _ := runOnce(t, m, false); changed || len(m.calls) != 0 {
		t.Errorf("changed %v, calls %q", changed, m.calls)
	}
	if _, ok := m.read(listA); ok {
		t.Error("a second file was created")
	}
}

func TestDifferentComponentsIsAnotherSource(t *testing.T) {
	setInputs(t, map[string]string{"REPO": repoA + " contrib", "UPDATECACHE": "false"})
	m := newMachine(t)
	m.write(t, listA, repoA+"\n")
	if changed, _ := runOnce(t, m, false); !changed {
		t.Error("no change")
	}
	if got, _ := m.read(listA); got != repoA+"\n"+repoA+" contrib\n" {
		t.Errorf("file holds %q", got)
	}
	if len(m.calls) != 0 {
		t.Errorf("updateCache false ran %q", m.calls)
	}
}

func TestEnableCommentedOut(t *testing.T) {
	setInputs(t, map[string]string{"REPO": repoA, "DIFF": "true"})
	m := newMachine(t)
	m.write(t, "/etc/apt/sources.list.d/tools.list", "# tools\n#  deb https://repo.example.com/apt stable main\n")
	changed, log := runOnce(t, m, false)
	if !changed {
		t.Error("no change")
	}
	if got, _ := m.read("/etc/apt/sources.list.d/tools.list"); got != "# tools\n"+repoA+"\n" {
		t.Errorf("file holds %q", got)
	}
	if _, ok := m.read(listA); ok {
		t.Error("the entry was added to a new file instead of turned on")
	}
	if !strings.Contains(log, "-#  deb https://repo.example.com/apt stable main") || !strings.Contains(log, "+"+repoA) {
		t.Errorf("no diff in the log:\n%s", log)
	}
	if changed, _ := runOnce(t, m, false); changed {
		t.Error("second run changed")
	}
}

func TestFilenameAndCRLF(t *testing.T) {
	setInputs(t, map[string]string{"REPO": repoA, "FILENAME": "tools.list"})
	m := newMachine(t)
	m.write(t, "/etc/apt/sources.list.d/tools.list", "deb https://other.example.com/apt stable main\r\n")
	runOnce(t, m, false)
	if got, _ := m.read("/etc/apt/sources.list.d/tools.list"); got != "deb https://other.example.com/apt stable main\r\n"+repoA+"\r\n" {
		t.Errorf("file holds %q", got)
	}
}

func TestAbsent(t *testing.T) {
	setInputs(t, map[string]string{"REPO": repoA, "STATE": "absent", "DIFF": "true"})
	m := newMachine(t)
	m.write(t, "/etc/apt/sources.list", "deb http://archive.example.com/ubuntu noble main\n# deb https://repo.example.com/apt stable main\n")
	m.write(t, listA, repoA+"\n\n")
	m.write(t, "/etc/apt/sources.list.d/keep.list", "# keep me\ndeb https://repo.example.com/apt/ stable main\ndeb https://x.example.com/ s c\n")
	m.write(t, "/etc/apt/sources.list.d/debian.sources", "Types: deb\nURIs: https://repo.example.com/apt\nSuites: stable\nComponents: main\n")

	m.notRoot = true
	changed, log := runOnce(t, m, true)
	if !changed || !strings.Contains(log, "Would remove "+listA) {
		t.Errorf("checkOnly: changed %v, log:\n%s", changed, log)
	}
	m.notRoot = false
	changed, log = runOnce(t, m, false)
	if !changed {
		t.Error("no change")
	}
	if got, _ := m.read("/etc/apt/sources.list"); got != "deb http://archive.example.com/ubuntu noble main\n" {
		t.Errorf("sources.list holds %q", got)
	}
	if _, ok := m.read(listA); ok {
		t.Error("the file left empty was kept")
	}
	if got, _ := m.read("/etc/apt/sources.list.d/keep.list"); got != "# keep me\ndeb https://x.example.com/ s c\n" {
		t.Errorf("keep.list holds %q", got)
	}
	if got, _ := m.read("/etc/apt/sources.list.d/debian.sources"); !strings.Contains(got, "URIs") {
		t.Error("a .sources file was touched")
	}
	if !strings.Contains(log, "variable=sourcesRemoved;isOutput=true]"+task.Escape(`["`+listA+`"]`)) {
		t.Errorf("no sourcesRemoved output:\n%s", log)
	}
	if !strings.Contains(log, "-"+repoA) {
		t.Errorf("no diff:\n%s", log)
	}
	if !slices.Equal(m.calls, []string{"apt-get update"}) {
		t.Errorf("calls %q", m.calls)
	}
	m.calls = nil
	if changed, _ := runOnce(t, m, false); changed || len(m.calls) != 0 {
		t.Errorf("second run: changed %v, calls %q", changed, m.calls)
	}
}

func TestMode(t *testing.T) {
	setInputs(t, map[string]string{"REPO": repoA, "MODE": "0600"})
	m := newMachine(t)
	runOnce(t, m, false)
	if got := m.mode(t, listA); got != 0o600 {
		t.Errorf("new file mode %o", got)
	}
	if changed, _ := runOnce(t, m, false); changed {
		t.Error("second run changed")
	}
	os.Chmod(filepath.Join(m.root, listA), 0o644)
	m.calls = nil
	changed, log := runOnce(t, m, true)
	if !changed || !strings.Contains(log, "Would set the mode of "+listA+" from 0644 to 0600") || m.mode(t, listA) != 0o644 {
		t.Errorf("checkOnly: changed %v, log:\n%s", changed, log)
	}
	if changed, _ := runOnce(t, m, false); !changed || m.mode(t, listA) != 0o600 {
		t.Errorf("mode not set: changed %v, mode %o", changed, m.mode(t, listA))
	}
	if len(m.calls) != 0 {
		t.Errorf("a mode change updated the cache: %q", m.calls)
	}
}

func TestUpdateRetries(t *testing.T) {
	setInputs(t, map[string]string{"REPO": repoA, "UPDATECACHERETRIES": "4", "UPDATECACHERETRYMAXDELAY": "3"})
	m := newMachine(t)
	m.failUpdate = 3
	if changed, _ := runOnce(t, m, false); !changed {
		t.Error("no change")
	}
	if len(m.calls) != 4 || !slices.Equal(m.sleeps, []time.Duration{time.Second, 2 * time.Second, 3 * time.Second}) {
		t.Errorf("calls %q, sleeps %v", m.calls, m.sleeps)
	}
}

// When the cache update keeps failing, the files are put back as they were.
func TestUpdateFailsPutsBack(t *testing.T) {
	setInputs(t, map[string]string{"REPO": repoA, "UPDATECACHERETRIES": "2", "FILENAME": "tools"})
	m := newMachine(t)
	m.failUpdate = -1
	m.write(t, "/etc/apt/sources.list.d/tools.list", "deb https://other.example.com/apt stable main\n")
	os.Chmod(filepath.Join(m.root, "/etc/apt/sources.list.d/tools.list"), 0o640)
	_, _, err := try(m, false)
	if err == nil || !strings.Contains(err.Error(), "apt-get update failed 2 times") || !strings.Contains(err.Error(), "put back") {
		t.Fatalf("error %v", err)
	}
	if got, _ := m.read("/etc/apt/sources.list.d/tools.list"); got != "deb https://other.example.com/apt stable main\n" {
		t.Errorf("not put back: %q", got)
	}
	if got := m.mode(t, "/etc/apt/sources.list.d/tools.list"); got != 0o640 {
		t.Errorf("mode %o after putting back", got)
	}

	// A new file is removed again.
	t.Setenv("INPUT_FILENAME", "")
	if _, _, err := try(m, false); err == nil {
		t.Fatal("no error")
	}
	if _, ok := m.read(listA); ok {
		t.Error("the new file was kept")
	}
}

func TestPPA(t *testing.T) {
	setInputs(t, map[string]string{"REPO": "ppa:owner/tools", "VALIDATECERTS": "false"})
	m := newMachine(t)
	const list = "/etc/apt/sources.list.d/owner-ubuntu-tools-noble.list"
	const key = "/etc/apt/keyrings/owner-ubuntu-tools.asc"
	const line = "deb [signed-by=" + key + "] https://ppa.launchpadcontent.net/owner/tools/ubuntu noble main"

	changed, log := runOnce(t, m, true)
	if !changed || len(m.calls) != 0 || !strings.Contains(log, "Would download the PPA key to "+key) {
		t.Errorf("checkOnly: changed %v, calls %q, log:\n%s", changed, m.calls, log)
	}
	runOnce(t, m, false)
	if got, _ := m.read(list); got != line+"\n" {
		t.Errorf("list holds %q", got)
	}
	if got, _ := m.read(key); got != armored {
		t.Errorf("key holds %q", got)
	}
	want := []string{"get https://launchpad.net/api/1.0/~owner/+archive/tools", "get " + keyServer + fpr, "apt-get update"}
	if !slices.Equal(m.calls, want) || !slices.Equal(m.insecure, []bool{true, true}) {
		t.Errorf("calls %q insecure %v", m.calls, m.insecure)
	}
	m.calls = nil
	if changed, _ := runOnce(t, m, false); changed || len(m.calls) != 0 {
		t.Errorf("second run: changed %v, calls %q", changed, m.calls)
	}

	// Another code name is another source; the key is shared.
	t.Setenv("INPUT_CODENAME", "jammy")
	runOnce(t, m, false)
	if _, ok := m.read("/etc/apt/sources.list.d/owner-ubuntu-tools-jammy.list"); !ok {
		t.Error("no jammy list")
	}
	t.Setenv("INPUT_CODENAME", "")

	t.Setenv("INPUT_STATE", "absent")
	runOnce(t, m, false)
	if _, ok := m.read(list); ok {
		t.Error("list kept")
	}
	if _, ok := m.read(key); ok {
		t.Error("key kept")
	}
}

func TestPPABadAnswers(t *testing.T) {
	setInputs(t, map[string]string{"REPO": "ppa:owner"})
	for name, get := range map[string]func(string, bool) ([]byte, error){
		"no fingerprint": func(string, bool) ([]byte, error) { return []byte(`{}`), nil },
		"bad key": func(u string, _ bool) ([]byte, error) {
			if strings.Contains(u, "launchpad") {
				return []byte(`{"signing_key_fingerprint":"` + fpr + `"}`), nil
			}
			return []byte("<html>"), nil
		},
		"network": func(string, bool) ([]byte, error) { return nil, errors.New("no route") },
	} {
		t.Run(name, func(t *testing.T) {
			m := newMachine(t)
			m.get = get
			if _, _, err := try(m, false); err == nil {
				t.Fatal("no error")
			}
			if _, ok := m.read("/etc/apt/sources.list.d/owner-ubuntu-ppa-noble.list"); ok {
				t.Error("the list was written without its key")
			}
		})
	}
}

func TestPPANeedsCodename(t *testing.T) {
	setInputs(t, map[string]string{"REPO": "ppa:owner/tools"})
	m := newMachine(t)
	m.write(t, "/etc/os-release", "ID=debian\n")
	if _, _, err := try(m, false); err == nil || !strings.Contains(err.Error(), "codename") {
		t.Errorf("error %v", err)
	}
}

func TestNeedsRoot(t *testing.T) {
	setInputs(t, map[string]string{"REPO": repoA})
	m := newMachine(t)
	m.notRoot = true
	if _, _, err := try(m, false); err == nil || err.Error() != "needs root: run the agent as root" {
		t.Errorf("error %v", err)
	}
	if _, ok := m.read(listA); ok || len(m.calls) != 0 {
		t.Error("changed without root")
	}
	// Nothing to change needs no root.
	m.write(t, listA, repoA+"\n")
	if changed, _ := runOnce(t, m, false); changed {
		t.Error("changed")
	}
}

func TestMissingAptGet(t *testing.T) {
	setInputs(t, map[string]string{"REPO": repoA})
	m := newMachine(t)
	m.noApt = true
	if _, _, err := try(m, true); err == nil || !strings.Contains(err.Error(), "apt-get") {
		t.Errorf("error %v", err)
	}
}

func TestTargetNotAFile(t *testing.T) {
	setInputs(t, map[string]string{"REPO": repoA})
	m := newMachine(t)
	os.MkdirAll(filepath.Join(m.root, listA), 0o755)
	if _, _, err := try(m, false); err == nil || !strings.Contains(err.Error(), "not a regular file") {
		t.Errorf("error %v", err)
	}
}

func TestParseLine(t *testing.T) {
	for _, c := range []struct {
		line        string
		want        string
		on, isEntry bool
	}{
		{"deb https://a/ s main", "deb https://a/ s main", true, true},
		{"  deb-src  [ arch=amd64 ]  https://a s main contrib # note", "deb-src [arch=amd64] https://a s main contrib", true, true},
		{"#deb https://a s main", "deb https://a s main", false, true},
		{"## deb https://a ./", "deb https://a ./", false, true},
		{"# just a comment", "", true, false},
		{"deb https://a", "", true, false},
		{"deb [arch=amd64 https://a s main", "", true, false},
		{"", "", true, false},
	} {
		e, on, ok := parseLine(c.line)
		if ok != c.isEntry || ok && (e.String() != c.want || on != c.on) {
			t.Errorf("%q: %q on %v ok %v", c.line, e.String(), on, ok)
		}
	}
}

func TestNames(t *testing.T) {
	for in, want := range map[string]string{
		"https://dl.example.com/linux/chrome/deb/": "dl_example_com_linux_chrome_deb",
		"file:/srv/repo":                   "srv_repo",
		"cdrom:[x]/":                       "x",
		"http://:/":                        "repository",
		"mirror+file:/etc/apt/mirrors.txt": "etc_apt_mirrors_txt",
	} {
		if got := nameFromURI(in); got != want {
			t.Errorf("%s: %q, want %q", in, got, want)
		}
	}
}
