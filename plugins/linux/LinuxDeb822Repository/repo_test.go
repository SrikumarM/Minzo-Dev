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

	"minzo.dev/plugins/internal/task"
)

const (
	armored = "-----BEGIN PGP PUBLIC KEY BLOCK-----\n\nmQINBF\n-----END PGP PUBLIC KEY BLOCK-----"
	dest    = "/etc/apt/sources.list.d/docker-ce.sources"
	asc     = "/etc/apt/keyrings/docker-ce.asc"
	gpg     = "/etc/apt/keyrings/docker-ce.gpg"
)

var basic = map[string]string{"NAME": "Docker CE", "URIS": "https://download.example.com/linux/debian",
	"SUITES": "trixie", "COMPONENTS": "stable"}

// machine is a temp root with root rights; calls records the key downloads.
type machine struct {
	sys
	calls   []string
	key     []byte
	notRoot bool
}

func newMachine(t *testing.T) *machine {
	m := &machine{key: []byte(armored + "\n")}
	m.sys = sys{
		root:   t.TempDir(),
		isRoot: func() bool { return !m.notRoot },
		get: func(u string) ([]byte, error) {
			m.calls = append(m.calls, "get "+u)
			return m.key, nil
		},
	}
	return m
}

func (m *machine) write(t *testing.T, p, s string, mode os.FileMode) {
	t.Helper()
	full := filepath.Join(m.root, filepath.FromSlash(p))
	if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(full, []byte(s), mode); err != nil {
		t.Fatal(err)
	}
	os.Chmod(full, mode)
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

func TestBasicCheckOnlyThenRealThenAgain(t *testing.T) {
	setInputs(t, basic)
	m := newMachine(t)
	m.notRoot = true
	changed, log := runOnce(t, m, true)
	if !changed || !strings.Contains(log, "Would create "+dest) {
		t.Errorf("checkOnly: changed %v, log:\n%s", changed, log)
	}
	if _, ok := m.read(dest); ok {
		t.Fatal("checkOnly wrote the file")
	}
	m.notRoot = false
	changed, log = runOnce(t, m, false)
	want := "X-Repolib-Name: Docker CE\nTypes: deb\nURIs: https://download.example.com/linux/debian\nSuites: trixie\nComponents: stable\n"
	if got, _ := m.read(dest); !changed || got != want {
		t.Errorf("changed %v, file:\n%s", changed, got)
	}
	if m.mode(t, dest) != 0o644 {
		t.Errorf("mode %o", m.mode(t, dest))
	}
	for _, out := range []string{"variable=dest;isOutput=true]" + dest, "variable=keyFilename;isOutput=true]\n",
		"variable=repo;isOutput=true]" + task.Escape(want)} {
		if !strings.Contains(log, out) {
			t.Errorf("log has no %q:\n%s", out, log)
		}
	}
	if changed, _ := runOnce(t, m, false); changed {
		t.Error("second run changed")
	}
}

func TestEveryField(t *testing.T) {
	setInputs(t, map[string]string{"NAME": "tools", "TYPES": "deb, deb-src", "URIS": "https://a.example.com/x\nhttp://b.example.com/x",
		"SUITES": "stable testing", "COMPONENTS": "main\ncontrib", "SIGNEDBY": "/usr/share/keyrings/tools.gpg",
		"ARCHITECTURES": "amd64 arm64", "LANGUAGES": "en de_DE", "TARGETS": "Packages", "INCLUDE": "tool-a\ntool-b",
		"EXCLUDE": "tool-c", "ENABLED": "false", "PDIFFS": "true", "BYHASH": "false", "ALLOWINSECURE": "true",
		"ALLOWWEAK": "false", "ALLOWDOWNGRADETOINSECURE": "false", "TRUSTED": "true", "CHECKVALIDUNTIL": "false",
		"CHECKDATE": "true", "DATEMAXFUTURE": "3600", "INRELEASEPATH": "dists/stable/InRelease", "MODE": "0640"})
	m := newMachine(t)
	_, log := runOnce(t, m, false)
	want := `X-Repolib-Name: tools
Types: deb deb-src
URIs: https://a.example.com/x http://b.example.com/x
Suites: stable testing
Components: main contrib
Architectures: amd64 arm64
Languages: en de_DE
Targets: Packages
PDiffs: yes
By-Hash: no
Allow-Insecure: yes
Allow-Weak: no
Allow-Downgrade-To-Insecure: no
Trusted: yes
Signed-By: /usr/share/keyrings/tools.gpg
Check-Valid-Until: no
Check-Date: yes
Date-Max-Future: 3600
InRelease-Path: dists/stable/InRelease
Include: tool-a tool-b
Exclude: tool-c
Enabled: no
`
	if got, _ := m.read("/etc/apt/sources.list.d/tools.sources"); got != want {
		t.Errorf("file:\n%s\nwant:\n%s", got, want)
	}
	if m.mode(t, "/etc/apt/sources.list.d/tools.sources") != 0o640 {
		t.Errorf("mode %o", m.mode(t, "/etc/apt/sources.list.d/tools.sources"))
	}
	if !strings.Contains(log, "keyring /usr/share/keyrings/tools.gpg of signedBy is not on this machine") {
		t.Errorf("no warning for the missing keyring:\n%s", log)
	}
	if len(m.calls) != 0 {
		t.Errorf("calls %q", m.calls)
	}
}

func TestInlineKey(t *testing.T) {
	setInputs(t, basic)
	t.Setenv("INPUT_SIGNEDBY", strings.ReplaceAll(armored, "\n", "\r\n"))
	m := newMachine(t)
	runOnce(t, m, false)
	got, _ := m.read(dest)
	if want := "Signed-By:\n -----BEGIN PGP PUBLIC KEY BLOCK-----\n .\n mQINBF\n -----END PGP PUBLIC KEY BLOCK-----\n"; !strings.HasSuffix(got, want) {
		t.Errorf("file:\n%s", got)
	}
	if _, ok := m.read(asc); ok {
		t.Error("an inline key was saved as a file")
	}
}

func TestFingerprints(t *testing.T) {
	setInputs(t, basic)
	t.Setenv("INPUT_SIGNEDBY", "0123456789ABCDEF0123456789ABCDEF01234567, 89ABCDEF0123456789ABCDEF0123456789ABCDEF!")
	m := newMachine(t)
	runOnce(t, m, false)
	if got, _ := m.read(dest); !strings.Contains(got, "\nSigned-By: 0123456789ABCDEF0123456789ABCDEF01234567,89ABCDEF0123456789ABCDEF0123456789ABCDEF!\n") {
		t.Errorf("file:\n%s", got)
	}
	// A fingerprint in groups, and a path.
	t.Setenv("INPUT_SIGNEDBY", "0123 4567 89AB CDEF 0123  4567 89AB CDEF 0123 4567\n/usr/share/keyrings/x.gpg")
	runOnce(t, m, false)
	if got, _ := m.read(dest); !strings.Contains(got, "\nSigned-By: 0123456789ABCDEF0123456789ABCDEF01234567,/usr/share/keyrings/x.gpg\n") {
		t.Errorf("file:\n%s", got)
	}
}

func TestKeyURL(t *testing.T) {
	setInputs(t, basic)
	t.Setenv("INPUT_SIGNEDBY", "https://download.example.com/gpg")
	m := newMachine(t)
	m.notRoot = true
	changed, log := runOnce(t, m, true)
	if !changed || !strings.Contains(log, "Would create "+asc) || !strings.Contains(log, "Would create "+dest) {
		t.Errorf("checkOnly: changed %v, log:\n%s", changed, log)
	}
	m.notRoot = false
	_, log = runOnce(t, m, false)
	if got, _ := m.read(asc); got != armored+"\n" {
		t.Errorf("key %q", got)
	}
	if got, _ := m.read(dest); !strings.Contains(got, "\nSigned-By: "+asc+"\n") {
		t.Errorf("file:\n%s", got)
	}
	if !strings.Contains(log, "variable=keyFilename;isOutput=true]"+asc) {
		t.Errorf("no keyFilename output:\n%s", log)
	}
	if !slices.Equal(m.calls, []string{"get https://download.example.com/gpg", "get https://download.example.com/gpg"}) {
		t.Errorf("calls %q", m.calls)
	}
	if changed, _ := runOnce(t, m, false); changed {
		t.Error("second run changed")
	}

	// The key turns binary: saved as .gpg, the .asc removed.
	m.key = []byte{0x99, 0x01, 0x0d}
	runOnce(t, m, false)
	if _, ok := m.read(asc); ok {
		t.Error(".asc kept")
	}
	if got, _ := m.read(gpg); got != "\x99\x01\x0d" {
		t.Errorf("gpg %q", got)
	}
	if got, _ := m.read(dest); !strings.Contains(got, "\nSigned-By: "+gpg+"\n") {
		t.Errorf("file:\n%s", got)
	}

	// Not a key.
	m.key = []byte("<html>")
	if _, _, err := try(m, false); err == nil || !strings.Contains(err.Error(), "OpenPGP") {
		t.Errorf("error %v", err)
	}
	m.get = func(string) ([]byte, error) { return nil, errors.New("no route") }
	if _, _, err := try(m, true); err == nil || !strings.Contains(err.Error(), "no route") {
		t.Errorf("error %v", err)
	}
}

func TestAbsent(t *testing.T) {
	setInputs(t, map[string]string{"NAME": "Docker CE", "STATE": "absent", "DIFF": "true"})
	m := newMachine(t)
	m.write(t, dest, "Types: deb\nURIs: https://x\nSuites: s\nComponents: c\n", 0o644)
	m.write(t, asc, armored, 0o644)
	m.write(t, "/etc/apt/sources.list.d/other.sources", "Types: deb\n", 0o644)
	m.notRoot = true
	changed, log := runOnce(t, m, true)
	if !changed || !strings.Contains(log, "Would remove "+dest) || !strings.Contains(log, "-URIs: https://x") {
		t.Errorf("checkOnly: changed %v, log:\n%s", changed, log)
	}
	if _, _, err := try(m, false); err == nil || err.Error() != "needs root: run the agent as root" {
		t.Errorf("error %v", err)
	}
	m.notRoot = false
	runOnce(t, m, false)
	for _, p := range []string{dest, asc} {
		if _, ok := m.read(p); ok {
			t.Errorf("%s kept", p)
		}
	}
	if _, ok := m.read("/etc/apt/sources.list.d/other.sources"); !ok {
		t.Error("another file was removed")
	}
	if changed, _ := runOnce(t, m, false); changed {
		t.Error("second run changed")
	}
}

func TestUpdateAndMode(t *testing.T) {
	setInputs(t, basic)
	t.Setenv("INPUT_DIFF", "true")
	m := newMachine(t)
	m.write(t, dest, "Types: deb\r\nURIs: https://old.example.com\r\n", 0o600)
	changed, log := runOnce(t, m, false)
	if !changed || !strings.Contains(log, "+Suites: trixie") || !strings.Contains(log, "-Types: deb") {
		t.Errorf("changed %v, log:\n%s", changed, log)
	}
	if m.mode(t, dest) != 0o600 {
		t.Errorf("an empty mode input changed the mode to %o", m.mode(t, dest))
	}
	t.Setenv("INPUT_MODE", "0644")
	changed, log = runOnce(t, m, false)
	if !changed || m.mode(t, dest) != 0o644 || !strings.Contains(log, "from 0600 to 0644") {
		t.Errorf("mode: changed %v, %o, log:\n%s", changed, m.mode(t, dest), log)
	}
	if changed, _ := runOnce(t, m, false); changed {
		t.Error("third run changed")
	}
}

func TestFlatSuite(t *testing.T) {
	setInputs(t, map[string]string{"NAME": "local", "URIS": "file:/srv/repo", "SUITES": "./", "TRUSTED": "true"})
	m := newMachine(t)
	runOnce(t, m, false)
	if got, _ := m.read("/etc/apt/sources.list.d/local.sources"); got != "X-Repolib-Name: local\nTypes: deb\nURIs: file:/srv/repo\nSuites: ./\nTrusted: yes\n" {
		t.Errorf("file:\n%s", got)
	}
}

func TestDestNotAFile(t *testing.T) {
	setInputs(t, basic)
	m := newMachine(t)
	os.MkdirAll(filepath.Join(m.root, dest), 0o755)
	if _, _, err := try(m, false); err == nil || !strings.Contains(err.Error(), "not a regular file") {
		t.Errorf("error %v", err)
	}
}

func TestSlug(t *testing.T) {
	for in, want := range map[string]string{"Docker CE": "docker-ce", "tools": "tools", "My_Repo (beta) 2": "my-repo-beta-2", "a..b": "a-b"} {
		if got := slug(in); got != want {
			t.Errorf("%q: %q, want %q", in, got, want)
		}
	}
}
