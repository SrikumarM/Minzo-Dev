// SPDX-License-Identifier: Apache-2.0

package service

import (
	"log/slog"
	"os"
	"os/exec"

	"minzo.dev/minzo/internal/agent"
)

// Install installs the service for the binary at exe, named name and running as user (both empty
// for the hardened default install; set for a self-contained install, ADR 0066).
func Install(exe, work, config, name, user string) error {
	return system(exe, work, config, name, user).Install()
}

// Uninstall removes the service named name (empty for the default).
func Uninstall(config, name string) error { return system("", "", config, name, "").Uninstall() }

// Status, Start, Stop and Restart drive the already-installed unit named name (empty for the default).
func Status(name string) error  { return system("", "", "", name, "").Status() }
func Start(name string) error   { return system("", "", "", name, "").Start() }
func Stop(name string) error    { return system("", "", "", name, "").Stop() }
func Restart(name string) error { return system("", "", "", name, "").Restart() }

func system(exe, work, config, name, user string) Systemd {
	unitName := name
	if unitName == "" {
		unitName = Name
	}
	_, selinux := os.Stat("/sys/fs/selinux/enforce") // there only while SELinux is on
	return Systemd{Exe: exe, Work: work, Config: config, User: user, SvcName: name, SELinux: selinux == nil,
		UnitPath: "/etc/systemd/system/" + unitName + ".service",
		Command: func(name string, args ...string) error {
			cmd := exec.Command(name, args...)
			cmd.Stdout, cmd.Stderr = os.Stderr, os.Stderr
			return cmd.Run()
		},
		Lookup: agent.LookupUser}
}

// IsService reports whether the process runs under the Windows service manager; never on Linux,
// where systemd runs it as a plain foreground process.
func IsService() bool { return false }

// RunService runs fn as a Windows service; it is not used on Linux.
func RunService(string, func(<-chan Signal, *slog.Logger) int) int { return 1 }
