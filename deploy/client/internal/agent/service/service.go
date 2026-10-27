// SPDX-License-Identifier: Apache-2.0

// Package service installs ci-agent as a service that starts at boot: an SCM service on Windows
// and a systemd unit on Linux (R22, KTD12). The definitions are plain data built here, so tests
// on any system can check them.
package service

import (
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
const Name = "ci-agent"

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
	DisplayName:      "CI agent",
	Description:      "Runs pipeline jobs for the CI server.",
	Account:          "LocalSystem",
	Args:             []string{"run"},
	DelayedAutoStart: true,
	RestartDelay:     5 * time.Second,
	Restarts:         3,
	ResetPeriod:      24 * time.Hour,
	EventSource:      Name,
}

// Unit returns the systemd unit for the binary at exe with the given work folder.
// deploy/ci-agent.service is this text for the defaults. Exit 3 means the secret was refused, so
// systemd does not restart it. The config folder stays read-only to the service.
func Unit(exe, work string) string {
	return `# SPDX-License-Identifier: Apache-2.0
#
# ci-agent systemd unit, as written by ` + "`ci-agent service install`" + `.
[Unit]
Description=CI agent (pull-based pipeline runner)
Wants=network-online.target
After=network-online.target docker.service

[Service]
Type=simple
User=ci-agent
Group=ci-agent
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
ReadWritePaths=` + work + `

[Install]
WantedBy=multi-user.target
`
}

// Systemd installs the Linux service. Its fields are the system it acts on, so tests can use
// temporary folders and fake commands.
type Systemd struct {
	Exe, Work, Config string
	// UnitPath is where the unit is written, normally /etc/systemd/system/ci-agent.service.
	UnitPath string
	// Command runs a program and returns its error.
	Command func(name string, args ...string) error
	// Lookup returns the uid and gid of a user, or an error when it does not exist.
	Lookup func(name string) (uid, gid int, err error)
}

// errNoSystemd explains what to do on a host without systemd.
var errNoSystemd = errors.New("this host has no systemd tools; run `ci-agent run` under your own supervisor instead")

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

// Install creates the ci-agent user when missing, gives it the work folder and credentials.json,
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
	for _, p := range []string{s.Work, filepath.Join(s.Config, "credentials.json")} {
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
