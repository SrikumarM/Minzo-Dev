// SPDX-License-Identifier: Apache-2.0

package service

import (
	"encoding/xml"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestPlist: the LaunchAgent runs `<exe> run` with the config folder and PATH, starts at load,
// restarts after a failure, gives a job 300 s to stop, runs as an interactive process, logs to
// the log file, escapes XML and is well-formed.
func TestPlist(t *testing.T) {
	p := Plist("/Users/ci/bin/agenthall-client", "/Users/ci/agenthall", "/opt/homebrew/bin:/usr/bin", "/Users/ci/Library/Logs/a&b.log")
	for _, want := range []string{"<string>agenthall</string>", "<string>/Users/ci/bin/agenthall-client</string>\n\t\t<string>run</string>",
		"<key>CI_AGENT_CONFIG_DIR</key>\n\t\t<string>/Users/ci/agenthall</string>", "<key>PATH</key>\n\t\t<string>/opt/homebrew/bin:/usr/bin</string>",
		"<key>RunAtLoad</key>\n\t<true/>", "<key>SuccessfulExit</key>\n\t\t<false/>", "<key>ExitTimeOut</key>\n\t<integer>300</integer>",
		"<key>ProcessType</key>\n\t<string>Interactive</string>", "<string>/Users/ci/Library/Logs/a&amp;b.log</string>"} {
		if !strings.Contains(p, want) {
			t.Errorf("plist lacks %q:\n%s", want, p)
		}
	}
	d := xml.NewDecoder(strings.NewReader(p))
	for {
		if _, err := d.Token(); err != nil {
			if err.Error() != "EOF" {
				t.Fatalf("plist is not well-formed: %v", err)
			}
			break
		}
	}
}

// TestLaunchdInstall: install writes the plist, boots out a loaded agent and bootstraps the new
// one into the user's domain; a failing bootstrap fails it. Uninstall boots out and deletes the
// plist, and does nothing without one.
func TestLaunchdInstall(t *testing.T) {
	var calls []string
	fail := false
	l := Launchd{Exe: "/bin/agenthall-client", Config: "/c", Path: "/usr/bin", PlistPath: filepath.Join(t.TempDir(), "LaunchAgents", "agenthall.plist"),
		Log: "/l", Domain: "gui/501", Command: func(name string, args ...string) error {
			calls = append(calls, name+" "+strings.Join(args, " "))
			if fail && args[0] == "bootstrap" || args[0] == "bootout" {
				return errors.New("exit status 5")
			}
			return nil
		}}
	if err := l.Install(); err != nil {
		t.Fatal(err)
	}
	if b, err := os.ReadFile(l.PlistPath); err != nil || string(b) != Plist("/bin/agenthall-client", "/c", "/usr/bin", "/l") {
		t.Fatalf("plist %q: %v", b, err)
	}
	if want := "launchctl bootout gui/501/agenthall|launchctl bootstrap gui/501 " + l.PlistPath; strings.Join(calls, "|") != want {
		t.Errorf("calls %q, want %q", calls, want)
	}
	fail = true
	if err := l.Install(); err == nil || !strings.Contains(err.Error(), "launchctl bootstrap gui/501") {
		t.Errorf("install with a failing bootstrap: %v", err)
	}
	calls = nil
	if err := l.Uninstall(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(l.PlistPath); !os.IsNotExist(err) || strings.Join(calls, "|") != "launchctl bootout gui/501/agenthall" {
		t.Errorf("after uninstall: %v, calls %q", err, calls)
	}
	calls = nil
	if err := l.Uninstall(); err != nil || calls != nil {
		t.Errorf("uninstall without a plist: %v, calls %q", err, calls)
	}
}
