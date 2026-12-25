// SPDX-License-Identifier: Apache-2.0

package service

import (
	"errors"
	"strings"
	"testing"
)

func TestCanRestart(t *testing.T) {
	env := func(id string) func(string) string {
		return func(k string) string {
			if k == "INVOCATION_ID" {
				return id
			}
			return ""
		}
	}
	n := func(v int) func() int { return func() int { return v } }
	for _, tc := range []struct {
		name      string
		id        string
		ppid, uid int
		ok        bool
	}{
		{"systemd service as root", "abc", 1, 0, true},
		{"not root", "abc", 1, 1000, false},
		{"by hand in a terminal", "", 4242, 0, false},
		{"under a user systemd", "abc", 4242, 0, false},
		{"pid 1 without systemd, as in a container", "", 1, 0, false},
	} {
		err := canRestart(env(tc.id), n(tc.ppid), n(tc.uid))
		if (err == nil) != tc.ok || err != nil && !strings.Contains(err.Error(), "systemd service running as root") {
			t.Errorf("%s: %v", tc.name, err)
		}
	}
}

func TestRestartWith(t *testing.T) {
	for _, tc := range []struct {
		name  string
		have  []string
		fails map[string]bool
		calls []string
		ok    bool
	}{
		{"systemctl", []string{"/usr/bin/systemctl", "/bin/systemctl", "/sbin/shutdown"}, nil, []string{"/usr/bin/systemctl reboot"}, true},
		{"systemctl in /bin", []string{"/bin/systemctl"}, nil, []string{"/bin/systemctl reboot"}, true},
		{"falls back to shutdown", []string{"/usr/bin/systemctl", "/bin/systemctl", "/sbin/shutdown"},
			map[string]bool{"/usr/bin/systemctl": true}, []string{"/usr/bin/systemctl reboot", "/sbin/shutdown -r now"}, true},
		{"both fail", []string{"/usr/bin/systemctl", "/usr/sbin/shutdown"},
			map[string]bool{"/usr/bin/systemctl": true, "/usr/sbin/shutdown": true}, []string{"/usr/bin/systemctl reboot", "/usr/sbin/shutdown -r now"}, false},
		{"neither there", nil, nil, nil, false},
	} {
		var calls []string
		err := restartWith(func(p string) bool {
			for _, h := range tc.have {
				if h == p {
					return true
				}
			}
			return false
		}, func(name string, args ...string) error {
			calls = append(calls, strings.Join(append([]string{name}, args...), " "))
			if tc.fails[name] {
				return errors.New("refused")
			}
			return nil
		})
		if (err == nil) != tc.ok || strings.Join(calls, ";") != strings.Join(tc.calls, ";") {
			t.Errorf("%s: calls %q, err %v", tc.name, calls, err)
		}
	}
}
