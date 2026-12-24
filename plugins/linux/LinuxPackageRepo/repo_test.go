// SPDX-License-Identifier: Apache-2.0

package main

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"minzo.dev/plugins/internal/task"
)

const armored = "-----BEGIN PGP PUBLIC KEY BLOCK-----\n\nmQINBF\n-----END PGP PUBLIC KEY BLOCK-----\n"

// machine is a temp root with tool on PATH and an os-release of trixie; calls records commands run.
type machine struct {
	sys
	calls []string
}

func newMachine(t *testing.T, tool string, key string) *machine {
	m := &machine{}
	m.sys = sys{
		root: t.TempDir(),
		has:  func(n string) bool { return n == tool },
		run:  func(n string, a ...string) error { m.calls = append(m.calls, n+" "+strings.Join(a, " ")); return nil },
		get:  func(string) ([]byte, error) { return []byte(key), nil },
	}
	m.write(t, "/etc/os-release", "ID=debian\nVERSION_CODENAME=trixie\n")
	return m
}

func (m *machine) write(t *testing.T, p, s string) {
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

func setInputs(t *testing.T, in map[string]string) {
	for k, v := range in {
		t.Setenv("INPUT_"+k, v)
	}
}

func runOnce(t *testing.T, m *machine, checkOnly bool) bool {
	t.Helper()
	r := &task.Run{CheckOnly: checkOnly}
	if err := run(r, m.sys); err != nil {
		t.Fatal(err)
	}
	return r.Changed
}

func TestApt(t *testing.T) {
	task.Out = io.Discard
	setInputs(t, map[string]string{"NAME": "docker", "URI": "https://download.example.com/linux/debian",
		"COMPONENTS": "main, stable", "KEYURL": "https://download.example.com/gpg", "UPDATECACHE": "true"})
	m := newMachine(t, "apt-get", armored)

	if !runOnce(t, m, true) {
		t.Error("checkOnly reported no change")
	}
	if _, ok := m.read("/etc/apt/sources.list.d/docker.sources"); ok || len(m.calls) != 0 {
		t.Fatalf("checkOnly wrote a file or ran %q", m.calls)
	}

	if !runOnce(t, m, false) {
		t.Error("first run reported no change")
	}
	want := "Types: deb\nURIs: https://download.example.com/linux/debian\nSuites: trixie\nComponents: main stable\n" +
		"Signed-By: /etc/apt/keyrings/docker.asc\n"
	if got, _ := m.read("/etc/apt/sources.list.d/docker.sources"); got != want {
		t.Errorf("sources:\n%s\nwant:\n%s", got, want)
	}
	if got, _ := m.read("/etc/apt/keyrings/docker.asc"); got != armored {
		t.Errorf("key %q", got)
	}
	if strings.Join(m.calls, "|") != "apt-get update" {
		t.Errorf("calls %q", m.calls)
	}

	m.calls = nil
	if runOnce(t, m, false) || len(m.calls) != 0 {
		t.Errorf("second run changed, calls %q", m.calls)
	}

	m.write(t, "/etc/apt/sources.list.d/docker.sources", "Types: deb\nURIs: http://old\n")
	if !runOnce(t, m, false) {
		t.Error("a changed file was not rewritten")
	}
	if got, _ := m.read("/etc/apt/sources.list.d/docker.sources"); got != want {
		t.Errorf("rewritten sources %q", got)
	}

	t.Setenv("INPUT_STATE", "absent")
	if !runOnce(t, m, false) {
		t.Error("absent reported no change")
	}
	for _, p := range []string{"/etc/apt/sources.list.d/docker.sources", "/etc/apt/keyrings/docker.asc"} {
		if _, ok := m.read(p); ok {
			t.Errorf("%s is still there", p)
		}
	}
	if runOnce(t, m, false) {
		t.Error("second absent run changed")
	}
}

func TestAptVariants(t *testing.T) {
	task.Out = io.Discard
	t.Run("binary key, flat suite, disabled", func(t *testing.T) {
		setInputs(t, map[string]string{"NAME": "tools", "URI": "https://repo.example.com/apt", "SUITE": "./",
			"KEYURL": "https://repo.example.com/key.gpg", "ENABLED": "false"})
		m := newMachine(t, "apt-get", "\x99\x01\x0dbinary")
		runOnce(t, m, false)
		want := "Types: deb\nURIs: https://repo.example.com/apt\nSuites: ./\nSigned-By: /etc/apt/keyrings/tools.gpg\nEnabled: no\n"
		if got, _ := m.read("/etc/apt/sources.list.d/tools.sources"); got != want {
			t.Errorf("sources %q", got)
		}
		if _, ok := m.read("/etc/apt/keyrings/tools.gpg"); !ok {
			t.Error("binary key not saved as .gpg")
		}
	})
	t.Run("no key, default component", func(t *testing.T) {
		setInputs(t, map[string]string{"NAME": "plain", "URI": "https://repo.example.com/apt", "SUITE": "stable"})
		m := newMachine(t, "apt-get", "")
		runOnce(t, m, false)
		want := "Types: deb\nURIs: https://repo.example.com/apt\nSuites: stable\nComponents: main\n"
		if got, _ := m.read("/etc/apt/sources.list.d/plain.sources"); got != want {
			t.Errorf("sources %q", got)
		}
		if len(m.calls) != 0 {
			t.Errorf("cache updated without updateCache: %q", m.calls)
		}
	})
}

func TestRpm(t *testing.T) {
	task.Out = io.Discard
	for tool, p := range map[string]string{"dnf": "/etc/yum.repos.d/tools.repo", "yum": "/etc/yum.repos.d/tools.repo",
		"zypper": "/etc/zypp/repos.d/tools.repo"} {
		t.Run(tool, func(t *testing.T) {
			setInputs(t, map[string]string{"NAME": "tools", "BASEURL": "https://repo.example.com/el9",
				"GPGKEY": "https://repo.example.com/key", "UPDATECACHE": "true"})
			m := newMachine(t, tool, "")
			if !runOnce(t, m, false) || runOnce(t, m, false) {
				t.Error("want a change on the first run only")
			}
			want := "[tools]\nname=tools\nbaseurl=https://repo.example.com/el9\nenabled=1\ngpgcheck=1\ngpgkey=https://repo.example.com/key\n"
			if got, _ := m.read(p); got != want {
				t.Errorf("repo %q", got)
			}
			if len(m.calls) != 1 || !strings.HasPrefix(m.calls[0], tool+" ") {
				t.Errorf("calls %q", m.calls)
			}
		})
	}
}

func TestErrors(t *testing.T) {
	task.Out = io.Discard
	tests := []struct {
		name, tool, key string
		inputs          map[string]string
		want            string
	}{
		{"name required", "apt-get", "", map[string]string{}, "name is required"},
		{"name with a path", "apt-get", "", map[string]string{"NAME": "../evil"}, "not valid"},
		{"apt needs uri", "apt-get", "", map[string]string{"NAME": "x"}, "uri is required"},
		{"rpm needs baseurl", "dnf", "", map[string]string{"NAME": "x"}, "baseurl is required"},
		{"line break in a value", "dnf", "", map[string]string{"NAME": "x", "BASEURL": "https://a\ngpgcheck=0"}, "line breaks"},
		{"plain http key", "apt-get", armored, map[string]string{"NAME": "x", "URI": "https://a", "KEYURL": "http://a/key"}, "https URL"},
		{"not a key", "apt-get", "<html>", map[string]string{"NAME": "x", "URI": "https://a", "KEYURL": "https://a/key"}, "OpenPGP"},
		{"no package manager", "", "", map[string]string{"NAME": "x"}, "no package manager"},
		{"bad state", "apt-get", "", map[string]string{"NAME": "x", "STATE": "gone"}, "not one of"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			setInputs(t, tt.inputs)
			m := newMachine(t, tt.tool, tt.key)
			err := run(&task.Run{}, m.sys)
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Errorf("err %v, want %q", err, tt.want)
			}
			if _, ok := m.read("/etc/apt/sources.list.d/x.sources"); ok {
				t.Error("a file was written")
			}
		})
	}
	t.Run("no codename", func(t *testing.T) {
		setInputs(t, map[string]string{"NAME": "x", "URI": "https://a"})
		m := newMachine(t, "apt-get", "")
		m.write(t, "/etc/os-release", "ID=debian\n")
		if err := run(&task.Run{}, m.sys); err == nil || !strings.Contains(err.Error(), "suite") {
			t.Errorf("err %v", err)
		}
	})
	t.Run("download fails", func(t *testing.T) {
		setInputs(t, map[string]string{"NAME": "x", "URI": "https://a", "KEYURL": "https://a/key"})
		m := newMachine(t, "apt-get", "")
		boom := errors.New("404 Not Found")
		m.get = func(string) ([]byte, error) { return nil, boom }
		if err := run(&task.Run{}, m.sys); !errors.Is(err, boom) {
			t.Errorf("err %v", err)
		}
	})
}
