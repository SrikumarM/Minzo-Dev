// SPDX-License-Identifier: Apache-2.0

// Package service installs the agent as a service that starts at boot: an SCM service on Windows,
// a systemd unit on Linux (R22, KTD12) and a launchd agent of the build user on macOS. The
// definitions are plain data built here, so tests on any system can check them.
package service

import (
	"encoding/xml"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

// Name is the service name on both systems, and the Windows Event Log source.
const Name = "agenthall"

// Signal is a request to the running agent from its console or its service manager (KTD18).
type Signal int

const (
	// SignalStop is a stop: the first lets the current job end, the second kills it.
	SignalStop Signal = iota + 1
	// SignalKill kills the current job at once.
	SignalKill
)

// Windows is the SCM service definition.
var Windows = struct {
	DisplayName, Description, Account string
	Args                              []string
	DelayedAutoStart                  bool
	// Recovery: restart after RestartDelay, Restarts times, counting reset after ResetPeriod.
	// Non-crash failures, such as exit 3 when the secret is refused, do not restart.
	RestartDelay time.Duration
	Restarts     int
	ResetPeriod  time.Duration
	EventSource  string
}{
	DisplayName:      "AgentHall agent",
	Description:      "Runs pipeline jobs for the AgentHall server.",
	Account:          "LocalSystem",
	Args:             []string{"run"},
	DelayedAutoStart: true,
	RestartDelay:     5 * time.Second,
	Restarts:         3,
	ResetPeriod:      24 * time.Hour,
	EventSource:      Name,
}

// Unit returns the systemd unit for the binary at exe with the given work folder.
// deploy/client/agenthall.service is this text for the defaults. Exit 3 means the secret was refused, so
// systemd does not restart it. The config folder stays read-only to the service.
func Unit(exe, work string) string {
	return `# SPDX-License-Identifier: Apache-2.0
#
# agenthall systemd unit, as written by ` + "`agenthall-client service install`" + `.
[Unit]
Description=AgentHall agent (pull-based pipeline runner)
Wants=network-online.target
After=network-online.target docker.service

[Service]
Type=simple
User=agenthall
Group=agenthall
ExecStart=` + exe + ` run
Restart=on-failure
RestartSec=5
RestartPreventExitStatus=3
# First signal: finish the current step and report; second signal: kill the process tree.
KillMode=mixed
KillSignal=SIGTERM
TimeoutStopSec=300
NoNewPrivileges=true
ProtectSystem=full
ReadWritePaths=` + work + ` ` + filepath.Dir(exe) + `

[Install]
WantedBy=multi-user.target
`
}

// Systemd installs the Linux service. Its fields are the system it acts on, so tests can use
// temporary folders and fake commands.
type Systemd struct {
	Exe, Work, Config string
	// UnitPath is where the unit is written, normally /etc/systemd/system/agenthall.service.
	UnitPath string
	// Command runs a program and returns its error.
	Command func(name string, args ...string) error
	// Lookup returns the uid and gid of a user, or an error when it does not exist.
	Lookup func(name string) (uid, gid int, err error)
}

// errNoSystemd explains what to do on a host without systemd.
var errNoSystemd = errors.New("this host has no systemd tools; run `agenthall-client run` under your own supervisor instead")

func (s Systemd) run(name string, args ...string) error {
	err := s.Command(name, args...)
	if errors.Is(err, exec.ErrNotFound) {
		return fmt.Errorf("%s: %w", name, errNoSystemd)
	}
	if err != nil {
		return fmt.Errorf("%s %s: %w", name, strings.Join(args, " "), err)
	}
	return nil
}

// Install creates the agenthall user when missing, gives it the work folder and agent.key,
// writes the unit and reloads systemd. It never adds the user to other groups (AS11). Running it
// again updates the unit. The config folder and agent.json stay owned by root: install runs as
// root and reads the work path from agent.json, so the service account must not be able to change
// it.
func (s Systemd) Install() error {
	if _, _, err := s.Lookup(Name); err != nil {
		if err := s.run("useradd", "--system", "--home-dir", s.Work, "--no-create-home", "--shell", "/usr/sbin/nologin", Name); err != nil {
			return err
		}
	}
	uid, gid, err := s.Lookup(Name)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(s.Work, 0o750); err != nil {
		return err
	}
	// Lchown: a link planted in the work folder is changed itself, never its target.
	for _, p := range []string{s.Work, filepath.Join(s.Config, "credentials.json"), filepath.Join(s.Config, "agent.key"), filepath.Join(s.Config, "env.json"), filepath.Join(s.Config, ".env")} {
		if err := os.Lchown(p, uid, gid); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
	}
	if err := os.WriteFile(s.UnitPath, []byte(Unit(s.Exe, s.Work)), 0o644); err != nil {
		return err
	}
	return s.run("systemctl", "daemon-reload")
}

// Uninstall stops and removes the unit. A missing unit is not an error.
func (s Systemd) Uninstall() error {
	if _, err := os.Stat(s.UnitPath); errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err := s.run("systemctl", "disable", "--now", Name); err != nil {
		return err
	}
	if err := os.Remove(s.UnitPath); err != nil {
		return err
	}
	return s.run("systemctl", "daemon-reload")
}

// Plist returns the launchd property list of the macOS LaunchAgent that runs the binary at exe
// with the config folder config and the PATH path, writing its standard error to log. launchd
// sends SIGTERM, then SIGKILL after ExitTimeOut, so a running job gets its stop grace. ProcessType
// Interactive keeps macOS from throttling builds as background work.
// shortcut: launchd cannot spare one exit code, so exit 3 (secret refused) restarts the agent once a
// minute instead of stopping it; wrap run in a script that sleeps on exit 3 if the server's log
// fills (TD-210)
func Plist(exe, config, path, log string) string {
	return `<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<!-- SPDX-License-Identifier: Apache-2.0. agenthall launchd agent, as written by ` + "`agenthall-client service install`" + `. -->
<plist version="1.0">
<dict>
	<key>Label</key>
	<string>` + Name + `</string>
	<key>ProgramArguments</key>
	<array>
		<string>` + xmlText(exe) + `</string>
		<string>run</string>
	</array>
	<key>EnvironmentVariables</key>
	<dict>
		<key>CI_AGENT_CONFIG_DIR</key>
		<string>` + xmlText(config) + `</string>
		<key>PATH</key>
		<string>` + xmlText(path) + `</string>
	</dict>
	<key>RunAtLoad</key>
	<true/>
	<key>KeepAlive</key>
	<dict>
		<key>SuccessfulExit</key>
		<false/>
	</dict>
	<key>ThrottleInterval</key>
	<integer>60</integer>
	<key>ExitTimeOut</key>
	<integer>300</integer>
	<key>ProcessType</key>
	<string>Interactive</string>
	<key>StandardErrorPath</key>
	<string>` + xmlText(log) + `</string>
</dict>
</plist>
`
}

func xmlText(s string) string {
	var b strings.Builder
	xml.EscapeText(&b, []byte(s))
	return b.String()
}

// Launchd installs the macOS LaunchAgent. It runs in the GUI session of the user who installs it,
// where Xcode finds that user's keychains and simulators. Its fields are the system it acts on,
// so tests can use temporary folders and fake commands.
type Launchd struct {
	Exe, Config, Path string
	// PlistPath is where the plist is written, normally ~/Library/LaunchAgents/agenthall.plist,
	// and Log the agent's log, normally ~/Library/Logs/agenthall.log.
	PlistPath, Log string
	// Domain is the user's launchd domain, gui/<uid>.
	Domain string
	// Command runs a program and returns its error.
	Command func(name string, args ...string) error
}

// Install writes the plist and loads it, which starts the agent. Running it again replaces a
// loaded agent: launchctl bootstrap refuses a label that is loaded, so it is booted out first.
func (l Launchd) Install() error {
	if err := os.MkdirAll(filepath.Dir(l.PlistPath), 0o755); err != nil {
		return err
	}
	if err := os.WriteFile(l.PlistPath, []byte(Plist(l.Exe, l.Config, l.Path, l.Log)), 0o644); err != nil {
		return err
	}
	_ = l.Command("launchctl", "bootout", l.Domain+"/"+Name) // fails when it is not loaded
	if err := l.Command("launchctl", "bootstrap", l.Domain, l.PlistPath); err != nil {
		return fmt.Errorf("launchctl bootstrap %s %s: %w", l.Domain, l.PlistPath, err)
	}
	return nil
}

// Uninstall stops the agent and removes the plist. A missing plist is not an error.
func (l Launchd) Uninstall() error {
	if _, err := os.Stat(l.PlistPath); errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	_ = l.Command("launchctl", "bootout", l.Domain+"/"+Name) // fails when it is not loaded
	return os.Remove(l.PlistPath)
}
